package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"log/slog"
	"mime"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/ratelimit"
	"mahiru/pkg/secret"
)

// Principal kinds.
const (
	KindAdmin    = "admin"
	KindUser     = "user"
	KindAPIToken = "api_token"
	KindSystem   = "system"
	KindAgent    = "agent"
	KindTelegram = "telegram"
)

// Cookie names.
const (
	AdminCookie = "mahiru_admin"
	UserCookie  = "mahiru_user"
)

// Principal is the authenticated caller.
type Principal struct {
	Kind      string
	ID        string // admin id or user id (for api tokens: the owning admin)
	Name      string
	RoleID    string
	Perms     PermSet
	SessionID string
	TokenID   string
	CSRF      string
	IP        string
}

// Has reports whether the principal holds perm.
func (p *Principal) Has(perm string) bool { return p != nil && p.Perms.Has(perm) }

// SystemPrincipal is used for scheduler / internal actions.
var SystemPrincipal = &Principal{Kind: KindSystem, ID: "system", Name: "system", Perms: NewPermSet([]string{"*"})}

const principalKey = "mahiru.principal"

// FromGin returns the principal in the request (nil if anonymous).
func FromGin(c *gin.Context) *Principal {
	if v, ok := c.Get(principalKey); ok {
		return v.(*Principal)
	}
	return nil
}

type ctxKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal from ctx.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// Service implements authentication.
type Service struct {
	DB            *gorm.DB
	AdminTTL      time.Duration
	UserTTL       time.Duration
	Issuer        func() string
	SecureCookies func(c *gin.Context) bool
	AllowedOrigin func(c *gin.Context, origin string) bool
	// Captcha verifies the login page's human check (Cloudflare Turnstile)
	// before any password is looked at; nil or a nil result = not required.
	Captcha func(ctx context.Context, token, ip string) error
	// OnLogin is told about every successful sign-in (Telegram 登录通知).
	OnLogin func(kind, username, ip, userAgent string)

	ipLimiter   *ratelimit.Keyed
	nameLimiter *ratelimit.Keyed
	apiLimiter  *ratelimit.Keyed

	mu        sync.Mutex
	roleCache map[string]cachedRole
	lastTOTP  map[string]int64
}

type cachedRole struct {
	perms PermSet
	at    time.Time
}

// NewService builds the auth service.
func NewService(db *gorm.DB, adminTTL, userTTL time.Duration) *Service {
	return &Service{
		DB: db, AdminTTL: adminTTL, UserTTL: userTTL,
		Issuer:        func() string { return "Mahiru" },
		SecureCookies: func(c *gin.Context) bool { return c.Request.TLS != nil },
		AllowedOrigin: func(c *gin.Context, origin string) bool { return sameHost(origin, c.Request.Host) },
		ipLimiter:     ratelimit.NewKeyed(20, 10),
		nameLimiter:   ratelimit.NewKeyed(10, 5),
		apiLimiter:    ratelimit.NewKeyed(600, 100),
		roleCache:     map[string]cachedRole{},
		lastTOTP:      map[string]int64{},
	}
}

func sameHost(origin, host string) bool {
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	return strings.EqualFold(o, host)
}

// Errors.
var (
	ErrInvalidCredentials = httpx.Unauthenticated("invalid username or password")
	ErrTOTPRequired       = &httpx.Error{Status: 401, Code: "totp_required", Message: "two-factor code required"}
	ErrTOTPInvalid        = &httpx.Error{Status: 401, Code: "totp_invalid", Message: "invalid two-factor code"}
	ErrAccountDisabled    = httpx.Forbidden("account is disabled")
)

// LoginInput is a login request.
type LoginInput struct {
	Username     string `json:"username"`
	Password     string `json:"password"`
	TOTPCode     string `json:"totp_code"`
	RecoveryCode string `json:"recovery_code"`
	CaptchaToken string `json:"captcha_token"`
}

// ErrNotJSON answers a login (or another public form) whose body is not
// declared as JSON.
var ErrNotJSON = httpx.Wrap(415, "unsupported_media_type", "the request body must be sent as application/json", nil)

