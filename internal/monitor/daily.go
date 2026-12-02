package monitor

import (
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

// 流量统计 · 每日: every user's traffic in a time range (a day in the
// browser's time zone), per node from the ledger and per client IP from the
// IP records; raw bytes as the servers measured them.

type dailyPart struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type dailyUser struct {
	UserID   string      `json:"user_id"`
	Username string      `json:"username"`
	Admin    bool        `json:"admin"`
	Up       int64       `json:"up"`
	Down     int64       `json:"down"`
	Nodes    []dailyPart `json:"nodes"`
	IPs      []dailyPart `json:"ips"`
}

func (m *module) daily(c *gin.Context) error {
	from, to := parseRange(c, 24*time.Hour)
	if to.Sub(from) > 31*24*time.Hour {
		from = to.Add(-31 * 24 * time.Hour)
	}
	db := m.d.DB
	byUser := map[string]*dailyUser{}
	get := func(uid string) *dailyUser {
		u := byUser[uid]
		if u == nil {
			u = &dailyUser{UserID: uid}
			byUser[uid] = u
		}
		return u
	}
	var nodeRows []struct {
		UserID, NodeID string
		Up, Down       int64
	}
	db.Model(&model.TrafficLedger{}).Select("user_id, node_id, SUM(raw_up) AS up, SUM(raw_down) AS down").
		Where("kind = ? AND at >= ? AND at < ? AND user_id <> ''", model.LedgerUsage, from, to).
		Group("user_id, node_id").Scan(&nodeRows)
	nodeIDs := map[string]bool{}
	for _, r := range nodeRows {
		u := get(r.UserID)
		u.Up += r.Up
		u.Down += r.Down
		u.Nodes = append(u.Nodes, dailyPart{ID: r.NodeID, Up: r.Up, Down: r.Down})
		nodeIDs[r.NodeID] = true
	}
	var ipRows []struct {
		UserID, IP string
		Up, Down   int64
	}
	db.Model(&model.TrafficIPRecord{}).Select("user_id, ip, SUM(up) AS up, SUM(down) AS down").
		Where("hour >= ? AND hour < ?", from, to).Group("user_id, ip").Scan(&ipRows)
	for _, r := range ipRows {
		u := get(r.UserID)
		u.IPs = append(u.IPs, dailyPart{ID: r.IP, Up: r.Up, Down: r.Down})
	}
	// names
	ids := make([]string, 0, len(byUser))
	for id := range byUser {
		ids = append(ids, id)
	}
	var users []model.User
	db.Select("id", "username", "admin_id").Where("id IN ?", ids).Find(&users)
	for _, u := range users {
		if d := byUser[u.ID]; d != nil {
			d.Username, d.Admin = u.Username, u.AdminID != nil
		}
	}
	nids := make([]string, 0, len(nodeIDs))
	for id := range nodeIDs {
		nids = append(nids, id)
	}
	names := map[string]string{}
	var nodes []model.Node
	db.Select("id", "name").Where("id IN ?", nids).Find(&nodes)
	for _, n := range nodes {
		names[n.ID] = n.Name
	}
	out := make([]*dailyUser, 0, len(byUser))
	for _, u := range byUser {
		for i := range u.Nodes {
			u.Nodes[i].Name = names[u.Nodes[i].ID]
		}
		bigFirst(u.Nodes)
		bigFirst(u.IPs)
		if u.Nodes == nil {
			u.Nodes = []dailyPart{}
		}
		if u.IPs == nil {
			u.IPs = []dailyPart{}
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Up+out[i].Down > out[j].Up+out[j].Down })
	httpx.OK(c, gin.H{"from": from, "to": to, "users": out})
	return nil
}

func bigFirst(p []dailyPart) {
	sort.Slice(p, func(i, j int) bool { return p[i].Up+p[i].Down > p[j].Up+p[j].Down })
}
