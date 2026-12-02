package trafficmonitor

import (
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func TestRunGroups(t *testing.T) {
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
	alice, bob := model.User{Username: "alice", RatioNum: 1, RatioDen: 1}, model.User{Username: "bob", RatioNum: 1, RatioDen: 1}
	db.Create(&alice)
	db.Create(&bob)
	now := time.Now().UTC().Truncate(time.Hour)
	rec := func(u model.User, host string, hoursAgo int, up, down int64) {
		r := model.TrafficMonitorRecord{Hour: now.Add(-time.Duration(hoursAgo) * time.Hour), ServerID: "srv_1", UserID: u.ID, NodeID: "nod_1",
			Host: host, Port: 443, Network: "tcp", Protocol: "tls", Up: up, Down: down, Conns: 1}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	rec(alice, "www.youtube.com", 1, 100, 9000)
	rec(alice, "www.youtube.com", 2, 100, 1000)
	rec(bob, "www.youtube.com", 1, 50, 500)
	rec(bob, "api.openai.com", 0, 10, 100)
	rec(alice, "old.example", 48, 1, 1) // outside the default range

	q := Query{From: now.Add(-24 * time.Hour), To: now.Add(time.Hour), Group: "host", Limit: 100}
	rows, total, err := Run(db, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Host != "www.youtube.com" || rows[0].Users != 2 || rows[0].Down != 10500 || rows[0].Conns != 3 {
		t.Fatalf("by host: %+v", rows)
	}
	if total.Up+total.Down != 10860 || !total.Last.Equal(now) {
		t.Fatalf("total: %+v", total)
	}
	if !rows[0].Last.Equal(now.Add(-time.Hour)) {
		t.Fatalf("last seen: %v", rows[0].Last)
	}

	q.Group = "user"
	rows, _, err = Run(db, q)
	if err != nil || len(rows) != 2 || rows[0].Username != "alice" || rows[0].Hosts != 1 || rows[1].Username != "bob" || rows[1].Hosts != 2 {
		t.Fatalf("by user: %v %+v", err, rows)
	}

	if total.Hosts != 2 || total.Users != 2 {
		t.Fatalf("distinct totals: %+v", total)
	}
	q.Group = "node"
	rows, _, err = Run(db, q)
	if err != nil || len(rows) != 1 || rows[0].NodeID != "nod_1" || rows[0].Users != 2 || rows[0].Hosts != 2 || rows[0].Conns != 4 {
		t.Fatalf("by node: %v %+v", err, rows)
	}
	q.Group = "hour"
	rows, _, err = Run(db, q)
	if err != nil || len(rows) != 3 || !rows[0].Hour.Equal(now.Add(-2*time.Hour)) || rows[1].Conns != 2 {
		t.Fatalf("by hour: %v %+v", err, rows)
	}

	q.Group, q.UserID, q.Host = "detail", bob.ID, "OPENAI"
	q.Host = "openai"
	rows, _, err = Run(db, q)
	if err != nil || len(rows) != 1 || rows[0].Host != "api.openai.com" || rows[0].Username != "bob" {
		t.Fatalf("detail filtered: %v %+v", err, rows)
	}
}
