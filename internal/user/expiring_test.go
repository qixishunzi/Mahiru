package user

import (
	"testing"
	"time"

	"mahiru/internal/model"
	"mahiru/internal/plan"
)

// The renewal list holds what ends soon or ended recently, soonest first.
func TestExpiringEntitlements(t *testing.T) {
	db := testDB(t)
	p := model.Plan{Name: "Monthly", Type: model.PlanPeriodic, DurationDays: 30, TrafficBytes: 1 << 30, Status: model.StatusActive,
		RatioNum: 1, RatioDen: 1, Version: 1}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	mk := func(name string, expires time.Time, status string) {
		u := model.User{Username: name, Status: model.StatusActive}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		e, err := plan.Assign(db, u.ID, &p, plan.AssignInput{})
		if err != nil {
			t.Fatal(err)
		}
		db.Model(e).Updates(map[string]any{"expires_at": expires, "status": status})
	}
	mk("soon", now.AddDate(0, 0, 3), model.EntActive)
	mk("later", now.AddDate(0, 0, 20), model.EntActive)
	mk("lapsed", now.AddDate(0, 0, -2), model.EntExpired)
	mk("long-gone", now.AddDate(0, 0, -60), model.EntExpired)
	mk("cancelled", now.AddDate(0, 0, 1), "cancelled")

	rows, err := expiringEntitlements(db, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Username)
	}
	if len(names) != 2 || names[0] != "lapsed" || names[1] != "soon" {
		t.Fatalf("got %v", names)
	}
	if rows[1].PlanName != "Monthly" {
		t.Fatalf("plan name %q", rows[1].PlanName)
	}
	if rows, _ := expiringEntitlements(db, now, 30); len(rows) != 3 {
		t.Fatalf("30 days: got %d rows", len(rows))
	}
}
