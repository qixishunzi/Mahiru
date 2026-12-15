package panel

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"mahiru/web"
)

// mountSPA serves the embedded frontend with history-mode fallback. Text
// assets (js, css, svg, json…) go out gzip-compressed to clients that accept
// it: the main bundle shrinks to about a third, which is most of the first
// page load on slow or far-away links.
func (a *App) mountSPA() {
	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return
	}
	a.Engine.NoRoute(spaHandler(dist))
}

func spaHandler(dist fs.FS) gin.HandlerFunc {
	index, idxErr := fs.ReadFile(dist, "index.html")
	var indexETag string
	var indexGzip []byte
	if idxErr == nil {
		sum := sha256.Sum256(index)
		indexETag = fmt.Sprintf(`W/"%x"`, sum[:8])
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		if _, err := zw.Write(index); err == nil && zw.Close() == nil && buf.Len() < len(index) {
			indexGzip = buf.Bytes()
		}
	}
	fileServer := http.FileServer(http.FS(dist))
	gz := &gzipAssets{fsys: dist}
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") {
			c.JSON(404, gin.H{"error": gin.H{"code": "not_found", "message": "endpoint not found"}})
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(405)
			return
		}
		clean := strings.TrimPrefix(path.Clean(p), "/")
		if clean != "" && clean != "index.html" {
			if st, err := fs.Stat(dist, clean); err == nil && !st.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				}
				c.Header("Vary", "Accept-Encoding")
				if acceptsGzip(c.Request) {
					if body, ok := gz.get(clean); ok {
						c.Header("Content-Encoding", "gzip")
						c.Header("Content-Length", strconv.Itoa(len(body)))
						c.Data(200, contentType(clean), body)
						return
					}
				}
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}
		if idxErr != nil {
			c.Data(200, "text/plain; charset=utf-8", []byte("Mahiru panel API is running. The web UI has not been built (run `npm run build` in web/)."))
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Header("ETag", indexETag)
		c.Header("Vary", "Accept-Encoding")
		if etagMatches(c.GetHeader("If-None-Match"), indexETag) {
			c.Status(http.StatusNotModified)
			return
		}
		if len(indexGzip) > 0 && acceptsGzip(c.Request) {
			c.Header("Content-Encoding", "gzip")
			c.Header("Content-Length", strconv.Itoa(len(indexGzip)))
			c.Data(200, "text/html; charset=utf-8", indexGzip)
			return
		}
		c.Header("Content-Length", strconv.Itoa(len(index)))
		c.Data(200, "text/html; charset=utf-8", index)
	}
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(ifNoneMatch, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" {
			return true
		}
		if strings.TrimPrefix(tag, "W/") == target {
			return true
		}
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(enc), "gzip") && strings.TrimSpace(q) != "q=0" {
			return true
		}
	}
	return false
}

var compressible = map[string]bool{".js": true, ".mjs": true, ".css": true, ".svg": true, ".json": true, ".html": true, ".txt": true, ".map": true, ".wasm": true}

func contentType(name string) string {
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// gzipAssets compresses each text asset once, on first request (the embedded
// files never change while the panel runs). Per-asset sync.Once prevents a
// thundering herd when many requests hit the same asset on cold start.
type gzipAssets struct {
	fsys  fs.FS
	cache sync.Map // name -> *gzipEntry
}

type gzipEntry struct {
	once sync.Once
	data []byte // nil: not worth compressing
}

func (g *gzipAssets) get(name string) ([]byte, bool) {
	if !compressible[path.Ext(name)] {
		return nil, false
	}
	v, _ := g.cache.LoadOrStore(name, &gzipEntry{})
	entry := v.(*gzipEntry)
	entry.once.Do(func() {
		raw, err := fs.ReadFile(g.fsys, name)
		if err != nil || len(raw) < 1024 {
			return
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		if _, err := zw.Write(raw); err != nil || zw.Close() != nil || buf.Len() >= len(raw) {
			return
		}
		entry.data = buf.Bytes()
	})
	return entry.data, entry.data != nil
}
