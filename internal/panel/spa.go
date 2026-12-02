package panel

import (
	"bytes"
	"compress/gzip"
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
	index, idxErr := fs.ReadFile(dist, "index.html")
	fileServer := http.FileServer(http.FS(dist))
	gz := &gzipAssets{fsys: dist}
	a.Engine.NoRoute(func(c *gin.Context) {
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
		c.Data(200, "text/html; charset=utf-8", index)
	})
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
// files never change while the panel runs).
type gzipAssets struct {
	fsys  fs.FS
	cache sync.Map // name -> []byte (nil: not worth compressing)
}

func (g *gzipAssets) get(name string) ([]byte, bool) {
	if !compressible[path.Ext(name)] {
		return nil, false
	}
	if v, ok := g.cache.Load(name); ok {
		b, _ := v.([]byte)
		return b, b != nil
	}
	raw, err := fs.ReadFile(g.fsys, name)
	if err != nil || len(raw) < 1024 {
		g.cache.Store(name, []byte(nil))
		return nil, false
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := zw.Write(raw); err != nil || zw.Close() != nil || buf.Len() >= len(raw) {
		g.cache.Store(name, []byte(nil))
		return nil, false
	}
	b := buf.Bytes()
	g.cache.Store(name, b)
	return b, true
}
