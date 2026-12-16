// Package admin provides administrator authentication endpoints and the
// management of administrators, roles and API tokens.
package admin

import (
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/avatar"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/hostguard"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

type module struct{ d *deps.Deps }

// Register mounts admin endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	pub := d.Public.Group("/admin/auth")
	pub.POST("/login", httpx.Handler(m.login))
	// the shared login page (users and administrators)
	d.Public.POST("/auth/login", httpx.Handler(m.sharedLogin))

	a := d.Admin.Group("/auth")
	a.POST("/logout", httpx.Handler(m.logout))
	a.GET("/me", httpx.Handler(m.me))
	a.GET("/avatar", httpx.Handler(m.avatarGet))
	a.POST("/avatar", httpx.Handler(m.avatarUpload))
	a.POST("/avatar-url", httpx.Handler(m.avatarFromURL))
	a.DELETE("/avatar", httpx.Handler(m.avatarReset))
	a.POST("/password", httpx.Handler(m.changePassword))
	a.POST("/totp/setup", httpx.Handler(m.totpSetup))
	a.POST("/totp/enable", httpx.Handler(m.totpEnable))
	a.POST("/totp/disable", httpx.Handler(m.totpDisable))
	a.GET("/sessions", httpx.Handler(m.sessions))
	a.DELETE("/sessions/:id", httpx.Handler(m.revokeSession))
	d.Admin.GET("/avatars/:kind/:id", httpx.Handler(m.avatarEntity))

	d.Admin.GET("/permissions", auth.Perm("roles:read"), httpx.Handler(func(c *gin.Context) error {
		httpx.OK(c, gin.H{"permissions": auth.AllPermissions(), "resources": auth.Resources, "special": auth.SpecialPermissions})
		return nil
	}))
	d.Admin.GET("/login-logs", auth.Perm("audit:read"), httpx.Handler(m.loginLogs))
	d.Admin.GET("/audit-logs", auth.Perm("audit:read"), httpx.Handler(m.auditLogs))

	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Role]{
		Name: "roles", Perm: "roles",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "description", Type: crud.TString, List: true},
			{Name: "builtin", Type: crud.TBool, List: true, ReadOnly: true},
			{Name: "permissions", Type: crud.TTags, Required: true},
		},
		Validate: func(c *crud.Ctx, r *model.Role, old *model.Role) error {
			if old != nil && old.Builtin {
				return httpx.Forbidden("built-in roles cannot be modified")
			}
			valid := map[string]bool{"*": true}
			for _, p := range auth.AllPermissions() {
				valid[p] = true
			}
			for _, res := range auth.Resources {
				valid[res+":*"] = true
			}
			for _, p := range r.Permissions.V {
				if !valid[p] {
					return httpx.InvalidField("permissions", "unknown permission "+p)
				}
			}
			// privilege escalation guard: can only grant what you hold
			for _, p := range r.Permissions.V {
				if !c.P.Has(p) {
					return httpx.Forbidden("cannot grant permission you do not hold: " + p)
				}
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, r *model.Role, old *model.Role) error {
			d.Auth.InvalidateRoles()
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, r *model.Role) error {
			if r.Builtin {
				return httpx.Forbidden("built-in roles cannot be deleted")
			}
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var admins []model.Admin
			db.Where("role_id = ?", id).Limit(20).Find(&admins)
			var refs []httpx.Reference
			for _, a := range admins {
				refs = append(refs, httpx.Reference{Type: "admins", ID: a.ID, Name: a.Username})
			}
			return refs, nil
		},
	})

	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Admin]{
		Name: "admins", Perm: "admins",
		Fields: []crud.Field{
			{Name: "username", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Immutable: true},
			{Name: "email", Type: crud.TString, List: true, Search: true},
			{Name: "role_id", Type: crud.TRef, Ref: "roles", List: true, Filter: true},
			{Name: "status", Type: crud.TEnum, Enum: []string{"active", "disabled"}, List: true, Filter: true},
			{Name: "totp_enabled", Type: crud.TBool, List: true, ReadOnly: true},
			{Name: "last_login_at", Type: crud.TTime, List: true, ReadOnly: true, Sort: true},
			{Name: "last_login_ip", Type: crud.TString, ReadOnly: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, a *model.Admin) { a.Status = model.StatusActive },
		Validate: func(c *crud.Ctx, a *model.Admin, old *model.Admin) error {
			if old != nil {
				if err := checkOutranks(c.DB, c.P, old); err != nil {
					return err
				}
			}
			// accounts are users or administrators: a new administrator gets
			// full access when role_id is omitted
			if a.RoleID == "" {
				if old != nil {
					a.RoleID = old.RoleID
				} else {
					var super model.Role
					if err := c.DB.Where("name = ?", "super_admin").Take(&super).Error; err != nil {
						return httpx.BadRequest("the super_admin role is missing")
					}
					a.RoleID = super.ID
				}
			}
			if old != nil && old.ID == c.P.ID && a.RoleID != old.RoleID {
				return httpx.BadRequest("you cannot change your own role")
			}
			var role model.Role
			if err := c.DB.Where("id = ?", a.RoleID).Take(&role).Error; err != nil {
				return httpx.InvalidField("role_id", "role not found")
			}
			if !holdsAll(c.P, role.Permissions.V) {
				return httpx.Forbidden("cannot assign a role with more privileges than your own")
			}
			if old != nil && old.ID == c.P.ID && a.Status != model.StatusActive {
				return httpx.BadRequest("you cannot disable your own account")
			}
			return nil
		},
		BeforeSave: func(c *crud.Ctx, tx *gorm.DB, a *model.Admin, old *model.Admin) error {
			if old == nil {
				// new admins get a random password that must be reset via the reset-password action
				h, err := auth.HashPassword(auth.RandomToken(24))
				if err != nil {
					return err
				}
				a.PasswordHash = h
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, a *model.Admin, old *model.Admin) error {
			if old != nil && (old.RoleID != a.RoleID || a.Status != model.StatusActive) {
				return tx.Where("subject_kind = ? AND subject_id = ?", auth.KindAdmin, a.ID).Delete(&model.Session{}).Error
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, a *model.Admin) error {
			if a.ID == c.P.ID {
				return httpx.BadRequest("you cannot delete your own account")
			}
			// the same rule as editing and resetting the password: never
			// an administrator who holds more than the caller
			if err := checkOutranks(tx, c.P, a); err != nil {
				return err
			}
			var supers int64
			tx.Model(&model.Admin{}).Joins("JOIN roles ON roles.id = administrators.role_id").
				Where("roles.name = ? AND administrators.status = ? AND administrators.id <> ?", "super_admin", model.StatusActive, a.ID).Count(&supers)
			if supers == 0 {
				return httpx.BadRequest("cannot delete the last active super administrator")
			}
			tx.Where("subject_kind = ? AND subject_id = ?", auth.KindAdmin, a.ID).Delete(&model.Session{})
			tx.Where("subject_kind = ? AND subject_id = ?", auth.KindAdmin, a.ID).Delete(&model.AccountAvatar{})
			// the administrator's own user account is switched off (its traffic history stays)
			if err := tx.Model(&model.User{}).Where("admin_id = ?", a.ID).
				Updates(map[string]any{"status": model.StatusDisabled, "admin_id": nil}).Error; err != nil {
				return err
			}
			return tx.Model(&model.APIToken{}).Where("admin_id = ? AND revoked_at IS NULL", a.ID).Update("revoked_at", time.Now().UTC()).Error
		},
	})
	d.Admin.POST("/admins/:id/reset-password", auth.Perm("admins:write"), httpx.Handler(m.resetAdminPassword))

	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.APIToken]{
		Name: "api-tokens", Perm: "api_tokens", NoCreate: true,
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "prefix", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "admin_id", Type: crud.TRef, Ref: "admins", List: true, ReadOnly: true, Filter: true},
			{Name: "scopes", Type: crud.TTags, List: true},
			{Name: "expires_at", Type: crud.TTime, List: true},
			{Name: "revoked_at", Type: crud.TTime, List: true, ReadOnly: true},
			{Name: "allowed_cidrs", Type: crud.TCIDRList},
			{Name: "rate_per_min", Type: crud.TInt, Min: crud.I64(0), Max: crud.I64(100000)},
			{Name: "mcp", Type: crud.TBool, List: true},
			{Name: "last_used_at", Type: crud.TTime, List: true, ReadOnly: true},
			{Name: "last_used_ip", Type: crud.TString, ReadOnly: true},
			{Name: "use_count", Type: crud.TInt, ReadOnly: true, List: true},
		},
		Validate: func(c *crud.Ctx, t *model.APIToken, old *model.APIToken) error {
			if old != nil {
				if c.P != nil && c.P.TokenID != "" && c.P.TokenID == old.ID {
					return httpx.Forbidden("an API token cannot modify itself")
				}
				if err := canManageToken(c.P, old); err != nil {
					return err
				}
			}
			if t.MCP && (old == nil || !old.MCP) && !c.P.Has("mcp:write") {
				return httpx.Forbidden("missing permission mcp:write")
			}
			if err := checkScopes(c.P, t.Scopes.V); err != nil {
				return err
			}
			return checkTokenRestrictions(c.DB, c.P, t)
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, t *model.APIToken) error {
			return canManageToken(c.P, t)
		},
	})
	d.Admin.POST("/api-tokens", auth.Perm("api_tokens:write"), httpx.Handler(m.issueToken))
	d.Admin.POST("/api-tokens/:id/revoke", auth.Perm("api_tokens:write"), httpx.Handler(m.revokeToken))
	d.Admin.POST("/api-tokens/:id/rotate", auth.Perm("api_tokens:write"), httpx.Handler(m.rotateToken))
}