// RequireJSON refuses a request whose body is not declared as
// application/json. A cross-site HTML form can only send text/plain,
// urlencoded or multipart bodies without a CORS preflight, so this keeps
// another site from signing a visitor in to an account of its choosing
// (login CSRF).
func RequireJSON(c *gin.Context) error {
	mt, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mt != "application/json" {
		return ErrNotJSON
	}
	return nil
}

// allowLogin applies the login rate limits. Every login path (the shared
// login, the admin and the user endpoints) shares one bucket per client
// address and one per name, so a name gets the same number of tries
// whichever endpoint is used.
func (s *Service) allowLogin(ip, name string) bool {
	return s.ipLimiter.Allow("login-ip:"+ip) && s.nameLimiter.Allow("login-name:"+name)
}

// ErrCaptcha is returned when the human check fails.
var ErrCaptcha = httpx.Wrap(400, "captcha_failed", "the human check (captcha) failed; try again", nil)

func (s *Service) checkCaptcha(c *gin.Context, kind, name string, in LoginInput) error {
	if s.Captcha == nil {
		return nil
	}
	if err := s.Captcha(c.Request.Context(), in.CaptchaToken, c.ClientIP()); err != nil {
		s.logLogin(kind, "", name, c.ClientIP(), c.Request.UserAgent(), false, "captcha_failed")
		return ErrCaptcha
	}
	return nil
}

// RolePerms returns cached role permissions.
func (s *Service) RolePerms(roleID string) PermSet {
	s.mu.Lock()
	if c, ok := s.roleCache[roleID]; ok && time.Since(c.at) < 15*time.Second {
		s.mu.Unlock()
		return c.perms
	}
	s.mu.Unlock()
	var r model.Role
	perms := PermSet{}
	if err := s.DB.Where("id = ?", roleID).Take(&r).Error; err == nil {
		perms = NewPermSet(r.Permissions.V)
	}
	s.mu.Lock()
	s.roleCache[roleID] = cachedRole{perms: perms, at: time.Now()}
	s.mu.Unlock()
	return perms
}

// InvalidateRoles clears the role cache.
func (s *Service) InvalidateRoles() {
	s.mu.Lock()
	s.roleCache = map[string]cachedRole{}
	s.mu.Unlock()
}

