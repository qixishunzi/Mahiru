package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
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
}
