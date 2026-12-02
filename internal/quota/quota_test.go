package quota_test

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/internal/quota"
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
			_ = s.Close() // test teardown
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func day(db *gorm.DB, id string, ts time.Time, up, down int64) {
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimIface, DimID: id, TS: ts, Up: up, Down: down})
}

func used(db *gorm.DB) model.Server {
	var s model.Server
	db.Where("id = ?", "srv_q").Take(&s)
	return s
}

func TestServerQuota(t *testing.T) {
	if err := clock.SetZone("Asia/Shanghai"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clock.SetZone("") })
	db := testDB(t)
	db.Create(&model.Server{Base: model.Base{ID: "srv_q"}, Name: "q", QuotaResetDay: 1, QuotaMode: quota.ModeBoth})
	now := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)      // 3 Dec, 10:00 in Beijing
	start := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)  // 1 Dec, 00:00 in Beijing
	day(db, "srv_q/eth0", start.AddDate(0, 0, -1), 999, 999) // last cycle
	day(db, "srv_q/eth0", start, 100, 300)
	day(db, "srv_q/eth0", start.AddDate(0, 0, 1), 50, 20)
	day(db, "srv_q/lo", start, 7000, 7000)  // loopback: not billed
	day(db, "srv_q/wg0", start, 8000, 8000) // tunnel over eth0: not billed twice
	day(db, "srv_x/eth0", start, 5, 5)      // another server

	for mode, want := range map[string]int64{quota.ModeBoth: 470, quota.ModeUp: 150, quota.ModeDown: 320, quota.ModeMax: 320} {
		db.Model(&model.Server{}).Where("id = ?", "srv_q").Update("quota_mode", mode)
		if err := quota.Refresh(db, "srv_q", now); err != nil {
			t.Fatal(err)
		}
		if got := used(db).QuotaUsedBytes; got != want {
			t.Errorf("%s: used %d, want %d", mode, got, want)
		}
	}

	// the administrator types the provider's figure: kept as a correction
	db.Model(&model.Server{}).Where("id = ?", "srv_q").Update("quota_mode", quota.ModeBoth)
	s := used(db)
	quota.Correct(db, &s, 1000, now)
	db.Save(&s)
	day(db, "srv_q/eth0", start.AddDate(0, 0, 2), 0, 10)
	if err := quota.Refresh(db, "srv_q", now); err != nil {
		t.Fatal(err)
	}
	if got := used(db).QuotaUsedBytes; got != 1010 {
		t.Fatalf("after correction and more traffic: %d, want 1010", got)
	}
	// a new cycle starts from zero, without the correction
	next := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) // 1 Jan, 08:00 in Beijing
	day(db, "srv_q/eth0", time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC), 3, 4)
	if err := quota.Refresh(db, "srv_q", next); err != nil {
		t.Fatal(err)
	}
	if s := used(db); s.QuotaUsedBytes != 7 || s.QuotaAdjustBytes != 0 {
		t.Fatalf("new cycle: used %d adjust %d, want 7 / 0", s.QuotaUsedBytes, s.QuotaAdjustBytes)
	}
}
