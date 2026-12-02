// Package trafficmonitor serves 流量监听: where users connected (destination
// host, port, bytes) on servers where an administrator switched traffic
// monitoring on. Reading it needs the traffic:monitor permission.
package trafficmonitor

import (
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

// MaxRange bounds one query (records are kept for days, not months).
const MaxRange = 31 * 24 * time.Hour

type module struct{ d *deps.Deps }

// Register mounts GET /admin/traffic-monitor.
func Register(d *deps.Deps) {
	m := &module{d: d}
	d.Admin.GET("/traffic-monitor", auth.Perm("traffic:monitor"), httpx.Handler(m.query))
}

// Row is one line of a grouped result; fields that are not part of the
// grouping are left empty.
type Row struct {
	UserID   string    `json:"user_id,omitempty"`
	Username string    `json:"username,omitempty"`
	Admin    bool      `json:"admin,omitempty"` // an administrator's own account
	NodeID   string    `json:"node_id,omitempty"`
	Node     string    `json:"node,omitempty"`
	Hour     time.Time `json:"hour,omitempty"`
	Host     string    `json:"host,omitempty"`
	Port     int       `json:"port,omitempty"`
	Network  string    `json:"network,omitempty"`
	Protocol string    `json:"protocol,omitempty"`
	Up       int64     `json:"up"`
	Down     int64     `json:"down"`
	Conns    int64     `json:"conns"`
	Users    int64     `json:"users,omitempty"` // distinct users (by host, node, totals)
	Hosts    int64     `json:"hosts,omitempty"` // distinct hosts (by user, node, totals)
	Last     time.Time `json:"last"`            // start of the last hour seen
}

// Query are the filters of GET /traffic-monitor.
type Query struct {
	From, To time.Time
	ServerID string
	UserID   string
	NodeID   string
	Host     string // substring
	Group    string // host | user | node | hour | detail
	Limit    int
}

func parseQuery(c *gin.Context, now time.Time) (Query, error) {
	q := Query{To: now, From: now.Add(-24 * time.Hour), ServerID: c.Query("server_id"), UserID: c.Query("user_id"), NodeID: c.Query("node_id"),
		Host: strings.ToLower(strings.TrimSpace(c.Query("q"))), Group: c.DefaultQuery("group", "host"), Limit: 100}
	for name, dst := range map[string]*time.Time{"from": &q.From, "to": &q.To} {
		if v := c.Query(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return q, httpx.InvalidField(name, "RFC 3339 time")
			}
			*dst = t.UTC()
		}
	}
	if !q.From.Before(q.To) || q.To.Sub(q.From) > MaxRange {
		return q, httpx.InvalidField("from", "a range of at most 31 days")
	}
	switch q.Group {
	case "host", "user", "node", "hour", "detail":
	default:
		return q, httpx.InvalidField("group", "host, user, node, hour or detail")
	}
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			return q, httpx.InvalidField("limit", "1 to 500")
		}
		q.Limit = n
	}
	return q, nil
}

