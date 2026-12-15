package user

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/clock"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/internal/node"
	"mahiru/pkg/secret"
)

func presentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPresentManyUsersPlansAndUserNodesSnapshot(t *testing.T) {
	db := presentTestDB(t)
	now := time.Now().UTC()

	u1 := model.User{Username: "alice", Status: model.StatusActive}
	u2 := model.User{Username: "bob", Status: model.StatusActive}
	db.Create(&u1)
	db.Create(&u2)

	p1 := model.Plan{Name: "Basic", Type: model.PlanPeriodic, TrafficBytes: 1000, DurationDays: 30}
	p2 := model.Plan{Name: "VIP", Type: model.PlanUnlimited, Unlimited: true, Permanent: true}
	db.Create(&p1)
	db.Create(&p2)

	exp := now.Add(72 * time.Hour)
	db.Create(&model.UserEntitlement{UserID: u1.ID, PlanID: p1.ID, Status: model.EntActive, StartsAt: now.Add(-time.Hour), ExpiresAt: &exp,
		TrafficLimit: 1000, UsedUp: 100, UsedDown: 200, Snapshot: model.J(model.PlanSnapshot{Name: "Basic"})})
	db.Create(&model.UserEntitlement{UserID: u1.ID, PlanID: p1.ID, Status: model.EntExhausted, StartsAt: now.Add(-time.Hour),
		TrafficLimit: 500, UsedDown: 500, Snapshot: model.J(model.PlanSnapshot{Name: "Basic"})})
	db.Create(&model.UserEntitlement{UserID: u2.ID, PlanID: p2.ID, Status: model.EntActive, StartsAt: now.Add(-time.Hour),
		Unlimited: true, Snapshot: model.J(model.PlanSnapshot{Name: "VIP"})})

	monthDay := clock.MonthStart(now)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimUser, DimID: u1.ID, TS: monthDay, Up: 40, Down: 60})

	// presentUsers matches presentUser for every user.
	users := []model.User{u1, u2}
	gotUsers := presentUsers(db, users)
	if len(gotUsers) != 2 {
		t.Fatalf("presentUsers len=%d", len(gotUsers))
	}
	for i := range users {
		want := presentUser(db, &users[i]).(userSummary)
		got := gotUsers[i].(userSummary)
		if len(got.Plans) != len(want.Plans) || got.TrafficUsed != want.TrafficUsed || got.TrafficLimit != want.TrafficLimit ||
			got.MonthUp != want.MonthUp || got.MonthDown != want.MonthDown {
			t.Fatalf("user %s mismatch: got=%+v want=%+v", users[i].Username, got, want)
		}
	}

	// presentPlans matches presentPlan (counting DISTINCT user_id).
	plans := []model.Plan{p1, p2}
	gotPlans := presentPlans(db, plans)
	if gotPlans[0].(planSummary).UsersCount != 1 || gotPlans[1].(planSummary).UsersCount != 1 {
		t.Fatalf("presentPlans counts: p1=%d p2=%d", gotPlans[0].(planSummary).UsersCount, gotPlans[1].(planSummary).UsersCount)
	}

	// Verify BuildForUserWithSnapshot + PreloadUserBuildCache reuses snapshot cleanly.
	srv := model.Server{Name: "s1", CommAddress: "203.0.113.5", Status: model.ServerOnline}
	db.Create(&srv)
	ib := model.Inbound{ServerID: srv.ID, Name: "v", Tag: "in-v", Protocol: "vless", Port: 443, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"})}
	db.Create(&ib)
	nd := model.Node{Name: "N1", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true}
	db.Create(&nd)
	db.Model(&model.UserEntitlement{}).Where("user_id = ? AND status = ?", u2.ID, model.EntActive).
		Update("snapshot", model.J(model.PlanSnapshot{Name: "VIP", NodeIDs: []string{nd.ID}}))

	snap, err := access.LoadForUser(db, u2.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	cache := node.PreloadUserBuildCache(db, snap, u2.ID, []string{nd.ID})
	spec, name, err := node.BuildForUserWithSnapshot(db, snap, u2.ID, nd.ID, cache)
	if err != nil || name != "N1" || spec.Server != "203.0.113.5" || spec.Port != 443 {
		t.Fatalf("BuildForUserWithSnapshot: spec=%+v name=%q err=%v", spec, name, err)
	}
}
