package admin

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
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
