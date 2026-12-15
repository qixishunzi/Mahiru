package monitor

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/clock"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/quota"
)

// DayTraffic is one day of the 30-day chart.
type DayTraffic struct {
	Date string `json:"date"` // YYYY-MM-DD (the panel's time zone)
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

// dailyTraffic returns the total traffic of each of the last n days, oldest
// first, with empty days included.
func dailyTraffic(db *gorm.DB, now time.Time, n int) []DayTraffic {
	l := clock.Local(now)
	start := clock.Date(l.Year(), l.Month(), l.Day()-(n-1))
	var rows []model.TrafficAggregate
	db.Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ?", "day", model.DimTotal, "all", start).Find(&rows)
	byDay := map[string]model.TrafficAggregate{}
	for _, r := range rows {
		k := clock.DayKey(r.TS)
		a := byDay[k]
		a.Up += r.Up
		a.Down += r.Down
		byDay[k] = a
	}
	out := make([]DayTraffic, 0, n)
	for i := 0; i < n; i++ {
		k := clock.DayKey(clock.Date(l.Year(), l.Month(), l.Day()-(n-1)+i))
		out = append(out, DayTraffic{Date: k, Up: byDay[k].Up, Down: byDay[k].Down})
	}
	return out
}

func dayStart(t time.Time) time.Time { return clock.DayStart(t) }

// quotaCycle is the server traffic cycle containing now (quota.Cycle).
func quotaCycle(resetDay int, now time.Time) (start, end time.Time) {
	return quota.Cycle(resetDay, now)
}

// ServerQuota is one row of the dashboard's server quota card.
type ServerQuota struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Used      int64     `json:"used"`
	Total     int64     `json:"total"` // 0 = unlimited
	CycleFrom time.Time `json:"cycle_from"`
	CycleTo   time.Time `json:"cycle_to"`
	Elapsed   float64   `json:"elapsed"` // share of the cycle already passed, 0..1
	RateDown  int64     `json:"rate_down"`
}

func serverQuotasFrom(servers []model.Server, now time.Time) []ServerQuota {
	out := make([]ServerQuota, 0, len(servers))
	for _, s := range servers {
		from, to := quotaCycle(s.QuotaResetDay, now)
		q := ServerQuota{ID: s.ID, Name: s.Name, Status: s.Status, Used: s.QuotaUsedBytes, Total: s.MonthlyQuotaBytes,
			CycleFrom: from, CycleTo: to, Elapsed: now.Sub(from).Seconds() / to.Sub(from).Seconds()}
		if s.Status == model.ServerOnline && s.LastMetrics.V != nil {
			rx, _ := s.LastMetrics.V["net_rx_rate"].(float64)
			q.RateDown = int64(rx)
		}
		out = append(out, q)
	}
	return out
}

// dimTotal sums one dimension's traffic in [from, to) (the denominator of
// "top N make up x% of all").
func dimTotal(db *gorm.DB, dim string, from, to time.Time) int64 {
	bucket := "hour"
	if to.Sub(from) > 72*time.Hour {
		bucket = "day"
	}
	var n int64
	db.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND ts >= ? AND ts < ?", bucket, dim, from, to).
		Select("COALESCE(SUM(up)+SUM(down),0)").Scan(&n)
	return n
}

// onlineUsers merges the devices each user has online across online servers
// (from the agents' heartbeats).
func onlineUsers(db *gorm.DB) map[string]int {
	_, ids := onlineSnapshot(db)
	return ids
}

func onlineUsersFrom(servers []model.Server) map[string]int {
	out := map[string]int{}
	for _, s := range servers {
		if s.Status != model.ServerOnline {
			continue
		}
		ips, _ := s.LastMetrics.V["online_ips"].(map[string]any)
		for uid, v := range ips {
			if n, ok := v.(float64); ok && n > 0 {
				out[uid] += int(n)
			}
		}
	}
	return out
}

