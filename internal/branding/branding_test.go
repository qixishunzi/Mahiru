package branding

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/settings"
)

func testDeps(t *testing.T) *deps.Deps {
	t.Helper()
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
	return &deps.Deps{DB: db, Settings: settings.New(db), Cfg: config.Panel{DataDir: dir}}
}

func get(t *testing.T, d *deps.Deps) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
	serve(c, d)
	return w
}

func post(t *testing.T, d *deps.Deps, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/settings/branding/icon", &body)
	c.Request.Header.Set("Content-Type", mw.FormDataContentType())
	if err := upload(c, d); err != nil {
		w.Code = http.StatusBadRequest
	}
	return w
}

func TestIconUploadServeReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	d := testDeps(t)
	if w := get(t, d); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), Default()) || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("default icon: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var pngData bytes.Buffer
	png.Encode(&pngData, img)
	if w := post(t, d, "icon.png", pngData.Bytes()); w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if d.Settings.Site().IconVersion == 0 {
		t.Fatal("upload must bump the icon version")
	}
	if w := get(t, d); !bytes.Equal(w.Body.Bytes(), pngData.Bytes()) {
		t.Fatal("the uploaded icon must be served")
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if w := post(t, d, "x.svg", svg); w.Code == 200 {
		t.Fatal("SVG must be refused")
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodDelete, "/settings/branding/icon", nil)
	if err := reset(c, d); err != nil {
		t.Fatal(err)
	}
	if w := get(t, d); !bytes.Equal(w.Body.Bytes(), Default()) || d.Settings.Site().IconVersion != 0 {
		t.Fatal("reset must bring the default back")
	}
}

// TestIconFromURLRefusesPrivate: the image link goes through pkg/safehttp,
// so links to the panel's own network are refused (SSRF).
func TestIconFromURLRefusesPrivate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	d := testDeps(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(Default()) }))
	defer srv.Close()
	for _, u := range []string{srv.URL + "/icon.png", "file:///etc/passwd", "ftp://example.com/a.png", ""} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/settings/branding/icon-url", strings.NewReader(`{"url":"`+u+`"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		if err := fromURL(c, d); err == nil {
			t.Fatalf("%q accepted", u)
		}
	}
	if d.Settings.Site().IconVersion != 0 {
		t.Fatal("icon changed")
	}
}

func TestIconCacheAnd304BeforeDiskRead(t *testing.T) {
	gin.SetMode(gin.TestMode)
	d := testDeps(t)

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{0, 128, 255, 255})
	var pngData bytes.Buffer
	_ = png.Encode(&pngData, img)
	if w := post(t, d, "icon.png", pngData.Bytes()); w.Code != http.StatusOK {
		t.Fatalf("upload: %d", w.Code)
	}
	w1 := get(t, d)
	etag := w1.Header().Get("ETag")
	if w1.Code != http.StatusOK || etag == "" || !bytes.Equal(w1.Body.Bytes(), pngData.Bytes()) {
		t.Fatalf("initial serve: code=%d etag=%q", w1.Code, etag)
	}

	// Remove the file from disk: in-memory cache still serves the uploaded bytes.
	if err := os.Remove(path(d)); err != nil {
		t.Fatal(err)
	}
	w2 := get(t, d)
	if w2.Code != http.StatusOK || !bytes.Equal(w2.Body.Bytes(), pngData.Bytes()) {
		t.Fatalf("expected cached icon bytes without disk read, got code=%d len=%d", w2.Code, w2.Body.Len())
	}

	// Even with a cold cache and missing disk file, matching If-None-Match returns 304 BEFORE reading disk.
	iconMu.Lock()
	iconCache = nil
	iconMu.Unlock()
	w3 := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w3)
	c.Request = httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
	c.Request.Header.Set("If-None-Match", etag)
	serve(c, d)
	if w3.Code != http.StatusNotModified || w3.Body.Len() != 0 {
		t.Fatalf("expected 304 before disk read, got code=%d len=%d", w3.Code, w3.Body.Len())
	}
}
