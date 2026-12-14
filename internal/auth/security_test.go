package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func jsonCtx(contentType string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	if contentType != "" {
		c.Request.Header.Set("Content-Type", contentType)
	}
	return c
}

// Only active users sign in and use the user center; disabled and banned
// ones get the wrong-password answer.
func TestInactiveUserRefused(t *testing.T) {
	db := openTestDB(t)
	h, _ := HashPassword("user-pass-123")
	for _, st := range []string{model.StatusActive, model.StatusDisabled, model.StatusBanned} {
		if err := db.Create(&model.User{Username: "u-" + st, PasswordHash: h, Status: st, RatioNum: 1, RatioDen: 1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(db, time.Hour, time.Hour)
	for _, st := range []string{model.StatusDisabled, model.StatusBanned} {
		if _, _, _, err := s.LoginUser(jsonCtx("application/json"), LoginInput{Username: "u-" + st, Password: "user-pass-123"}); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s user login: %v, want the wrong-password answer", st, err)
		}
		if _, _, _, _, err := s.Login(jsonCtx("application/json"), LoginInput{Username: "u-" + st, Password: "user-pass-123"}, true, true); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s shared login: %v, want the wrong-password answer", st, err)
		}
	}
	u, _, tok, err := s.LoginUser(jsonCtx("application/json"), LoginInput{Username: "u-active", Password: "user-pass-123"})
	if err != nil {
		t.Fatalf("active user: %v", err)
	}

	e := gin.New()
	e.GET("/me", s.RequireUser(), func(c *gin.Context) { c.String(200, "ok") })
	get := func() int {
		r := httptest.NewRequest("GET", "/me", nil)
		r.AddCookie(&http.Cookie{Name: UserCookie, Value: tok})
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	if get() != 200 {
		t.Fatal("active user session refused")
	}
	// disabled after signing in: the session stops working
	if err := db.Model(&model.User{}).Where("id = ?", u.ID).Update("status", model.StatusDisabled).Error; err != nil {
		t.Fatal(err)
	}
	if get() != 401 {
		t.Fatal("a disabled user's session must not reach the user center")
	}
}

// Login bodies must be declared as JSON, so a cross-site form cannot sign a
// visitor in (login CSRF).
func TestLoginRequiresJSON(t *testing.T) {
	db := openTestDB(t)
	h, _ := HashPassword("user-pass-123")
	db.Create(&model.User{Username: "ann", PasswordHash: h, Status: model.StatusActive, RatioNum: 1, RatioDen: 1})
	s := NewService(db, time.Hour, time.Hour)
	in := LoginInput{Username: "ann", Password: "user-pass-123"}
	for _, ct := range []string{"", "text/plain", "text/plain; charset=utf-8", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
		var he *httpx.Error
		_, _, _, _, err := s.Login(jsonCtx(ct), in, true, true)
		if !errors.As(err, &he) || he.Status != 415 {
			t.Errorf("shared login with %q: %v, want 415", ct, err)
		}
		if _, _, _, err := s.LoginUser(jsonCtx(ct), in); !errors.Is(err, ErrNotJSON) {
			t.Errorf("user login with %q: %v", ct, err)
		}
		if _, _, _, err := s.LoginAdmin(jsonCtx(ct), in); !errors.Is(err, ErrNotJSON) {
			t.Errorf("admin login with %q: %v", ct, err)
		}
	}
	if _, _, _, err := s.LoginUser(jsonCtx("application/json; charset=utf-8"), in); err != nil {
		t.Fatalf("JSON login: %v", err)
	}
}

// One name gets one bucket of attempts, whichever login endpoint is used.
func TestLoginLimiterShared(t *testing.T) {
	s := NewService(openTestDB(t), time.Hour, time.Hour)
	// a failing captcha keeps every attempt cheap; the limiter runs first
	captchaErr := errors.New("no")
	s.Captcha = func(context.Context, string, string) error { return captchaErr }
	in := LoginInput{Username: "Target"}
	limited := func(err error) bool {
		var he *httpx.Error
		return errors.As(err, &he) && he.Status == 429
	}
	attempts := []func() error{
		func() error { _, _, _, err := s.LoginAdmin(jsonCtx("application/json"), in); return err },
		func() error { _, _, _, err := s.LoginUser(jsonCtx("application/json"), in); return err },
		func() error { _, _, _, _, err := s.Login(jsonCtx("application/json"), in, true, true); return err },
	}
	n := 0
	for ; n < 50; n++ {
		if limited(attempts[n%3]()) {
			break
		}
	}
	if n == 0 || n > 6 {
		t.Fatalf("rate limited after %d attempts across the three endpoints, want the per-name burst (5)", n)
	}
	for i, a := range attempts {
		if !limited(a()) {
			t.Errorf("endpoint %d still allows the exhausted name", i)
		}
	}
}

// A recovery code works once, also when two logins race with it.
func TestRecoveryCodeSingleUse(t *testing.T) {
	db := openTestDB(t)
	plain, hashes := NewRecoveryCodes(3)
	a := &model.Admin{Username: "root", Status: model.StatusActive, TOTPEnabled: true, RecoveryCodes: model.J(hashes)}
	if err := db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(db, time.Hour, time.Hour)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var cp model.Admin
			if err := db.Where("id = ?", a.ID).Take(&cp).Error; err != nil {
				t.Error(err)
				return
			}
			if s.consumeRecoveryCode(&cp, plain[0]) {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("the same recovery code worked %d times", ok)
	}
	var cur model.Admin
	db.Where("id = ?", a.ID).Take(&cur)
	if len(cur.RecoveryCodes.V) != 2 {
		t.Fatalf("%d codes left, want 2", len(cur.RecoveryCodes.V))
	}
	if s.consumeRecoveryCode(&cur, plain[0]) {
		t.Fatal("a used recovery code worked again")
	}
	if !s.consumeRecoveryCode(&cur, plain[1]) || !s.consumeRecoveryCode(&cur, plain[2]) {
		t.Fatal("the other codes must still work")
	}
	if s.consumeRecoveryCode(&cur, "zzzz-zzzz-zzzz") {
		t.Fatal("an unknown code worked")
	}
}

func TestAPITokenHighRateLimitNotCappedAt600(t *testing.T) {
	db := openTestDB(t)
	role := model.Role{Name: "super_admin", Permissions: model.J([]string{"*"})}
	if err := db.Create(&role).Error; err != nil {
		t.Fatal(err)
	}
	adm := model.Admin{Username: "root", RoleID: role.ID, Status: model.StatusActive}
	if err := db.Create(&adm).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(db, time.Hour, time.Hour)
	tok := &model.APIToken{Name: "fast", AdminID: adm.ID, Scopes: model.J([]string{"servers:read"}), RatePerMin: 1200}
	plain, err := s.IssueAPIToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	e := gin.New()
	e.GET("/ping", s.RequireAdmin(), func(c *gin.Context) { c.Status(200) })

	for i := 0; i < 800; i++ {
		r := httptest.NewRequest(http.MethodGet, "/ping", nil)
		r.Header.Set("Authorization", "Bearer "+plain)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("request %d failed with %d despite RatePerMin=1200", i, w.Code)
		}
	}
}