// checkScopes validates API token scopes: each one a known permission (or
// "resource:*") that the caller holds itself ("x:write" covers "x:read").
func checkScopes(p *auth.Principal, scopes []string) error {
	if len(scopes) == 0 {
		return httpx.InvalidField("scopes", "at least one scope is required")
	}
	valid := map[string]bool{}
	for _, perm := range auth.AllPermissions() {
		valid[perm] = true
	}
	for _, res := range auth.Resources {
		valid[res+":*"] = true
	}
	for _, s := range scopes {
		if s == "*" {
			return httpx.InvalidField("scopes", "wildcard scope is not allowed; list scopes explicitly")
		}
		if !valid[s] {
			return httpx.InvalidField("scopes", "unknown scope "+s)
		}
		if !p.Has(s) {
			return httpx.Forbidden("cannot issue scope you do not hold: " + s)
		}
	}
	return nil
}

// requireSession refuses API tokens on session-only account management endpoints.
func requireSession(p *auth.Principal) error {
	if p == nil || p.TokenID != "" {
		return httpx.Forbidden("session authentication required")
	}
	return nil
}

// checkTokenRestrictions ensures an API token caller cannot create or edit
// another API token with looser rate limits, CIDR bounds, or expiry than
// the calling token itself.
func checkTokenRestrictions(db *gorm.DB, p *auth.Principal, t *model.APIToken) error {
	if p == nil || p.TokenID == "" {
		return nil
	}
	var caller model.APIToken
	if err := db.Where("id = ?", p.TokenID).Take(&caller).Error; err != nil {
		return httpx.Forbidden("caller API token not found")
	}
	if caller.RatePerMin > 0 && (t.RatePerMin <= 0 || t.RatePerMin > caller.RatePerMin) {
		return httpx.Forbidden("cannot set rate_per_min looser than caller token")
	}
	if caller.ExpiresAt != nil && (t.ExpiresAt == nil || t.ExpiresAt.After(*caller.ExpiresAt)) {
		return httpx.Forbidden("cannot set expires_at later than caller token")
	}
	if len(caller.AllowedCIDRs.V) > 0 && (len(t.AllowedCIDRs.V) == 0 || !cidrsSubset(t.AllowedCIDRs.V, caller.AllowedCIDRs.V)) {
		return httpx.Forbidden("cannot set allowed_cidrs looser than caller token")
	}
	return nil
}

