package database

import (
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/model"
)

// Per-batch usage rows become one row per hour and key; totals stay; other
// kinds and rows already hourly are untouched.
func TestLedgerHourlyMigration(t *testing.T) {
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := db.AutoMigrate(&model.TrafficLedger{}); err != nil {
		t.Fatal(err)
	}
	h := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	row := func(at time.Duration, user, node, note string, up, billed int64, batch string) {
		r := model.TrafficLedger{At: h.Add(at), UserID: user, NodeID: node, ServerID: "srv", EntitlementID: "ent", Kind: model.LedgerUsage,
			RawUp: up, RawDown: up * 10, BilledUp: billed, BilledDown: billed * 10, Note: note, BatchID: batch}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 120; i++ { // an hour of 30 s batches
		row(time.Duration(i)*30*time.Second, "u1", "n1", "r1", 1, 2, "srv:b:"+string(rune('a'+i%26)))
	}
	row(10*time.Minute, "u1", "n2", "r1", 5, 5, "srv:b:x") // another node
	row(20*time.Minute, "u1", "n1", "r2", 3, 6, "srv:b:y") // another ratio note
	row(65*time.Minute, "u1", "n1", "r1", 4, 8, "srv:b:z") // next hour
	row(70*time.Minute, "u2", "n1", "r1", 9, 9, "")        // already hourly
	db.Create(&model.TrafficLedger{At: h.Add(time.Minute), UserID: "u1", Kind: model.LedgerAdjust, Note: "adjust"})
	if err := ledgerHourly(db); err != nil {
		t.Fatal(err)
	}
	var rows []model.TrafficLedger
	db.Order("at, user_id, node_id, note").Find(&rows)
	type got struct {
		at         time.Duration
		user, node string
		kind, note string
		up, billed int64
		batch      string
	}
	want := []got{
		{0, "u1", "n1", "usage", "r1", 120, 240, ""},
		{0, "u1", "n1", "usage", "r2", 3, 6, ""},
		{0, "u1", "n2", "usage", "r1", 5, 5, ""},
		{time.Minute, "u1", "", "adjust", "adjust", 0, 0, ""},
		{time.Hour, "u1", "n1", "usage", "r1", 4, 8, ""},
		{70 * time.Minute, "u2", "n1", "usage", "r1", 9, 9, ""},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows: %d", len(rows))
	}
	for i, w := range want {
		r := rows[i]
		g := got{r.At.Sub(h), r.UserID, r.NodeID, r.Kind, r.Note, r.RawUp, r.BilledUp, r.BatchID}
		if g != w || r.RawDown != r.RawUp*10 {
			t.Errorf("row %d: %+v want %+v", i, g, w)
		}
	}
	// a second run changes nothing
	if err := ledgerHourly(db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.TrafficLedger{}).Count(&n)
	if n != int64(len(want)) {
		t.Fatalf("second run: %d rows", n)
	}
}