// OnlineUser is a user's live presence across the online servers.
type OnlineUser struct {
	Conns   int      `json:"conns"`
	IPs     []string `json:"ips"`
	UpBps   int64    `json:"up_bps"`
	DownBps int64    `json:"down_bps"`
	Servers []string `json:"servers"` // names of the servers they are connected to
	// the nodes they use now, most connections first
	Nodes []OnlineNode `json:"nodes"`
}

// OnlineNode is one node an online user is connected through.
type OnlineNode struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Conns int    `json:"conns"`
	// Server: an agent too old to count per node reports only the server's
	// total; the entry then names the server instead of a node
	Server bool `json:"server,omitempty"`
}

var onlineMemo struct {
	sync.Mutex
	db  *gorm.DB
	at  time.Time
	out map[string]*OnlineUser
	ids map[string]int
}

// OnlineDetail is every online user's connections, IPs and speed from the
// online servers' last heartbeats (cached briefly so consecutive list/stat
// calls share one query).
func OnlineDetail(db *gorm.DB) map[string]*OnlineUser {
	out, _ := onlineSnapshot(db)
	return out
}

func onlineSnapshot(db *gorm.DB) (map[string]*OnlineUser, map[string]int) {
	onlineMemo.Lock()
	defer onlineMemo.Unlock()
	if onlineMemo.db == db && onlineMemo.out != nil && time.Since(onlineMemo.at) < 900*time.Millisecond {
		return onlineMemo.out, onlineMemo.ids
	}
	var servers []model.Server
	db.Select("id", "name", "status", "last_metrics").Where("status = ?", model.ServerOnline).Order("name").Find(&servers)
	out := map[string]*OnlineUser{}
	for _, s := range servers {
		users, _ := s.LastMetrics.V["online"].(map[string]any)
		for uid, v := range users {
			m, _ := v.(map[string]any)
			conns, _ := m["conns"].(float64)
			up, _ := m["up_bps"].(float64)
			down, _ := m["down_bps"].(float64)
			ips, _ := m["ips"].([]any)
			if conns == 0 && len(ips) == 0 {
				continue
			}
			u := out[uid]
			if u == nil {
				u = &OnlineUser{IPs: []string{}, Servers: []string{}, Nodes: []OnlineNode{}}
				out[uid] = u
			}
			u.Conns += int(conns)
			u.UpBps += int64(up)
			u.DownBps += int64(down)
			u.Servers = append(u.Servers, s.Name)
			if nodes, _ := m["nodes"].(map[string]any); len(nodes) > 0 {
				for nid, v := range nodes {
					if n, _ := v.(float64); n > 0 {
						u.Nodes = append(u.Nodes, OnlineNode{ID: nid, Conns: int(n)})
					}
				}
			} else if conns > 0 {
				u.Nodes = append(u.Nodes, OnlineNode{ID: s.ID, Name: s.Name, Conns: int(conns), Server: true})
			}
			for _, ip := range ips {
				if s, ok := ip.(string); ok && !slices.Contains(u.IPs, s) {
					u.IPs = append(u.IPs, s)
				}
			}
		}
	}
	// node names, in one query
	ids := map[string]bool{}
	for _, u := range out {
		for _, n := range u.Nodes {
			if !n.Server {
				ids[n.ID] = true
			}
		}
	}
	names := map[string]string{}
	if len(ids) > 0 {
		list := make([]string, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		var nodes []model.Node
		db.Select("id", "name").Where("id IN ?", list).Find(&nodes)
		for _, n := range nodes {
			names[n.ID] = n.Name
		}
	}
	for _, u := range out {
		sort.Strings(u.IPs)
		for i := range u.Nodes {
			if u.Nodes[i].Server {
				continue
			}
			if u.Nodes[i].Name = names[u.Nodes[i].ID]; u.Nodes[i].Name == "" {
				u.Nodes[i].Name = u.Nodes[i].ID
			}
		}
		sort.Slice(u.Nodes, func(i, j int) bool {
			if u.Nodes[i].Conns != u.Nodes[j].Conns {
				return u.Nodes[i].Conns > u.Nodes[j].Conns
			}
			return u.Nodes[i].Name < u.Nodes[j].Name
		})
	}
	onlineIDs := onlineUsersFrom(servers)
	for uid, u := range out {
		if _, ok := onlineIDs[uid]; !ok {
			n := len(u.IPs)
			if n == 0 && u.Conns > 0 {
				n = 1
			}
			if n > 0 {
				onlineIDs[uid] = n
			}
		}
	}
	onlineMemo.db, onlineMemo.at, onlineMemo.out, onlineMemo.ids = db, time.Now(), out, onlineIDs
	return out, onlineIDs
}

// UserStats is the users page summary.
type UserStats struct {
	Total        int64                  `json:"total"`
	MultiPlan    int64                  `json:"multi_plan"`    // users with more than one current plan
	ActiveToday  int64                  `json:"active_today"`  // users with traffic today
	Online       int                    `json:"online"`        // users with a live connection
	OnlineIDs    map[string]int         `json:"online_ids"`    // user id -> devices online
	OnlineUsers  map[string]*OnlineUser `json:"online_users"`  // user id -> connections, IPs, speed now
	MonthAverage int64                  `json:"month_average"` // bytes this month per user
	OverQuota    int64                  `json:"over_quota"`
	NearQuota    int64                  `json:"near_quota"`    // ≥ 80 % of the quota used
	Expiring     int64                  `json:"expiring"`      // a plan ends within 7 days
	Expired      int64                  `json:"expired"`       // no current plan, at least one expired
	QuotaBuckets [5]int64               `json:"quota_buckets"` // 0–20 20–50 50–80 80–100 over (users with a quota)
	DailyActive  []DayCount             `json:"daily_active"`
	// user id -> traffic counted on the servers but not booked yet (live overview only)
	Pending map[string]agentproto.PendingTraffic `json:"pending,omitempty"`
}

// DayCount is a count per day.
type DayCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

// quotaUse is the share of its quota a user has used: the fullest of the
// user's current limited plans; ok=false when every plan is unlimited.
type quotaUse struct {
	ratio float64
	ok    bool
}

func userQuotaUse(db *gorm.DB) map[string]quotaUse {
	var ents []model.UserEntitlement
	db.Select("user_id", "status", "unlimited", "traffic_limit", "used_up", "used_down").
		Where("status IN ?", []string{model.EntActive, model.EntExhausted}).Find(&ents)
	out := map[string]quotaUse{}
	for _, e := range ents {
		if e.Unlimited || e.TrafficLimit <= 0 {
			if _, seen := out[e.UserID]; !seen {
				out[e.UserID] = quotaUse{}
			}
			continue
		}
		r := float64(e.Used()) / float64(e.TrafficLimit)
		if e.Status == model.EntExhausted && r < 1 {
			r = 1
		}
		if cur := out[e.UserID]; !cur.ok || r > cur.ratio {
			out[e.UserID] = quotaUse{ratio: r, ok: true}
		}
	}
	return out
}

// usersByState lists the ids of users in one of the users page's states.
func usersByState(db *gorm.DB, state string, now time.Time) []string {
	ids := []string{}
	switch state {
	case "online":
		for id := range onlineUsers(db) {
			ids = append(ids, id)
		}
	case "over", "near":
		for id, u := range userQuotaUse(db) {
			if u.ok && ((state == "over" && u.ratio >= 1) || (state == "near" && u.ratio >= 0.8 && u.ratio < 1)) {
				ids = append(ids, id)
			}
		}
	case "expiring":
		db.Model(&model.UserEntitlement{}).Where("status = ? AND expires_at IS NOT NULL AND expires_at >= ? AND expires_at < ?",
			model.EntActive, now, now.Add(7*24*time.Hour)).Distinct().Pluck("user_id", &ids)
	case "expired":
		db.Raw(`SELECT u.id FROM users u WHERE NOT EXISTS
			(SELECT 1 FROM user_entitlements e WHERE e.user_id = u.id AND e.status IN ('active','pending','exhausted')) AND EXISTS
			(SELECT 1 FROM user_entitlements e2 WHERE e2.user_id = u.id AND e2.status = 'expired')`).Scan(&ids)
	}
	sort.Strings(ids)
	return ids
}

func userStats(db *gorm.DB, now time.Time) UserStats {
	var st UserStats
	db.Model(&model.User{}).Count(&st.Total)
	db.Raw(`SELECT COUNT(*) FROM (SELECT user_id FROM user_entitlements WHERE status IN ('active','exhausted')
		GROUP BY user_id HAVING COUNT(*) > 1) t`).Scan(&st.MultiPlan)
	today := dayStart(now)
	db.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND ts >= ? AND up + down > 0", "hour", model.DimUser, today).
		Distinct("dim_id").Count(&st.ActiveToday)
	st.OnlineUsers, st.OnlineIDs = onlineSnapshot(db)
	st.Online = len(st.OnlineIDs)
	if st.Total > 0 {
		month := clock.MonthStart(now)
		st.MonthAverage = dimTotal(db, model.DimUser, month, now.Add(time.Hour)) / st.Total
	}
	for _, u := range userQuotaUse(db) {
		if !u.ok {
			continue
		}
		switch {
		case u.ratio >= 1:
			st.OverQuota++
			st.QuotaBuckets[4]++
		case u.ratio >= 0.8:
			st.NearQuota++
			st.QuotaBuckets[3]++
		case u.ratio >= 0.5:
			st.QuotaBuckets[2]++
		case u.ratio >= 0.2:
			st.QuotaBuckets[1]++
		default:
			st.QuotaBuckets[0]++
		}
	}
	db.Model(&model.UserEntitlement{}).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at >= ? AND expires_at < ?",
			model.EntActive, now, now.Add(7*24*time.Hour)).
		Distinct("user_id").Count(&st.Expiring)
	db.Raw(`SELECT COUNT(DISTINCT u.id) FROM users u WHERE NOT EXISTS
		(SELECT 1 FROM user_entitlements e WHERE e.user_id = u.id AND e.status IN ('active','pending','exhausted')) AND EXISTS
		(SELECT 1 FROM user_entitlements e2 WHERE e2.user_id = u.id AND e2.status = 'expired')`).Scan(&st.Expired)
	lt := clock.Local(now)
	start := clock.Date(lt.Year(), lt.Month(), lt.Day()-29)
	var rows []struct {
		TS    time.Time
		Count int64
	}
	db.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND ts >= ? AND up + down > 0", "day", model.DimUser, start).
		Select("ts, COUNT(DISTINCT dim_id) AS count").Group("ts").Scan(&rows)
	byDay := map[string]int64{}
	for _, r := range rows {
		byDay[clock.DayKey(r.TS)] += r.Count
	}
	for i := 0; i < 30; i++ {
		k := clock.DayKey(clock.Date(lt.Year(), lt.Month(), lt.Day()-29+i))
		st.DailyActive = append(st.DailyActive, DayCount{Date: k, Count: byDay[k]})
	}
	return st
}

func (m *module) userStats(c *gin.Context) error {
	st := userStats(m.d.DB.WithContext(c.Request.Context()), time.Now().UTC())
	if m.d.Hub != nil {
		// traffic counted on the servers but not booked yet (only while the overview watches live)
		if _, users := m.d.Hub.Pending(); len(users) > 0 {
			st.Pending = users
		}
	}
	httpx.OK(c, st)
	return nil
}

// UsersInState is used by the users list (?state=) to filter by a summary state.
func UsersInState(db *gorm.DB, state string) []string {
	return usersByState(db, state, time.Now().UTC())
}
