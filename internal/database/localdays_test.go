package database

import (
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/model"
)

// Daily counters are rebuilt on Beijing days from the hourly ones, starting
// at the first UTC midnight the hourly counters cover; older days stay.
func TestLocalDaysMigration(t *testing.T) {
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close() // the temp dir cannot be removed on Windows while the file is open
		}
	})
	if err := db.AutoMigrate(model.All()...); err != nil {
		t.Fatal(err)
	}
	utc := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	agg := func(bucket string, ts time.Time, up int64) {
		if err := db.Create(&model.TrafficAggregate{Bucket: bucket, Dim: model.DimTotal, DimID: "all", TS: ts, Up: up}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// hourly counters from 1 Dec 20:00 UTC; the old UTC daily rows
	agg("hour", utc(1, 20), 1) // before the first full UTC day: stays in the old 1 Dec row
	agg("hour", utc(2, 3), 10) // 2 Dec 11:00 Beijing
	agg("hour", utc(2, 17), 100)
	agg("hour", utc(3, 1), 1000) // 3 Dec 09:00 Beijing
	agg("day", utc(1, 0), 5)     // old UTC day 1 Dec (includes the 20:00 hour)
	agg("day", utc(2, 0), 110)   // old UTC day 2 Dec
	agg("day", utc(3, 0), 1000)  // old UTC day 3 Dec
	if err := localDays(db); err != nil {
		t.Fatal(err)
	}
	var rows []model.TrafficAggregate
	db.Where("bucket = ?", "day").Order("ts").Find(&rows)
	got := map[string]int64{}
	for _, r := range rows {
		got[r.TS.UTC().Format("01-02 15h")] = r.Up
	}
	want := map[string]int64{
		"12-01 00h": 5,    // untouched
		"12-01 16h": 10,   // Beijing 2 Dec, from 2 Dec 00:00 UTC on (08:00 Beijing)
		"12-02 16h": 1100, // Beijing 3 Dec
	}
	if len(got) != len(want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("rows %v, want %v", got, want)
		}
	}
}
