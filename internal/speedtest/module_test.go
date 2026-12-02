package speedtest

import (
	"path/filepath"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

// An outbound test started from the outbound itself (no speed test) records
// the outbound's health, latency and egress IP.
func TestOutboundTestUpdatesHealth(t *testing.T) {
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
	ob := model.Outbound{Name: "landing", Kind: model.OutboundDirect}
	db.Create(&ob)
	task := model.AgentTask{ServerID: "srv_1", Kind: agentproto.TaskOutboundTest, Status: model.TaskSucceeded,
		Params: model.J(map[string]any{"outbound_id": ob.ID}), Result: model.J(map[string]any{"ok": true, "latency_ms": 1012.0, "egress_ip": "203.0.113.7"})}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	m := &module{d: &deps.Deps{DB: db, Bus: events.New()}}
	m.onTaskDone(events.Event{Topic: "task.done", Data: map[string]any{"task_id": task.ID}})
	var got model.Outbound
	db.Where("id = ?", ob.ID).Take(&got)
	if got.Health != "healthy" || got.LatencyMs != 1012 || got.EgressIP != "203.0.113.7" || got.CheckedAt == nil {
		t.Fatalf("outbound not updated: health=%q latency=%d egress=%q", got.Health, got.LatencyMs, got.EgressIP)
	}
}
