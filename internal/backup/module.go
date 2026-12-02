// Package backup creates, stores, verifies and restores panel backups.
//
// Archive layout (tar.gz): manifest.json + mahiru.db (SQLite consistent
// snapshot via VACUUM INTO) or mahiru.sql (pg_dump). Optional encryption:
// "MHBK1" magic + 16 byte salt + AES-256-GCM(Argon2id(passphrase, salt)).
// The panel master key is never included: restoring encrypted fields needs it.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/argon2"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/version"
	"mahiru/pkg/safehttp"
	"mahiru/pkg/secret"
)

const magic = "MHBK1"

type module struct{ d *deps.Deps }

// Manifest describes a backup.
type Manifest struct {
	Version     string           `json:"version"`
	Fingerprint string           `json:"schema_fingerprint"`
	Driver      string           `json:"driver"`
	CreatedAt   time.Time        `json:"created_at"`
	Counts      map[string]int64 `json:"counts"`
}

// Register mounts endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.BackupRecord]{
		Name: "backups", Perm: "backups", NoCreate: true,
		Fields: []crud.Field{
			{Name: "kind", Type: crud.TString, List: true, Filter: true, ReadOnly: true},
			{Name: "storage", Type: crud.TString, List: true, Filter: true, ReadOnly: true},
			{Name: "path", Type: crud.TString, ReadOnly: true},
			{Name: "size", Type: crud.TBytes, List: true, ReadOnly: true},
			{Name: "sha256", Type: crud.TString, ReadOnly: true},
			{Name: "encrypted", Type: crud.TBool, List: true, ReadOnly: true},
			{Name: "status", Type: crud.TString, List: true, Filter: true, ReadOnly: true},
			{Name: "error", Type: crud.TText, ReadOnly: true},
			{Name: "finished_at", Type: crud.TTime, List: true, ReadOnly: true},
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, b *model.BackupRecord) error {
			if b.Storage == "local" && b.Path != "" && strings.HasPrefix(filepath.Clean(b.Path), filepath.Clean(m.dir())) {
				os.Remove(b.Path)
			}
			return nil
		},
	})
	a := d.Admin
	a.POST("/backups", auth.Perm("backups:write"), httpx.Handler(m.create))
	a.GET("/backups/:id/download", auth.Perm("backups:write"), m.download)
	a.POST("/backups/:id/restore", auth.Perm("backups:restore"), httpx.Handler(m.restore))
	a.GET("/settings/backup", auth.Perm("settings:read"), httpx.Handler(m.getSettings))
	a.PUT("/settings/backup", auth.Perm("settings:write"), httpx.Handler(m.putSettings))
	a.POST("/settings/backup/test", auth.Perm("settings:write"), httpx.Handler(m.testRemote))
	d.Background(m.scheduler)
	m.reconcile()
}

func (m *module) dir() string { return filepath.Join(m.d.Cfg.DataDir, "backups") }

// reconcile settles backups left "running" at startup: no backup survives a
// restart, but a restored database holds the record of the very backup it
// came from as it was mid-run. The archive written then (named after the
// time it started) completes the record; without one it failed.
func (m *module) reconcile() {
	var recs []model.BackupRecord
	m.d.DB.Where("status = ?", "running").Find(&recs)
	for _, r := range recs {
		upd := map[string]any{"status": "failed", "error": "interrupted by a restart"}
		for _, delta := range []time.Duration{0, time.Second, -time.Second, 2 * time.Second} {
			matches, _ := filepath.Glob(filepath.Join(m.dir(), "mahiru-"+r.CreatedAt.Add(delta).UTC().Format("20060102T150405Z")+".*"))
			if len(matches) == 0 {
				continue
			}
			data, err := os.ReadFile(matches[0])
			if err != nil {
				break
			}
			sum := sha256.Sum256(data)
			upd = map[string]any{"status": "ok", "error": "", "path": matches[0], "size": int64(len(data)), "sha256": hex.EncodeToString(sum[:])}
			break
		}
		upd["finished_at"] = time.Now().UTC()
		m.d.DB.Model(&model.BackupRecord{}).Where("id = ?", r.ID).Updates(upd)
	}
}