// Run executes a query: grouped rows (largest traffic first) and totals.
func Run(db *gorm.DB, q Query) ([]Row, Row, error) {
	base := db.Model(&model.TrafficMonitorRecord{}).Where("traffic_monitor_records.hour >= ? AND traffic_monitor_records.hour < ?",
		q.From.Truncate(time.Hour), q.To)
	if q.ServerID != "" {
		base = base.Where("traffic_monitor_records.server_id = ?", q.ServerID)
	}
	if q.UserID != "" {
		base = base.Where("traffic_monitor_records.user_id = ?", q.UserID)
	}
	if q.NodeID != "" {
		base = base.Where("traffic_monitor_records.node_id = ?", q.NodeID)
	}
	if q.Host != "" {
		base = base.Where("traffic_monitor_records.host LIKE ?", "%"+escapeLike(q.Host)+"%")
	}
	var total Row
	var tl sql.NullString
	err := base.Session(&gorm.Session{}).Select("COALESCE(SUM(up),0), COALESCE(SUM(down),0), COALESCE(SUM(conns),0), MAX(hour), "+
		"COUNT(DISTINCT host), COUNT(DISTINCT user_id)").
		Row().Scan(&total.Up, &total.Down, &total.Conns, &tl, &total.Hosts, &total.Users)
	if err != nil {
		return nil, total, err
	}
	total.Last = parseTime(tl)

	sums := "SUM(traffic_monitor_records.up) AS up, SUM(traffic_monitor_records.down) AS down, " +
		"SUM(traffic_monitor_records.conns) AS conns, MAX(traffic_monitor_records.hour) AS last"
	var sel, group string
	switch q.Group {
	case "host":
		sel = "traffic_monitor_records.host, traffic_monitor_records.port, traffic_monitor_records.network, " +
			"MAX(traffic_monitor_records.protocol) AS protocol, COUNT(DISTINCT traffic_monitor_records.user_id) AS users, " + sums
		group = "traffic_monitor_records.host, traffic_monitor_records.port, traffic_monitor_records.network"
	case "user":
		sel = "traffic_monitor_records.user_id, users.username, users.admin_id, COUNT(DISTINCT traffic_monitor_records.host) AS hosts, " + sums
		group = "traffic_monitor_records.user_id, users.username, users.admin_id"
	case "node":
		sel = "traffic_monitor_records.node_id, nodes.name, COUNT(DISTINCT traffic_monitor_records.host) AS hosts, " +
			"COUNT(DISTINCT traffic_monitor_records.user_id) AS users, " + sums
		group = "traffic_monitor_records.node_id, nodes.name"
	case "hour":
		sel = "traffic_monitor_records.hour, " + sums
		group = "traffic_monitor_records.hour"
	default:
		sel = "traffic_monitor_records.user_id, users.username, traffic_monitor_records.host, traffic_monitor_records.port, " +
			"traffic_monitor_records.network, MAX(traffic_monitor_records.protocol) AS protocol, " + sums
		group = "traffic_monitor_records.user_id, users.username, traffic_monitor_records.host, traffic_monitor_records.port, traffic_monitor_records.network"
	}
	qq := base.Session(&gorm.Session{}).Select(sel).Joins("LEFT JOIN users ON users.id = traffic_monitor_records.user_id")
	if q.Group == "node" {
		qq = qq.Joins("LEFT JOIN nodes ON nodes.id = traffic_monitor_records.node_id")
	}
	qq = qq.Group(group)
	if q.Group == "hour" {
		qq = qq.Order("traffic_monitor_records.hour") // every hour of the range (at most 31 x 24)
	} else {
		qq = qq.Order("SUM(traffic_monitor_records.up) + SUM(traffic_monitor_records.down) DESC").Limit(q.Limit)
	}
	rows, err := qq.Rows()
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		var last, username, protocol, adminID, nodeName, hour sql.NullString
		switch q.Group {
		case "host":
			err = rows.Scan(&r.Host, &r.Port, &r.Network, &protocol, &r.Users, &r.Up, &r.Down, &r.Conns, &last)
		case "user":
			err = rows.Scan(&r.UserID, &username, &adminID, &r.Hosts, &r.Up, &r.Down, &r.Conns, &last)
		case "node":
			err = rows.Scan(&r.NodeID, &nodeName, &r.Hosts, &r.Users, &r.Up, &r.Down, &r.Conns, &last)
		case "hour":
			err = rows.Scan(&hour, &r.Up, &r.Down, &r.Conns, &last)
		default:
			err = rows.Scan(&r.UserID, &username, &r.Host, &r.Port, &r.Network, &protocol, &r.Up, &r.Down, &r.Conns, &last)
		}
		if err != nil {
			return nil, total, err
		}
		r.Username, r.Protocol, r.Last = username.String, protocol.String, parseTime(last)
		r.Admin, r.Node, r.Hour = adminID.String != "", nodeName.String, parseTime(hour)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (m *module) query(c *gin.Context) error {
	q, err := parseQuery(c, time.Now().UTC())
	if err != nil {
		return err
	}
	rows, total, err := Run(m.d.DB.WithContext(c.Request.Context()), q)
	if err != nil {
		return err
	}
	var servers []model.Server
	m.d.DB.Select("id", "name").Where("traffic_monitor = ?", true).Order("name").Find(&servers)
	monitored := make([]gin.H, 0, len(servers))
	for _, s := range servers {
		monitored = append(monitored, gin.H{"id": s.ID, "name": s.Name})
	}
	// how far back records are kept (site settings, 流量监听保留); the page warns when a range reaches further
	retain := m.d.Settings.Site().MonitorRetainDays
	if retain <= 0 {
		retain = 7
	}
	httpx.OK(c, gin.H{"rows": rows, "total": total, "from": q.From, "to": q.To, "monitored_servers": monitored, "retain_days": retain})
	return nil
}

// parseTime reads MAX(hour): SQLite returns text, PostgreSQL a timestamp.
func parseTime(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05-07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s.String); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
