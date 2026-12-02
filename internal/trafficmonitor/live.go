package trafficmonitor

import (
	"strings"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/events"
	"mahiru/internal/model"
)

// LiveTopic carries each monitored server's open connections (sent by its
// agent every few seconds) to the live 流量监听 view; only admins allowed to
// monitor traffic receive it.
const LiveTopic = "traffic.live"

// LiveConn is one open connection as the live view shows it.
type LiveConn struct {
	ID       uint64 `json:"id"`
	UserID   string `json:"user_id,omitempty"`
	Username string `json:"username,omitempty"`
	Admin    bool   `json:"admin,omitempty"` // an administrator's own subscription
	NodeID   string `json:"node_id,omitempty"`
	Node     string `json:"node,omitempty"`
	Source   string `json:"source,omitempty"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Network  string `json:"network"`
	Protocol string `json:"protocol,omitempty"`
	Outbound string `json:"outbound,omitempty"` // outbound name; "" = direct
	Start    int64  `json:"start"`
	Up       int64  `json:"up"`
	Down     int64  `json:"down"`
}

// LiveRelay returns the hub callback that names the open connections an
// agent sent and publishes them on LiveTopic.
func LiveRelay(db *gorm.DB, bus *events.Bus) func(serverID string, l agentproto.LiveConns) {
	return func(serverID string, l agentproto.LiveConns) {
		var users, nodes, tags []string
		for _, c := range l.Conns {
			if uid, nid, ok := access.ParseIdentity(c.Identity); ok {
				users, nodes = append(users, uid), append(nodes, nid)
			}
			if c.Outbound != "" {
				tags = append(tags, c.Outbound)
			}
		}
		names := func(model any, col string, ids []string, where string, args ...any) map[string]string {
			out := map[string]string{}
			if len(ids) == 0 {
				return out
			}
			type row struct{ K, V string }
			var rows []row
			q := db.Model(model).Select(col+" AS k, name AS v").Where(col+" IN ?", ids)
			if where != "" {
				q = q.Where(where, args...)
			}
			q.Scan(&rows)
			for _, r := range rows {
				out[r.K] = r.V
			}
			return out
		}
		nodeNames := names(&model.Node{}, "id", nodes, "")
		outNames := names(&model.Outbound{}, "tag", tags, "server_id = ? OR server_id IS NULL OR server_id = ''", serverID)
		userNames := map[string]string{}
		admins := map[string]bool{}
		if len(users) > 0 {
			var us []model.User
			db.Select("id", "username", "admin_id").Where("id IN ?", users).Find(&us)
			for _, u := range us {
				userNames[u.ID] = u.Username
				admins[u.ID] = u.AdminID != nil && *u.AdminID != ""
			}
		}
		out := make([]LiveConn, 0, len(l.Conns))
		for _, c := range l.Conns {
			uid, nid, ok := access.ParseIdentity(c.Identity)
			if !ok || c.Host == "" {
				continue // only connections of identified users
			}
			network := c.Network
			if network != "udp" {
				network = "tcp"
			}
			ob := outNames[c.Outbound]
			if ob == "" && c.Outbound != "" && !strings.HasPrefix(c.Outbound, "direct") {
				ob = c.Outbound
			}
			out = append(out, LiveConn{ID: c.ID, UserID: uid, Username: userNames[uid], Admin: admins[uid], NodeID: nid,
				Node: nodeNames[nid], Source: c.Source, Host: strings.ToLower(c.Host), Port: c.Port, Network: network,
				Protocol: c.Protocol, Outbound: ob, Start: c.Start, Up: c.Up, Down: c.Down})
		}
		bus.Publish(LiveTopic, map[string]any{"server_id": serverID, "at": l.At, "total": l.Total, "conns": out})
	}
}