func (m *module) cfg() settings.Backup {
	b := settings.Backup{Keep: 7, Storage: "local"}
	_ = m.d.Settings.Get("backup", &b)
	// secrets are stored encrypted (settings saved before that are plain)
	b.Passphrase = openSecret(b.Passphrase)
	for _, mp := range []map[string]string{b.S3, b.WebDAV} {
		for k, v := range mp {
			if isSecretKey(k) {
				mp[k] = openSecret(v)
			}
		}
	}
	return b
}

// saveCfg stores the settings with the passphrase and remote credentials
// encrypted with the panel key.
func (m *module) saveCfg(b settings.Backup) error {
	b.Passphrase = sealSecret(b.Passphrase)
	cp := func(in map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range in {
			if isSecretKey(k) {
				v = sealSecret(v)
			}
			out[k] = v
		}
		return out
	}
	b.S3, b.WebDAV = cp(b.S3), cp(b.WebDAV)
	return m.d.Settings.Set("backup", b)
}

func isSecretKey(k string) bool {
	return strings.Contains(k, "secret") || strings.Contains(k, "password")
}

func sealSecret(v string) string {
	if v == "" || secret.IsEncrypted(v) {
		return v
	}
	enc, err := secret.Default().Encrypt([]byte(v))
	if err != nil {
		return v
	}
	return enc
}

