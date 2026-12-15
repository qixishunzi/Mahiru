package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func TestGzipAssets(t *testing.T) {
	js := strings.Repeat("console.log('mahiru');\n", 200)
	g := &gzipAssets{fsys: fstest.MapFS{
		"assets/app.js":  {Data: []byte(js)},
		"assets/tiny.js": {Data: []byte("x")},
		"assets/a.png":   {Data: bytes.Repeat([]byte{1}, 4096)},
	}}
	b, ok := g.get("assets/app.js")
	if !ok || len(b) >= len(js) {
		t.Fatalf("js not compressed: %v %d", ok, len(b))
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := io.ReadAll(zr); string(out) != js {
		t.Fatal("round trip")
	}
	if _, ok := g.get("assets/tiny.js"); ok {
		t.Fatal("tiny files are not worth compressing")
	}
	if _, ok := g.get("assets/a.png"); ok {
		t.Fatal("images are served as they are")
	}
	r := httptest.NewRequest("GET", "/", nil)
	for h, want := range map[string]bool{"gzip, deflate, br": true, "br": false, "gzip;q=0": false, "": false} {
		r.Header.Set("Accept-Encoding", h)
		if acceptsGzip(r) != want {
			t.Errorf("Accept-Encoding %q", h)
		}
	}

	// Concurrent get on the same asset produces identical compressed bytes.
	var wg sync.WaitGroup
	results := make([][]byte, 16)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], _ = g.get("assets/app.js")
		}(i)
	}
	wg.Wait()
	for i := 1; i < len(results); i++ {
		if !bytes.Equal(results[0], results[i]) {
			t.Fatalf("concurrent gzipAssets.get mismatch at %d", i)
		}
	}
}

func TestSPAIndexETagAndGzip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	html := "<!doctype html><html><head><title>Mahiru</title></head><body>" + strings.Repeat("<div>Mahiru Panel</div>", 40) + "</body></html>"
	dist := fstest.MapFS{
		"index.html": {Data: []byte(html)},
	}
	e := gin.New()
	e.NoRoute(spaHandler(dist))

	// 1) Plain request gets weak ETag and full HTML.
	w1 := httptest.NewRecorder()
	e.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("plain status=%d", w1.Code)
	}
	etag := w1.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("expected weak ETag, got %q", etag)
	}
	if w1.Header().Get("Content-Encoding") != "" || w1.Body.String() != html {
		t.Fatalf("expected uncompressed index.html")
	}

	// 2) Client accepting gzip gets gzipped index.html + same weak ETag.
	reqGz := httptest.NewRequest(http.MethodGet, "/users", nil)
	reqGz.Header.Set("Accept-Encoding", "gzip, deflate")
	w2 := httptest.NewRecorder()
	e.ServeHTTP(w2, reqGz)
	if w2.Code != http.StatusOK || w2.Header().Get("Content-Encoding") != "gzip" || w2.Header().Get("ETag") != etag {
		t.Fatalf("gzip index: code=%d enc=%q etag=%q", w2.Code, w2.Header().Get("Content-Encoding"), w2.Header().Get("ETag"))
	}
	if got := gunzipBody(t, w2.Body.Bytes()); got != html {
		t.Fatalf("gzip index round-trip mismatch")
	}

	// 3) Matching If-None-Match returns 304 Not Modified with no body.
	req304 := httptest.NewRequest(http.MethodGet, "/users", nil)
	req304.Header.Set("Accept-Encoding", "gzip")
	req304.Header.Set("If-None-Match", etag)
	w3 := httptest.NewRecorder()
	e.ServeHTTP(w3, req304)
	if w3.Code != http.StatusNotModified || w3.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body, got code=%d len=%d", w3.Code, w3.Body.Len())
	}
}