func parsePrefixOrAddr(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		addr := p.Addr().Unmap()
		if addr != p.Addr() && p.Bits() >= 96 {
			return netip.PrefixFrom(addr, p.Bits()-96).Masked(), true
		}
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}

func cidrsSubset(child, parent []string) bool {
	if len(child) == 0 {
		return false
	}
	parents := make([]netip.Prefix, 0, len(parent))
	for _, s := range parent {
		p, ok := parsePrefixOrAddr(s)
		if !ok {
			return false
		}
		parents = append(parents, p)
	}
	for _, s := range child {
		cp, ok := parsePrefixOrAddr(s)
		if !ok {
			return false
		}
		covered := false
		for _, pp := range parents {
			if pp.Addr().BitLen() == cp.Addr().BitLen() && pp.Bits() <= cp.Bits() && pp.Contains(cp.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// isSessionSuperAdmin reports whether p is a super administrator signed in
// with a session (not an API token, whose rights are only its scopes).
func isSessionSuperAdmin(p *auth.Principal) bool {
	return p != nil && p.Kind == auth.KindAdmin && p.TokenID == "" && p.Has("*")
}

// canManageToken allows changing, rotating, revoking or deleting an API
// token only to its owner or to a super administrator's session.
func canManageToken(p *auth.Principal, t *model.APIToken) error {
	if p != nil && p.ID != "" && t.AdminID == p.ID {
		return nil
	}
	if isSessionSuperAdmin(p) {
		return nil
	}
	return httpx.Forbidden("this API token belongs to another administrator")
}

// holdsAll reports whether p holds every permission in perms.
func holdsAll(p *auth.Principal, perms []string) bool {
	for _, perm := range perms {
		if !p.Has(perm) {
			return false
		}
	}
	return true
}

// checkOutranks refuses acting on an administrator whose role grants
// something the caller does not hold.
func checkOutranks(db *gorm.DB, p *auth.Principal, a *model.Admin) error {
	if p.Has("*") {
		return nil
	}
	var role model.Role
	if err := db.Where("id = ?", a.RoleID).Take(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // no role, no privileges
		}
		return err
	}
	if !holdsAll(p, role.Permissions.V) {
		return httpx.Forbidden("cannot act on a more privileged administrator")
	}
	return nil
}

type adminView struct {
	model.Admin
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	CSRFToken   string   `json:"csrf_token"`
}

func (m *module) view(c *gin.Context, a *model.Admin, csrf string) adminView {
	var role model.Role
	m.d.DB.Where("id = ?", a.RoleID).Take(&role)
	return adminView{Admin: *a, Role: role.Name, Permissions: m.d.Auth.RolePerms(a.RoleID).List(), CSRFToken: csrf}
}

func (m *module) login(c *gin.Context) error {
	if err := auth.RequireJSON(c); err != nil {
		return err
	}
	var in auth.LoginInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	a, sess, tok, err := m.d.Auth.LoginAdmin(c, in)
	if err != nil {
		return err
	}
	m.d.Auth.SetSessionCookie(c, auth.AdminCookie, tok, m.d.Auth.AdminTTL)
	ctx := auth.WithPrincipal(c.Request.Context(), &auth.Principal{Kind: auth.KindAdmin, ID: a.ID, Name: a.Username, IP: c.ClientIP()})
	audit.Record(ctx, m.d.DB, audit.Entry{Action: "auth.login", ResourceType: "admins", ResourceID: a.ID, Summary: "登录", RequestID: httpx.RequestID(c)})
	httpx.OK(c, m.view(c, a, sess.CSRFToken))
	return nil
}

// sharedLogin signs in whoever the name and password belong to (an
// administrator first, then a user) and says which: {kind: "admin", admin}
// or {kind: "user", user, csrf_token}. The address decides which kinds may
// sign in (hostguard.LoginKinds).
func (m *module) sharedLogin(c *gin.Context) error {
	if err := auth.RequireJSON(c); err != nil {
		return err
	}
	var in auth.LoginInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	site := m.d.Settings.Site()
	admins, users := hostguard.LoginKinds(site, c.Request.Host)
	a, u, sess, tok, err := m.d.Auth.Login(c, in, admins, users)
	if err != nil {
		return err
	}
	if a != nil {
		m.d.Auth.SetSessionCookie(c, auth.AdminCookie, tok, m.d.Auth.AdminTTL)
		ctx := auth.WithPrincipal(c.Request.Context(), &auth.Principal{Kind: auth.KindAdmin, ID: a.ID, Name: a.Username, IP: c.ClientIP()})
		audit.Record(ctx, m.d.DB, audit.Entry{Action: "auth.login", ResourceType: "admins", ResourceID: a.ID, Summary: "登录", RequestID: httpx.RequestID(c)})
		httpx.OK(c, gin.H{"kind": "admin", "admin": m.view(c, a, sess.CSRFToken)})
		return nil
	}
	m.d.Auth.SetSessionCookie(c, auth.UserCookie, tok, m.d.Auth.UserTTL)
	monitored := access.UserMonitored(m.d.DB, site.MonitorNotice, u.ID, time.Now().UTC())
	httpx.OK(c, gin.H{"kind": "user", "user": u.Self(), "csrf_token": sess.CSRFToken, "traffic_monitor": monitored})
	return nil
}

func (m *module) logout(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	if p.SessionID != "" {
		_ = m.d.Auth.Logout(p.SessionID)
	}
	m.d.Auth.ClearSessionCookie(c, auth.AdminCookie)
	httpx.NoContent(c)
	return nil
}

func (m *module) avatarGet(c *gin.Context) error {
	return avatar.Serve(c, m.d.DB, auth.KindAdmin, auth.FromGin(c).ID)
}

func (m *module) avatarUpload(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	return avatar.Upload(c, m.d.DB, auth.KindAdmin, p.ID)
}

func (m *module) avatarFromURL(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	return avatar.FromURL(c, m.d.DB, auth.KindAdmin, p.ID)
}

func (m *module) avatarReset(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	return avatar.Reset(c, m.d.DB, auth.KindAdmin, p.ID)
}

func (m *module) avatarEntity(c *gin.Context) error {
	return avatar.ServeAdminView(c, m.d.DB)
}

func (m *module) me(c *gin.Context) error {
	p := auth.FromGin(c)
	var a model.Admin
	if err := m.d.DB.Where("id = ?", p.ID).Take(&a).Error; err != nil {
		return err
	}
	v := m.view(c, &a, p.CSRF)
	if p.TokenID != "" {
		v.Permissions = p.Perms.List()
	}
	httpx.OK(c, v)
	return nil
}

func (m *module) changePassword(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var a model.Admin
	if err := m.d.DB.Where("id = ?", p.ID).Take(&a).Error; err != nil {
		return err
	}
	if _, err := auth.VerifyPassword(a.PasswordHash, in.Current); err != nil {
		return httpx.InvalidField("current_password", "incorrect password")
	}
	if err := auth.ValidatePasswordPolicy(in.New); err != nil {
		return httpx.InvalidField("new_password", err.Error())
	}
	h, err := auth.HashPassword(in.New)
	if err != nil {
		return err
	}
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&a).Update("password_hash", h).Error; err != nil {
			return err
		}
		// revoke other sessions
		return tx.Where("subject_kind = ? AND subject_id = ? AND id <> ?", auth.KindAdmin, a.ID, p.SessionID).Delete(&model.Session{}).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "auth.password_change", ResourceType: "admins", ResourceID: a.ID, Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) resetAdminPassword(c *gin.Context) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if err := auth.ValidatePasswordPolicy(in.Password); err != nil {
		return httpx.InvalidField("password", err.Error())
	}
	var a model.Admin
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&a).Error; err != nil {
		return err
	}
	if err := checkOutranks(m.d.DB, auth.FromGin(c), &a); err != nil {
		return err
	}
	h, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&a).Update("password_hash", h).Error; err != nil {
			return err
		}
		return tx.Where("subject_kind = ? AND subject_id = ?", auth.KindAdmin, a.ID).Delete(&model.Session{}).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "admins.reset_password", ResourceType: "admins", ResourceID: a.ID, Summary: a.Username, Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) totpSetup(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	var a model.Admin
	if err := m.d.DB.Where("id = ?", p.ID).Take(&a).Error; err != nil {
		return err
	}
	if a.TOTPEnabled {
		return httpx.Conflict("two-factor authentication is already enabled")
	}
	key, err := m.d.Auth.NewTOTP(a.Username)
	if err != nil {
		return err
	}
	// store pending secret (not enabled until verified)
	if err := m.d.DB.Model(&a).Update("totp_secret", secret.String(key.Secret())).Error; err != nil {
		return err
	}
	httpx.OK(c, gin.H{"secret": key.Secret(), "otpauth_url": key.URL()})
	return nil
}

