package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func gunzipBody(t *testing.T, raw []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip read: %v", err)
	}
	return string(out)
}

func TestGzipMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(gzipMiddleware())

	largeText := strings.Repeat(`{"item":"mahiru-panel-performance-test"},`, 60)
	r.GET("/api/v1/large", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/json; charset=utf-8", []byte("["+largeText+"{}]"))
	})
	r.GET("/api/v1/chunked", func(c *gin.Context) {
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString(strings.Repeat("a", 600))
		_, _ = c.Writer.WriteString(strings.Repeat("b", 600))
	})
	r.GET("/api/v1/small", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/api/v1/empty", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	r.GET("/api/v1/binary", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/octet-stream", bytes.Repeat([]byte("X"), 4096))
	})
	r.GET("/api/v1/image", func(c *gin.Context) {
		c.Data(http.StatusOK, "image/png", bytes.Repeat([]byte("P"), 4096))
	})
	r.GET("/api/v1/archive", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/zip", bytes.Repeat([]byte("Z"), 4096))
	})
	r.GET("/api/v1/precompressed", func(c *gin.Context) {
		c.Header("Content-Encoding", "br")
		c.Data(http.StatusOK, "application/json", bytes.Repeat([]byte("a"), 4096))
	})
	r.GET("/api/v1/admin/events/stream", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/plain", bytes.Repeat([]byte("e"), 4096))
	})
	r.GET("/api/agent/heartbeat", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/json", bytes.Repeat([]byte("a"), 4096))
	})
	r.GET("/api/v1/stream-flush", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString("data: hello\n\n")
		c.Writer.Flush()
		_, _ = c.Writer.WriteString("data: " + strings.Repeat("x", 2048) + "\n\n")
		c.Writer.Flush()
	})

	t.Run("compresses large JSON when client accepts gzip", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/large", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d", w.Code)
		}
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected Content-Encoding: gzip, got %q", w.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("expected Vary: Accept-Encoding, got %q", w.Header().Get("Vary"))
		}
		if w.Header().Get("Content-Length") != "" {
			t.Fatalf("expected Content-Length deleted, got %q", w.Header().Get("Content-Length"))
		}
		want := "[" + largeText + "{}]"
		if w.Body.Len() >= len(want) {
			t.Fatalf("expected compressed size < %d, got %d", len(want), w.Body.Len())
		}
		if got := gunzipBody(t, w.Body.Bytes()); got != want {
			t.Fatalf("round-trip mismatch: got len %d, want len %d", len(got), len(want))
		}
	})

	t.Run("compresses multi-write response crossing 1024 byte threshold", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/chunked", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("expected gzip, got %q", w.Header().Get("Content-Encoding"))
		}
		want := strings.Repeat("a", 600) + strings.Repeat("b", 600)
		if got := gunzipBody(t, w.Body.Bytes()); got != want {
			t.Fatalf("chunked round-trip mismatch")
		}
	})

	t.Run("skips small response below 1024 bytes", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/small", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("small response should not be gzipped: code=%d enc=%q", w.Code, w.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("unexpected body: %s", w.Body.String())
		}
	})

	t.Run("skips 204 no content", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/empty", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent || w.Header().Get("Content-Encoding") != "" || w.Body.Len() != 0 {
			t.Fatalf("204 unexpected: code=%d enc=%q len=%d", w.Code, w.Header().Get("Content-Encoding"), w.Body.Len())
		}
	})

	t.Run("skips when client does not accept gzip", func(t *testing.T) {
		for _, ae := range []string{"", "br", "gzip;q=0"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/large", nil)
			if ae != "" {
				req.Header.Set("Accept-Encoding", ae)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Header().Get("Content-Encoding") != "" {
				t.Fatalf("Accept-Encoding=%q unexpectedly gzipped", ae)
			}
		}
	})

	t.Run("skips websocket, SSE, /events, /api/agent/, and non-compressible types", func(t *testing.T) {
		cases := []struct {
			name    string
			path    string
			headers map[string]string
			wantEnc string
		}{
			{"websocket", "/api/v1/large", map[string]string{"Upgrade": "websocket"}, ""},
			{"sse accept", "/api/v1/large", map[string]string{"Accept": "text/event-stream"}, ""},
			{"events path", "/api/v1/admin/events/stream", nil, ""},
			{"agent path", "/api/agent/heartbeat", nil, ""},
			{"octet-stream", "/api/v1/binary", nil, ""},
			{"image", "/api/v1/image", nil, ""},
			{"zip", "/api/v1/archive", nil, ""},
			{"already encoded", "/api/v1/precompressed", nil, "br"},
		}
		for _, tc := range cases {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if got := w.Header().Get("Content-Encoding"); got != tc.wantEnc {
				t.Errorf("%s: Content-Encoding=%q, want %q", tc.name, got, tc.wantEnc)
			}
		}
	})

	t.Run("flusher passes through streaming response uncompressed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stream-flush", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if !w.Flushed {
			t.Fatal("expected ResponseWriter to be flushed")
		}
		if w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("streaming response should not be gzipped, got %q", w.Header().Get("Content-Encoding"))
		}
		if !strings.HasPrefix(w.Body.String(), "data: hello\n\n") {
			t.Fatalf("unexpected stream body: %q", w.Body.String()[:20])
		}
	})
}
