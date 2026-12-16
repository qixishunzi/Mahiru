package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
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

func status(err error) int {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he.Status
	}
	if err != nil {
		return 500
	}
	return 200
}

func TestCheckScopes(t *testing.T) {
	p := &auth.Principal{Kind: auth.KindAdmin, ID: "adm_1", Perms: auth.NewPermSet([]string{"users:write", "servers:read"})}
	for _, c := range []struct {
		scopes []string
		want   int
	}{
		{[]string{"users:read"}, 200},  // write covers read
		{[]string{"users:write"}, 200}, // held
		{[]string{"servers:read"}, 200},
		{[]string{"servers:write"}, 403}, // not held
		{[]string{"users:*"}, 403},       // more than held
		{[]string{""}, 400},              // must not panic
		{[]string{"x"}, 400},
		{[]string{"users:reawrite"}, 400},
		{[]string{"*"}, 400},
		{nil, 400},
	} {
		if got := status(checkScopes(p, c.scopes)); got != c.want {
			t.Errorf("%q: got %d, want %d", c.scopes, got, c.want)
		}
	}
}

// Rotating or revoking an API token: only its owner or a super
// administrator's session, and never into scopes the caller lacks.
func TestTokenRotateRevokeOwnership(t *testing.T) {
	db := testDB(t)
	super := model.Role{Name: "super_admin", Permissions: model.J([]string{"*"})}
	ops := model.Role{Name: "ops", Permissions: model.J([]string{"api_tokens:write", "servers:write"})}
	for _, r := range []*model.Role{&super, &ops} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	root := model.Admin{Username: "root", RoleID: super.ID, Status: model.StatusActive}
	bob := model.Admin{Username: "bob", RoleID: ops.ID, Status: model.StatusActive}
	for _, a := range []*model.Admin{&root, &bob} {
		if err := db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := auth.NewService(db, 0, 0)
	m := &module{d: &deps.Deps{DB: db, Auth: svc}}
	issue := func(owner string, scopes ...string) string {
		tk := &model.APIToken{Name: "t", AdminID: owner, Scopes: model.J(scopes)}
		if _, err := svc.IssueAPIToken(tk); err != nil {
			t.Fatal(err)
		}
		return tk.ID
	}
	call := func(fn func(*gin.Context) error, p *auth.Principal, id string) (int, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/api/v1/admin/api-tokens/"+id+"/rotate", nil)
		c.Params = gin.Params{{Key: "id", Value: id}}
		auth.SetPrincipal(c, p)
		err := fn(c)
		if err == nil {
			return w.Code, w
		}
		return status(err), w
	}
	bobSession := &auth.Principal{Kind: auth.KindAdmin, ID: bob.ID, Perms: auth.NewPermSet(ops.Permissions.V), SessionID: "ses_b"}
	rootSession := &auth.Principal{Kind: auth.KindAdmin, ID: root.ID, Perms: auth.NewPermSet([]string{"*"}), SessionID: "ses_r"}
	rootToken := &auth.Principal{Kind: auth.KindAPIToken, ID: root.ID, TokenID: "tok_r",
		Perms: auth.NewPermSet([]string{"*"}).Intersect([]string{"api_tokens:write", "servers:write"})}
	bobToken := &auth.Principal{Kind: auth.KindAPIToken, ID: bob.ID, TokenID: "tok_b",
		Perms: auth.NewPermSet(ops.Permissions.V).Intersect([]string{"api_tokens:write"})}

	rootTok := issue(root.ID, "servers:write")
	if code, _ := call(m.rotateToken, bobSession, rootTok); code != 403 {
		t.Fatalf("another administrator's token rotated: %d", code)
	}
	if code, _ := call(m.revokeToken, bobSession, rootTok); code != 403 {
		t.Fatalf("another administrator's token revoked: %d", code)
	}
	var cnt int64
	db.Model(&model.APIToken{}).Where("admin_id = ?", root.ID).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("a refused rotation must not mint a token (%d tokens)", cnt)
	}

	// own token, but scopes the calling API token does not carry
	bobTok := issue(bob.ID, "servers:write")
	if code, _ := call(m.rotateToken, bobToken, bobTok); code != 403 {
		t.Fatalf("a token rotated into scopes the caller lacks: %d", code)
	}
	// own token, scopes held: fine
	if code, w := call(m.rotateToken, bobSession, bobTok); code != 201 {
		t.Fatalf("owner rotation: %d %s", code, w.Body.String())
	}
	var old model.APIToken
	db.Where("id = ?", bobTok).Take(&old)
	if old.RevokedAt == nil {
		t.Fatal("the rotated token must be revoked")
	}
	if code, _ := call(m.rotateToken, bobSession, bobTok); code != 400 {
		t.Fatalf("a revoked token rotated again: %d", code)
	}

	// a super administrator through an API token is only its scopes
	bobTok2 := issue(bob.ID, "servers:write")
	if code, _ := call(m.rotateToken, rootToken, bobTok2); code != 403 {
		t.Fatalf("super admin via API token rotated someone else's token: %d", code)
	}
	if code, w := call(m.rotateToken, rootSession, bobTok2); code != 201 {
		t.Fatalf("super admin session rotation: %d %s", code, w.Body.String())
	}
	bobTok3 := issue(bob.ID, "servers:write")
	if code, _ := call(m.revokeToken, rootSession, bobTok3); code != 204 && code != 200 {
		t.Fatalf("super admin session revoke: %d", code)
	}
	if err := canManageToken(bobToken, &model.APIToken{AdminID: bob.ID}); err != nil {
		t.Fatalf("own token: %v", err)
	}
}