func (m *module) totpEnable(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var a model.Admin
	if err := m.d.DB.Where("id = ?", p.ID).Take(&a).Error; err != nil {
		return err
	}
	if a.TOTPEnabled || !a.TOTPSecret.IsSet() {
		return httpx.BadRequest("run setup first")
	}
	if !m.d.Auth.VerifyTOTPCode(a.ID, a.TOTPSecret.Plain(), in.Code) {
		return auth.ErrTOTPInvalid
	}
	plain, hashes := auth.NewRecoveryCodes(10)
	err := m.d.DB.Model(&a).Updates(map[string]any{"totp_enabled": true, "recovery_codes": model.J(hashes)}).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "auth.totp_enable", ResourceType: "admins", ResourceID: a.ID, Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"recovery_codes": plain})
	return nil
}

func (m *module) totpDisable(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var a model.Admin
	if err := m.d.DB.Where("id = ?", p.ID).Take(&a).Error; err != nil {
		return err
	}
	if _, err := auth.VerifyPassword(a.PasswordHash, in.Password); err != nil {
		return httpx.InvalidField("password", "incorrect password")
	}
	if a.TOTPEnabled && !m.d.Auth.VerifyTOTPCode(a.ID, a.TOTPSecret.Plain(), in.Code) {
		return auth.ErrTOTPInvalid
	}
	err := m.d.DB.Model(&a).Updates(map[string]any{"totp_enabled": false, "totp_secret": secret.String(""), "recovery_codes": model.J([]string{})}).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "auth.totp_disable", ResourceType: "admins", ResourceID: a.ID, Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) sessions(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	var list []model.Session
	if err := m.d.DB.Where("subject_kind = ? AND subject_id = ? AND expires_at > ?", auth.KindAdmin, p.ID, time.Now().UTC()).
		Order("last_seen_at desc").Find(&list).Error; err != nil {
		return err
	}
	type row struct {
		model.Session
		Current bool `json:"current"`
	}
	out := make([]row, len(list))
	for i, s := range list {
		out[i] = row{Session: s, Current: s.ID == p.SessionID}
	}
	httpx.OK(c, out)
	return nil
}

