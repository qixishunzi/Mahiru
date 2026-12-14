package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

// MaxUpload is the largest backup file accepted by upload.
const MaxUpload = 1 << 30

// keyEntry is the archive entry holding the panel's master key, so a backup
// restores on a reinstalled panel (whose new key could not read the
// encrypted columns).
const keyEntry = "secret.key"

// currentKey is the panel's master key, base64 ("" when unknown).
func currentKey(cfg config.Panel) string {
	if cfg.SecretKey != "" {
		if k, err := secret.DecodeKey(cfg.SecretKey); err == nil {
			return base64.StdEncoding.EncodeToString(k)
		}
		return ""
	}
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return ""
	}
	k, err := secret.DecodeKey(strings.TrimSpace(string(b)))
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(k)
}

// archive is a read backup.
type archive struct {
	man     *Manifest
	payload []byte
	name    string // mahiru.db | mahiru.sql
	key     string // master key (base64), "" in older backups
}

func openArchive(data []byte, pass string) (*archive, error) {
	plain, err := decrypt(data, pass)
	if err != nil {
		return nil, err
	}
	man, payload, name, key, err := readArchiveKey(plain)
	if err != nil {
		return nil, err
	}
	if key != "" {
		k, err := secret.DecodeKey(key)
		if err != nil {
			return nil, errors.New("backup holds an invalid master key")
		}
		key = base64.StdEncoding.EncodeToString(k)
	}
	return &archive{man: man, payload: payload, name: name, key: key}, nil
}

// stage puts a restore in place for the next start (ApplyPendingRestore):
// the database and, when the backup's master key differs, the key. src is
// the archive file restored from: the restored database's record of that
// backup (taken mid-run) is completed with it after the restart.
func stage(cfg config.Panel, a *archive, src string) error {
	if a.name != "mahiru.db" {
		return errors.New("PostgreSQL backups are restored with psql by the operator")
	}
	newKey := a.key != "" && a.key != currentKey(cfg)
	if newKey && cfg.SecretKey != "" {
		return errors.New("this backup was made with another master key: set MAHIRU_SECRET_KEY to it to restore")
	}
	if newKey {
		if err := os.WriteFile(filepath.Join(cfg.DataDir, "restore-pending.key"), []byte(a.key+"\n"), 0o600); err != nil {
			return err
		}
	} else {
		os.Remove(filepath.Join(cfg.DataDir, "restore-pending.key")) // none, or left by an earlier attempt
	}
	if src != "" {
		b, _ := json.Marshal(restoreSource{Path: src, CreatedAt: a.man.CreatedAt})
		if err := os.WriteFile(filepath.Join(cfg.DataDir, restoreSourceFile), b, 0o600); err != nil {
			return err
		}
	}
	pendingPath := filepath.Join(cfg.DataDir, "restore-pending.db")
	tmpPath := pendingPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, werr := io.Copy(f, io.LimitReader(bytes.NewReader(a.payload), maxPayloadEntryBytes+1))
	cerr := f.Close()
	if werr != nil || cerr != nil || n > maxPayloadEntryBytes {
		os.Remove(tmpPath)
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
		return errors.New("database payload exceeds size limit")
	}
	return os.Rename(tmpPath, pendingPath)
}

const restoreSourceFile = "restore-source.json"

type restoreSource struct {
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
}

// completeRestored gives the restored database's record of the backup it
// came from (left "running") the archive it was restored from.
func (m *module) completeRestored() {
	p := filepath.Join(m.d.Cfg.DataDir, restoreSourceFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	defer os.Remove(p)
	var src restoreSource
	if json.Unmarshal(b, &src) != nil || src.Path == "" {
		return
	}
	data, err := os.ReadFile(src.Path)
	if err != nil {
		return
	}
	var recs []model.BackupRecord
	m.d.DB.Where("status = ? AND created_at BETWEEN ? AND ?", "running", src.CreatedAt.Add(-3*time.Second), src.CreatedAt.Add(3*time.Second)).Find(&recs)
	if len(recs) != 1 {
		return
	}
	sum := sha256.Sum256(data)
	now := time.Now().UTC()
	m.d.DB.Model(&model.BackupRecord{}).Where("id = ?", recs[0].ID).Updates(map[string]any{"status": "ok", "error": "", "path": src.Path,
		"size": int64(len(data)), "sha256": hex.EncodeToString(sum[:]), "encrypted": bytes.HasPrefix(data, []byte(magic)), "storage": "local", "finished_at": now})
}

// restart exits so the service manager starts the panel again, which applies
// the staged restore before the database opens.
func restart() {
	go func() {
		time.Sleep(700 * time.Millisecond)
		slog.Warn("restarting to apply the staged restore")
		os.Exit(3)
	}()
}

// ReadUpload reads the "file" field of a multipart upload.
func ReadUpload(c *gin.Context) ([]byte, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxUpload+1<<20)
	fh, err := c.FormFile("file")
	if err != nil {
		return nil, httpx.InvalidField("file", "choose a backup file")
	}
	if fh.Size > MaxUpload {
		return nil, httpx.InvalidField("file", "the file is too large")
	}
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxUpload))
}

