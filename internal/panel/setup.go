package panel

import (
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/crud"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/realip"
	"mahiru/internal/settings"
	"mahiru/internal/speedtest"
	"mahiru/internal/version"
)

func (a *App) registerCoreRoutes() {
	d := a.Deps
	d.Public.GET("/system/info", func(c *gin.Context) {
		site := a.Settings.Site()
		var admins int64
		a.DB.Model(&model.Admin{}).Count(&admins)
		httpx.OK(c, gin.H{
			"name": site.Name, "icon_version": site.IconVersion, "version": version.Version, "initialized": admins > 0,
			"default_locale": site.DefaultLocale, "telegram_mini_app": site.TelegramMiniApp,
		})
	})
	d.Public.POST("/setup", httpx.Handler(a.setup))
	a.registerSetupRoutes()
	d.Admin.GET("/meta/resources", func(c *gin.Context) { httpx.OK(c, crud.Metas()) })
	d.Admin.GET("/system/client-ip", auth.Perm("settings:read"), a.clientIP)
	d.Admin.GET("/settings", auth.Perm("settings:read"), httpx.Handler(func(c *gin.Context) error {
		httpx.OK(c, a.Settings.Site())
		return nil
	}))
	d.Admin.PUT("/settings", auth.Perm("settings:write"), httpx.Handler(func(c *gin.Context) error {
		var in settings.Site
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
		old := a.Settings.Site()
		in.Initialized = old.Initialized
		// the agent address changes only through the checked switch
		// (POST /agent-address/apply), never with a plain save
		in.AgentURL = old.AgentURL
		// the icon changes only through its upload / reset endpoints
		in.IconVersion = old.IconVersion
		if err := validateURL(in.PublicURL); err != nil {
			return httpx.InvalidField("public_url", err.Error())
		}
		if err := validateURL(in.AgentURL); err != nil {
			return httpx.InvalidField("agent_url", err.Error())
		}
		if err := validateURL(in.SubscriptionURL); err != nil {
			return httpx.InvalidField("subscription_url", err.Error())
		}
		if in.OfflineGraceSec < 0 || in.OfflineBudgetBytes < 0 {
			return httpx.BadRequest("offline limits must be non-negative")
		}
		if err := validRealIP(&in); err != nil {
			return err
		}
		in.LatencyTarget = strings.TrimSpace(in.LatencyTarget)
		if !slices.Contains(speedtest.LatencyTypes, in.LatencyType) {
			return httpx.InvalidField("latency_type", "tcp, icmp or http")
		}
		if err := speedtest.ValidLatency(in.LatencyType, in.LatencyTarget); err != nil {
			return httpx.InvalidField("latency_target", err.Error())
		}
		if in.Timezone = strings.TrimSpace(in.Timezone); !clock.Valid(in.Timezone) {
			return httpx.InvalidField("timezone", "unknown time zone (use a name such as Asia/Shanghai)")
		}
		if !slices.Contains(speedtest.SpeedSources, in.SpeedSource) {
			return httpx.InvalidField("speed_source", "speedtest, cloudflare or panel")
		}
		if f, msg := access.ValidAutoLimits(in.AutoLimits); f != "" {
			return httpx.InvalidField(f, msg)
		}
		err := a.Settings.SetSite(in)
		audit.Record(c.Request.Context(), a.DB, audit.Entry{Action: "settings.update", ResourceType: "settings", ResourceID: "site", Before: old, After: in, Err: err})
		if err != nil {
			return err
		}
		a.Bus.Publish("settings.site", in)
		httpx.OK(c, in)
		return nil
	}))
}

func validateURL(s string) error {
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return httpx.BadRequest("must be an absolute http(s) URL")
	}
	return nil
}

type setupInput struct {
	Token         string `json:"token"`
	SiteName      string `json:"site_name"`
	PublicURL     string `json:"public_url"`
	AgentURL      string `json:"agent_url"`
	AdminUsername string `json:"admin_username"`
	AdminPassword string `json:"admin_password"`
	AdminEmail    string `json:"admin_email"`
	Locale        string `json:"locale"`
}

// setupLockKey is the PostgreSQL advisory lock taken by the first-run setup
// (an arbitrary constant: "mahiru setup").
const setupLockKey int64 = 0x6d61686972750001

