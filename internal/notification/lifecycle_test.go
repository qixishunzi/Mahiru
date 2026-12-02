package notification

import (
	"path/filepath"
	"testing"
	"time"

	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func engineDB(t *testing.T) *Engine {
	t.Helper()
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
	return &Engine{d: &deps.Deps{DB: db, Bus: events.New()}, over: map[string]time.Time{}, lastRun: map[string]time.Time{}}
}

func status(t *testing.T, e *Engine, event string) string {
	t.Helper()
	var ev model.AlertEvent
	if err := e.d.DB.Where("event = ?", event).Order("created_at desc").Take(&ev).Error; err != nil {
		return "none"
	}
	return ev.Status
}

// Alerts that fire on a failure resolve when the same thing succeeds later;
// an upgrade the administrator cancelled is not a failure.
func TestAlertsResolveOnRecovery(t *testing.T) {
	e := engineDB(t)
	up := func(status string) {
		e.onTaskDone(events.Event{Topic: "task.done", Data: map[string]any{"kind": "agent.upgrade", "server_id": "srv_1", "status": status, "task_id": "tsk_1"}})
	}
	up(model.TaskCancelled)
	if s := status(t, e, "agent_upgrade_failed"); s != "none" {
		t.Fatalf("cancelled upgrade fired an alert: %s", s)
	}
	up(model.TaskFailed)
	if s := status(t, e, "agent_upgrade_failed"); s != "firing" {
		t.Fatalf("failed upgrade: %s", s)
	}
	up(model.TaskSucceeded)
	if s := status(t, e, "agent_upgrade_failed"); s != "resolved" {
		t.Fatalf("succeeded upgrade must resolve: %s", s)
	}

	e.onAlertTopic(events.Event{Topic: "alert.node_unhealthy", Data: map[string]any{"node_id": "nod_1", "name": "n1", "error": "EOF"}})
	if s := status(t, e, "node_unhealthy"); s != "firing" {
		t.Fatalf("node unhealthy: %s", s)
	}
	e.onAlertTopic(events.Event{Topic: "alert.node_healthy", Data: map[string]any{"node_id": "nod_1", "name": "n1"}})
	if s := status(t, e, "node_unhealthy"); s != "resolved" {
		t.Fatalf("healthy node must resolve: %s", s)
	}
}
