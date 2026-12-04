package backup

import (
	"bytes"
	"context"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func keyOf(t *testing.T, dir string) string {
	t.Helper()
	k, err := secret.LoadOrCreateKeyFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k)
}

func (p *testPanel) upload(t *testing.T, data []byte) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/upload", httpx.Handler(p.m.upload))
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "mahiru-backup.bak")
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// A backup downloaded from one panel is uploaded to a reinstalled one (a new
// master key) and restores with the old key, which the encrypted columns need.
func TestRestoreOnReinstalledPanel(t *testing.T) {
	oldDir, newDir := t.TempDir(), t.TempDir()
	oldKey, newKey := keyOf(t, oldDir), keyOf(t, newDir)
	if oldKey == newKey {
		t.Fatal("keys should differ")
	}
	old := openPanel(t, oldDir)
	old.db.Create(&model.User{Username: "alice", Status: model.StatusActive})
	rec, err := old.m.Run(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(rec.Path)
	if err != nil {
		t.Fatal(err)
	}
	ar, err := openArchive(data, "")
	if err != nil || ar.key != oldKey {
		t.Fatalf("backup does not carry the master key: %v", err)
	}

	p := openPanel(t, newDir)
	if code, out := p.upload(t, []byte("not a backup")); code != 400 {
		t.Fatalf("junk upload: %d %s", code, out)
	}
	code, out := p.upload(t, data)
	if code != 201 {
		t.Fatalf("upload: %d %s", code, out)
	}
	var up model.BackupRecord
	if err := p.db.Where("created_by <> ?", "test").Take(&up).Error; err != nil {
		t.Fatal(err)
	}
	if up.Status != "ok" || up.Size != int64(len(data)) || !strings.HasPrefix(filepath.Clean(up.Path), filepath.Join(newDir, "backups")) {
		t.Fatalf("uploaded record: %+v", up)
	}
	if code, out := p.restore(t, up.ID, map[string]any{"dry_run": true}); code != 200 {
		t.Fatalf("dry run of the uploaded backup: %d %v", code, out)
	}

	uploaded, err := os.ReadFile(up.Path)
	if err != nil {
		t.Fatal(err)
	}
	ar, err = openArchive(uploaded, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := stage(p.m.d.Cfg, ar, up.Path); err != nil {
		t.Fatal(err)
	}
	p.close()
	if err := ApplyPendingRestore(newDir, filepath.Join(newDir, "mahiru.db")); err != nil {
		t.Fatal(err)
	}
	if got := keyOf(t, newDir); got != oldKey {
		t.Fatal("the backup's master key was not restored")
	}
	if kept, _ := filepath.Glob(filepath.Join(newDir, "backups", "pre-restore-*.key")); len(kept) != 1 {
		t.Fatalf("replaced key not kept: %v", kept)
	}
	if _, err := os.Stat(filepath.Join(newDir, "restore-pending.key")); !os.IsNotExist(err) {
		t.Fatalf("staged key left behind: %v", err)
	}
	p2 := openPanel(t, newDir)
	if got := usernames(t, p2.db); got != "alice" {
		t.Fatalf("users after restore: %s", got)
	}
	// the restored database's record of the backup is completed with the
	// uploaded archive, and that archive is not listed a second time
	p2.m.completeRestored()
	p2.m.reconcile()
	p2.m.adopt()
	var recs []model.BackupRecord
	p2.db.Find(&recs)
	if len(recs) != 1 || recs[0].Status != "ok" || filepath.Clean(recs[0].Path) != filepath.Clean(up.Path) {
		t.Fatalf("backups after restore: %+v", recs)
	}
}

// Backup files in the backup directory without a record are listed.
func TestAdoptBackupFiles(t *testing.T) {
	src := openPanel(t, t.TempDir())
	rec, err := src.m.Run(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(rec.Path)

	dir := t.TempDir()
	p := openPanel(t, dir)
	_ = os.MkdirAll(filepath.Join(dir, "backups"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "backups", "mahiru-20261201T000000Z.tar.gz"), data, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "backups", "mahiru-junk.tar.gz"), []byte("junk"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "backups", "pre-restore-x.db"), []byte("x"), 0o600)
	p.m.adopt()
	p.m.adopt()
	var recs []model.BackupRecord
	p.db.Find(&recs)
	if len(recs) != 1 || recs[0].Status != "ok" || recs[0].Size != int64(len(data)) || !recs[0].CreatedAt.Equal(rec.CreatedAt.Truncate(0)) && recs[0].CreatedAt.IsZero() {
		t.Fatalf("adopted: %+v", recs)
	}
}
