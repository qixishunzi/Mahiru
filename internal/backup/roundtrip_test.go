package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

const testPassphrase = "correct horse battery staple"

// testPanel is a backup module on a real SQLite database in dir, laid out
// the way the panel lays out its data directory.
type testPanel struct {
	m      *module
	db     *gorm.DB
	dir    string
	dbPath string
	closed bool
}

func openPanel(t *testing.T, dir string) *testPanel {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	p := &testPanel{dir: dir, dbPath: filepath.Join(dir, "mahiru.db")}
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: p.dbPath})
	if err != nil {
		t.Fatal(err)
	}
	p.db = db
	t.Cleanup(p.close)
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	p.m = &module{d: &deps.Deps{Cfg: config.Panel{DataDir: dir}, DB: db, Settings: settings.New(db), Bus: events.New()}}
	return p
}

func (p *testPanel) close() {
	if p.closed {
		return
	}
	p.closed = true
	if s, err := p.db.DB(); err == nil {
		s.Close()
	}
}

// restore calls the restore endpoint as the router does.
func (p *testPanel) restore(t *testing.T, id string, body map[string]any) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/backups/:id/restore", httpx.Handler(p.m.restore))
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/backups/"+id+"/restore", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("restore response %d is not JSON: %s", w.Code, w.Body.String())
	}
	return w.Code, out
}

func usernames(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var names []string
	if err := db.Model(&model.User{}).Order("username").Pluck("username", &names).Error; err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, ",")
}

