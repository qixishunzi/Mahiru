// Package backup creates, stores, verifies and restores panel backups.
//
// Archive layout (tar.gz): manifest.json + mahiru.db (SQLite consistent
// snapshot via VACUUM INTO) or mahiru.sql (pg_dump). Optional encryption:
// "MHBK1" magic + 16 byte salt + AES-256-GCM(Argon2id(passphrase, salt)).
// The panel master key is included (secret.key): a backup restores on a
// reinstalled panel too.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	Kind        string           `json:"kind,omitempty"`
	Fingerprint string           `json:"schema_fingerprint"`
	Driver      string           `json:"driver"`
	CreatedAt   time.Time        `json:"created_at"`
	Counts      map[string]int64 `json:"counts"`
}

// configStripTables lists high-volume runtime telemetry and history tables
// excluded from `kind == "config"` backups (both current GORM table names and
// legacy aliases).
var configStripTables = []string{
	"traffic_ledgers",
	"traffic_ip_records",
	"traffic_ips",
	"traffic_monitor_records",
	"traffic_monitors",
	"traffic_batches",
	"traffic_aggregates",
	"server_metrics",
	"server_metrics_hourly",
	"health_check_results",
	"speedtest_results",
	"login_logs",
	"audit_logs",
	"alert_events",
	"agent_tasks",
}