func (s *Service) logLogin(kind, subjectID, username, ip, ua string, ok bool, reason string) {
	_ = s.DB.Create(&model.LoginLog{SubjectKind: kind, SubjectID: subjectID, Username: username, IP: ip,
		UserAgent: trunc(ua, 255), Success: ok, Reason: reason, At: time.Now().UTC()}).Error
	if ok && s.OnLogin != nil {
		go s.OnLogin(kind, username, ip, ua)
	}
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// LoginAdmin authenticates an administrator and creates a session.
func (s *Service) LoginAdmin(c *gin.Context, in LoginInput) (*model.Admin, *model.Session, string, error) {
	if err := RequireJSON(c); err != nil {
		return nil, nil, "", err
	}
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	name := strings.ToLower(strings.TrimSpace(in.Username))
	if !s.allowLogin(ip, name) {
		s.logLogin(KindAdmin, "", name, ip, ua, false, "rate_limited")
		return nil, nil, "", httpx.RateLimited()
	}
	if err := s.checkCaptcha(c, KindAdmin, name, in); err != nil {
		return nil, nil, "", err
	}
	a, rehash, err := s.checkAdmin(c, name, in.Password)
	if err != nil {
		if a == nil {
			VerifyDummy(in.Password)
		}
		return nil, nil, "", ErrInvalidCredentials
	}
	return s.finishAdmin(c, a, name, in, rehash)
}

// LoginUser authenticates an end user and creates a session.
func (s *Service) LoginUser(c *gin.Context, in LoginInput) (*model.User, *model.Session, string, error) {
	if err := RequireJSON(c); err != nil {
		return nil, nil, "", err
	}
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	name := strings.ToLower(strings.TrimSpace(in.Username))
	if !s.allowLogin(ip, name) {
		s.logLogin(KindUser, "", name, ip, ua, false, "rate_limited")
		return nil, nil, "", httpx.RateLimited()
	}
	if err := s.checkCaptcha(c, KindUser, name, in); err != nil {
		return nil, nil, "", err
	}
	u, rehash, err := s.checkUser(c, name, in.Password)
	if err != nil {
		if u == nil {
			VerifyDummy(in.Password)
		}
		return nil, nil, "", ErrInvalidCredentials
	}
	return s.finishUser(c, u, name, in, rehash)
}

// Login (统一登录) signs in an administrator or a user from one form: an
// administrator whose name and password match comes first, then users. A
// failure is answered the same way whichever account kind was tried.
// admins / users say which kinds may sign in at this address.
func (s *Service) Login(c *gin.Context, in LoginInput, admins, users bool) (*model.Admin, *model.User, *model.Session, string, error) {
	if err := RequireJSON(c); err != nil {
		return nil, nil, nil, "", err
	}
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	name := strings.ToLower(strings.TrimSpace(in.Username))
	if !s.allowLogin(ip, name) {
		s.logLogin(KindUser, "", name, ip, ua, false, "rate_limited")
		return nil, nil, nil, "", httpx.RateLimited()
	}
	if err := s.checkCaptcha(c, KindUser, name, in); err != nil {
		return nil, nil, nil, "", err
	}
	known := false
	if admins {
		a, rehash, err := s.checkAdmin(c, name, in.Password)
		if err == nil {
			a, sess, tok, err := s.finishAdmin(c, a, name, in, rehash)
			return a, nil, sess, tok, err
		}
		known = a != nil
	}
	if users {
		u, rehash, err := s.checkUser(c, name, in.Password)
		if err == nil {
			u, sess, tok, err := s.finishUser(c, u, name, in, rehash)
			return nil, u, sess, tok, err
		}
		known = known || u != nil
	}
	if !known {
		VerifyDummy(in.Password) // the same work as a wrong password
	}
	return nil, nil, nil, "", ErrInvalidCredentials
}

// checkAdmin finds an administrator by name and checks the password. The
// admin is returned (with an error) when only the password was wrong.
func (s *Service) checkAdmin(c *gin.Context, name, password string) (*model.Admin, bool, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	var a model.Admin
	if err := s.DB.Where("lower(username) = ?", name).Take(&a).Error; err != nil {
		s.logLogin(KindAdmin, "", name, ip, ua, false, "unknown_user")
		return nil, false, ErrInvalidCredentials
	}
	rehash, err := VerifyPassword(a.PasswordHash, password)
	if err != nil {
		s.logLogin(KindAdmin, a.ID, name, ip, ua, false, "bad_password")
		return &a, false, ErrInvalidCredentials
	}
	return &a, rehash, nil
}

// checkUser finds a user by name or email and checks the password.
func (s *Service) checkUser(c *gin.Context, name, password string) (*model.User, bool, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	var u model.User
	if err := s.DB.Where("lower(username) = ? OR lower(email) = ?", name, name).Take(&u).Error; err != nil {
		s.logLogin(KindUser, "", name, ip, ua, false, "unknown_user")
		return nil, false, ErrInvalidCredentials
	}
	rehash, err := VerifyPassword(u.PasswordHash, password)
	if err != nil {
		s.logLogin(KindUser, u.ID, name, ip, ua, false, "bad_password")
		return &u, false, ErrInvalidCredentials
	}
	return &u, rehash, nil
}

// finishAdmin completes an administrator login after the password matched:
// account status, two-factor code, session.
func (s *Service) finishAdmin(c *gin.Context, a *model.Admin, name string, in LoginInput, rehash bool) (*model.Admin, *model.Session, string, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	if a.Status != model.StatusActive {
		s.logLogin(KindAdmin, a.ID, name, ip, ua, false, "disabled")
		return nil, nil, "", ErrAccountDisabled
	}
	if a.TOTPEnabled {
		switch {
		case in.TOTPCode != "":
			if !s.verifyTOTP(a.ID, a.TOTPSecret.Plain(), in.TOTPCode) {
				s.logLogin(KindAdmin, a.ID, name, ip, ua, false, "bad_totp")
				return nil, nil, "", ErrTOTPInvalid
			}
		case in.RecoveryCode != "":
			if !s.consumeRecoveryCode(a, in.RecoveryCode) {
				s.logLogin(KindAdmin, a.ID, name, ip, ua, false, "bad_recovery")
				return nil, nil, "", ErrTOTPInvalid
			}
		default:
			return nil, nil, "", ErrTOTPRequired
		}
	}
	if rehash {
		if h, err := HashPassword(in.Password); err == nil {
			s.DB.Model(a).Update("password_hash", h)
		}
	}
	now := time.Now().UTC()
	s.DB.Model(a).Updates(map[string]any{"last_login_at": now, "last_login_ip": ip})
	sess, tok, err := s.createSession(KindAdmin, a.ID, ip, ua, s.AdminTTL, a.TOTPEnabled)
	if err != nil {
		return nil, nil, "", err
	}
	s.logLogin(KindAdmin, a.ID, name, ip, ua, true, "")
	return a, sess, tok, nil
}

// finishUser completes a user login after the password matched.
func (s *Service) finishUser(c *gin.Context, u *model.User, name string, in LoginInput, rehash bool) (*model.User, *model.Session, string, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	if u.Status != model.StatusActive {
		// disabled or banned: answered like a wrong password
		s.logLogin(KindUser, u.ID, name, ip, ua, false, "inactive:"+trunc(u.Status, 32))
		return nil, nil, "", ErrInvalidCredentials
	}
	if rehash {
		if h, err := HashPassword(in.Password); err == nil {
			s.DB.Model(u).Update("password_hash", h)
		}
	}
	now := time.Now().UTC()
	s.DB.Model(u).Updates(map[string]any{"last_login_at": now})
	sess, tok, err := s.createSession(KindUser, u.ID, ip, ua, s.UserTTL, false)
	if err != nil {
		return nil, nil, "", err
	}
	s.logLogin(KindUser, u.ID, name, ip, ua, true, "")
	return u, sess, tok, nil
}

// CreateUserSession creates a session for an already-authenticated or newly
// registered user (e.g. invite registration), updating last_login_at and
// recording a login log entry.
func (s *Service) CreateUserSession(c *gin.Context, u *model.User, reason string) (*model.Session, string, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	if u.Status != model.StatusActive {
		s.logLogin(KindUser, u.ID, u.Username, ip, ua, false, "inactive:"+trunc(u.Status, 32))
		return nil, "", ErrInvalidCredentials
	}
	now := time.Now().UTC()
	s.DB.Model(u).Updates(map[string]any{"last_login_at": now})
	u.LastLoginAt = &now
	sess, tok, err := s.createSession(KindUser, u.ID, ip, ua, s.UserTTL, false)
	if err != nil {
		return nil, "", err
	}
	s.logLogin(KindUser, u.ID, u.Username, ip, ua, true, reason)
	return sess, tok, nil
}

// LoginUserTelegram signs in the user bound to a Telegram account whose
// identity the caller has verified (Telegram Mini App launch data). Inactive
// users are refused like a wrong password.
func (s *Service) LoginUserTelegram(c *gin.Context, u *model.User) (*model.Session, string, error) {
	ip, ua := c.ClientIP(), c.Request.UserAgent()
	if u.Status != model.StatusActive {
		s.logLogin(KindUser, u.ID, u.Username, ip, ua, false, "telegram:inactive:"+trunc(u.Status, 32))
		return nil, "", ErrInvalidCredentials
	}
	s.DB.Model(u).Updates(map[string]any{"last_login_at": time.Now().UTC()})
	sess, tok, err := s.createSession(KindUser, u.ID, ip, ua, s.UserTTL, false)
	if err != nil {
		return nil, "", err
	}
	s.logLogin(KindUser, u.ID, u.Username, ip, ua, true, "telegram")
	return sess, tok, nil
}

func (s *Service) createSession(kind, subject, ip, ua string, ttl time.Duration, mfa bool) (*model.Session, string, error) {
	tok := RandomToken(32)
	now := time.Now().UTC()
	sess := &model.Session{
		SubjectKind: kind, SubjectID: subject, TokenHash: HashToken(tok), CSRFToken: RandomToken(24),
		IP: ip, UserAgent: trunc(ua, 255), ExpiresAt: now.Add(ttl), LastSeenAt: now, MFAVerified: mfa,
	}
	if err := s.DB.Create(sess).Error; err != nil {
		return nil, "", err
	}
	return sess, tok, nil
}

// SetSessionCookie writes the session cookie.
func (s *Service) SetSessionCookie(c *gin.Context, name, tok string, ttl time.Duration) {
	c.SetSameSite(2) // http.SameSiteLaxMode
	c.SetCookie(name, tok, int(ttl.Seconds()), "/", "", s.SecureCookies(c), true)
}

// ClearSessionCookie removes the session cookie.
func (s *Service) ClearSessionCookie(c *gin.Context, name string) {
	c.SetSameSite(2)
	c.SetCookie(name, "", -1, "/", "", s.SecureCookies(c), true)
}

// Logout deletes the current session.
func (s *Service) Logout(sessionID string) error {
	return s.DB.Where("id = ?", sessionID).Delete(&model.Session{}).Error
}

// lookupSession validates a cookie token.
func (s *Service) lookupSession(kind, tok string) (*model.Session, error) {
	var sess model.Session
	if err := s.DB.Where("token_hash = ? AND subject_kind = ?", HashToken(tok), kind).Take(&sess).Error; err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if now.After(sess.ExpiresAt) {
		s.DB.Delete(&sess)
		return nil, errors.New("session expired")
	}
	if now.Sub(sess.LastSeenAt) > time.Minute {
		// sliding expiration, throttled to one write per minute
		ttl := s.UserTTL
		if kind == KindAdmin {
			ttl = s.AdminTTL
		}
		s.DB.Model(&sess).Updates(map[string]any{"last_seen_at": now, "expires_at": now.Add(ttl)})
	}
	return &sess, nil
}

// ---------------------------------------------------------------------------
// TOTP
// ---------------------------------------------------------------------------

// NewTOTP generates a TOTP key for an account.
func (s *Service) NewTOTP(account string) (*otp.Key, error) {
	return totp.Generate(totp.GenerateOpts{Issuer: s.Issuer(), AccountName: account})
}

func (s *Service) verifyTOTP(subject, sec, code string) bool {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if sec == "" || len(code) != 6 {
		return false
	}
	now := time.Now().UTC()
	ok, err := totp.ValidateCustom(code, sec, now, totp.ValidateOpts{Period: 30, Skew: 1, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil || !ok {
		return false
	}
	// replay protection: a code is valid for at most 90s (skew window); reject
	// any reuse of the same code by the same subject inside that window.
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.lastTOTP[subject+":"+code]; ok && now.Unix()-last < 90 {
		return false
	}
	for k, at := range s.lastTOTP {
		if now.Unix()-at >= 90 {
			delete(s.lastTOTP, k)
		}
	}
	s.lastTOTP[subject+":"+code] = now.Unix()
	return true
}

// VerifyTOTPCode verifies a code against a plaintext secret (used during enrolment).
func (s *Service) VerifyTOTPCode(subject, sec, code string) bool {
	return s.verifyTOTP(subject, sec, code)
}

// NewRecoveryCodes returns plaintext codes and their hashes.
func NewRecoveryCodes(n int) (plain []string, hashes []string) {
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	for i := 0; i < n; i++ {
		raw := []byte(RandomToken(8))
		code := strings.ToLower(enc.EncodeToString(raw))[:12]
		code = code[:4] + "-" + code[4:8] + "-" + code[8:12]
		plain = append(plain, code)
		hashes = append(hashes, hashRecovery(code))
	}
	return
}

func hashRecovery(code string) string {
	c := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	h := sha256.Sum256([]byte("mahiru-recovery:" + c))
	return hex.EncodeToString(h[:])
}

// consumeRecoveryCode removes a matching recovery code and reports whether
// there was one. The removal is a conditional UPDATE on the value just read,
// so two logins racing with the same code cannot both succeed.
func (s *Service) consumeRecoveryCode(a *model.Admin, code string) bool {
	h := hashRecovery(code)
	for attempt := 0; attempt < 5; attempt++ {
		var raw sql.NullString
		if err := s.DB.Model(&model.Admin{}).Select("recovery_codes").Where("id = ?", a.ID).Row().Scan(&raw); err != nil {
			slog.Warn("reading recovery codes failed", "admin_id", a.ID, "err", err)
			return false
		}
		if !raw.Valid {
			return false
		}
		var cur model.JSON[[]string]
		if err := cur.Scan(raw.String); err != nil {
			slog.Warn("recovery codes unreadable", "admin_id", a.ID, "err", err)
			return false
		}
		idx := -1
		for i, c := range cur.V {
			if ConstantEqual(c, h) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return false
		}
		rest := append(cur.V[:idx:idx], cur.V[idx+1:]...)
		res := s.DB.Model(&model.Admin{}).Where("id = ? AND recovery_codes = ?", a.ID, raw.String).
			Update("recovery_codes", model.J(rest))
		if res.Error != nil {
			slog.Warn("consuming a recovery code failed", "admin_id", a.ID, "err", res.Error)
			return false
		}
		if res.RowsAffected == 1 {
			a.RecoveryCodes = model.J(rest)
			return true
		}
		// the codes changed in between (another login): read them again
	}
	return false
}

// ---------------------------------------------------------------------------
// Middleware
// ---------------------------------------------------------------------------

func isSafeMethod(m string) bool { return m == "GET" || m == "HEAD" || m == "OPTIONS" }

// RequireAdmin authenticates administrators via session cookie or API token.
func (s *Service) RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
			p, err := s.authAPIToken(c, strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
			if err != nil {
				httpx.Fail(c, err)
				return
			}
			c.Set(principalKey, p)
			c.Request = c.Request.WithContext(WithPrincipal(c.Request.Context(), p))
			c.Next()
			return
		}
		tok, err := c.Cookie(AdminCookie)
		if err != nil || tok == "" {
			httpx.Fail(c, httpx.Unauthenticated("login required"))
			return
		}
		sess, err := s.lookupSession(KindAdmin, tok)
		if err != nil {
			s.ClearSessionCookie(c, AdminCookie)
			httpx.Fail(c, httpx.Unauthenticated("session expired"))
			return
		}
		var a model.Admin
		if err := s.DB.Where("id = ?", sess.SubjectID).Take(&a).Error; err != nil || a.Status != model.StatusActive {
			httpx.Fail(c, httpx.Unauthenticated("account unavailable"))
			return
		}
		if !isSafeMethod(c.Request.Method) {
			if err := s.checkCSRF(c, sess); err != nil {
				httpx.Fail(c, err)
				return
			}
		}
		p := &Principal{Kind: KindAdmin, ID: a.ID, Name: a.Username, RoleID: a.RoleID, Perms: s.RolePerms(a.RoleID),
			SessionID: sess.ID, CSRF: sess.CSRFToken, IP: c.ClientIP()}
		c.Set(principalKey, p)
		c.Request = c.Request.WithContext(WithPrincipal(c.Request.Context(), p))
		c.Next()
	}
}

// RequireUser authenticates end users via session cookie.
func (s *Service) RequireUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		tok, err := c.Cookie(UserCookie)
		if err != nil || tok == "" {
			httpx.Fail(c, httpx.Unauthenticated("login required"))
			return
		}
		sess, err := s.lookupSession(KindUser, tok)
		if err != nil {
			s.ClearSessionCookie(c, UserCookie)
			httpx.Fail(c, httpx.Unauthenticated("session expired"))
			return
		}
		var u model.User
		if err := s.DB.Where("id = ?", sess.SubjectID).Take(&u).Error; err != nil || u.Status != model.StatusActive {
			httpx.Fail(c, httpx.Unauthenticated("account unavailable"))
			return
		}
		if !isSafeMethod(c.Request.Method) {
			if err := s.checkCSRF(c, sess); err != nil {
				httpx.Fail(c, err)
				return
			}
		}
		p := &Principal{Kind: KindUser, ID: u.ID, Name: u.Username, Perms: PermSet{}, SessionID: sess.ID, CSRF: sess.CSRFToken, IP: c.ClientIP()}
		c.Set(principalKey, p)
		c.Request = c.Request.WithContext(WithPrincipal(c.Request.Context(), p))
		c.Next()
	}
}

