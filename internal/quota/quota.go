// Package quota computes a server's traffic in its quota cycle (服务器流量配额)
// the way providers bill it: the physical network cards' traffic since the
// cycle began on the panel's calendar, counted both ways, one way or by the
// larger direction, plus the administrator's correction. It is derived from
// the stored counters, so it cannot drift and starts over by itself when a
// new cycle begins.
package quota

import (
	"strings"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/model"
)

// Modes are the ways of counting (QuotaMode).
const (
	ModeBoth = "both" // up + down
	ModeUp   = "up"   // out of the server
	ModeDown = "down" // into the server
	ModeMax  = "max"  // the larger direction
)

// Modes lists the valid modes.
var Modes = []string{ModeBoth, ModeUp, ModeDown, ModeMax}

// Apply counts up and down traffic by mode.
func Apply(mode string, up, down int64) int64 {
	switch mode {
	case ModeUp:
		return up
	case ModeDown:
		return down
	case ModeMax:
		return max(up, down)
	}
	return up + down
}

// Cycle is the quota cycle containing now: it starts at midnight (panel's
// time zone) of the reset day, 1–28 (anything else counts as 1).
func Cycle(resetDay int, now time.Time) (start, end time.Time) {
	if resetDay < 1 || resetDay > 28 {
		resetDay = 1
	}
	l := clock.Local(now)
	m := l.Month()
	start = clock.Date(l.Year(), m, resetDay)
	if start.After(now) {
		m--
		start = clock.Date(l.Year(), m, resetDay)
	}
	return start, clock.Date(l.Year(), m+1, resetDay)
}

// virtual interfaces carry traffic that also crosses a physical card (or
// never leaves the machine): counting them would count it twice
var virtual = []string{"lo", "mh", "docker", "veth", "br-", "virbr", "cni", "flannel", "cali", "tun", "tap", "wg", "warp",
	"tailscale", "zt", "kube", "ifb", "dummy", "sit", "gre", "ip6tnl", "vxlan", "lxc", "podman"}

// Physical reports whether an interface name counts toward the quota.
func Physical(name string) bool {
	for _, p := range virtual {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return name != ""
}

// Raw is the server's physical network traffic (up = sent, down = received)
// in [from, now], from the daily counters (which begin at the panel's midnight,
// like the cycle).
func Raw(db *gorm.DB, serverID string, from time.Time) (up, down int64) {
	var rows []struct {
		DimID    string
		Up, Down int64
	}
	db.Model(&model.TrafficAggregate{}).Select("dim_id, SUM(up) AS up, SUM(down) AS down").
		Where("bucket = ? AND dim = ? AND dim_id LIKE ? AND ts >= ?", "day", model.DimIface, serverID+"/%", from).
		Group("dim_id").Scan(&rows)
	for _, r := range rows {
		if Physical(strings.TrimPrefix(r.DimID, serverID+"/")) {
			up += r.Up
			down += r.Down
		}
	}
	return up, down
}

// Refresh recomputes a server's usage for the cycle containing now and
// stores it; a new cycle drops the previous correction.
func Refresh(db *gorm.DB, serverID string, now time.Time) error {
	var s model.Server
	if err := db.Select("id", "quota_mode", "quota_reset_day", "quota_adjust_bytes", "quota_used_bytes", "quota_cycle_start").
		Where("id = ?", serverID).Take(&s).Error; err != nil {
		return err
	}
	start, _ := Cycle(s.QuotaResetDay, now)
	adjust := s.QuotaAdjustBytes
	if s.QuotaCycleStart == nil || !s.QuotaCycleStart.Equal(start) {
		adjust = 0
	}
	up, down := Raw(db, serverID, start)
	used := Apply(s.QuotaMode, up, down) + adjust
	if used < 0 {
		used = 0
	}
	if used == s.QuotaUsedBytes && adjust == s.QuotaAdjustBytes && s.QuotaCycleStart != nil && s.QuotaCycleStart.Equal(start) {
		return nil
	}
	return db.Model(&model.Server{}).Where("id = ?", serverID).
		Updates(map[string]any{"quota_used_bytes": used, "quota_adjust_bytes": adjust, "quota_cycle_start": start}).Error
}

// Correct sets this cycle's usage to what the administrator says it is (the
// provider's figure): the difference to the measured usage is kept as the
// cycle's correction.
func Correct(db *gorm.DB, s *model.Server, used int64, now time.Time) {
	start, _ := Cycle(s.QuotaResetDay, now)
	up, down := Raw(db, s.ID, start)
	s.QuotaAdjustBytes = used - Apply(s.QuotaMode, up, down)
	s.QuotaUsedBytes = used
	s.QuotaCycleStart = &start
}

// RefreshAll recomputes every server with a quota (a new cycle may have
// begun on a server without traffic).
func RefreshAll(db *gorm.DB, now time.Time) {
	var ids []string
	db.Model(&model.Server{}).Pluck("id", &ids)
	for _, id := range ids {
		_ = Refresh(db, id, now) // a server deleted meanwhile is simply skipped
	}
}
