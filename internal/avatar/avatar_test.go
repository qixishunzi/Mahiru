package avatar_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/avatar"
	"mahiru/internal/branding"
	"mahiru/internal/database"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

func TestAvatarUploadServeFallbackAndReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	adm := model.Admin{Username: "root", Status: model.StatusActive}
	if err := db.Create(&adm).Error; err != nil {
		t.Fatal(err)
	}
	linkedUser := model.User{Username: "root", Status: model.StatusActive, AdminID: &adm.ID, RatioNum: 1, RatioDen: 1}
	if err := db.Create(&linkedUser).Error; err != nil {
		t.Fatal(err)
	}
	normalUser := model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	if err := db.Create(&normalUser).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	adminGroup := r.Group("/admin", func(c *gin.Context) {
		p := &auth.Principal{Kind: auth.KindAdmin, ID: adm.ID, Name: adm.Username, Perms: auth.NewPermSet([]string{"*"})}
		c.Set("mahiru.principal", p)
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	adminGroup.GET("/auth/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Serve(c, db, auth.KindAdmin, adm.ID)
	}))
	adminGroup.POST("/auth/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Upload(c, db, auth.KindAdmin, adm.ID)
	}))
	adminGroup.DELETE("/auth/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Reset(c, db, auth.KindAdmin, adm.ID)
	}))
	adminGroup.GET("/avatars/:kind/:id", httpx.Handler(func(c *gin.Context) error {
		return avatar.ServeAdminView(c, db)
	}))

	userGroup := r.Group("/user", func(c *gin.Context) {
		p := &auth.Principal{Kind: auth.KindUser, ID: normalUser.ID, Name: normalUser.Username}
		c.Set("mahiru.principal", p)
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	userGroup.GET("/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Serve(c, db, auth.KindUser, normalUser.ID)
	}))
	userGroup.POST("/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Upload(c, db, auth.KindUser, normalUser.ID)
	}))
	userGroup.DELETE("/avatar", httpx.Handler(func(c *gin.Context) error {
		return avatar.Reset(c, db, auth.KindUser, normalUser.ID)
	}))

	uploadReq := func(path, filename string, payload []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(payload); err != nil {
			t.Fatal(err)
		}
		mw.Close()
		req := httptest.NewRequest(http.MethodPost, path, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. SVG upload must be rejected (XSS prevention).
	if w := uploadReq("/user/avatar", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)); w.Code != 400 {
		t.Fatalf("expected 400 on SVG upload, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Valid PNG upload by user succeeds and updates User.AvatarVersion.
	png := branding.Default()
	if w := uploadReq("/user/avatar", "avatar.png", png); w.Code != 200 {
		t.Fatalf("expected 200 on user PNG upload, got %d: %s", w.Code, w.Body.String())
	}
	var gotUser model.User
	db.Where("id = ?", normalUser.ID).Take(&gotUser)
	if gotUser.AvatarVersion <= 0 {
		t.Fatalf("expected positive AvatarVersion on user, got %d", gotUser.AvatarVersion)
	}

	// 3. Serving user avatar returns bytes, ETag, nosniff, and 304 on If-None-Match.
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/user/avatar", nil))
	if wGet.Code != 200 || !bytes.Equal(wGet.Body.Bytes(), png) || wGet.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected user avatar response: code=%d len=%d", wGet.Code, wGet.Body.Len())
	}
	etag := wGet.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, "/user/avatar", nil)
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	r.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", w304.Code)
	}

	// 4. Admin upload updates both Admin.AvatarVersion and linked User.AvatarVersion,
	// and /admin/avatars/user/:linkedUserID serves the admin's avatar seamlessly.
	if w := uploadReq("/admin/auth/avatar", "admin.png", png); w.Code != 200 {
		t.Fatalf("expected 200 on admin PNG upload, got %d: %s", w.Code, w.Body.String())
	}
	var gotAdm model.Admin
	var gotLinked model.User
	db.Where("id = ?", adm.ID).Take(&gotAdm)
	db.Where("id = ?", linkedUser.ID).Take(&gotLinked)
	if gotAdm.AvatarVersion <= 0 || gotLinked.AvatarVersion != gotAdm.AvatarVersion {
		t.Fatalf("expected synced avatar version: admin=%d linkedUser=%d", gotAdm.AvatarVersion, gotLinked.AvatarVersion)
	}
	wLinked := httptest.NewRecorder()
	r.ServeHTTP(wLinked, httptest.NewRequest(http.MethodGet, "/admin/avatars/user/"+linkedUser.ID, nil))
	if wLinked.Code != 200 || !bytes.Equal(wLinked.Body.Bytes(), png) {
		t.Fatalf("expected 200 serving linked admin user avatar, got %d", wLinked.Code)
	}

	// 5. Reset clears avatar and sets version back to 0.
	wDel := httptest.NewRecorder()
	r.ServeHTTP(wDel, httptest.NewRequest(http.MethodDelete, "/user/avatar", nil))
	if wDel.Code != 200 {
		t.Fatalf("expected 200 on reset, got %d", wDel.Code)
	}
	db.Where("id = ?", normalUser.ID).Take(&gotUser)
	if gotUser.AvatarVersion != 0 {
		t.Fatalf("expected AvatarVersion=0 after reset, got %d", gotUser.AvatarVersion)
	}
	w404 := httptest.NewRecorder()
	r.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/user/avatar", nil))
	if w404.Code != 404 {
		t.Fatalf("expected 404 after reset, got %d", w404.Code)
	}
}