func (m *module) revokeSession(c *gin.Context) error {
	p := auth.FromGin(c)
	if err := requireSession(p); err != nil {
		return err
	}
	res := m.d.DB.Where("id = ? AND subject_kind = ? AND subject_id = ?", c.Param("id"), auth.KindAdmin, p.ID).Delete(&model.Session{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return httpx.NotFound("session")
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) loginLogs(c *gin.Context) error {
	page, size := httpx.Page(c)
	q := m.d.DB.Model(&model.LoginLog{})
	if k := c.Query("subject_kind"); k != "" {
		q = q.Where("subject_kind = ?", k)
	}
	if v := c.Query("success"); v != "" {
		q = q.Where("success = ?", v == "true")
	}
	if v := c.Query("q"); v != "" {
		q = q.Where("username LIKE ? OR ip LIKE ?", "%"+v+"%", "%"+v+"%")
	}
	var total int64
	q.Count(&total)
	var rows []model.LoginLog
	if err := q.Order("at desc").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return err
	}
	httpx.List(c, rows, httpx.Meta{Page: page, PageSize: size, Total: total})
	return nil
}

func (m *module) auditLogs(c *gin.Context) error {
	page, size := httpx.Page(c)
	q := m.d.DB.Model(&model.AuditLog{})
	for _, f := range []string{"actor_kind", "actor_id", "resource_type", "resource_id", "action", "result"} {
		if v := c.Query(f); v != "" {
			q = q.Where(f+" = ?", v)
		}
	}
	if v := c.Query("q"); v != "" {
		q = q.Where("summary LIKE ? OR action LIKE ? OR actor_name LIKE ?", "%"+v+"%", "%"+v+"%", "%"+v+"%")
	}
	if v := c.Query("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q = q.Where("created_at >= ?", t)
		}
	}
	if v := c.Query("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q = q.Where("created_at <= ?", t)
		}
	}
	var total int64
	q.Count(&total)
	var rows []model.AuditLog
	if err := q.Order("created_at desc").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return err
	}
	httpx.List(c, rows, httpx.Meta{Page: page, PageSize: size, Total: total})
	return nil
}