// setup is the first-run wizard: only available while no administrator exists.
func (a *App) setup(c *gin.Context) error {
	var in setupInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return err
	}
	in.AdminUsername = strings.TrimSpace(in.AdminUsername)
	if len(in.AdminUsername) < 3 || len(in.AdminUsername) > 64 {
		return httpx.InvalidField("admin_username", "must be 3-64 characters")
	}
	if err := auth.ValidatePasswordPolicy(in.AdminPassword); err != nil {
		return httpx.InvalidField("admin_password", err.Error())
	}
	if err := validateURL(in.PublicURL); err != nil {
		return httpx.InvalidField("public_url", err.Error())
	}
	if err := validateURL(in.AgentURL); err != nil {
		return httpx.InvalidField("agent_url", err.Error())
	}
	hash, err := auth.HashPassword(in.AdminPassword)
	if err != nil {
		return err
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if a.setupClosing || a.initialised() {
		return httpx.Forbidden("the panel is already initialised")
	}
	if err := a.checkSetupToken(in.Token); err != nil {
		return err
	}
	var created model.Admin
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		// count-then-insert must not race: two first-run requests could both
		// see no administrator. SQLite transactions start with BEGIN
		// IMMEDIATE (database DSN), which already serialises them; PostgreSQL
		// takes a transaction-scoped advisory lock, so the second request
		// counts only after the first committed.
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", setupLockKey).Error; err != nil {
				return err
			}
		}
		var n int64
		if err := tx.Model(&model.Admin{}).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return httpx.Forbidden("the panel is already initialised")
		}
		var role model.Role
		if err := tx.Where("name = ?", "super_admin").Take(&role).Error; err != nil {
			return err
		}
		created = model.Admin{Username: in.AdminUsername, Email: in.AdminEmail, PasswordHash: hash, RoleID: role.ID, Status: model.StatusActive}
		return tx.Create(&created).Error
	})
	if err != nil {
		return err
	}
	site := a.Settings.Site()
	if in.SiteName != "" {
		site.Name = in.SiteName
	}
	site.PublicURL = strings.TrimSuffix(in.PublicURL, "/")
	site.AgentURL = strings.TrimSuffix(in.AgentURL, "/")
	if in.Locale != "" {
		site.DefaultLocale = in.Locale
	}
	site.Initialized = true
	if err := a.Settings.SetSite(site); err != nil {
		return err
	}
	if _, err := EnsureSetupToken(a.Cfg.DataDir, true); err != nil {
		slog.Warn("setup: removing the setup token", "err", err)
	}
	a.Bus.Publish("setup.completed", created.ID)
	ctx := auth.WithPrincipal(c.Request.Context(), &auth.Principal{Kind: auth.KindAdmin, ID: created.ID, Name: created.Username, IP: c.ClientIP()})
	audit.Record(ctx, a.DB, audit.Entry{Action: "system.setup", ResourceType: "admins", ResourceID: created.ID, Summary: "初始化面板"})
	httpx.Created(c, gin.H{"admin_id": created.ID})
	return nil
}

var reHeaderName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)

// validRealIP checks the real-IP settings (internal/realip).
func validRealIP(s *settings.Site) error {
	if !slices.Contains(realip.Modes, s.RealIPMode) {
		return httpx.InvalidField("real_ip_mode", "unknown mode")
	}
	s.RealIPHeader = strings.TrimSpace(s.RealIPHeader)
	if s.RealIPMode == realip.ModeHeader && !reHeaderName.MatchString(s.RealIPHeader) {
		return httpx.InvalidField("real_ip_header", "a header name like X-Client-IP")
	}
	var trusted []string
	for _, v := range s.RealIPTrusted {
		if v = strings.TrimSpace(v); v != "" {
			trusted = append(trusted, v)
		}
	}
	if bad, ok := realip.ValidNets(trusted); !ok {
		return httpx.InvalidField("real_ip_trusted", "not an IP or CIDR: "+bad)
	}
	if len(trusted) > 500 {
		return httpx.InvalidField("real_ip_trusted", "at most 500 entries")
	}
	s.RealIPTrusted = trusted
	return nil
}

// clientIP shows how the panel sees the current request: the visitor, the
// connection, and the forwarding headers present (to pick the right mode).
func (a *App) clientIP(c *gin.Context) {
	res := a.RealIP.Resolve(c.Request)
	// the middleware already rewrote RemoteAddr: resolve from the connection
	if p := realip.Peer(c); p != nil {
		req := c.Request.Clone(c.Request.Context())
		req.RemoteAddr = net.JoinHostPort(p.String(), "0")
		res = a.RealIP.Resolve(req)
	}
	headers := gin.H{}
	for _, h := range []string{"CF-Connecting-IP", "EO-Connecting-IP", "Ali-Real-Client-IP", "Ali-CDN-Real-IP", "True-Client-IP", "X-Real-IP", "X-Forwarded-For", "X-Forwarded-Proto"} {
		if v := c.GetHeader(h); v != "" {
			headers[h] = trunc(v, 200)
		}
	}
	detected := ""
	switch {
	case c.GetHeader("CF-Connecting-IP") != "":
		detected = realip.ModeCloudflare
	case c.GetHeader("EO-Connecting-IP") != "":
		detected = realip.ModeEdgeOne
	case c.GetHeader("Ali-Real-Client-IP") != "" || c.GetHeader("Ali-CDN-Real-IP") != "":
		detected = realip.ModeESA
	case c.GetHeader("X-Forwarded-For") != "" || c.GetHeader("X-Real-IP") != "":
		detected = realip.ModeProxy
	}
	ip := func(v net.IP) string {
		if v == nil {
			return ""
		}
		return v.String()
	}
	httpx.OK(c, gin.H{"ip": ip(res.IP), "peer": ip(res.Peer), "edge": ip(res.Edge), "via_cdn": res.ViaCDN, "https": realip.HTTPS(c),
		"headers": headers, "detected": detected, "mode": a.Settings.Site().RealIPMode})
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