// RestoreUpload restores an uploaded backup during first-run setup: it is
// verified, staged and the panel restarts into it.
func RestoreUpload(cfg config.Panel, data []byte, pass string) (*Manifest, error) {
	a, err := openArchive(data, pass)
	if err != nil {
		return nil, httpx.BadRequest(err.Error())
	}
	// the file is kept as a backup of the restored panel
	dir := filepath.Join(cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ext := ".tar.gz"
	if bytes.HasPrefix(data, []byte(magic)) {
		ext = ".tar.gz.mhbk"
	}
	src := filepath.Join(dir, "mahiru-"+a.man.CreatedAt.UTC().Format("20060102T150405Z")+"-restored"+ext)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		return nil, err
	}
	if err := stage(cfg, a, src); err != nil {
		os.Remove(src)
		return nil, httpx.BadRequest(err.Error())
	}
	restart()
	return a.man, nil
}

// upload stores a backup file (one downloaded earlier, e.g. before
// reinstalling) as a backup of this panel, to be restored from the list.
func (m *module) upload(c *gin.Context) error {
	data, err := ReadUpload(c)
	if err != nil {
		return err
	}
	enc := bytes.HasPrefix(data, []byte(magic))
	created := time.Now().UTC()
	kind := "full"
	if !enc {
		man, _, _, _, err := readArchiveKey(data)
		if err != nil {
			return httpx.InvalidField("file", "not a Mahiru backup")
		}
		created = man.CreatedAt
		if man.Kind == "config" {
			kind = "config"
		}
	} else if len(data) < len(magic)+16+12+16 {
		return httpx.InvalidField("file", "not a Mahiru backup")
	}
	by := ""
	if p := auth.FromGin(c); p != nil {
		by = p.ID
	}
	rec, err := m.store(data, enc, created, by)
	if err != nil {
		return err
	}
	if kind != "full" {
		m.d.DB.Model(rec).Update("kind", kind)
		rec.Kind = kind
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.upload", ResourceType: "backups", ResourceID: rec.ID, Summary: "上传备份"})
	httpx.Created(c, rec)
	return nil
}

// store writes an archive into the backup directory and records it.
func (m *module) store(data []byte, enc bool, created time.Time, by string) (*model.BackupRecord, error) {
	if err := os.MkdirAll(m.dir(), 0o700); err != nil {
		return nil, err
	}
	ext := ".tar.gz"
	if enc {
		ext = ".tar.gz.mhbk"
	}
	base := "mahiru-" + time.Now().UTC().Format("20060102T150405Z") + "-upload"
	var path string
	for i := 1; ; i++ {
		name := base + ext
		if i > 1 {
			name = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		path = filepath.Join(m.dir(), name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return nil, err
		}
		break
	}
	return m.record(path, data, enc, created, by)
}

func (m *module) record(path string, data []byte, enc bool, created time.Time, by string) (*model.BackupRecord, error) {
	sum := sha256.Sum256(data)
	now := time.Now().UTC()
	rec := &model.BackupRecord{Kind: "full", Storage: "local", Path: path, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		Encrypted: enc, Status: "ok", CreatedBy: by, FinishedAt: &now}
	rec.CreatedAt = created
	if err := m.d.DB.Create(rec).Error; err != nil {
		return nil, err
	}
	return rec, nil
}

var archiveName = regexp.MustCompile(`^mahiru-.+\.tar\.gz(\.mhbk)?$`)

// adopt lists backup files in the backup directory that have no record (the
// database was replaced, or files were copied in by hand).
func (m *module) adopt() {
	entries, err := os.ReadDir(m.dir())
	if err != nil {
		return
	}
	var paths []string
	m.d.DB.Model(&model.BackupRecord{}).Where("path <> ''").Pluck("path", &paths)
	known := map[string]bool{}
	for _, p := range paths {
		known[filepath.Clean(p)] = true
	}
	for _, e := range entries {
		if e.IsDir() || !archiveName.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(m.dir(), e.Name())
		if known[filepath.Clean(path)] {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		enc := bytes.HasPrefix(data, []byte(magic))
		created := time.Now().UTC()
		if info, err := e.Info(); err == nil {
			created = info.ModTime().UTC()
		}
		if !enc {
			man, _, _, _, err := readArchiveKey(data)
			if err != nil {
				continue // not a backup
			}
			created = man.CreatedAt
		}
		if _, err := m.record(path, data, enc, created, "system"); err != nil {
			slog.Warn("backup file not listed", "file", e.Name(), "err", err)
		}
	}
}

func registerUpload(m *module) {
	m.d.Root.POST("/api/v1/admin/backups/upload", m.d.Auth.RequireAdmin(), auth.Perm("backups:write"), httpx.Handler(m.upload))
	m.d.Admin.GET("/backups/remote", auth.Perm("backups:write"), httpx.Handler(m.remoteList))
	m.d.Admin.POST("/backups/remote/import", auth.Perm("backups:write"), httpx.Handler(m.remoteImport))
}

// remoteSource is one target's backups for 从云端导入.
type remoteSource struct {
	Target string       `json:"target"`
	Files  []RemoteFile `json:"files"`
	Error  string       `json:"error,omitempty"`
}

// remoteList lists the backups on every configured target that can be listed.
func (m *module) remoteList(c *gin.Context) error {
	cfg := m.cfg()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	out := []remoteSource{}
	for _, t := range targets(cfg) {
		if !listable[t] {
			continue
		}
		s := remoteSource{Target: t, Files: []RemoteFile{}}
		if files, err := ListRemote(ctx, cfg, t); err != nil {
			s.Error = err.Error()
		} else {
			s.Files = files
		}
		out = append(out, s)
	}
	httpx.OK(c, out)
	return nil
}

// remoteImport downloads a backup from a configured target into the list.
func (m *module) remoteImport(c *gin.Context) error {
	var in struct {
		Target string `json:"target"`
		Name   string `json:"name"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if !archiveName.MatchString(in.Name) || strings.ContainsAny(in.Name, "/\\") {
		return httpx.InvalidField("name", "not a backup file name")
	}
	cfg := m.cfg()
	ok := false
	for _, t := range targets(cfg) {
		ok = ok || (t == in.Target && listable[t])
	}
	if !ok {
		return httpx.InvalidField("target", "not a configured backup target")
	}
	// already here (made by this panel, or imported before)
	var have model.BackupRecord
	if m.d.DB.Where("path = ?", filepath.Join(m.dir(), in.Name)).Take(&have).Error == nil {
		httpx.OK(c, have)
		return nil
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()
	data, err := FetchRemote(ctx, cfg, in.Target, in.Name)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	enc := bytes.HasPrefix(data, []byte(magic))
	created := time.Now().UTC()
	if !enc {
		man, _, _, _, err := readArchiveKey(data)
		if err != nil {
			return httpx.BadRequest("not a Mahiru backup")
		}
		created = man.CreatedAt
	}
	if err := os.MkdirAll(m.dir(), 0o700); err != nil {
		return err
	}
	by := ""
	if p := auth.FromGin(c); p != nil {
		by = p.ID
	}
	var rec *model.BackupRecord
	path := filepath.Join(m.dir(), in.Name)
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return err
		}
		rec, err = m.record(path, data, enc, created, by)
		if err != nil {
			return err
		}
	} else if rec, err = m.store(data, enc, created, by); err != nil {
		return err
	}
	m.d.DB.Model(rec).Update("storage", "local,"+in.Target)
	rec.Storage = "local," + in.Target
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "backups.import", ResourceType: "backups", ResourceID: rec.ID, Summary: "从云端导入备份 " + in.Name})
	httpx.Created(c, rec)
	return nil
}

// RemoteTarget is a single cloud target given in full (first-run setup:
// the new panel has no backup settings yet).
type RemoteTarget struct {
	Target string            `json:"target"`
	Config map[string]string `json:"config"`
}

// Settings is the target as backup settings.
func (r RemoteTarget) Settings() (settings.Backup, error) {
	b := settings.Backup{}
	switch r.Target {
	case "s3":
		b.S3 = r.Config
	case "r2":
		b.R2 = r.Config
	case "webdav":
		b.WebDAV = r.Config
	case "gdrive":
		b.GDrive = r.Config
	default:
		return b, httpx.InvalidField("target", "s3, r2, webdav or gdrive")
	}
	return b, nil
}