func openSecret(v string) string {
	if !secret.IsEncrypted(v) {
		return v
	}
	b, err := secret.Default().Decrypt(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func (m *module) getSettings(c *gin.Context) error {
	b := m.cfg()
	if b.Passphrase != "" {
		b.Passphrase = "******"
	}
	for _, mp := range []map[string]string{b.S3, b.WebDAV} {
		for k := range mp {
			if strings.Contains(k, "secret") || strings.Contains(k, "password") {
				mp[k] = "******"
			}
		}
	}
	httpx.OK(c, b)
	return nil
}

// mergeMasked puts the saved secrets back where the form sent the mask.
func (m *module) mergeMasked(in *settings.Backup) error {
	return mergeMasked(in, m.cfg())
}

// mergeMasked puts the secrets of old back where in holds the mask. Remote
// credentials are only reused while the address they are sent to (S3
// endpoint, WebDAV url) is unchanged; otherwise they must be entered again.
func mergeMasked(in *settings.Backup, old settings.Backup) error {
	if in.Passphrase == "******" {
		in.Passphrase = old.Passphrase // never leaves the panel
	}
	for _, r := range []struct {
		name, dest string
		in, old    map[string]string
	}{{"s3", "endpoint", in.S3, old.S3}, {"webdav", "url", in.WebDAV, old.WebDAV}} {
		same := normalizeDest(r.in[r.dest]) == normalizeDest(r.old[r.dest])
		for k, v := range r.in {
			if v != "******" {
				continue
			}
			if !same {
				return httpx.InvalidField(r.name+"."+k, r.dest+" changed: enter "+k+" again")
			}
			r.in[k] = r.old[k]
		}
	}
	return nil
}

func normalizeDest(s string) string { return strings.TrimSuffix(strings.TrimSpace(s), "/") }

// testRemote checks the remote target the way a backup uses it: a small
// probe file is uploaded and deleted again (write and delete permission;
// the probe is not named like a backup).
func (m *module) testRemote(c *gin.Context) error {
	var in settings.Backup
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if err := m.mergeMasked(&in); err != nil {
		return err
	}
	if in.Storage == "" || in.Storage == "local" {
		httpx.OK(c, gin.H{"ok": true})
		return nil
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	name := "mahiru-probe-" + time.Now().UTC().Format("20060102T150405Z") + ".txt"
	if err := remotePut(ctx, in, name, []byte("mahiru backup connection test\n")); err != nil {
		httpx.OK(c, gin.H{"ok": false, "step": "upload", "error": err.Error()})
		return nil
	}
	if err := remoteDelete(ctx, in, name); err != nil {
		httpx.OK(c, gin.H{"ok": false, "step": "delete", "error": err.Error()})
		return nil
	}
	httpx.OK(c, gin.H{"ok": true})
	return nil
}

func (m *module) putSettings(c *gin.Context) error {
	var in settings.Backup
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if err := m.mergeMasked(&in); err != nil {
		return err
	}
	if in.Encrypt && len(in.Passphrase) < 12 {
		return httpx.InvalidField("passphrase", "at least 12 characters for encrypted backups")
	}
	if in.Schedule != "" {
		if _, err := parseEvery(in.Schedule); err != nil {
			return httpx.InvalidField("schedule", err.Error())
		}
	}
	switch in.Storage {
	case "", "local", "s3", "webdav":
	default:
		return httpx.InvalidField("storage", "local, s3 or webdav")
	}
	err := m.saveCfg(in)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "settings.backup", ResourceType: "settings", ResourceID: "backup", Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func parseEvery(s string) (time.Duration, error) {
	switch s {
	case "@daily":
		return 24 * time.Hour, nil
	case "@weekly":
		return 7 * 24 * time.Hour, nil
	}
	if !strings.HasPrefix(s, "@every ") {
		return 0, errors.New("use @daily, @weekly or @every <duration>")
	}
	d, err := time.ParseDuration(strings.TrimPrefix(s, "@every "))
	if err != nil || d < time.Hour {
		return 0, errors.New("interval must be at least 1h")
	}
	return d, nil
}

func (m *module) create(c *gin.Context) error {
	p := auth.FromGin(c)
	rec, err := m.Run(c.Request.Context(), p.ID)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.create", ResourceType: "backups", ResourceID: rec.ID, Err: err})
	if err != nil {
		return httpx.Wrap(500, "backup_failed", err.Error(), err)
	}
	httpx.Created(c, rec)
	return nil
}

// Run performs one backup.
func (m *module) Run(ctx context.Context, by string) (*model.BackupRecord, error) {
	cfg := m.cfg()
	rec := &model.BackupRecord{Kind: "full", Storage: "local", Status: "running", CreatedBy: by, Encrypted: cfg.Encrypt}
	m.d.DB.Create(rec)
	fail := func(err error) (*model.BackupRecord, error) {
		now := time.Now().UTC()
		m.d.DB.Model(rec).Updates(map[string]any{"status": "failed", "error": err.Error(), "finished_at": now})
		m.d.Bus.Publish("alert.backup_failed", map[string]any{"backup_id": rec.ID, "error": err.Error()})
		rec.Status, rec.Error = "failed", err.Error()
		return rec, err
	}
	if err := os.MkdirAll(m.dir(), 0o700); err != nil {
		return fail(err)
	}
	man := Manifest{Version: version.Version, Fingerprint: database.SchemaFingerprint(), Driver: m.d.DB.Dialector.Name(), CreatedAt: time.Now().UTC(), Counts: counts(m.d.DB)}
	var payloadName string
	var payload []byte
	switch man.Driver {
	case "sqlite":
		p, err := database.BackupSQLite(m.d.DB, m.d.Cfg.DataDir, "snapshot")
		if err != nil {
			return fail(err)
		}
		payload, err = os.ReadFile(p)
		os.Remove(p)
		if err != nil {
			return fail(err)
		}
		payloadName = "mahiru.db"
	case "postgres":
		bin, err := exec.LookPath("pg_dump")
		if err != nil {
			return fail(errors.New("pg_dump is not installed on the panel host"))
		}
		// the password goes in the environment, not on the command line
		// (visible to every local user in the process list)
		dsn, pass := splitPGPassword(m.d.Cfg.Database.DSN)
		cmd := exec.CommandContext(ctx, bin, "--no-owner", "--format=plain", dsn)
		if pass != "" {
			cmd.Env = append(os.Environ(), "PGPASSWORD="+pass)
		}
		out, err := cmd.Output()
		if err != nil {
			return fail(fmt.Errorf("pg_dump: %w", err))
		}
		payload, payloadName = out, "mahiru.sql"
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	mb, _ := json.MarshalIndent(man, "", "  ")
	for _, f := range []struct {
		name string
		data []byte
	}{{"manifest.json", mb}, {payloadName, payload}} {
		tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data)), ModTime: man.CreatedAt})
		tw.Write(f.data)
	}
	tw.Close()
	gz.Close()
	data := buf.Bytes()
	ext := ".tar.gz"
	if cfg.Encrypt {
		enc, err := encrypt(data, cfg.Passphrase)
		if err != nil {
			return fail(err)
		}
		data, ext = enc, ".tar.gz.mhbk"
	}
	sum := sha256.Sum256(data)
	// every backup gets its own archive: two backups started within the
	// same second must not overwrite each other (pruning one would then
	// delete the archive of the one kept)
	base := "mahiru-" + man.CreatedAt.Format("20060102T150405Z")
	var name, path string
	for i := 1; ; i++ {
		name = base + ext
		if i > 1 {
			name = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		path = filepath.Join(m.dir(), name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return fail(err)
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return fail(err)
		}
		break
	}
	rec.Path, rec.Size, rec.SHA256 = path, int64(len(data)), hex.EncodeToString(sum[:])
	switch cfg.Storage {
	case "s3":
		if err := putS3(ctx, cfg.S3, name, data); err != nil {
			return fail(fmt.Errorf("S3 upload: %w", err))
		}
		rec.Storage = "s3"
	case "webdav":
		if err := putWebDAV(ctx, cfg.WebDAV, name, data); err != nil {
			return fail(fmt.Errorf("WebDAV upload: %w", err))
		}
		rec.Storage = "webdav"
	}
	now := time.Now().UTC()
	m.d.DB.Model(rec).Updates(map[string]any{"status": "ok", "path": rec.Path, "size": rec.Size, "sha256": rec.SHA256, "storage": rec.Storage, "finished_at": now})
	rec.Status = "ok"
	m.prune(cfg.Keep)
	return rec, nil
}

func counts(db *gorm.DB) map[string]int64 {
	out := map[string]int64{}
	for name, mdl := range map[string]any{"users": &model.User{}, "servers": &model.Server{}, "nodes": &model.Node{}, "plans": &model.Plan{},
		"inbounds": &model.Inbound{}, "forward_chains": &model.ForwardChain{}, "subscriptions": &model.Subscription{}, "entitlements": &model.UserEntitlement{}} {
		var n int64
		db.Model(mdl).Count(&n)
		out[name] = n
	}
	return out
}

func (m *module) prune(keep int) {
	if keep <= 0 {
		keep = 7
	}
	cfg := m.cfg()
	var recs []model.BackupRecord
	m.d.DB.Where("status = ?", "ok").Order("created_at desc").Find(&recs)
	for i, r := range recs {
		if i < keep {
			continue
		}
		// the remote copy goes too (a failure leaves it there; the backup itself is safe)
		if r.Storage == "s3" || r.Storage == "webdav" {
			rc := cfg
			rc.Storage = r.Storage
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			if err := remoteDelete(ctx, rc, filepath.Base(r.Path)); err != nil {
				slog.Warn("old remote backup not deleted", "name", filepath.Base(r.Path), "err", err)
			}
			cancel()
		}
		if r.Storage == "local" || strings.HasPrefix(filepath.Clean(r.Path), filepath.Clean(m.dir())) {
			os.Remove(r.Path)
		}
		m.d.DB.Delete(&r)
	}
}

func encrypt(data []byte, pass string) ([]byte, error) {
	if pass == "" {
		return nil, errors.New("encryption enabled but no passphrase configured")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte(pass), salt, 3, 64*1024, 2, 32)
	blk, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(blk)
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	out := append([]byte(magic), salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, data, []byte(magic)), nil
}

func decrypt(data []byte, pass string) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte(magic)) {
		return data, nil
	}
	if pass == "" {
		return nil, errors.New("backup is encrypted: passphrase required")
	}
	if len(data) < len(magic)+16+12 {
		return nil, errors.New("encrypted backup is truncated")
	}
	salt := data[len(magic) : len(magic)+16]
	key := argon2.IDKey([]byte(pass), salt, 3, 64*1024, 2, 32)
	blk, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(blk)
	off := len(magic) + 16
	nonce := data[off : off+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, data[off+aead.NonceSize():], []byte(magic))
	if err != nil {
		return nil, errors.New("wrong passphrase or corrupted backup")
	}
	return plain, nil
}

