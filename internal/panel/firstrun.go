package panel

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/backup"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
)

// First run (设置向导): until an administrator exists the panel serves the
// setup page, and only someone holding the setup token — written to
// <data>/setup-token, printed by the installer as a link, and shown by
// `mahiru-panel setup-token` — can choose the database, create the
// administrator and name the panel. The token goes away with the first
// administrator.

const setupTokenFile = "setup-token"

// SetupTokenPath is where the setup token lives.
func SetupTokenPath(dataDir string) string { return filepath.Join(dataDir, setupTokenFile) }

// EnsureSetupToken creates the setup token of a panel without administrators
// (an existing one is kept) and returns it; "" once initialised.
func EnsureSetupToken(dataDir string, initialised bool) (string, error) {
	p := SetupTokenPath(dataDir)
	if initialised {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if b, err := os.ReadFile(p); err == nil {
		if tok := strings.TrimSpace(string(b)); len(tok) >= 32 {
			return tok, nil
		}
	}
	tok := auth.RandomToken(24)
	if err := os.WriteFile(p, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

// checkSetupToken compares in constant time; nothing passes once the token
// is gone.
func (a *App) checkSetupToken(tok string) error {
	b, err := os.ReadFile(SetupTokenPath(a.Cfg.DataDir))
	want := strings.TrimSpace(string(b))
	if err != nil || len(want) < 32 || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(tok)), []byte(want)) != 1 {
		return httpx.Forbidden("the setup link is invalid or has been used")
	}
	return nil
}

func (a *App) initialised() bool {
	var n int64
	a.DB.Model(&model.Admin{}).Count(&n)
	return n > 0
}

// registerSetupRoutes mounts the first-run endpoints.
func (a *App) registerSetupRoutes() {
	d := a.Deps
	// multipart and larger than the API body limit: registered on the root
	d.Root.POST("/api/v1/setup/restore", httpx.Handler(a.restoreFromBackup))
	d.Public.POST("/setup/remote/list", httpx.Handler(a.remoteBackups))
	d.Public.POST("/setup/remote/restore", httpx.Handler(a.restoreFromRemote))
	// whether a setup link is still good (the page checks it on load)
	d.Public.POST("/setup/check", httpx.Handler(func(c *gin.Context) error {
		var in struct {
			Token string `json:"token"`
		}
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
		if a.setupClosing || a.initialised() {
			return httpx.Forbidden("the panel is already initialised")
		}
		if err := a.checkSetupToken(in.Token); err != nil {
			return err
		}
		pubURL := a.Settings.Site().PublicURL
		if pubURL == "" {
			pubURL = a.Cfg.PublicURL
		}
		httpx.OK(c, gin.H{"database": a.Cfg.Database.Driver, "public_url": pubURL})
		return nil
	}))
	d.Public.POST("/setup/database", httpx.Handler(a.setupDatabase))
}

// setupDatabaseInput: SQLite (in the data directory) or PostgreSQL.
type setupDatabaseInput struct {
	Token    string `json:"token"`
	Driver   string `json:"driver"` // sqlite | postgres
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Name     string `json:"name"`
	SSLMode  string `json:"sslmode"` // disable require verify-full
}

// setupDatabase switches a fresh panel to another database: it checks the
// connection, records it in <data>/database.json and restarts (systemd and
// Docker start it again), after which setup continues on that database.
func (a *App) setupDatabase(c *gin.Context) error {
	var in setupDatabaseInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return err
	}
	if os.Getenv("MAHIRU_DB_DRIVER") != "" || os.Getenv("MAHIRU_DB_DSN") != "" {
		return httpx.BadRequest("the database is set by MAHIRU_DB_* environment variables")
	}
	var file config.DatabaseFile
	switch in.Driver {
	case "sqlite":
		if a.Cfg.Database.Driver == "sqlite" {
			httpx.OK(c, gin.H{"restart": false})
			return nil
		}
		file = config.DatabaseFile{Driver: "sqlite"}
	case "postgres":
		dsn, err := postgresDSN(in)
		if err != nil {
			return err
		}
		if err := tryPostgres(c.Request.Context(), dsn); err != nil {
			return httpx.BadRequest("cannot connect: " + err.Error())
		}
		file = config.DatabaseFile{Driver: "postgres", DSN: dsn}
	default:
		return httpx.InvalidField("driver", "sqlite or postgres")
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return err
	}
	if err := config.WriteDatabaseFile(a.Cfg.DataDir, file); err != nil {
		return err
	}
	a.setupClosing = true
	slog.Info("setup: database chosen, restarting", "driver", file.Driver)
	httpx.OK(c, gin.H{"restart": true})
	go func() {
		time.Sleep(700 * time.Millisecond)
		os.Exit(3) // the service manager starts the panel again on the new database
	}()
	return nil
}

