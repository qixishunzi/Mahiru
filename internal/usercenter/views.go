package usercenter

import (
	"time"

	"gorm.io/gorm"

	"mahiru/internal/user"
)

type resetView struct {
	Kind         string `json:"kind"`
	Day          int    `json:"day,omitempty"`
	Weekday      int    `json:"weekday,omitempty"`
	IntervalDays int    `json:"interval_days,omitempty"`
}

type selfEntitlement struct {
	ID           string     `json:"id"`
	PlanID       string     `json:"plan_id"`
	PlanName     string     `json:"plan_name"`
	Status       string     `json:"status"`
	Usable       bool       `json:"usable"`
	Priority     int        `json:"priority"`
	TrafficLimit int64      `json:"traffic_limit"`
	Unlimited    bool       `json:"unlimited"`
	UsedUp       int64      `json:"used_up"`
	UsedDown     int64      `json:"used_down"`
	Remaining    int64      `json:"remaining"`
	StartsAt     time.Time  `json:"starts_at"`
	ExpiresAt    *time.Time `json:"expires_at"`
	Reset        resetView  `json:"reset"`
	NextResetAt  *time.Time `json:"next_reset_at"`
}

func selfEntitlements(db *gorm.DB, uid string) ([]selfEntitlement, error) {
	v, err := user.EntitlementViews(db, uid)
	if err != nil {
		return nil, err
	}
	out := make([]selfEntitlement, len(v))
	for i, e := range v {
		r := e.Reset.V
		out[i] = selfEntitlement{ID: e.ID, PlanID: e.PlanID, PlanName: e.PlanName, Status: e.Status, Usable: e.Usable, Priority: e.Priority,
			TrafficLimit: e.TrafficLimit, Unlimited: e.Unlimited, UsedUp: e.UsedUp, UsedDown: e.UsedDown,
			Remaining: e.Remaining, StartsAt: e.StartsAt, ExpiresAt: e.ExpiresAt,
			Reset: resetView{Kind: r.Kind, Day: r.Day, Weekday: r.Weekday, IntervalDays: r.IntervalDays}, NextResetAt: e.NextResetAt}
	}
	return out, nil
}
