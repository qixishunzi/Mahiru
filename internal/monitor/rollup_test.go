package monitor

import (
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/database"
	"mahiru/internal/model"
)

func TestRollupMetricsBigIntAndFailurePreservesRaw(t *testing.T) {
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
	if err := db.AutoMigrate(&model.ServerMetric{}); err != nil {
		t.Fatal(err)
	}

	const gib = int64(1 << 30)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, m := range []model.ServerMetric{
		{ServerID: "srv_1", TS: base.Add(10 * time.Minute), CPU: 20, MemUsed: 16 * gib, MemTotal: 32 * gib, DiskUsed: 500 * gib, DiskTotal: 1000 * gib, Bucket: "raw"},
		{ServerID: "srv_1", TS: base.Add(30 * time.Minute), CPU: 40, MemUsed: 20 * gib, MemTotal: 32 * gib, DiskUsed: 500 * gib, DiskTotal: 1000 * gib, Bucket: "raw"},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := rollupMetrics(db, base.Add(2*time.Hour)); err != nil {
		t.Fatalf("rollupMetrics: %v", err)
	}
	var rawCount int64
	db.Model(&model.ServerMetric{}).Where("bucket = ?", "raw").Count(&rawCount)
	if rawCount != 0 {
		t.Fatalf("raw metrics left = %d, want 0", rawCount)
	}
	var rolled model.ServerMetric
	if err := db.Where("bucket = ?", "1h").Take(&rolled).Error; err != nil {
		t.Fatal(err)
	}
	if rolled.MemUsed != 18*gib || rolled.DiskUsed != 500*gib {
		t.Fatalf("rolled 64-bit values wrong: mem=%d disk=%d", rolled.MemUsed, rolled.DiskUsed)
	}

	// Simulate an INSERT failure (trigger aborting 1h insert): raw rows MUST NOT be deleted.
	if err := db.Create(&model.ServerMetric{ServerID: "srv_1", TS: base.Add(3 * time.Hour), CPU: 50, MemUsed: 8 * gib, Bucket: "raw"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER fail_hourly_insert BEFORE INSERT ON server_metrics WHEN NEW.bucket = '1h' BEGIN SELECT RAISE(ABORT, 'disk full'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := rollupMetrics(db, base.Add(5*time.Hour)); err == nil {
		t.Fatal("expected rollupMetrics to return error when INSERT fails")
	}
	db.Model(&model.ServerMetric{}).Where("bucket = ?", "raw").Count(&rawCount)
	if rawCount != 1 {
		t.Fatalf("raw rows deleted despite rollup INSERT failure: count=%d, want 1", rawCount)
	}
}
