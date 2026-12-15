// Package plan manages plan templates, their instantiation as user
// entitlements, periodic resets and expiry.
package plan

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/events"
	"mahiru/internal/model"
)

func isUnlimitedPlan(p *model.Plan) bool {
	return p.Unlimited || p.Type == model.PlanUnlimited || (p.Type == model.PlanTime && p.TrafficBytes <= 0)
}

// Snapshot freezes a plan's terms.
func Snapshot(p *model.Plan) model.PlanSnapshot {
	return model.PlanSnapshot{Name: p.Name, Type: p.Type, TrafficBytes: p.TrafficBytes, Unlimited: isUnlimitedPlan(p),
		SpeedUpBps: p.SpeedUpBps, SpeedDownBps: p.SpeedDownBps, DeviceLimit: p.DeviceLimit, ConnLimit: p.ConnLimit,
		NodeIDs: p.NodeIDs.V, NodeGroupIDs: p.NodeGroupIDs.V, Permissions: p.Permissions.V, RatioNum: p.RatioNum, RatioDen: p.RatioDen,
		TemplateID: model.Deref(p.TemplateID), NodeLimits: p.NodeLimits.V, TrafficMode: p.TrafficMode, AutoLimits: p.AutoLimits.V}
}

// NextReset computes the next reset time after `after` for a policy.
// anchor is the entitlement start (used by "anniversary").
func NextReset(r model.ResetPolicy, after, anchor time.Time) *time.Time {
	after = after.UTC()
	// days and months of the panel's calendar (site time zone)
	la := clock.Local(after)
	var t time.Time
	switch r.Kind {
	case "daily":
		t = clock.Date(la.Year(), la.Month(), la.Day()+1)
	case "weekly":
		wd := r.Weekday % 7
		delta := (wd - int(la.Weekday()) + 7) % 7
		if delta == 0 {
			delta = 7
		}
		t = clock.Date(la.Year(), la.Month(), la.Day()+delta)
	case "monthly":
		day := clampDay(r.Day)
		t = clock.Date(la.Year(), la.Month(), day)
		if !t.After(after) {
			t = clock.Date(la.Year(), la.Month()+1, day)
		}
	case "anniversary":
		day := clampDay(anchor.UTC().Day())
		t = time.Date(after.Year(), after.Month(), day, anchor.Hour(), anchor.Minute(), 0, 0, time.UTC)
		if !t.After(after) {
			t = time.Date(after.Year(), after.Month()+1, day, anchor.Hour(), anchor.Minute(), 0, 0, time.UTC)
		}
	case "custom":
		if r.IntervalDays <= 0 {
			return nil
		}
		t = anchor.UTC()
		for !t.After(after) {
			t = t.AddDate(0, 0, r.IntervalDays)
		}
	default: // never, manual, ""
		return nil
	}
	return &t
}

func clampDay(d int) int {
	if d < 1 {
		return 1
	}
	if d > 28 {
		return 28 // valid in every month
	}
	return d
}

// AssignInput parameterises Assign.
type AssignInput struct {
	StartsAt *time.Time
	Priority *int
	Remark   string
	ActorID  string
}