func (m *module) issueToken(c *gin.Context) error {
	p := auth.FromGin(c)
	var in struct {
		Name         string     `json:"name"`
		Scopes       []string   `json:"scopes"`
		ExpiresAt    *time.Time `json:"expires_at"`
		AllowedCIDRs []string   `json:"allowed_cidrs"`
		RatePerMin   int        `json:"rate_per_min"`
		MCP          bool       `json:"mcp"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.Name == "" {
		return httpx.InvalidField("name", "is required")
	}
	if in.MCP && !p.Has("mcp:write") {
		return httpx.Forbidden("missing permission mcp:write")
	}
	if err := checkScopes(p, in.Scopes); err != nil {
		return err
	}
	t := &model.APIToken{Name: in.Name, AdminID: p.ID, Scopes: model.J(in.Scopes), ExpiresAt: in.ExpiresAt,
		AllowedCIDRs: model.J(in.AllowedCIDRs), RatePerMin: in.RatePerMin, MCP: in.MCP}
	if err := checkTokenRestrictions(m.d.DB, p, t); err != nil {
		return err
	}
	plain, err := m.d.Auth.IssueAPIToken(t)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "api-tokens.create", ResourceType: "api-tokens", ResourceID: t.ID, Summary: in.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, gin.H{"token": plain, "api_token": t})
	return nil
}

func (m *module) revokeToken(c *gin.Context) error {
	var t model.APIToken
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFound("api token")
		}
		return err
	}
	if err := canManageToken(auth.FromGin(c), &t); err != nil {
		return err
	}
	now := time.Now().UTC()
	res := m.d.DB.Model(&model.APIToken{}).Where("id = ? AND revoked_at IS NULL", t.ID).Update("revoked_at", now)
	if res.Error != nil {
		return res.Error
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "api-tokens.revoke", ResourceType: "api-tokens", ResourceID: c.Param("id")})
	httpx.NoContent(c)
	return nil
}

func (m *module) rotateToken(c *gin.Context) error {
	var old model.APIToken
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&old).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFound("api token")
		}
		return err
	}
	p := auth.FromGin(c)
	if err := canManageToken(p, &old); err != nil {
		return err
	}
	// the new token carries the old one's scopes: never more than the caller holds
	if err := checkScopes(p, old.Scopes.V); err != nil {
		return err
	}
	if old.MCP && !p.Has("mcp:write") {
		return httpx.Forbidden("missing permission mcp:write")
	}
	if err := checkTokenRestrictions(m.d.DB, p, &old); err != nil {
		return err
	}
	if old.RevokedAt != nil {
		return httpx.BadRequest("token is revoked")
	}
	nt := &model.APIToken{Name: old.Name, AdminID: old.AdminID, Scopes: old.Scopes, ExpiresAt: old.ExpiresAt,
		AllowedCIDRs: old.AllowedCIDRs, RatePerMin: old.RatePerMin, MCP: old.MCP}
	var plain string
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		// revoke first, conditionally: two rotations of one token cannot both mint
		res := tx.Model(&model.APIToken{}).Where("id = ? AND revoked_at IS NULL", old.ID).Update("revoked_at", time.Now().UTC())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return httpx.BadRequest("token is revoked")
		}
		var err error
		plain, err = auth.IssueAPITokenTx(tx, nt)
		return err
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "api-tokens.rotate", ResourceType: "api-tokens", ResourceID: old.ID, Summary: old.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, gin.H{"token": plain, "api_token": nt})
	return nil
}
