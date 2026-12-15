package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func setupServerTest(t *testing.T) (*deps.Deps, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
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
	r := gin.New()
	admin := r.Group("/api/v1/admin")
	admin.Use(func(c *gin.Context) {
		c.Set("mahiru.principal", auth.SystemPrincipal)
		c.Next()
	})
	bus := events.New()
	st := settings.New(db)
	des := desired.New(db, st)
	hub := agenthub.New(db, bus)
	d := &deps.Deps{
		DB:         db,
		Bus:        bus,
		Settings:   st,
		Desired:    des,
		Hub:        hub,
		Root:       r,
		Public:     r.Group("/api/v1"),
		Admin:      admin,
		User:       r.Group("/api/v1/user"),
		Background: func(func(context.Context)) {},
	}
	Register(d)
	return d, r
}

func TestTaskDoneClearsStartedMessage(t *testing.T) {
	d, r := setupServerTest(t)
	db := d.DB

	srv := model.Server{Name: "srv-1", Status: model.ServerOnline}
	db.Create(&srv)

	task := model.AgentTask{
		ServerID: srv.ID,
		Kind:     agentproto.TaskSpeedtest,
		Status:   model.TaskSucceeded,
		Progress: 100,
		Message:  "started",
	}
	db.Create(&task)

	// 1) Present strips stale "started" on terminal tasks even before DB update
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/tasks/"+task.ID, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /tasks/:id status %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data model.AgentTask `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.Message != "" {
		t.Fatalf("expected Present to hide raw 'started' on completed task, got %q", resp.Data.Message)
	}

	// 2) task.done event clears message = "" in DB when message == "started"
	d.Bus.Publish("task.done", map[string]any{"task_id": task.ID, "server_id": srv.ID, "status": model.TaskSucceeded})
	var stored model.AgentTask
	db.Where("id = ?", task.ID).Take(&stored)
	if stored.Message != "" {
		t.Fatalf("expected DB message cleared from 'started' to '', got %q", stored.Message)
	}
}

func TestOfflineRealityProbeLeavesNoOrphanedTask(t *testing.T) {
	d, _ := setupServerTest(t)
	db := d.DB

	srv := model.Server{Name: "offline-srv", Status: model.ServerOffline}
	db.Create(&srv)

	_, err := CreateTask(context.Background(), d, srv.ID, agentproto.TaskRealityProbe, map[string]any{"targets": []string{"example.com"}}, 60, 1, nil, "admin")
	if err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("expected offline error for reality.probe on offline server, got %v", err)
	}
	var count int64
	db.Model(&model.AgentTask{}).Where("kind = ?", agentproto.TaskRealityProbe).Count(&count)
	if count != 0 {
		t.Fatalf("expected 0 orphaned reality.probe tasks in DB, got %d", count)
	}
}

func TestServerListPresentManyNodeCounts(t *testing.T) {
	d, r := setupServerTest(t)
	db := d.DB

	s1 := model.Server{Name: "s-one", Status: model.ServerOnline}
	s2 := model.Server{Name: "s-two", Status: model.ServerOnline}
	db.Create(&s1)
	db.Create(&s2)
	db.Create(&model.Node{Name: "n1", Type: model.NodeDirect, ServerID: &s1.ID})
	db.Create(&model.Node{Name: "n2", Type: model.NodeDirect, ServerID: &s1.ID})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/servers", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /servers status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct {
			ID        string `json:"id"`
			NodeCount int64  `json:"node_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, row := range resp.Data {
		counts[row.ID] = row.NodeCount
	}
	if counts[s1.ID] != 2 || counts[s2.ID] != 0 {
		t.Fatalf("unexpected server node counts: %+v", counts)
	}
}