func errMessage(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// An encrypted backup made by Run restores the database as it was: the
// dry run only previews, a wrong passphrase is refused, and the real restore
// stages the snapshot, restarts the panel (exit code 3) and is applied before
// the database opens again.
func TestBackupRestoreRoundTripEncrypted(t *testing.T) {
	dir := t.TempDir()
	p := openPanel(t, dir)
	for _, name := range []string{"alice", "bob"} {
		if err := p.db.Create(&model.User{Username: name, Status: model.StatusActive}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := p.db.Create(&model.Server{Name: "tokyo-1", Status: model.ServerOnline}).Error; err != nil {
		t.Fatal(err)
	}
	if err := p.m.saveCfg(settings.Backup{Keep: 7, Storage: "local", Encrypt: true, Passphrase: testPassphrase}); err != nil {
		t.Fatal(err)
	}

	rec, err := p.m.Run(context.Background(), "usr_test")
	if err != nil {
		t.Fatal(err)
	}
	var stored model.BackupRecord
	if err := p.db.Where("id = ?", rec.ID).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != "ok" || !stored.Encrypted || stored.Storage != "local" || stored.FinishedAt == nil || !strings.HasSuffix(stored.Path, ".tar.gz.mhbk") {
		t.Fatalf("backup record: %+v", stored)
	}
	data, err := os.ReadFile(stored.Path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if !bytes.HasPrefix(data, []byte(magic)) || int64(len(data)) != stored.Size || hex.EncodeToString(sum[:]) != stored.SHA256 {
		t.Fatalf("archive does not match its record (size %d/%d, magic %q)", len(data), stored.Size, data[:len(magic)])
	}
	if _, _, _, err := readArchive(data); err == nil {
		t.Fatal("encrypted archive readable without the passphrase")
	}

	// the data changes after the backup
	if err := p.db.Where("username = ?", "bob").Delete(&model.User{}).Error; err != nil {
		t.Fatal(err)
	}
	p.db.Model(&model.User{}).Where("username = ?", "alice").Update("username", "mallory")
	p.db.Create(&model.User{Username: "carol", Status: model.StatusActive})
	p.db.Where("1 = 1").Delete(&model.Server{})
	if got := usernames(t, p.db); got != "carol,mallory" {
		t.Fatalf("users after the change: %s", got)
	}

	// dry run: previews the backup, changes nothing
	code, out := p.restore(t, rec.ID, map[string]any{"dry_run": true, "passphrase": testPassphrase})
	if code != 200 {
		t.Fatalf("dry run: %d %v", code, out)
	}
	pv, _ := out["data"].(map[string]any)
	man, _ := pv["manifest"].(map[string]any)
	counts, _ := man["counts"].(map[string]any)
	if pv["dry_run"] != true || pv["payload"] != "mahiru.db" || pv["schema_matches"] != true || pv["staged"] != nil {
		t.Fatalf("dry run preview: %v", pv)
	}
	if man["driver"] != "sqlite" || counts["users"] != float64(2) || counts["servers"] != float64(1) {
		t.Fatalf("manifest: %v", man)
	}
	if got := usernames(t, p.db); got != "carol,mallory" {
		t.Fatalf("dry run changed the database: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "restore-pending.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run staged a restore: %v", err)
	}

	// a wrong passphrase is refused
	code, out = p.restore(t, rec.ID, map[string]any{"dry_run": true, "passphrase": "not the passphrase"})
	if code != 400 || !strings.Contains(errMessage(out), "wrong passphrase") {
		t.Fatalf("wrong passphrase: %d %v", code, out)
	}

	// the real restore runs in a child process: it ends the process (exit 3)
	// so the service manager restarts the panel
	p.close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestoreChildProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "MAHIRU_TEST_RESTORE_DIR="+dir, "MAHIRU_TEST_RESTORE_ID="+rec.ID)
	outb, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("restore did not restart the panel (err %v):\n%s", err, outb)
	}
	if !strings.Contains(string(outb), `"staged":true`) {
		t.Fatalf("restore response:\n%s", outb)
	}
	if _, err := os.Stat(filepath.Join(dir, "restore-pending.db")); err != nil {
		t.Fatalf("restore not staged: %v", err)
	}

	// next start: the staged database replaces the current one
	if err := ApplyPendingRestore(dir, filepath.Join(dir, "mahiru.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "restore-pending.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged restore left behind: %v", err)
	}
	if kept, _ := filepath.Glob(filepath.Join(dir, "backups", "pre-restore-*.db")); len(kept) != 1 {
		t.Fatalf("replaced database not kept: %v", kept)
	}
	p2 := openPanel(t, dir)
	if got := usernames(t, p2.db); got != "alice,bob" {
		t.Fatalf("users after restore: %s", got)
	}
	var servers []model.Server
	p2.db.Find(&servers)
	if len(servers) != 1 || servers[0].Name != "tokyo-1" {
		t.Fatalf("servers after restore: %+v", servers)
	}
	// the restore was audited in the database that was replaced, not in the restored one
	var n int64
	p2.db.Model(&model.AuditLog{}).Where("action = ?", "backups.restore").Count(&n)
	if n != 0 {
		t.Fatalf("restored database holds %d restore audit rows", n)
	}
}

// TestRestoreChildProcess is the panel process of the round trip test: it
// runs the real restore (no passphrase in the request: the saved one is
// used) and must be ended by it.
func TestRestoreChildProcess(t *testing.T) {
	dir := os.Getenv("MAHIRU_TEST_RESTORE_DIR")
	if dir == "" {
		t.Skip("child process of TestBackupRestoreRoundTripEncrypted")
	}
	p := openPanel(t, dir)
	code, out := p.restore(t, os.Getenv("MAHIRU_TEST_RESTORE_ID"), map[string]any{})
	b, _ := json.Marshal(out)
	fmt.Printf("%d %s\n", code, b)
	time.Sleep(10 * time.Second) // the restore exits the process before this ends
	t.Fatal("panel did not exit after the restore")
}

// A modified archive fails the integrity check; an unencrypted backup is a
// plain tar.gz whose preview needs no passphrase.
func TestRestoreRejectsTamperedArchive(t *testing.T) {
	p := openPanel(t, t.TempDir())
	p.db.Create(&model.User{Username: "alice", Status: model.StatusActive})
	rec, err := p.m.Run(context.Background(), "usr_test")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Encrypted || !strings.HasSuffix(rec.Path, ".tar.gz") {
		t.Fatalf("unencrypted backup: %+v", rec)
	}
	code, out := p.restore(t, rec.ID, map[string]any{"dry_run": true})
	if code != 200 {
		t.Fatalf("dry run: %d %v", code, out)
	}
	data, err := os.ReadFile(rec.Path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(rec.Path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = p.restore(t, rec.ID, map[string]any{"dry_run": true})
	if code != 400 || !strings.Contains(errMessage(out), "checksum mismatch") {
		t.Fatalf("tampered archive: %d %v", code, out)
	}
}

// Retention keeps the newest Keep backups and deletes the older archives;
// every kept record still points at its own, intact archive.
func TestRetentionKeepsNewest(t *testing.T) {
	p := openPanel(t, t.TempDir())
	if err := p.m.saveCfg(settings.Backup{Keep: 2, Storage: "local"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 4; i++ {
		p.db.Create(&model.User{Username: fmt.Sprintf("user%d", i), Status: model.StatusActive})
		rec, err := p.m.Run(context.Background(), "usr_test")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, rec.ID)
	}
	var recs []model.BackupRecord
	p.db.Order("created_at desc").Find(&recs)
	if len(recs) != 2 {
		t.Fatalf("kept %d backup records, want 2", len(recs))
	}
	kept := map[string]bool{}
	for _, r := range recs {
		kept[r.ID] = true
	}
	if !kept[ids[2]] || !kept[ids[3]] {
		t.Fatalf("kept %v, want the newest %v", kept, ids[2:])
	}
	if recs[0].Path == recs[1].Path {
		t.Fatalf("two backups share one archive: %s", recs[0].Path)
	}
	files, _ := filepath.Glob(filepath.Join(p.m.dir(), "mahiru-*.tar.gz"))
	if len(files) != 2 {
		t.Fatalf("archives on disk: %v", files)
	}
	for _, r := range recs {
		code, out := p.restore(t, r.ID, map[string]any{"dry_run": true})
		if code != 200 {
			t.Fatalf("kept backup %s not restorable: %d %v", r.ID, code, out)
		}
	}
	// the newest backup holds all four users
	code, out := p.restore(t, ids[3], map[string]any{"dry_run": true})
	pv, _ := out["data"].(map[string]any)
	man, _ := pv["manifest"].(map[string]any)
	counts, _ := man["counts"].(map[string]any)
	if code != 200 || counts["users"] != float64(4) {
		t.Fatalf("newest backup counts: %v", man)
	}
}
