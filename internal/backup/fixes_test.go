package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mahiru/internal/database"
	"mahiru/internal/model"
)

func TestSchedulerAndPruneProtectHealthyBackupsOnPartialFailed(t *testing.T) {
	p := openPanel(t, t.TempDir())
	now := time.Now().UTC()

	// 1. Scheduler must NOT re-trigger within `every` after a partial_failed full backup.
	pf := model.BackupRecord{Kind: "full", Storage: "local", Status: "partial_failed", CreatedBy: "scheduler"}
	pf.CreatedAt = now.Add(-10 * time.Minute)
	if err := p.db.Create(&pf).Error; err != nil {
		t.Fatal(err)
	}
	if shouldRunScheduled(p.db, 24*time.Hour, now) {
		t.Fatal("scheduler should not re-trigger every 10m when last backup was partial_failed within interval")
	}
	// Once interval elapses, scheduler runs again.
	if !shouldRunScheduled(p.db, 5*time.Minute, now) {
		t.Fatal("scheduler should run once interval has elapsed")
	}

	// 2. Prune must never allow a flood of partial_failed records to wipe out all healthy "ok" backups.
	p2 := openPanel(t, t.TempDir())
	okRecs := make([]model.BackupRecord, 2)
	for i := range okRecs {
		f := filepath.Join(p2.m.dir(), "mahiru-ok-"+string(rune('a'+i))+".tar.gz")
		_ = os.MkdirAll(p2.m.dir(), 0o700)
		_ = os.WriteFile(f, []byte("ok"), 0o600)
		okRecs[i] = model.BackupRecord{Kind: "full", Storage: "local", Status: "ok", Path: f}
		okRecs[i].CreatedAt = now.Add(-time.Duration(20-i) * time.Hour)
		if err := p2.db.Create(&okRecs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 6; i++ {
		f := filepath.Join(p2.m.dir(), "mahiru-pf-"+string(rune('a'+i))+".tar.gz")
		_ = os.WriteFile(f, []byte("pf"), 0o600)
		r := model.BackupRecord{Kind: "full", Storage: "local", Status: "partial_failed", Path: f}
		r.CreatedAt = now.Add(-time.Duration(6-i) * time.Hour)
		if err := p2.db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}

	p2.m.prune(2)

	var remaining []model.BackupRecord
	p2.db.Order("created_at desc").Find(&remaining)
	okCount := 0
	for _, r := range remaining {
		if r.Status == "ok" {
			okCount++
		}
	}
	if okCount != 2 {
		t.Fatalf("healthy ok backups remaining = %d, want 2 (all records: %+v)", okCount, remaining)
	}
}

func TestConfigKindBackupStripsTelemetryAndPGDumpFlags(t *testing.T) {
	// Verify pg_dump flags for both full and config kinds.
	fullArgs := pgDumpArgs("postgres://u@h/mahiru", "full")
	for _, want := range []string{"--clean", "--if-exists", "--no-owner", "--no-privileges"} {
		if !slices.Contains(fullArgs, want) {
			t.Errorf("pg_dump full args %v missing %s", fullArgs, want)
		}
	}
	cfgArgs := pgDumpArgs("postgres://u@h/mahiru", "config")
	if !slices.Contains(cfgArgs, "--exclude-table-data=traffic_ledgers") || !slices.Contains(cfgArgs, "--exclude-table-data=server_metrics") {
		t.Fatalf("pg_dump config args missing exclude-table-data: %v", cfgArgs)
	}

	// Verify SQLite POST /api/v1/admin/backups {"kind": "config"} strips telemetry while keeping config!
	dir := t.TempDir()
	r, p := setupBackupRouter(t, dir, []string{"backups:write", "backups:read"})
	if err := p.db.Create(&model.User{Username: "alice", Status: model.StatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	if err := p.db.Create(&model.TrafficLedger{At: time.Now().UTC(), UserID: "usr_1", Kind: model.LedgerUsage, RawUp: 999}).Error; err != nil {
		t.Fatal(err)
	}
	if err := p.db.Create(&model.ServerMetric{ServerID: "srv_1", TS: time.Now().UTC(), CPU: 55, Bucket: "raw"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := p.db.Create(&model.LoginLog{SubjectKind: "admin", Username: "admin", IP: "127.0.0.1", At: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/backups", strings.NewReader(`{"kind":"config"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /backups kind=config: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data model.BackupRecord `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.Kind != "config" {
		t.Fatalf("record kind = %q, want config", resp.Data.Kind)
	}

	rawArchive, err := os.ReadFile(resp.Data.Path)
	if err != nil {
		t.Fatal(err)
	}
	man, payload, _, err := readArchive(rawArchive)
	if err != nil {
		t.Fatal(err)
	}
	if man.Kind != "config" {
		t.Fatalf("manifest kind = %q, want config", man.Kind)
	}
	snapPath := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(snapPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	snapDB, err := database.Open(database.Options{Driver: "sqlite", DSN: snapPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s, err := snapDB.DB(); err == nil {
			_ = s.Close()
		}
	}()
	var users, ledgers, metrics, logins int64
	snapDB.Model(&model.User{}).Count(&users)
	snapDB.Model(&model.TrafficLedger{}).Count(&ledgers)
	snapDB.Model(&model.ServerMetric{}).Count(&metrics)
	snapDB.Model(&model.LoginLog{}).Count(&logins)
	if users != 1 || ledgers != 0 || metrics != 0 || logins != 0 {
		t.Fatalf("config backup rows: users=%d (want 1), ledgers=%d, metrics=%d, logins=%d (want 0)", users, ledgers, metrics, logins)
	}
}

func TestApplyPendingRestoreCheckpointsWALIntoPreRestoreBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mahiru.db")
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	// Prevent auto-checkpoint while writing so rows live in -wal when the connection closes abruptly or stays in WAL.
	_ = db.Exec("PRAGMA wal_autocheckpoint=0").Error
	if err := db.Create(&model.User{Username: "wal_only_user", Status: model.StatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	if s, err := db.DB(); err == nil {
		_ = s.Close()
	}

	// Create a valid empty SQLite DB as restore-pending.db.
	pendingPath := filepath.Join(dir, "restore-pending.db")
	pdb, err := database.Open(database.Options{Driver: "sqlite", DSN: pendingPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := pdb.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_ = pdb.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	_ = pdb.Exec("PRAGMA journal_mode=DELETE").Error
	if s, err := pdb.DB(); err == nil {
		_ = s.Close()
	}

	if err := ApplyPendingRestore(dir, dbPath); err != nil {
		t.Fatalf("ApplyPendingRestore: %v", err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, "backups", "pre-restore-*.db"))
	if len(kept) != 1 {
		t.Fatalf("pre-restore backups = %v, want 1", kept)
	}
	preDB, err := database.Open(database.Options{Driver: "sqlite", DSN: kept[0]})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s, err := preDB.DB(); err == nil {
			_ = s.Close()
		}
	}()
	var n int64
	preDB.Model(&model.User{}).Where("username = ?", "wal_only_user").Count(&n)
	if n != 1 {
		t.Fatalf("pre-restore DB lost WAL write: count=%d, want 1", n)
	}
}

func TestArchiveTarEntrySizeCap(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	oversized := bytes.Repeat([]byte("a"), maxMetaEntryBytes+10)
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(oversized))})
	_, _ = tw.Write(oversized)
	_ = tw.Close()
	_ = gz.Close()

	if _, _, _, _, err := readArchiveKey(buf.Bytes()); err == nil {
		t.Fatal("oversized manifest.json entry should be rejected")
	}
}

func TestS3SigV4EncodingAndEndpointPathPrefix(t *testing.T) {
	// 1. Strict RFC 3986 URI encoding checks.
	if got := s3URIEncode("a+b!c*d~e-f_g.h/i j", false); got != "a%2Bb%21c%2Ad~e-f_g.h/i%20j" {
		t.Fatalf("s3URIEncode(path) = %q", got)
	}
	if got := s3URIEncode("a+b!c*d~e/f g", true); got != "a%2Bb%21c%2Ad~e%2Ff%20g" {
		t.Fatalf("s3URIEncode(query) = %q", got)
	}
	q := url.Values{
		"prefix":             {"backups/2026+12!01*/"},
		"list-type":          {"2"},
		"continuation-token": {"tok~1+2"},
	}
	wantQS := "continuation-token=tok~1%2B2&list-type=2&prefix=backups%2F2026%2B12%2101%2A%2F"
	if got := s3CanonicalQuery(q); got != wantQS {
		t.Fatalf("s3CanonicalQuery = %q, want %q", got, wantQS)
	}

	// 2. End-to-end S3 request against a custom path-prefixed endpoint (/minio), verifying exact SigV4 signature!
	secretKey := "test-secret-key"
	var gotPath, gotRawQuery, gotAuth, gotAmzDate, gotContentSHA string
	var gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		rawURI, _, _ := strings.Cut(r.RequestURI, "?")
		gotPath = rawURI
		gotRawQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotAmzDate = r.Header.Get("x-amz-date")
		gotContentSHA = r.Header.Get("x-amz-content-sha256")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := map[string]string{
		"endpoint":   srv.URL + "/minio",
		"bucket":     "my-bucket",
		"region":     "ap-northeast-1",
		"access_key": "AKIA_TEST",
		"secret_key": secretKey,
		"prefix":     "dir+1",
	}
	payload := []byte("backup-bytes")
	if err := putS3(context.Background(), cfg, "file!name*1~2.tar.gz", payload); err != nil {
		t.Fatalf("putS3: %v", err)
	}

	wantEscapedPath := "/minio/my-bucket/dir%2B1/file%21name%2A1~2.tar.gz"
	if gotPath != wantEscapedPath {
		t.Fatalf("request path = %q, want %q", gotPath, wantEscapedPath)
	}
	// Recompute expected AWS SigV4 signature independently.
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])
	if gotContentSHA != wantHash {
		t.Fatalf("content sha256 = %q, want %q", gotContentSHA, wantHash)
	}
	date := gotAmzDate[:8]
	canonical := strings.Join([]string{
		http.MethodPut,
		wantEscapedPath,
		gotRawQuery,
		"host:" + gotHost,
		"x-amz-content-sha256:" + wantHash,
		"x-amz-date:" + gotAmzDate,
		"",
		"host;x-amz-content-sha256;x-amz-date",
		wantHash,
	}, "\n")
	cs := sha256.Sum256([]byte(canonical))
	scope := date + "/ap-northeast-1/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + gotAmzDate + "\n" + scope + "\n" + hex.EncodeToString(cs[:])
	k := hmacSHA256([]byte("AWS4"+secretKey), date)
	k = hmacSHA256(k, "ap-northeast-1")
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	wantSig := hex.EncodeToString(hmacSHA256(k, toSign))
	if !strings.Contains(gotAuth, "Signature="+wantSig) {
		t.Fatalf("Authorization = %q, want Signature=%s", gotAuth, wantSig)
	}
}
