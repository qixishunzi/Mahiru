// Package panel assembles and runs the Mahiru panel.
package panel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/agentaddr"
	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/backup"
	"mahiru/internal/clock"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/hostguard"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/monitor"
	"mahiru/internal/notification"
	"mahiru/internal/realip"
	"mahiru/internal/settings"
	"mahiru/internal/tlspin"
	"mahiru/pkg/secret"
)

// App is the running panel.
type App struct {
	Cfg      config.Panel
	DB       *gorm.DB
	Bus      *events.Bus
	Auth     *auth.Service
	Settings *settings.Service
	Engine   *gin.Engine
	Deps     *deps.Deps
	Hub      *agenthub.Hub
	Alerts   *notification.Engine
	Desired  *desired.Builder
	RealIP   *realip.Resolver

	setupMu      sync.Mutex
	setupClosing bool
	background   []func(ctx context.Context)
	closers      []func()
}

// SetupLogging configures slog.
// LogRing keeps recent panel log lines for the logs page.
var LogRing = monitor.NewRing(5000)

func SetupLogging(cfg config.Log) (io.Closer, error) {
	var w io.Writer = io.MultiWriter(os.Stdout, LogRing)
	var closer io.Closer = io.NopCloser(nil)
	if cfg.File != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.File), 0o750); err != nil {
			return nil, err
		}
		rw, err := NewRotatingFile(cfg.File, 50<<20, 7)
		if err != nil {
			return nil, err
		}
		w = io.MultiWriter(os.Stdout, LogRing, rw)
		closer = rw
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(cfg.Level)); err != nil {
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	var h slog.Handler
	if cfg.JSON {
		h = slog.NewJSONHandler(w, opts)
	} else {
		h = slog.NewTextHandler(w, opts)
	}
	slog.SetDefault(slog.New(h))
	return closer, nil
}

// OpenStorage opens the database, the keyring and runs migrations. It is
// shared by `serve` and the CLI maintenance commands.
func OpenStorage(cfg config.Panel) (*gorm.DB, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	if cfg.Database.Driver == "sqlite" {
		if err := backup.ApplyPendingRestore(cfg.DataDir, cfg.Database.DSN); err != nil {
			return nil, fmt.Errorf("apply staged restore: %w", err)
		}
	}
	var key []byte
	var err error
	if cfg.SecretKey != "" {
		key, err = secret.DecodeKey(cfg.SecretKey)
	} else {
		key, err = secret.LoadOrCreateKeyFile(filepath.Join(cfg.DataDir, "secret.key"))
	}
	if err != nil {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	kr, err := secret.NewKeyring(1, map[int][]byte{1: key})
	if err != nil {
		return nil, err
	}
	secret.SetDefault(kr)
	db, err := database.Open(database.Options{Driver: cfg.Database.Driver, DSN: cfg.Database.DSN})
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := database.Migrate(db, cfg.DataDir); err != nil {
		return nil, err
	}
	if err := database.KeyCheck(db, key); err != nil {
		return nil, err
	}
	if err := SeedBuiltins(db); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}
	return db, nil
}

