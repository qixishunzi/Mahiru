package plan

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahiru/internal/access"
	"mahiru/internal/clock"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

// inZone runs a test with the panel's time zone set to name.
func inZone(t *testing.T, name string) {
	t.Helper()
	if err := clock.SetZone(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clock.SetZone("") }) // back to the default
}

func ts(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }

func TestNextReset(t *testing.T) {
	inZone(t, "UTC")
	anchor := ts("2026-01-31T10:30:00Z")
	cases := []struct {
		p     model.ResetPolicy
		after string
		want  string
	}{
		{model.ResetPolicy{Kind: "daily"}, "2026-11-30T13:00:00Z", "2026-12-01T00:00:00Z"},
		{model.ResetPolicy{Kind: "weekly", Weekday: 1}, "2026-11-30T13:00:00Z", "2026-12-07T00:00:00Z"}, // Monday 30 Nov → next Monday
		{model.ResetPolicy{Kind: "monthly", Day: 1}, "2026-11-30T13:00:00Z", "2026-12-01T00:00:00Z"},
		{model.ResetPolicy{Kind: "monthly", Day: 31}, "2026-02-10T00:00:00Z", "2026-02-28T00:00:00Z"}, // clamped
		{model.ResetPolicy{Kind: "anniversary"}, "2026-03-01T00:00:00Z", "2026-03-28T10:30:00Z"},
		{model.ResetPolicy{Kind: "custom", IntervalDays: 10}, "2026-02-20T00:00:00Z", "2026-02-20T10:30:00Z"},
	}
	for _, c := range cases {
		got := NextReset(c.p, ts(c.after), anchor)
		if got == nil || !got.Equal(ts(c.want)) {
			t.Errorf("%+v after %s: got %v want %s", c.p, c.after, got, c.want)
		}
	}
	if NextReset(model.ResetPolicy{Kind: "never"}, time.Now(), anchor) != nil {
		t.Error("never must not reset")
	}
}

// Resets happen at midnight of the panel's time zone: 16:00 UTC in China.
func TestNextResetLocalMidnight(t *testing.T) {
	inZone(t, "Asia/Shanghai")
	anchor := ts("2026-01-31T10:30:00Z")
	for _, c := range []struct {
		p           model.ResetPolicy
		after, want string
	}{
		{model.ResetPolicy{Kind: "daily"}, "2026-11-30T13:00:00Z", "2026-11-30T16:00:00Z"}, // 21:00 → midnight Beijing
		{model.ResetPolicy{Kind: "daily"}, "2026-11-30T17:00:00Z", "2026-12-01T16:00:00Z"}, // 01:00 on 1 Dec → next midnight
		{model.ResetPolicy{Kind: "monthly", Day: 1}, "2026-11-30T17:00:00Z", "2026-12-31T16:00:00Z"},
	} {
		got := NextReset(c.p, ts(c.after), anchor)
		if got == nil || !got.Equal(ts(c.want)) {
			t.Errorf("%+v after %s: got %v want %s", c.p, c.after, got, c.want)
		}
	}
}

func TestAssignPlanTimeZeroQuotaIsUnlimited(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}

	u := model.User{Username: "timeuser", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}

	// PlanTime with TrafficBytes == 0 and Unlimited == false must create an Unlimited entitlement.
	pTime := model.Plan{
		Name: "30-day time plan", Type: model.PlanTime, TrafficBytes: 0, Unlimited: false,
		DurationDays: 30, Status: model.StatusActive, RatioNum: 1, RatioDen: 1,
	}
	if err := db.Create(&pTime).Error; err != nil {
		t.Fatal(err)
	}
	ent, err := Assign(db, u.ID, &pTime, AssignInput{})
	if err != nil {
		t.Fatalf("Assign time plan: %v", err)
	}
	if !ent.Unlimited || !ent.Snapshot.V.Unlimited {
		t.Fatalf("PlanTime with TrafficBytes=0 must be Unlimited: ent=%+v snap=%+v", ent, ent.Snapshot.V)
	}
	if !access.EntitlementUsable(ent, time.Now().UTC()) {
		t.Fatal("PlanTime entitlement must be usable immediately")
	}
	var ledger model.TrafficLedger
	if err := db.Where("entitlement_id = ? AND kind = ?", ent.ID, model.LedgerGrant).Take(&ledger).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ledger.Note, "不限流量") {
		t.Fatalf("expected unlimited grant note, got %q", ledger.Note)
	}

	// PlanTime with an explicit TrafficBytes > 0 retains its traffic cap.
	pCapped := model.Plan{
		Name: "capped time plan", Type: model.PlanTime, TrafficBytes: 10 << 30, Unlimited: false,
		DurationDays: 30, Status: model.StatusActive, RatioNum: 1, RatioDen: 1,
	}
	if err := db.Create(&pCapped).Error; err != nil {
		t.Fatal(err)
	}
	entCapped, err := Assign(db, u.ID, &pCapped, AssignInput{})
	if err != nil {
		t.Fatalf("Assign capped time plan: %v", err)
	}
	if entCapped.Unlimited || entCapped.TrafficLimit != 10<<30 {
		t.Fatalf("PlanTime with positive cap should stay limited: unlimited=%v limit=%d", entCapped.Unlimited, entCapped.TrafficLimit)
	}
}
