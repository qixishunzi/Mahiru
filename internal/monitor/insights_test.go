package monitor

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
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
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestQuotaCycle(t *testing.T) {
	inZone(t, "UTC")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	from, to := quotaCycle(13, now)
	if !from.Equal(time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day 13: %v – %v", from, to)
	}
	from, _ = quotaCycle(31, now) // out of range: the 1st, as the scheduler does
	if !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day 31: %v", from)
	}
}

func TestDailyTrafficFillsEmptyDays(t *testing.T) {
	inZone(t, "UTC")
	db := testDB(t)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Up: 5, Down: 50})
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Up: 9, Down: 9})
	days := dailyTraffic(db, now, 30)
	if len(days) != 30 || days[29].Date != "2026-12-10" || days[0].Date != "2026-11-11" {
		t.Fatalf("range: %s … %s (%d)", days[0].Date, days[len(days)-1].Date, len(days))
	}
	if days[27] != (DayTraffic{Date: "2026-12-08", Up: 5, Down: 50}) || days[28].Up+days[28].Down != 0 {
		t.Fatalf("values: %+v %+v", days[27], days[28])
	}
}

// Users fall into quota buckets by the fullest of their limited plans;
// online users come from the online servers' heartbeats.
func TestUserStatsAndStates(t *testing.T) {
	db := testDB(t)
	now := time.Now().UTC()
	mk := func(name string) string {
		u := model.User{Username: name, Status: model.StatusActive}
		db.Create(&u)
		return u.ID
	}
	ent := func(uid string, limit, used int64, status string, expires *time.Time, unlimited bool) {
		db.Create(&model.UserEntitlement{UserID: uid, PlanID: "pln_x", TrafficLimit: limit, UsedDown: used, Status: status, ExpiresAt: expires, Unlimited: unlimited})
	}
	soon := now.Add(48 * time.Hour)
	past := now.Add(-48 * time.Hour)
	light, near, over, unl, gone := mk("light"), mk("near"), mk("over"), mk("unl"), mk("gone")
	ent(light, 100, 10, model.EntActive, nil, false)
	ent(near, 100, 85, model.EntActive, &soon, false)
	ent(over, 100, 20, model.EntExhausted, nil, false)
	ent(over, 100, 5, model.EntActive, nil, false) // a second plan
	ent(unl, 0, 999, model.EntActive, nil, true)
	ent(gone, 100, 0, model.EntExpired, &past, false)
	db.Create(&model.Server{Name: "s1", Status: model.ServerOnline, LastMetrics: model.J(map[string]any{"online_ips": map[string]any{light: 2}})})
	db.Create(&model.Server{Name: "s2", Status: model.ServerOffline, LastMetrics: model.J(map[string]any{"online_ips": map[string]any{near: 1}})})

	st := userStats(db, now)
	if st.Total != 5 || st.MultiPlan != 1 || st.Online != 1 || st.OnlineIDs[light] != 2 {
		t.Fatalf("counts: %+v", st)
	}
	if st.OverQuota != 1 || st.NearQuota != 1 || st.QuotaBuckets != [5]int64{1, 0, 0, 1, 1} {
		t.Fatalf("quota: over %d near %d buckets %v", st.OverQuota, st.NearQuota, st.QuotaBuckets)
	}
	if st.Expiring != 1 || st.Expired != 1 || len(st.DailyActive) != 30 {
		t.Fatalf("expiry: %+v", st)
	}
	for state, want := range map[string]string{"online": light, "near": near, "over": over, "expiring": near, "expired": gone} {
		if got := usersByState(db, state, now); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v", state, got)
		}
	}
}

// inZone runs a test with the panel's time zone set to name.
func inZone(t *testing.T, name string) {
	t.Helper()
	if err := clock.SetZone(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clock.SetZone("") }) // back to the default
}

// In China the cycle and the days begin at 16:00 UTC the day before.
func TestCalendarInChina(t *testing.T) {
	inZone(t, "Asia/Shanghai")
	now := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC) // 04:00 on 13 Dec in Beijing
	from, to := quotaCycle(13, now)
	if !from.Equal(time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2027, 1, 12, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("cycle %v – %v", from, to)
	}
	db := testDB(t)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC), Up: 1, Down: 2})
	days := dailyTraffic(db, now, 2)
	if days[1] != (DayTraffic{Date: "2026-12-13", Up: 1, Down: 2}) || days[0].Date != "2026-12-12" {
		t.Fatalf("days %+v", days)
	}
}