// New builds the application.
func New(cfg config.Panel) (*App, error) {
	db, err := OpenStorage(cfg)
	if err != nil {
		return nil, err
	}
	a := &App{Cfg: cfg, DB: db, Bus: events.New(), Settings: settings.New(db)}
	tlspin.SetLocalTLS(cfg.Listen, cfg.TLS.CertFile)
	// calendar days and months follow the site's time zone (时区)
	if err := clock.SetZone(a.Settings.Site().Timezone); err != nil {
		slog.Warn("time zone not loaded; using the default", "err", err)
	}
	a.Bus.Handle("settings.site", func(events.Event) {
		if err := clock.SetZone(a.Settings.Site().Timezone); err != nil {
			slog.Warn("time zone not loaded", "err", err)
		}
	})
	if tok, err := EnsureSetupToken(cfg.DataDir, a.initialised()); err != nil {
		return nil, fmt.Errorf("setup token: %w", err)
	} else if tok != "" {
		slog.Info("the panel is not set up yet: `mahiru-panel setup-token` prints the setup link")
	}
	a.Auth = auth.NewService(db, cfg.Session.AdminTTL, cfg.Session.UserTTL)
	a.Auth.Issuer = func() string { return a.Settings.Site().Name }
	a.RealIP = realip.New(func() realip.Config {
		s := a.Settings.Site()
		return realip.Config{Mode: s.RealIPMode, Header: s.RealIPHeader, Trusted: s.RealIPTrusted, TrustAll: s.RealIPTrustAll}
	}, cfg.TrustedProxies, cfg.DataDir)
	a.Auth.SecureCookies = func(c *gin.Context) bool {
		if realip.HTTPS(c) {
			return true
		}
		return strings.HasPrefix(a.Settings.Site().PublicURL, "https://")
	}
	a.Auth.AllowedOrigin = func(c *gin.Context, origin string) bool {
		o := strings.TrimSuffix(origin, "/")
		if pu := strings.TrimSuffix(a.Settings.Site().PublicURL, "/"); pu != "" && strings.EqualFold(o, pu) {
			return true
		}
		if cfg.DevCORSOrigin != "" && strings.EqualFold(o, cfg.DevCORSOrigin) {
			return true
		}
		host := strings.TrimPrefix(strings.TrimPrefix(o, "https://"), "http://")
		return strings.EqualFold(host, c.Request.Host)
	}
	if err := a.buildRouter(); err != nil {
		return nil, err
	}
	return a, nil
}

// OnBackground registers a background loop started by Run.
func (a *App) OnBackground(fn func(ctx context.Context)) { a.background = append(a.background, fn) }

// OnClose registers a cleanup function.
func (a *App) OnClose(fn func()) { a.closers = append(a.closers, fn) }

func (a *App) buildRouter() error {
	gin.SetMode(gin.ReleaseMode)
	e := gin.New()
	e.HandleMethodNotAllowed = false
	e.ContextWithFallback = true
	// proxies and CDNs are resolved by realip (RemoteAddr becomes the
	// visitor), so gin itself trusts no forwarding header
	if err := e.SetTrustedProxies(nil); err != nil {
		return err
	}
	e.Use(httpx.Recover(), httpx.RequestIDMiddleware(), a.RealIP.Middleware(), httpx.SecurityHeaders(), httpx.AccessLog())
	// the agent address (Agent 通信地址), when it has a host of its own, serves agents only
	e.Use(agentaddr.Guard(func() (string, string) {
		s := a.Settings.Site()
		return s.AgentURL, s.PublicURL
	}))
	// the subscription address serves subscriptions (and, as the user
	// entrance, the user center), never the admin side
	e.Use(hostguard.Middleware(a.Settings.Site, hostguard.Rules{SubPrefix: a.Cfg.Subscription.PathPrefix}))
	if a.Cfg.DevCORSOrigin != "" {
		e.Use(devCORS(a.Cfg.DevCORSOrigin))
	}
	e.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	e.GET("/readyz", func(c *gin.Context) {
		sqlDB, err := a.DB.DB()
		if err == nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			err = sqlDB.PingContext(ctx)
		}
		if err != nil {
			c.JSON(503, gin.H{"status": "unavailable"})
			return
		}
		c.JSON(200, gin.H{"status": "ready"})
	})
	api := e.Group("/api/v1", httpx.BodyLimit(8<<20), gzipMiddleware())
	admin := api.Group("/admin", a.Auth.RequireAdmin())
	user := api.Group("/user", a.Auth.RequireUser())
	a.Engine = e
	a.Deps = &deps.Deps{Cfg: a.Cfg, DB: a.DB, Bus: a.Bus, Auth: a.Auth, Settings: a.Settings,
		Admin: admin, User: user, Public: api, Root: e}
	a.registerModules()
	a.mountSPA()
	return nil
}

func devCORS(origin string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Origin") == origin {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token, Authorization")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
			if c.Request.Method == http.MethodOptions {
				c.AbortWithStatus(204)
				return
			}
		}
		c.Next()
	}
}