const (
	maxMetaEntryBytes    = 64 << 10 // 64 KiB for manifest.json and secret.key
	maxPayloadEntryBytes = 2 << 30  // 2 GiB cap for database payload extraction
)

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
		Summary: func(b *model.BackupRecord) string {
			if b.Path == "" {
				return ""
			}
			return filepath.Base(b.Path)
		},
		PreDelete: m.preDelete,
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, b *model.BackupRecord) error {
			if m.inDir(b.Path) {
				if err := os.Remove(b.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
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
	if d.Root != nil && d.Auth != nil {
		registerUpload(m)
	}
	d.Background(m.scheduler)
	m.completeRestored()
	m.reconcile()
	m.adopt()
}

func (m *module) dir() string { return filepath.Join(m.d.Cfg.DataDir, "backups") }

// inDir reports whether p is a file path strictly inside m.dir().
func (m *module) inDir(p string) bool {
	if p == "" {
		return false
	}
	dir, err := filepath.Abs(m.dir())
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, abs)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (m *module) preDelete(c *crud.Ctx, b *model.BackupRecord) error {
	if b.Status == "running" {
		return httpx.Conflict("backup is currently running")
	}
	if c.Gin != nil && (c.Gin.Query("remote") == "1" || c.Gin.Query("remote") == "true") && b.Path != "" {
		name := filepath.Base(b.Path)
		if archiveName.MatchString(name) {
			cfg := m.cfg()
			for _, t := range storageTargets(b.Storage) {
				if !listable[t] {
					continue
				}
				ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
				err := deleteFrom(ctx, cfg, t, name)
				cancel()
				if err != nil {
					return httpx.BadRequest(fmt.Sprintf("delete from %s: %v", t, err))
				}
			}
		}
	}
	return nil
}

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
	for _, mp := range []map[string]string{b.S3, b.R2, b.WebDAV, b.GDrive} {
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
	b.S3, b.R2, b.WebDAV, b.GDrive = cp(b.S3), cp(b.R2), cp(b.WebDAV), cp(b.GDrive)
	return m.d.Settings.Set("backup", b)
}

func isSecretKey(k string) bool {
	return strings.Contains(k, "secret") || strings.Contains(k, "password") || strings.Contains(k, "token")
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
	for _, mp := range []map[string]string{b.S3, b.R2, b.WebDAV, b.GDrive} {
		for k, v := range mp {
			if isSecretKey(k) && v != "" {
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
	}{{"s3", "endpoint", in.S3, old.S3}, {"r2", "account_id", in.R2, old.R2}, {"webdav", "url", in.WebDAV, old.WebDAV},
		{"gdrive", "client_id", in.GDrive, old.GDrive}} {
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
	type result struct {
		Target string `json:"target"`
		OK     bool   `json:"ok"`
		Step   string `json:"step,omitempty"`
		Error  string `json:"error,omitempty"`
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	name := "mahiru-probe-" + time.Now().UTC().Format("20060102T150405Z") + ".txt"
	out := gin.H{"ok": true}
	results := []result{}
	for _, t := range targets(in) {
		r := result{Target: t, OK: true}
		if err := putTo(ctx, m.d, in, t, name, []byte("mahiru backup connection test\n")); err != nil {
			r = result{Target: t, Step: "upload", Error: err.Error()}
		} else if err := deleteFrom(ctx, in, t, name); err != nil {
			r = result{Target: t, Step: "delete", Error: err.Error()}
		}
		if !r.OK && out["ok"] == true {
			out = gin.H{"ok": false, "step": t + " " + r.Step, "error": r.Error}
		}
		results = append(results, r)
	}
	out["results"] = results
	httpx.OK(c, out)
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
	if in.Storage != "" && in.Storage != "local" && !remoteStorages[in.Storage] {
		return httpx.InvalidField("storage", "local, s3, r2, webdav, gdrive or telegram")
	}
	for _, t := range in.Targets {
		if !remoteStorages[t] {
			return httpx.InvalidField("targets", "s3, r2, webdav, gdrive or telegram")
		}
	}
	in.Targets = targets(in)
	in.Storage = "local"
	if len(in.Targets) > 0 {
		in.Storage = in.Targets[0]
	}
	for _, t := range in.Targets {
		if t == "r2" {
			if _, err := r2S3(in.R2); err != nil {
				return httpx.InvalidField("r2.account_id", err.Error())
			}
		}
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
	kind := "full"
	if c.Request.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 4096))
		if err != nil {
			return httpx.BadRequest("invalid request body")
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			var in struct {
				Kind string `json:"kind"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return httpx.BadRequest("invalid JSON body")
			}
			if in.Kind != "" {
				kind = strings.TrimSpace(in.Kind)
			}
		}
	}
	if kind != "full" && kind != "config" {
		return httpx.InvalidField("kind", "full or config")
	}
	p := auth.FromGin(c)
	rec, err := m.RunKind(c.Request.Context(), p.ID, kind)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.create", ResourceType: "backups", ResourceID: rec.ID, Summary: kind, Err: err})
	if err != nil {
		return httpx.Wrap(500, "backup_failed", err.Error(), err)
	}
	httpx.Created(c, rec)
	return nil
}

// Run performs one full backup.
func (m *module) Run(ctx context.Context, by string) (*model.BackupRecord, error) {
	return m.RunKind(ctx, by, "full")
}

func pgDumpArgs(dsn, kind string) []string {
	args := []string{"--clean", "--if-exists", "--no-owner", "--no-privileges", "--format=plain"}
	if kind == "config" {
		for _, tbl := range configStripTables {
			args = append(args, "--exclude-table-data="+tbl)
		}
	}
	args = append(args, dsn)
	return args
}

func stripSQLiteTelemetry(snapshotPath string) error {
	snapDB, err := database.Open(database.Options{Driver: "sqlite", DSN: snapshotPath})
	if err != nil {
		return err
	}
	sqlDB, err := snapDB.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	for _, tbl := range configStripTables {
		var exists int64
		if err := snapDB.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", tbl).Scan(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			if err := snapDB.Exec(`DELETE FROM "` + strings.ReplaceAll(tbl, `"`, ``) + `"`).Error; err != nil {
				return err
			}
		}
	}
	_ = snapDB.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	_ = snapDB.Exec("PRAGMA journal_mode=DELETE").Error
	return snapDB.Exec("VACUUM").Error
}

// RunKind performs one backup of the given kind ("full" or "config").
func (m *module) RunKind(ctx context.Context, by, kind string) (*model.BackupRecord, error) {
	if kind == "" {
		kind = "full"
	}
	cfg := m.cfg()
	rec := &model.BackupRecord{Kind: kind, Storage: "local", Status: "running", CreatedBy: by, Encrypted: cfg.Encrypt}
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
	man := Manifest{Version: version.Version, Kind: kind, Fingerprint: database.SchemaFingerprint(), Driver: m.d.DB.Dialector.Name(), CreatedAt: time.Now().UTC(), Counts: counts(m.d.DB)}
	var payloadName string
	var payload []byte
	switch man.Driver {
	case "sqlite":
		p, err := database.BackupSQLite(m.d.DB, m.d.Cfg.DataDir, "snapshot")
		if err != nil {
			return fail(err)
		}
		if kind == "config" {
			if err := stripSQLiteTelemetry(p); err != nil {
				os.Remove(p)
				return fail(err)
			}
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
		cmd := exec.CommandContext(ctx, bin, pgDumpArgs(dsn, kind)...)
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
	files := []struct {
		name string
		data []byte
	}{{"manifest.json", mb}, {payloadName, payload}}
	if k := currentKey(m.d.Cfg); k != "" {
		files = append(files, struct {
			name string
			data []byte
		}{keyEntry, []byte(k + "\n")})
	}
	for _, f := range files {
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
	// every remote copy is attempted; the local one is kept either way
	stored := []string{"local"}
	var failed []string
	for _, t := range targets(cfg) {
		if err := putTo(ctx, m.d, cfg, t, name, data); err != nil {
			failed = append(failed, t+": "+err.Error())
			continue
		}
		stored = append(stored, t)
	}
	rec.Storage, rec.Status, rec.Error = strings.Join(stored, ","), "ok", ""
	if len(failed) > 0 {
		rec.Status, rec.Error = "partial_failed", strings.Join(failed, "; ")
		m.d.Bus.Publish("alert.backup_failed", map[string]any{"backup_id": rec.ID, "error": rec.Error})
	}
	now := time.Now().UTC()
	m.d.DB.Model(rec).Updates(map[string]any{"status": rec.Status, "error": rec.Error, "path": rec.Path, "size": rec.Size, "sha256": rec.SHA256,
		"storage": rec.Storage, "finished_at": now})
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
	m.d.DB.Where("status IN ?", []string{"ok", "partial_failed"}).Order("created_at desc").Find(&recs)
	totalOK := 0
	for _, r := range recs {
		if r.Status == "ok" {
			totalOK++
		}
	}
	maxPartial := keep - min(totalOK, keep)
	okKept := 0
	partialKept := 0
	for i, r := range recs {
		if r.Status == "ok" {
			if okKept < keep {
				okKept++
				continue
			}
		} else {
			// Never evict healthy "ok" backups below `keep`; keep at least the
			// just-created partial_failed record when i == 0 so it isn't deleted mid-return.
			if partialKept < maxPartial || (i == 0 && partialKept == 0) {
				partialKept++
				continue
			}
		}
		// the remote copy goes too (a failure leaves it there; the backup itself is safe)
		for _, t := range storageTargets(r.Storage) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			if err := deleteFrom(ctx, cfg, t, filepath.Base(r.Path)); err != nil {
				slog.Warn("old remote backup not deleted", "target", t, "name", filepath.Base(r.Path), "err", err)
			}
			cancel()
		}
		if m.inDir(r.Path) {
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
	if !m.inDir(r.Path) {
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
	ar, err := openArchive(data, pass)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	preview := gin.H{"manifest": ar.man, "payload": ar.name, "current_fingerprint": database.SchemaFingerprint(),
		"schema_matches": ar.man.Fingerprint == database.SchemaFingerprint(), "dry_run": in.DryRun}
	if ar.name == "mahiru.sql" {
		preview["note"] = "PostgreSQL backups are restored with psql by the operator (see docs/DEPLOYMENT.md)"
		httpx.OK(c, preview)
		return nil
	}
	if in.DryRun {
		httpx.OK(c, preview)
		return nil
	}
	if err := stage(m.d.Cfg, ar, r.Path); err != nil {
		return httpx.BadRequest(err.Error())
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.restore", ResourceType: "backups", ResourceID: r.ID, Summary: "恢复备份，面板重启"})
	if m.d.DB != nil && m.d.DB.Dialector.Name() == "sqlite" {
		_ = m.d.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	}
	preview["staged"] = true
	preview["restart"] = true
	httpx.OK(c, preview)
	// the open database cannot be swapped: the panel exits and its service
	// manager (systemd, Docker) starts it again, which applies the staged
	// restore before the database opens (ApplyPendingRestore). Waiting for
	// some later restart instead would roll back everything done meanwhile.
	restart()
	return nil
}

func readTarLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("backup archive entry exceeds size limit")
	}
	return b, nil
}

func readArchive(b []byte) (*Manifest, []byte, string, error) {
	man, payload, name, _, err := readArchiveKey(b)
	return man, payload, name, err
}

func readArchiveKey(b []byte) (*Manifest, []byte, string, string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, nil, "", "", errors.New("not a Mahiru backup archive")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var man *Manifest
	var payload []byte
	var name, key string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, "", "", err
		}
		switch h.Name {
		case "manifest.json":
			if h.Size > maxMetaEntryBytes {
				return nil, nil, "", "", errors.New("manifest entry exceeds size limit")
			}
			data, err := readTarLimited(tr, maxMetaEntryBytes)
			if err != nil {
				return nil, nil, "", "", err
			}
			man = &Manifest{}
			if err := json.Unmarshal(data, man); err != nil {
				return nil, nil, "", "", errors.New("invalid manifest")
			}
		case "mahiru.db", "mahiru.sql":
			if h.Size > maxPayloadEntryBytes {
				return nil, nil, "", "", errors.New("database payload exceeds size limit")
			}
			data, err := readTarLimited(tr, maxPayloadEntryBytes)
			if err != nil {
				return nil, nil, "", "", err
			}
			payload, name = data, h.Name
		case keyEntry:
			if h.Size > maxMetaEntryBytes {
				return nil, nil, "", "", errors.New("key entry exceeds size limit")
			}
			data, err := readTarLimited(tr, maxMetaEntryBytes)
			if err != nil {
				return nil, nil, "", "", err
			}
			key = strings.TrimSpace(string(data))
		default:
			// Ignore unexpected tar entries without reading unbounded bytes into RAM.
		}
	}
	if man == nil || payload == nil {
		return nil, nil, "", "", errors.New("archive is incomplete")
	}
	if name == "mahiru.db" && !bytes.HasPrefix(payload, []byte("SQLite format 3\x00")) {
		return nil, nil, "", "", errors.New("database payload is not a SQLite file")
	}
	return man, payload, name, key, nil
}

func checkpointExistingSQLite(dbPath string) {
	if _, err := os.Stat(dbPath + "-wal"); err != nil {
		return
	}
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: dbPath})
	if err != nil {
		return
	}
	_ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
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
		// Fold any uncheckpointed WAL frames into dbPath before archiving it as pre-restore-*.db.
		checkpointExistingSQLite(dbPath)
		keep := filepath.Join(dataDir, "backups", "pre-restore-"+time.Now().UTC().Format("20060102T150405Z")+".db")
		if err := os.Rename(dbPath, keep); err != nil {
			return err
		}
		if st, err := os.Stat(dbPath + "-wal"); err == nil && st.Size() > 0 {
			_ = os.Rename(dbPath+"-wal", keep+"-wal")
		} else {
			os.Remove(dbPath + "-wal")
		}
		os.Remove(dbPath + "-shm")
	}
	if err := os.Rename(pending, dbPath); err != nil {
		return err
	}
	// the backup's master key, when it differs from this panel's
	pendingKey := filepath.Join(dataDir, "restore-pending.key")
	if _, err := os.Stat(pendingKey); err == nil {
		keyFile := filepath.Join(dataDir, "secret.key")
		if _, err := os.Stat(keyFile); err == nil {
			keep := filepath.Join(dataDir, "backups", "pre-restore-"+time.Now().UTC().Format("20060102T150405Z")+".key")
			if err := os.Rename(keyFile, keep); err != nil {
				return err
			}
		}
		if err := os.Rename(pendingKey, keyFile); err != nil {
			return err
		}
	}
	slog.Warn("restored database from staged backup", "path", dbPath)
	return nil
}

func shouldRunScheduled(db *gorm.DB, every time.Duration, now time.Time) bool {
	var last model.BackupRecord
	if db.Where("status IN ? AND (kind = ? OR kind = '')", []string{"ok", "partial_failed"}, "full").
		Order("created_at desc").Take(&last).Error == nil && now.Sub(last.CreatedAt) < every {
		return false
	}
	return true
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
		if !shouldRunScheduled(m.d.DB, every, time.Now().UTC()) {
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
