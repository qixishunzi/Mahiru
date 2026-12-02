package usercenter

import (
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

// 用户中心 · 日志: how much each client IP used in the current period (since
// the latest reset or start of the user's active plans; 30 days without one).

type ipRow struct {
	IP     string    `json:"ip"`
	Up     int64     `json:"up"`
	Down   int64     `json:"down"`
	Nodes  []string  `json:"nodes"`
	LastAt time.Time `json:"last_at"`
}

func (m *module) periodStart(uid string, now time.Time) time.Time {
	from := now.AddDate(0, 0, -30)
	var ents []model.UserEntitlement
	m.d.DB.Select("starts_at", "last_reset_at").Where("user_id = ? AND status = ?", uid, model.EntActive).Find(&ents)
	var latest time.Time
	for _, e := range ents {
		s := e.StartsAt
		if e.LastResetAt != nil && e.LastResetAt.After(s) {
			s = *e.LastResetAt
		}
		if s.After(latest) {
			latest = s
		}
	}
	if !latest.IsZero() && latest.Before(now) {
		from = latest
	}
	return from.UTC()
}

func (m *module) trafficIPs(c *gin.Context) error {
	uid := auth.FromGin(c).ID
	now := time.Now().UTC()
	from := m.periodStart(uid, now)
	var recs []model.TrafficIPRecord
	m.d.DB.Where("user_id = ? AND hour >= ?", uid, from.Truncate(time.Hour)).Find(&recs)
	by := map[string]*ipRow{}
	nodeSeen := map[string]map[string]bool{}
	var nodeIDs []string
	for _, r := range recs {
		row := by[r.IP]
		if row == nil {
			row = &ipRow{IP: r.IP}
			by[r.IP] = row
			nodeSeen[r.IP] = map[string]bool{}
		}
		row.Up += r.Up
		row.Down += r.Down
		if end := r.Hour.Add(time.Hour); end.After(row.LastAt) {
			row.LastAt = end
		}
		if !nodeSeen[r.IP][r.NodeID] {
			nodeSeen[r.IP][r.NodeID] = true
			nodeIDs = append(nodeIDs, r.NodeID)
		}
	}
	names := map[string]string{}
	var nodes []model.Node
	m.d.DB.Select("id", "name").Where("id IN ?", nodeIDs).Find(&nodes)
	for _, n := range nodes {
		names[n.ID] = n.Name
	}
	out := make([]*ipRow, 0, len(by))
	for ip, row := range by {
		for nid := range nodeSeen[ip] {
			if name := names[nid]; name != "" {
				row.Nodes = append(row.Nodes, name)
			}
		}
		sort.Strings(row.Nodes)
		if row.LastAt.After(now) {
			row.LastAt = now
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Up+out[i].Down > out[j].Up+out[j].Down })
	httpx.OK(c, gin.H{"from": from, "ips": out})
	return nil
}
