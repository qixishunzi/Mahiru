package backup

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func setupBackupRouter(t *testing.T, dir string, perms []string) (*gin.Engine, *testPanel) {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dbPath := filepath.Join(dir, "mahiru.db")
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	p := &testPanel{dir: dir, dbPath: dbPath, db: db}
	t.Cleanup(p.close)
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	admin := r.Group("/api/v1/admin", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{
			Kind:  auth.KindAdmin,
			ID:    "adm_test",
			Name:  "admin",
			Perms: auth.NewPermSet(perms),
		})
	})
	d := &deps.Deps{
		Cfg:        config.Panel{DataDir: dir},
		DB:         db,
		Settings:   settings.New(db),
		Bus:        events.New(),
		Admin:      admin,
		Background: func(func(context.Context)) {},
	}
	Register(d)
	p.m = &module{d: d}
	return r, p
}

func TestDeleteBackupLocalRemoteAndSafety(t *testing.T) {
	dir := t.TempDir()

	// Read-only role cannot delete backups.
	roRouter, _ := setupBackupRouter(t, t.TempDir(), []string{"backups:read"})
	w := httptest.NewRecorder()
	roRouter.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/bak_none", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("read-only delete status = %d, want 403", w.Code)
	}

	r, p := setupBackupRouter(t, dir, []string{"backups:write"})

	// 1. Local backup: deleting removes both DB row and archive file, and adopt() does not bring it back.
	rec, err := p.m.Run(context.Background(), "adm_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rec.Path); err != nil {
		t.Fatalf("backup file missing before delete: %v", err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+rec.ID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete local backup: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(rec.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup archive still exists on disk after delete: %v", err)
	}
	var count int64
	p.db.Model(&model.BackupRecord{}).Where("id = ?", rec.ID).Count(&count)
	if count != 0 {
		t.Fatalf("backup record still in DB after delete")
	}
	p.m.adopt()
	p.db.Model(&model.BackupRecord{}).Count(&count)
	if count != 0 {
		t.Fatalf("adopt resurrected deleted backup: count=%d", count)
	}
	var logRow model.AuditLog
	if err := p.db.Where("action = ? AND resource_id = ?", "backups.delete", rec.ID).Take(&logRow).Error; err != nil {
		t.Fatalf("missing audit log for backups.delete: %v", err)
	}
	if logRow.Result != "ok" || logRow.Summary != filepath.Base(rec.Path) {
		t.Fatalf("audit log = %+v, want summary %q", logRow, filepath.Base(rec.Path))
	}

	// 2. Remote backup: default delete keeps remote copy; ?remote=1 deletes remote copy too.
	var mu sync.Mutex
	var remoteDeletes []string
	dav := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			mu.Lock()
			remoteDeletes = append(remoteDeletes, req.URL.Path)
			mu.Unlock()
		}
		rw.WriteHeader(http.StatusNoContent)
	}))
	defer dav.Close()
	if err := p.m.saveCfg(settings.Backup{
		Keep:    7,
		Storage: "webdav",
		Targets: []string{"webdav"},
		WebDAV:  map[string]string{"url": dav.URL + "/bk"},
	}); err != nil {
		t.Fatal(err)
	}

	recKeepRemote, err := p.m.Run(context.Background(), "adm_test")
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+recKeepRemote.ID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete without remote=1: %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	if len(remoteDeletes) != 0 {
		t.Fatalf("remote copy deleted without ?remote=1: %v", remoteDeletes)
	}
	mu.Unlock()

	recDelRemote, err := p.m.Run(context.Background(), "adm_test")
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+recDelRemote.ID+"?remote=1", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete with remote=1: %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	gotDeletes := strings.Join(remoteDeletes, ",")
	mu.Unlock()
	wantPath := "/bk/" + filepath.Base(recDelRemote.Path)
	if gotDeletes != wantPath {
		t.Fatalf("remote deletes = %q, want %q", gotDeletes, wantPath)
	}

	// 3. Running backup cannot be deleted; failed backup record can be deleted.
	running := &model.BackupRecord{Kind: "full", Storage: "local", Status: "running"}
	if err := p.db.Create(running).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+running.ID, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("running backup delete status = %d, want 409", w.Code)
	}

	failed := &model.BackupRecord{Kind: "full", Storage: "local", Status: "failed", Error: "disk full"}
	if err := p.db.Create(failed).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+failed.ID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("failed backup delete status = %d, want 204", w.Code)
	}

	// 4. Path safety: sibling directory with shared prefix ("backups-extra") or parent file must never be removed.
	siblingDir := filepath.Join(dir, "backups-extra")
	if err := os.MkdirAll(siblingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(siblingDir, "keep.tar.gz")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	escaped := &model.BackupRecord{Kind: "full", Storage: "local", Status: "ok", Path: outsideFile}
	if err := p.db.Create(escaped).Error; err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/backups/"+escaped.ID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("escaped record delete status = %d, want 204", w.Code)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file was deleted: %v", err)
	}
}