func postgresDSN(in setupDatabaseInput) (string, error) {
	host := strings.TrimSpace(in.Host)
	if host == "" || strings.ContainsAny(host, "/@?# ") {
		return "", httpx.InvalidField("host", "a host name or IP address")
	}
	port := in.Port
	if port == 0 {
		port = 5432
	}
	if port < 1 || port > 65535 {
		return "", httpx.InvalidField("port", "1-65535")
	}
	if strings.TrimSpace(in.User) == "" {
		return "", httpx.InvalidField("user", "required")
	}
	if strings.TrimSpace(in.Name) == "" {
		return "", httpx.InvalidField("name", "required")
	}
	ssl := in.SSLMode
	switch ssl {
	case "":
		ssl = "disable"
	case "disable", "require", "verify-full":
	default:
		return "", httpx.InvalidField("sslmode", "disable, require or verify-full")
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(strings.TrimSpace(in.User), in.Password),
		Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: "/" + strings.TrimSpace(in.Name),
		RawQuery: "sslmode=" + ssl}
	return u.String(), nil
}

// tryPostgres opens the database and pings it.
func tryPostgres(ctx context.Context, dsn string) error {
	db, err := database.Open(database.Options{Driver: "postgres", DSN: dsn})
	if err != nil {
		return trimDSNError(err, dsn)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return trimDSNError(err, dsn)
	}
	return nil
}

// trimDSNError keeps the password out of error messages.
func trimDSNError(err error, dsn string) error {
	msg := err.Error()
	if u, perr := url.Parse(dsn); perr == nil {
		if pw, ok := u.User.Password(); ok && pw != "" {
			msg = strings.ReplaceAll(msg, pw, "***")
		}
	}
	return errors.New(msg)
}

// SetupLink is the address of the setup page with its token.
func SetupLink(publicURL, token string) string {
	base := strings.TrimSuffix(publicURL, "/")
	if base == "" {
		base = "https://<面板地址>"
	}
	return fmt.Sprintf("%s/setup?token=%s", base, url.QueryEscape(token))
}

// restoreFromBackup (从备份恢复) sets the panel up from a backup file instead
// of a new administrator: the panel restarts into the restored database.
func (a *App) restoreFromBackup(c *gin.Context) error {
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, backup.MaxUpload+1<<20) // before the form is parsed
	tok := c.PostForm("token")
	if err := a.checkSetupToken(tok); err != nil {
		return err
	}
	if a.Cfg.Database.Driver != "sqlite" {
		return httpx.BadRequest("restoring a backup here needs the SQLite database")
	}
	data, err := backup.ReadUpload(c)
	if err != nil {
		return err
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(tok); err != nil {
		return err
	}
	_ = a.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	man, err := backup.RestoreUpload(a.Cfg, data, c.PostForm("passphrase"))
	if err != nil {
		return err
	}
	a.setupClosing = true
	_, _ = EnsureSetupToken(a.Cfg.DataDir, true)
	slog.Warn("setup: restoring a backup", "made_at", man.CreatedAt)
	httpx.OK(c, gin.H{"restart": true, "created_at": man.CreatedAt})
	return nil
}

type remoteSetupInput struct {
	Token      string              `json:"token"`
	Source     backup.RemoteTarget `json:"source"`
	Name       string              `json:"name"`
	Passphrase string              `json:"passphrase"`
}

// remoteSetup checks a setup request for a cloud backup and returns its
// storage settings.
func (a *App) remoteSetup(c *gin.Context, in *remoteSetupInput) (settings.Backup, error) {
	if err := httpx.Bind(c, in); err != nil {
		return settings.Backup{}, err
	}
	if a.setupClosing || a.initialised() {
		return settings.Backup{}, httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return settings.Backup{}, err
	}
	if a.Cfg.Database.Driver != "sqlite" {
		return settings.Backup{}, httpx.BadRequest("restoring a backup here needs the SQLite database")
	}
	return in.Source.Settings()
}

// remoteBackups lists the backups on a cloud target (从备份恢复 · 从云端).
func (a *App) remoteBackups(c *gin.Context) error {
	var in remoteSetupInput
	b, err := a.remoteSetup(c, &in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	files, err := backup.ListRemote(ctx, b, in.Source.Target)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	httpx.OK(c, files)
	return nil
}

// restoreFromRemote restores a backup downloaded from a cloud target.
func (a *App) restoreFromRemote(c *gin.Context) error {
	var in remoteSetupInput
	b, err := a.remoteSetup(c, &in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()
	data, err := backup.FetchRemote(ctx, b, in.Source.Target, in.Name)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return err
	}
	_ = a.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
	man, err := backup.RestoreUpload(a.Cfg, data, in.Passphrase)
	if err != nil {
		return err
	}
	a.setupClosing = true
	_, _ = EnsureSetupToken(a.Cfg.DataDir, true)
	slog.Warn("setup: restoring a backup from the cloud", "target", in.Source.Target, "made_at", man.CreatedAt)
	httpx.OK(c, gin.H{"restart": true, "created_at": man.CreatedAt})
	return nil
}