// Deleting an administrator follows the same rank rule as editing.
func TestCheckOutranks(t *testing.T) {
	db := testDB(t)
	super := model.Role{Name: "super_admin", Permissions: model.J([]string{"*"})}
	if err := db.Create(&super).Error; err != nil {
		t.Fatal(err)
	}
	target := &model.Admin{Username: "root", RoleID: super.ID}
	scoped := &auth.Principal{Kind: auth.KindAPIToken, ID: "adm_x", TokenID: "tok_x", Perms: auth.NewPermSet([]string{"admins:write"})}
	if status(checkOutranks(db, scoped, target)) != 403 {
		t.Fatal("an admins:write token must not act on a super administrator")
	}
	if err := checkOutranks(db, &auth.Principal{Perms: auth.NewPermSet([]string{"*"})}, target); err != nil {
		t.Fatalf("super administrator: %v", err)
	}
}

func TestSessionOnlyAuthEndpointsAndAPITokenEscalationGuards(t *testing.T) {
	db := testDB(t)
	super := model.Role{Name: "super_admin", Permissions: model.J([]string{"*"})}
	observer := model.Role{Name: "observer", Permissions: model.J([]string{"servers:read"})}
	for _, r := range []*model.Role{&super, &observer} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	pwHash, _ := auth.HashPassword("Admin-Pass-123")
	root := model.Admin{Username: "root", PasswordHash: pwHash, RoleID: super.ID, Status: model.StatusActive}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	svc := auth.NewService(db, time.Hour, time.Hour)
	r := gin.New()
	pub := r.Group("/api/v1")
	adm := pub.Group("/admin", svc.RequireAdmin())
	Register(&deps.Deps{DB: db, Auth: svc, Bus: events.New(), Public: pub, Admin: adm})

	// Mint a restricted API token (no mcp:write, rate_per_min=30, allowed_cidrs=10.0.0.0/8, expires in 1h).
	exp := time.Now().UTC().Add(time.Hour)
	callerTok := &model.APIToken{
		Name:         "restricted",
		AdminID:      root.ID,
		Scopes:       model.J([]string{"api_tokens:write", "api_tokens:read", "servers:read", "admins:write", "admins:read"}),
		ExpiresAt:    &exp,
		AllowedCIDRs: model.J([]string{"10.0.0.0/8"}),
		RatePerMin:   30,
	}
	plain, err := svc.IssueAPIToken(callerTok)
	if err != nil {
		t.Fatal(err)
	}

	doTok := func(method, path string, body any) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.RemoteAddr = "10.1.2.3:12345"
		req.Header.Set("Authorization", "Bearer "+plain)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. GET /me works for API tokens, while all session-only endpoints reject API tokens with 403.
	if w := doTok(http.MethodGet, "/api/v1/admin/auth/me", nil); w.Code != 200 {
		t.Fatalf("GET /me with API token: %d %s", w.Code, w.Body.String())
	}
	for _, ep := range []struct{ m, p string }{
		{http.MethodPost, "/api/v1/admin/auth/logout"},
		{http.MethodPost, "/api/v1/admin/auth/password"},
		{http.MethodPost, "/api/v1/admin/auth/totp/setup"},
		{http.MethodPost, "/api/v1/admin/auth/totp/enable"},
		{http.MethodPost, "/api/v1/admin/auth/totp/disable"},
		{http.MethodGet, "/api/v1/admin/auth/sessions"},
		{http.MethodDelete, "/api/v1/admin/auth/sessions/ses_123"},
	} {
		if w := doTok(ep.m, ep.p, map[string]any{}); w.Code != 403 {
			t.Errorf("%s %s with API token: got %d, want 403 (%s)", ep.m, ep.p, w.Code, w.Body.String())
		}
	}

	// 2. An API token cannot modify itself.
	if w := doTok(http.MethodPatch, "/api/v1/admin/api-tokens/"+callerTok.ID, map[string]any{"name": "hacked"}); w.Code != 403 {
		t.Fatalf("API token modified itself: %d %s", w.Code, w.Body.String())
	}

	// 3. Cannot create an MCP token without mcp:write permission.
	if w := doTok(http.MethodPost, "/api/v1/admin/api-tokens", map[string]any{
		"name":          "mcp-attempt",
		"scopes":        []string{"servers:read"},
		"mcp":           true,
		"rate_per_min":  10,
		"allowed_cidrs": []string{"10.1.0.0/16"},
		"expires_at":    exp.Add(-10 * time.Minute),
	}); w.Code != 403 {
		t.Fatalf("created MCP token without mcp:write: %d %s", w.Code, w.Body.String())
	}

	// 4. Cannot create a token with looser rate_per_min, expires_at, or allowed_cidrs than caller token.
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"higher rate", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 100, "allowed_cidrs": []string{"10.1.0.0/16"}, "expires_at": exp.Add(-time.Minute)}},
		{"unlimited rate", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 0, "allowed_cidrs": []string{"10.1.0.0/16"}, "expires_at": exp.Add(-time.Minute)}},
		{"later expiry", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 10, "allowed_cidrs": []string{"10.1.0.0/16"}, "expires_at": exp.Add(time.Hour)}},
		{"no expiry", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 10, "allowed_cidrs": []string{"10.1.0.0/16"}}},
		{"wider cidr", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 10, "allowed_cidrs": []string{"0.0.0.0/0"}, "expires_at": exp.Add(-time.Minute)}},
		{"empty cidr", map[string]any{"name": "x", "scopes": []string{"servers:read"}, "rate_per_min": 10, "expires_at": exp.Add(-time.Minute)}},
	} {
		if w := doTok(http.MethodPost, "/api/v1/admin/api-tokens", tc.body); w.Code != 403 {
			t.Errorf("%s: got %d, want 403 (%s)", tc.name, w.Code, w.Body.String())
		}
	}

	// Valid narrower child token succeeds.
	if w := doTok(http.MethodPost, "/api/v1/admin/api-tokens", map[string]any{
		"name":          "child",
		"scopes":        []string{"servers:read"},
		"rate_per_min":  15,
		"allowed_cidrs": []string{"10.1.2.0/24"},
		"expires_at":    exp.Add(-5 * time.Minute),
	}); w.Code != 201 {
		t.Fatalf("narrower child token refused: %d %s", w.Code, w.Body.String())
	}

	// 5. Admins CRUD exposes role_id (can create an admin with observer role, and cannot change own role_id).
	wCreate := doTok(http.MethodPost, "/api/v1/admin/admins", map[string]any{
		"username": "obs_admin",
		"role_id":  observer.ID,
	})
	if wCreate.Code != 201 {
		t.Fatalf("create admin with role_id: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var createdAdmin model.Admin
	db.Where("username = ?", "obs_admin").Take(&createdAdmin)
	if createdAdmin.RoleID != observer.ID {
		t.Fatalf("admin role_id = %q, want %q", createdAdmin.RoleID, observer.ID)
	}
	superPlain, err := svc.IssueAPIToken(&model.APIToken{
		Name:    "super-tok",
		AdminID: root.ID,
		Scopes:  model.J([]string{"*"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := json.Marshal(map[string]any{"role_id": observer.ID})
	reqSelf := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/admins/"+root.ID, bytes.NewReader(rawBody))
	reqSelf.Header.Set("Authorization", "Bearer "+superPlain)
	reqSelf.Header.Set("Content-Type", "application/json")
	wSelf := httptest.NewRecorder()
	r.ServeHTTP(wSelf, reqSelf)
	if wSelf.Code != 400 {
		t.Fatalf("admin allowed to change own role_id: %d %s", wSelf.Code, wSelf.Body.String())
	}
}

func TestSharedLoginReturnsTrafficMonitor(t *testing.T) {
	db := testDB(t)
	pwHash, err := auth.HashPassword("User-Pass-123")
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "alice", PasswordHash: pwHash, Status: model.StatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "jp-mon", Status: model.ServerOnline, TrafficMonitor: true}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{ServerID: srv.ID, Name: "ib1", Tag: "ib1", Protocol: "trojan", Port: 443, Enabled: true}
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	nod := model.Node{Name: "n1", ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true}
	if err := db.Create(&nod).Error; err != nil {
		t.Fatal(err)
	}
	ent := model.UserEntitlement{
		UserID:    u.ID,
		PlanID:    "pln_mon",
		Status:    model.EntActive,
		Unlimited: true,
		StartsAt:  time.Now().UTC().Add(-time.Hour),
		Snapshot:  model.J(model.PlanSnapshot{Name: "Mon", NodeIDs: []string{nod.ID}}),
	}
	if err := db.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	st := settings.New(db)
	site := st.Site()
	site.MonitorNotice = true
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}

	svc := auth.NewService(db, time.Hour, time.Hour)
	r := gin.New()
	pub := r.Group("/api/v1")
	adm := pub.Group("/admin", svc.RequireAdmin())
	Register(&deps.Deps{DB: db, Auth: svc, Settings: st, Bus: events.New(), Public: pub, Admin: adm})

	login := func() (int, map[string]any) {
		body, _ := json.Marshal(map[string]string{"username": "alice", "password": "User-Pass-123"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out struct {
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Data
	}

	code, data := login()
	if code != http.StatusOK {
		t.Fatalf("sharedLogin: %d %v", code, data)
	}
	if data["kind"] != "user" {
		t.Fatalf("kind = %v, want user", data["kind"])
	}
	if mon, ok := data["traffic_monitor"].(bool); !ok || !mon {
		t.Fatalf("expected traffic_monitor=true on sharedLogin, got %v", data["traffic_monitor"])
	}

	site.MonitorNotice = false
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}
	code, data = login()
	if code != http.StatusOK {
		t.Fatalf("sharedLogin notice off: %d %v", code, data)
	}
	if mon, ok := data["traffic_monitor"].(bool); !ok || mon {
		t.Fatalf("expected traffic_monitor=false when MonitorNotice off, got %v", data["traffic_monitor"])
	}
}