func (m *module) download(c *gin.Context) {
	var r model.BackupRecord
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&r).Error; err != nil || r.Path == "" {
		c.Status(404)
		return
	}
	if !strings.HasPrefix(filepath.Clean(r.Path), filepath.Clean(m.dir())) {
		c.Status(403)
		return
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.download", ResourceType: "backups", ResourceID: r.ID})
	c.FileAttachment(r.Path, filepath.Base(r.Path))
}

// restore verifies a backup; unless dry_run it stages it to replace the
// database on the next panel start.
func (m *module) restore(c *gin.Context) error {
	var in struct {
		DryRun     bool   `json:"dry_run"`
		Passphrase string `json:"passphrase"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var r model.BackupRecord
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&r).Error; err != nil {
		return err
	}
	data, err := os.ReadFile(r.Path)
	if err != nil {
		return httpx.BadRequest("backup file not available locally")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != r.SHA256 {
		return httpx.BadRequest("integrity check failed: checksum mismatch")
	}
	pass := in.Passphrase
	if pass == "" {
		pass = m.cfg().Passphrase
	}
	plain, err := decrypt(data, pass)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	man, payload, name, err := readArchive(plain)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	preview := gin.H{"manifest": man, "payload": name, "current_fingerprint": database.SchemaFingerprint(),
		"schema_matches": man.Fingerprint == database.SchemaFingerprint(), "dry_run": in.DryRun}
	if name == "mahiru.sql" {
		preview["note"] = "PostgreSQL backups are restored with psql by the operator (see docs/DEPLOYMENT.md)"
		httpx.OK(c, preview)
		return nil
	}
	if in.DryRun {
		httpx.OK(c, preview)
		return nil
	}
	pending := filepath.Join(m.d.Cfg.DataDir, "restore-pending.db")
	if err := os.WriteFile(pending, payload, 0o600); err != nil {
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.restore", ResourceType: "backups", ResourceID: r.ID, Summary: "恢复备份，面板重启"})
	preview["staged"] = true
	preview["restart"] = true
	httpx.OK(c, preview)
	// the open database cannot be swapped: the panel exits and its service
	// manager (systemd, Docker) starts it again, which applies the staged
	// restore before the database opens (ApplyPendingRestore). Waiting for
	// some later restart instead would roll back everything done meanwhile.
	go func() {
		time.Sleep(700 * time.Millisecond)
		slog.Warn("restarting to apply the staged restore")
		os.Exit(3)
	}()
	return nil
}

func readArchive(b []byte) (*Manifest, []byte, string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, nil, "", errors.New("not a Mahiru backup archive")
	}
	tr := tar.NewReader(gz)
	var man *Manifest
	var payload []byte
	var name string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, "", err
		}
		data, err := io.ReadAll(io.LimitReader(tr, 4<<30))
		if err != nil {
			return nil, nil, "", err
		}
		switch h.Name {
		case "manifest.json":
			man = &Manifest{}
			if err := json.Unmarshal(data, man); err != nil {
				return nil, nil, "", errors.New("invalid manifest")
			}
		case "mahiru.db", "mahiru.sql":
			payload, name = data, h.Name
		}
	}
	if man == nil || payload == nil {
		return nil, nil, "", errors.New("archive is incomplete")
	}
	if name == "mahiru.db" && !bytes.HasPrefix(payload, []byte("SQLite format 3\x00")) {
		return nil, nil, "", errors.New("database payload is not a SQLite file")
	}
	return man, payload, name, nil
}

// ApplyPendingRestore swaps in a staged restore before the database opens.
func ApplyPendingRestore(dataDir, dbPath string) error {
	pending := filepath.Join(dataDir, "restore-pending.db")
	if _, err := os.Stat(pending); err != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "backups"), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(dbPath); err == nil {
		keep := filepath.Join(dataDir, "backups", "pre-restore-"+time.Now().UTC().Format("20060102T150405Z")+".db")
		if err := os.Rename(dbPath, keep); err != nil {
			return err
		}
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}
	if err := os.Rename(pending, dbPath); err != nil {
		return err
	}
	slog.Warn("restored database from staged backup", "path", dbPath)
	return nil
}

func (m *module) scheduler(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cfg := m.cfg()
		every, err := parseEvery(cfg.Schedule)
		if err != nil || cfg.Schedule == "" {
			continue
		}
		var last model.BackupRecord
		if m.d.DB.Where("status = ?", "ok").Order("created_at desc").Take(&last).Error == nil && time.Since(last.CreatedAt) < every {
			continue
		}
		if _, err := m.Run(ctx, "scheduler"); err != nil {
			slog.Error("scheduled backup failed", "err", err)
		}
	}
}

// ---------------------------------------------------------------------------
// Remote storage
// ---------------------------------------------------------------------------

// remoteHTTP sends backup uploads: the administrator's own storage, often on
// a private network.
func remoteHTTP() *safehttp.Client {
	return safehttp.New(safehttp.Options{Timeout: 10 * time.Minute, AllowPrivate: true})
}

func remotePut(ctx context.Context, b settings.Backup, name string, data []byte) error {
	switch b.Storage {
	case "s3":
		return putS3(ctx, b.S3, name, data)
	case "webdav":
		return putWebDAV(ctx, b.WebDAV, name, data)
	}
	return nil
}

func remoteDelete(ctx context.Context, b settings.Backup, name string) error {
	switch b.Storage {
	case "s3":
		return s3Do(ctx, b.S3, http.MethodDelete, name, nil)
	case "webdav":
		return webdavDo(ctx, b.WebDAV, http.MethodDelete, name, nil)
	}
	return nil
}

func putWebDAV(ctx context.Context, cfg map[string]string, name string, data []byte) error {
	return webdavDo(ctx, cfg, http.MethodPut, name, data)
}

func webdavDo(ctx context.Context, cfg map[string]string, method, name string, data []byte) error {
	base := strings.TrimSuffix(cfg["url"], "/")
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		return errors.New("webdav url must be http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/"+url.PathEscape(name), bytes.NewReader(data))
	if err != nil {
		return err
	}
	if cfg["username"] != "" {
		req.SetBasicAuth(cfg["username"], cfg["password"])
	}
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// putS3 uploads with AWS Signature V4 (path-style; works with S3 compatible stores).
func putS3(ctx context.Context, cfg map[string]string, name string, data []byte) error {
	return s3Do(ctx, cfg, http.MethodPut, name, data)
}

// s3Do sends a signed (SigV4, path-style) object request.
func s3Do(ctx context.Context, cfg map[string]string, method, name string, data []byte) error {
	endpoint := strings.TrimSuffix(cfg["endpoint"], "/")
	bucket, region := cfg["bucket"], cfg["region"]
	if endpoint == "" || bucket == "" || cfg["access_key"] == "" || cfg["secret_key"] == "" {
		return errors.New("endpoint, bucket, access_key and secret_key are required")
	}
	if region == "" {
		region = "us-east-1"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return errors.New("invalid endpoint")
	}
	key := strings.TrimPrefix(strings.TrimSuffix(cfg["prefix"], "/")+"/"+name, "/")
	path := "/" + bucket + "/" + key
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	sum := sha256.Sum256(data)
	payloadHash := hex.EncodeToString(sum[:])
	canonical := strings.Join([]string{method, (&url.URL{Path: path}).EscapedPath(), "",
		"host:" + u.Host, "x-amz-content-sha256:" + payloadHash, "x-amz-date:" + amzDate, "",
		"host;x-amz-content-sha256;x-amz-date", payloadHash}, "\n")
	cs := sha256.Sum256([]byte(canonical))
	scope := date + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(cs[:])
	k := hmacSHA256([]byte("AWS4"+cfg["secret_key"]), date)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	req, err := http.NewRequestWithContext(ctx, method, u.Scheme+"://"+u.Host+(&url.URL{Path: path}).EscapedPath(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s", cfg["access_key"], scope, sig))
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, b)
	}
	return nil
}