// Assign creates an entitlement for a user from a plan (inside tx).
func Assign(tx *gorm.DB, userID string, p *model.Plan, in AssignInput) (*model.UserEntitlement, error) {
	if p.Status != model.StatusActive {
		return nil, fmt.Errorf("plan %s is not active", p.Name)
	}
	now := time.Now().UTC()
	start := now
	if in.StartsAt != nil {
		start = in.StartsAt.UTC()
	}
	e := &model.UserEntitlement{UserID: userID, PlanID: p.ID, PlanVersion: p.Version, Snapshot: model.J(Snapshot(p)),
		TrafficLimit: p.TrafficBytes, Unlimited: isUnlimitedPlan(p), StartsAt: start,
		Reset: p.Reset, Status: model.EntActive, Remark: in.Remark}
	switch {
	case p.Permanent || p.Type == model.PlanPermanent:
		e.ExpiresAt = nil
	case p.FixedExpireAt != nil:
		t := p.FixedExpireAt.UTC()
		e.ExpiresAt = &t
	case p.DurationDays > 0:
		t := start.AddDate(0, 0, p.DurationDays)
		e.ExpiresAt = &t
	}
	if p.Type == model.PlanOneTime || p.Type == model.PlanPermanent {
		e.Reset = model.J(model.ResetPolicy{Kind: "never"})
	}
	if in.Priority != nil {
		e.Priority = *in.Priority
	} else {
		var maxP int
		tx.Model(&model.UserEntitlement{}).Where("user_id = ?", userID).Select("COALESCE(MAX(priority), -1)").Scan(&maxP)
		e.Priority = maxP + 1
	}
	if start.After(now) {
		e.Status = model.EntPending
	}
	e.NextResetAt = NextReset(e.Reset.V, start, start)
	if err := tx.Create(e).Error; err != nil {
		return nil, err
	}
	err := tx.Create(&model.TrafficLedger{At: now, UserID: userID, EntitlementID: e.ID, Kind: model.LedgerGrant,
		Note: assignNote(p), ActorID: in.ActorID}).Error
	return e, err
}

// Scheduler runs resets, expiry and activation.
type Scheduler struct {
	DB  *gorm.DB
	Bus *events.Bus
}

// Run ticks every minute.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	s.Tick(time.Now().UTC())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.Tick(now.UTC())
		}
	}
}

// Tick processes due entitlements; returns the number of changes.
func (s *Scheduler) Tick(now time.Time) int {
	changes := 0
	// activation of future-dated entitlements
	res := s.DB.Model(&model.UserEntitlement{}).Where("status = ? AND starts_at <= ?", model.EntPending, now).Update("status", model.EntActive)
	changes += int(res.RowsAffected)
	// expiry
	res = s.DB.Model(&model.UserEntitlement{}).Where("status IN ? AND expires_at IS NOT NULL AND expires_at <= ?",
		[]string{model.EntActive, model.EntExhausted}, now).Update("status", model.EntExpired)
	changes += int(res.RowsAffected)
	// periodic resets
	var due []model.UserEntitlement
	s.DB.Where("status IN ? AND next_reset_at IS NOT NULL AND next_reset_at <= ?", []string{model.EntActive, model.EntExhausted}, now).Limit(1000).Find(&due)
	for _, e := range due {
		if err := s.DB.Transaction(func(tx *gorm.DB) error { return Reset(tx, &e, now, "", "周期重置") }); err != nil {
			slog.Error("entitlement reset failed", "entitlement", e.ID, "err", err)
			continue
		}
		changes++
	}
	if changes > 0 && s.Bus != nil {
		s.Bus.Publish("access.changed", map[string]any{"reason": "schedule", "changes": changes})
	}
	return changes
}

// Reset zeroes usage of an entitlement and computes the next reset.
func Reset(tx *gorm.DB, e *model.UserEntitlement, now time.Time, actor, note string) error {
	if err := tx.Create(&model.TrafficLedger{At: now, UserID: e.UserID, EntitlementID: e.ID, Kind: model.LedgerReset,
		BilledUp: -e.UsedUp, BilledDown: -e.UsedDown, Note: note, ActorID: actor}).Error; err != nil {
		return err
	}
	upd := map[string]any{"used_up": 0, "used_down": 0, "last_reset_at": now}
	if e.Status == model.EntExhausted {
		upd["status"] = model.EntActive
	}
	upd["next_reset_at"] = NextReset(e.Reset.V, now, e.StartsAt)
	return tx.Model(&model.UserEntitlement{}).Where("id = ?", e.ID).Updates(upd).Error
}

// assignNote is the ledger note of a new assignment, for people to read.
func assignNote(p *model.Plan) string {
	if isUnlimitedPlan(p) {
		return "分配套餐 " + p.Name + "（不限流量）"
	}
	return "分配套餐 " + p.Name + "（流量 " + HumanBytes(p.TrafficBytes) + "）"
}

// HumanBytes writes a byte count in binary multiples, written KB / MB / GB ("100 GB", "1.5 TB").
func HumanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d %s", int64(v), units[i])
	}
	return fmt.Sprintf("%.2f %s", v, units[i])
}