// Run serves HTTP until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, fn := range a.background {
		go func(fn func(context.Context)) {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("background loop panic", "panic", r)
				}
			}()
			fn(ctx)
		}(fn)
	}
	// request contexts derive from baseCtx so long-lived streams (SSE,
	// WebSocket sessions) end when the panel shuts down.
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Addr:              a.Cfg.Listen,
		Handler:           a.Engine,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		// TCP latency checks (延迟检测) connect and hang up: their "TLS
		// handshake error ... EOF" is not worth a log line
		ErrorLog: log.New(quietHandshakes{}, "", 0),
	}
	ln, err := net.Listen("tcp", a.Cfg.Listen)
	if err != nil {
		return err
	}
	if a.Cfg.TLS.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(a.Cfg.TLS.CertFile, a.Cfg.TLS.KeyFile)
		if err != nil {
			_ = ln.Close() // not serving
			return err
		}
		tlspin.SetLocalTLS(ln.Addr().String(), a.Cfg.TLS.CertFile)
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}}
		ln = newMixedListener(ln, srv.TLSConfig)
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("panel listening", "addr", ln.Addr().String())
		errCh <- srv.Serve(ln)
	}()
	httpSrv := a.serveHTTPChallenges(baseCtx)
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	slog.Info("shutting down")
	if httpSrv != nil {
		_ = httpSrv.Close()
	}
	shutCtx, c2 := context.WithTimeout(context.Background(), a.Cfg.ShutdownGrace)
	defer c2()
	shutDone := make(chan struct{})
	go func() { _ = srv.Shutdown(shutCtx); close(shutDone) }()
	// give ordinary requests a moment, then end streams and agent sessions
	select {
	case <-shutDone:
	case <-time.After(time.Second):
	}
	if a.Hub != nil {
		a.Hub.CloseAll()
	}
	cancelBase()
	<-shutDone
	cancel()
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
	if sqlDB, err := a.DB.DB(); err == nil {
		_ = sqlDB.Close()
	}
	return nil
}

// SeedBuiltins creates or updates built-in roles. It is idempotent.
func SeedBuiltins(db *gorm.DB) error {
	for _, br := range auth.BuiltinRoles() {
		var r model.Role
		err := db.Where("name = ?", br.Name).Take(&r).Error
		if model.IsNotFound(err) {
			r = model.Role{Name: br.Name, Description: br.Description, Builtin: true, Permissions: model.J(br.Permissions)}
			if err := db.Create(&r).Error; err != nil {
				return err
			}
			continue
		} else if err != nil {
			return err
		}
		if err := db.Model(&r).Updates(map[string]any{"builtin": true, "description": br.Description,
			"permissions": model.J(br.Permissions)}).Error; err != nil {
			return err
		}
	}
	return nil
}

// quietHandshakes is the HTTP server's error log without the handshakes that
// were abandoned before they started (connection checks).
type quietHandshakes struct{}

func (quietHandshakes) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if strings.Contains(line, "TLS handshake error") && strings.HasSuffix(line, "EOF") {
		return len(p), nil
	}
	slog.Info(line)
	return len(p), nil
}

// serveHTTPChallenges runs the plain-HTTP side of an HTTPS panel: ACME
// HTTP-01 challenges (a CA, or a CDN in front, asks on port 80) and a
// redirect to HTTPS for everything else. Without the port it logs and goes on.
func (a *App) serveHTTPChallenges(baseCtx context.Context) *http.Server {
	addr := a.Cfg.TLS.HTTPListen
	if a.Cfg.TLS.CertFile == "" || addr == "off" {
		return nil
	}
	if addr == "" {
		addr = ":80"
		if host, port, err := net.SplitHostPort(a.Cfg.Listen); err == nil {
			if port == "80" {
				return nil
			}
			addr = net.JoinHostPort(host, "80")
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Warn("no HTTP listener for ACME HTTP-01 challenges", "addr", addr, "err", err)
		return nil
	}
	_, tlsPort, _ := net.SplitHostPort(a.Cfg.Listen)
	srv := &http.Server{
		Handler:           challengeHandler(a.Engine, tlsPort),
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    1 << 16,
		ErrorLog:          log.New(quietHandshakes{}, "", 0),
	}
	go func() {
		slog.Info("HTTP listener for ACME challenges", "addr", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("HTTP challenge listener stopped", "err", err)
		}
	}()
	return srv
}

// challengeHandler passes ACME challenges to the panel and redirects the
// rest to HTTPS on tlsPort.
func challengeHandler(panel http.Handler, tlsPort string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/acme-challenge/") {
			panel.ServeHTTP(w, r)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if tlsPort != "" && tlsPort != "443" {
			host += ":" + tlsPort
		}
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
}
