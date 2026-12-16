package update

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/pkg/safehttp"
)

func TestLatestRelease(t *testing.T) {
	answer := `{"tag_name":"v1.2.3","name":"Mahiru v1.2.3","body":"notes","html_url":"https://example.invalid/r","published_at":"2026-12-01T00:00:00Z"}`
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	oldAPI, oldClient := ReleaseAPI, releaseClient
	ReleaseAPI = srv.URL
	releaseClient = func() *safehttp.Client { return safehttp.New(safehttp.Options{AllowPrivate: true}) }
	defer func() { ReleaseAPI, releaseClient = oldAPI, oldClient }()

	r, err := latestRelease(context.Background(), ReleaseAPI, true)
	if err != nil || r.Version != "v1.2.3" || r.Notes != "notes" {
		t.Fatalf("%+v %v", r, err)
	}
	code = 404
	if _, err := latestRelease(context.Background(), ReleaseAPI, true); err == nil {
		t.Fatal("no release must be reported")
	}
	code, answer = 200, `{"tag_name":"v1; rm -rf /"}`
	if _, err := latestRelease(context.Background(), ReleaseAPI, true); err == nil {
		t.Fatal("a tag that is not a version must be refused")
	}
}

func TestUpdaterState(t *testing.T) {
	dir := t.TempDir()
	m := &module{d: &deps.Deps{Cfg: config.Panel{DataDir: dir}}}
	if st := m.updater(); st.Installed {
		t.Fatal("no updater installed yet")
	}
	ud := filepath.Clean(dir) + "-update"
	t.Cleanup(func() { os.RemoveAll(ud) })
	os.MkdirAll(ud, 0o750)
	os.WriteFile(filepath.Join(ud, ".enabled"), nil, 0o640)
	os.WriteFile(filepath.Join(ud, "status"), []byte("ok\n"), 0o640)
	os.WriteFile(filepath.Join(ud, "log"), []byte("\x1b[32m✓\x1b[0m 面板已更新到 v1.2.3\n"), 0o640)
	st := m.updater()
	if !st.Installed || st.Status != "ok" || st.Log != "✓ 面板已更新到 v1.2.3\n" || st.FinishedAt == nil {
		t.Fatalf("%+v", st)
	}
}

func TestPanelUpdateRequestedAtAndStaleStatusRace(t *testing.T) {
	gin.SetMode(gin.TestMode)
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

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte(`{"tag_name":"v2.0.0","name":"v2.0.0","body":"notes","html_url":"https://example.invalid/r","published_at":"2026-12-01T00:00:00Z"}`))
	}))
	defer srv.Close()
	oldAPI, oldClient := ReleaseAPI, releaseClient
	ReleaseAPI = srv.URL
	releaseClient = func() *safehttp.Client { return safehttp.New(safehttp.Options{AllowPrivate: true}) }
	defer func() { ReleaseAPI, releaseClient = oldAPI, oldClient }()

	m := &module{d: &deps.Deps{DB: db, Cfg: config.Panel{DataDir: dir}}}
	state := filepath.Clean(dir) + "-update"
	t.Cleanup(func() { os.RemoveAll(state) })
	os.MkdirAll(state, 0o755)
	os.WriteFile(filepath.Join(state, ".enabled"), nil, 0o640)

	// Simulate a previous completed update from 1 minute ago.
	statusPath := filepath.Join(state, "status")
	logPath := filepath.Join(state, "log")
	os.WriteFile(statusPath, []byte("ok\n"), 0o640)
	os.WriteFile(logPath, []byte("old run log\n"), 0o640)
	past := time.Now().UTC().Add(-time.Minute)
	os.Chtimes(statusPath, past, past)
	os.Chtimes(logPath, past, past)

	// POST /updates/panel must return requested_at and suppress stale ok/log.
	wPost := httptest.NewRecorder()
	cPost, _ := gin.CreateTestContext(wPost)
	cPost.Request = httptest.NewRequest(http.MethodPost, "/updates/panel", strings.NewReader(`{"version":"v2.0.0"}`))
	cPost.Request.Header.Set("Content-Type", "application/json")
	if err := m.panelUpdate(cPost); err != nil {
		t.Fatalf("panelUpdate: %v", err)
	}
	if wPost.Code != http.StatusAccepted {
		t.Fatalf("POST status = %d, want 202: %s", wPost.Code, wPost.Body.String())
	}
	var postResp struct {
		Data updaterState `json:"data"`
	}
	if err := json.Unmarshal(wPost.Body.Bytes(), &postResp); err != nil {
		t.Fatal(err)
	}
	if !postResp.Data.Pending || postResp.Data.Status != "queued" || postResp.Data.RequestedAt == nil || postResp.Data.FinishedAt != nil || postResp.Data.Log != "" {
		t.Fatalf("unexpected POST response: %+v", postResp.Data)
	}

	// GET /updates/panel while request exists must include requested_at, pending=true, status=queued, no stale log/ok.
	wGet := httptest.NewRecorder()
	cGet, _ := gin.CreateTestContext(wGet)
	cGet.Request = httptest.NewRequest(http.MethodGet, "/updates/panel", nil)
	if err := m.panelStatus(cGet); err != nil {
		t.Fatalf("panelStatus: %v", err)
	}
	var getResp struct {
		Data struct {
			RequestedAt *time.Time   `json:"requested_at"`
			Updater     updaterState `json:"updater"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wGet.Body.Bytes(), &getResp); err != nil {
		t.Fatal(err)
	}
	if getResp.Data.RequestedAt == nil || getResp.Data.Updater.RequestedAt == nil {
		t.Fatalf("GET /updates/panel missing requested_at: %s", wGet.Body.String())
	}
	if !getResp.Data.Updater.Pending || getResp.Data.Updater.Status != "queued" || getResp.Data.Updater.Log != "" || getResp.Data.Updater.FinishedAt != nil {
		t.Fatalf("GET /updates/panel exposed stale state: %+v", getResp.Data.Updater)
	}

	// Race window: request file deleted before updater overwrites stale prior "ok" status.
	os.Remove(filepath.Join(dir, "update", "request"))
	stRace := m.updater()
	if !stRace.Pending || stRace.Status != "queued" || stRace.Log != "" || stRace.FinishedAt != nil {
		t.Fatalf("race window exposed stale prior status: %+v", stRace)
	}

	// Updater writes fresh "running" status after requested_at.
	futureRun := postResp.Data.RequestedAt.Add(time.Second)
	os.WriteFile(statusPath, []byte("running\n"), 0o640)
	os.WriteFile(logPath, []byte("downloading v2.0.0...\n"), 0o640)
	os.Chtimes(statusPath, futureRun, futureRun)
	stRunning := m.updater()
	if stRunning.Pending || stRunning.Status != "running" || stRunning.Log != "downloading v2.0.0...\n" || stRunning.FinishedAt != nil {
		t.Fatalf("unexpected running state: %+v", stRunning)
	}

	// Updater finishes with fresh "ok" status after requested_at.
	futureDone := postResp.Data.RequestedAt.Add(2 * time.Second)
	os.WriteFile(statusPath, []byte("ok\n"), 0o640)
	os.WriteFile(logPath, []byte("updated to v2.0.0\n"), 0o640)
	os.Chtimes(statusPath, futureDone, futureDone)
	stDone := m.updater()
	if stDone.Pending || stDone.Status != "ok" || stDone.FinishedAt == nil || stDone.RequestedAt == nil || stDone.FinishedAt.Before(*stDone.RequestedAt) {
		t.Fatalf("unexpected finished state: %+v", stDone)
	}
}