func (s *Service) checkCSRF(c *gin.Context, sess *model.Session) error {
	if o := c.GetHeader("Origin"); o != "" && !s.AllowedOrigin(c, o) {
		return &httpx.Error{Status: 403, Code: "csrf_failed", Message: "cross-origin request rejected"}
	}
	if site := c.GetHeader("Sec-Fetch-Site"); site == "cross-site" {
		return &httpx.Error{Status: 403, Code: "csrf_failed", Message: "cross-site request rejected"}
	}
	if !ConstantEqual(c.GetHeader("X-CSRF-Token"), sess.CSRFToken) {
		return &httpx.Error{Status: 403, Code: "csrf_failed", Message: "missing or invalid CSRF token"}
	}
	return nil
}

// Perm requires a permission.
func Perm(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := FromGin(c)
		if p == nil || !p.Has(perm) {
			httpx.Fail(c, httpx.Forbidden("missing permission "+perm))
			return
		}
		c.Next()
	}
}

// APITokenPrefix prefixes issued API tokens.
const APITokenPrefix = "mht_"

func (s *Service) authAPIToken(c *gin.Context, tok string) (*Principal, error) {
	if !strings.HasPrefix(tok, APITokenPrefix) {
		return nil, httpx.Unauthenticated("invalid token")
	}
	var t model.APIToken
	if err := s.DB.Where("token_hash = ?", HashToken(tok)).Take(&t).Error; err != nil {
		return nil, httpx.Unauthenticated("invalid token")
	}
	now := time.Now().UTC()
	if t.RevokedAt != nil || (t.ExpiresAt != nil && now.After(*t.ExpiresAt)) {
		return nil, httpx.Unauthenticated("token expired or revoked")
	}
	ip := c.ClientIP()
	if len(t.AllowedCIDRs.V) > 0 && !ipInCIDRs(ip, t.AllowedCIDRs.V) {
		return nil, httpx.Forbidden("source address not allowed for this token")
	}
	var allowed bool
	if t.RatePerMin > 0 {
		allowed = s.apiLimiter.Custom("tok:"+t.ID, t.RatePerMin)
	} else {
		allowed = s.apiLimiter.Allow("tokglobal:" + t.ID)
	}
	if !allowed {
		return nil, httpx.RateLimited()
	}
	var a model.Admin
	if err := s.DB.Where("id = ?", t.AdminID).Take(&a).Error; err != nil || a.Status != model.StatusActive {
		return nil, httpx.Unauthenticated("token owner unavailable")
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) > 30*time.Second {
		s.DB.Model(&t).Updates(map[string]any{"last_used_at": now, "last_used_ip": ip, "use_count": gorm.Expr("use_count + 1")})
	}
	perms := s.RolePerms(a.RoleID).Intersect(t.Scopes.V)
	return &Principal{Kind: KindAPIToken, ID: a.ID, Name: a.Username + "/" + t.Name, RoleID: a.RoleID,
		Perms: perms, TokenID: t.ID, IP: ip}, nil
}

func ipInCIDRs(ip string, cidrs []string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(strings.TrimSpace(c)); err == nil && p.Contains(addr) {
			return true
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(c)); err == nil && a == addr {
			return true
		}
	}
	return false
}

// IssueAPIToken creates a token and returns the plaintext once.
func (s *Service) IssueAPIToken(t *model.APIToken) (string, error) {
	return IssueAPITokenTx(s.DB, t)
}

// IssueAPITokenTx creates a token with db (for use inside a transaction)
// and returns the plaintext once.
func IssueAPITokenTx(db *gorm.DB, t *model.APIToken) (string, error) {
	plain := APITokenPrefix + RandomToken(32)
	t.TokenHash = HashToken(plain)
	t.Prefix = plain[:12]
	if err := db.Create(t).Error; err != nil {
		return "", err
	}
	return plain, nil
}

// EncryptOrEmpty is a helper for TOTP secrets.
func EncryptOrEmpty(v string) secret.String { return secret.String(v) }

// SetPrincipal stores p on the request (used by internal callers and tests).
func SetPrincipal(c *gin.Context, p *Principal) {
	c.Set(principalKey, p)
	c.Request = c.Request.WithContext(WithPrincipal(c.Request.Context(), p))
}
