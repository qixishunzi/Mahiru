package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

const gzipMinSize = 1024

var gzipPool = sync.Pool{
	New: func() any {
		zw, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return zw
	},
}

// gzipMiddleware compresses API responses >= 1024 bytes when the client accepts
// gzip, skipping WebSockets, SSE streams, agent endpoints and non-compressible
// binary/image payloads.
func gzipMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !shouldTryGzip(c) {
			c.Next()
			return
		}
		orig := c.Writer
		gw := &gzipWriter{ResponseWriter: orig}
		c.Writer = gw
		defer func() {
			gw.finish()
			c.Writer = orig
		}()
		c.Next()
	}
}

func shouldTryGzip(c *gin.Context) bool {
	if c.Request.Method == http.MethodHead || !acceptsGzip(c.Request) {
		return false
	}
	if c.GetHeader("Upgrade") != "" {
		return false
	}
	if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/event-stream") {
		return false
	}
	p := c.Request.URL.Path
	if strings.Contains(p, "/events") || strings.HasPrefix(p, "/api/agent/") {
		return false
	}
	return true
}

func isCompressibleContentType(ct string) bool {
	mt, _, _ := strings.Cut(ct, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	switch {
	case mt == "text/event-stream",
		mt == "application/octet-stream",
		mt == "application/gzip",
		mt == "application/x-gzip",
		mt == "application/zip",
		strings.HasPrefix(mt, "image/"):
		return false
	}
	return true
}

func bodyAllowedForStatus(status int) bool {
	return !((status >= 100 && status <= 199) || status == http.StatusNoContent || status == http.StatusNotModified)
}

func addVaryAcceptEncoding(h http.Header) {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			p := strings.TrimSpace(part)
			if strings.EqualFold(p, "Accept-Encoding") || p == "*" {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

type gzipWriter struct {
	gin.ResponseWriter
	gz       *gzip.Writer
	buf      bytes.Buffer
	decided  bool
	useGzip  bool
	status   int
	wroteHdr bool
}

func (g *gzipWriter) effectiveStatus() int {
	if g.status != 0 {
		return g.status
	}
	if s := g.ResponseWriter.Status(); s != 0 {
		return s
	}
	return http.StatusOK
}

func (g *gzipWriter) Status() int {
	if g.status != 0 {
		return g.status
	}
	return g.ResponseWriter.Status()
}

func (g *gzipWriter) Size() int {
	if !g.decided {
		return g.buf.Len()
	}
	return g.ResponseWriter.Size()
}

func (g *gzipWriter) Written() bool {
	return g.wroteHdr || g.decided || g.buf.Len() > 0 || g.ResponseWriter.Written()
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.decided || g.wroteHdr {
		return
	}
	if code > 0 {
		g.status = code
	}
}

func (g *gzipWriter) WriteHeaderNow() {
	if !g.decided {
		g.decided = true
		_ = g.writePlain(g.effectiveStatus(), g.buf.Bytes())
		g.buf.Reset()
	}
	g.ResponseWriter.WriteHeaderNow()
}

func (g *gzipWriter) WriteString(s string) (int, error) {
	return g.Write([]byte(s))
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if g.decided {
		if g.useGzip {
			return g.gz.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	if g.buf.Len() == 0 && len(p) >= gzipMinSize {
		if err := g.decideWith(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	g.buf.Write(p)
	if g.buf.Len() >= gzipMinSize {
		data := g.buf.Bytes()
		if err := g.decideWith(data); err != nil {
			g.buf.Reset()
			return 0, err
		}
		g.buf.Reset()
	}
	return len(p), nil
}

func (g *gzipWriter) decideWith(data []byte) error {
	g.decided = true
	status := g.effectiveStatus()
	if !bodyAllowedForStatus(status) || g.Header().Get("Content-Encoding") != "" {
		return g.writePlain(status, data)
	}
	ct := g.Header().Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	if !isCompressibleContentType(ct) {
		return g.writePlain(status, data)
	}
	if g.Header().Get("Content-Type") == "" {
		g.Header().Set("Content-Type", ct)
	}
	g.useGzip = true
	g.Header().Del("Content-Length")
	g.Header().Set("Content-Encoding", "gzip")
	addVaryAcceptEncoding(g.Header())
	g.ResponseWriter.WriteHeader(status)
	g.wroteHdr = true
	zw := gzipPool.Get().(*gzip.Writer)
	zw.Reset(g.ResponseWriter)
	g.gz = zw
	_, err := g.gz.Write(data)
	return err
}

func (g *gzipWriter) writePlain(status int, data []byte) error {
	g.useGzip = false
	if !g.wroteHdr {
		g.ResponseWriter.WriteHeader(status)
		g.wroteHdr = true
	}
	if len(data) == 0 || !bodyAllowedForStatus(status) {
		return nil
	}
	_, err := g.ResponseWriter.Write(data)
	return err
}

func (g *gzipWriter) Flush() {
	if !g.decided {
		g.decided = true
		_ = g.writePlain(g.effectiveStatus(), g.buf.Bytes())
		g.buf.Reset()
		g.ResponseWriter.Flush()
		return
	}
	if g.useGzip && g.gz != nil {
		_ = g.gz.Flush()
	}
	g.ResponseWriter.Flush()
}

func (g *gzipWriter) finish() {
	if g.useGzip && g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipPool.Put(g.gz)
		g.gz = nil
		return
	}
	if !g.decided {
		g.decided = true
		if g.buf.Len() > 0 {
			_ = g.writePlain(g.effectiveStatus(), g.buf.Bytes())
			g.buf.Reset()
		} else if g.status != 0 && !g.wroteHdr {
			g.ResponseWriter.WriteHeader(g.status)
			g.wroteHdr = true
		}
	}
}
