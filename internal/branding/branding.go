// Package branding serves the panel icon (面板图标): the one an administrator
// uploaded (系统 → 站点设置), or the built-in default. It is the logo of the
// admin and user pages, the login page and the browser tab.
package branding

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/pkg/safehttp"
)

//go:embed default.png
var defaultIcon []byte

var (
	defaultContentType = http.DetectContentType(defaultIcon)
	defaultETag        = `"icon-0"`
)

type cachedIcon struct {
	path        string
	version     int64
	etag        string
	contentType string
	data        []byte
}

var (
	iconMu    sync.RWMutex
	iconCache *cachedIcon
)

// MaxBytes is the largest icon accepted.
const MaxBytes = 1 << 20

// allowed are the image types served as the icon. SVG is refused: served
// from the panel's own origin it could carry scripts.
var allowed = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func path(d *deps.Deps) string { return filepath.Join(d.Cfg.DataDir, "branding", "icon") }

// Register mounts GET /branding/icon (public) and the admin upload / reset.
func Register(d *deps.Deps) {
	d.Root.GET("/branding/icon", func(c *gin.Context) { serve(c, d) })
	d.Admin.POST("/settings/branding/icon", auth.Perm("settings:write"), httpx.Handler(func(c *gin.Context) error { return upload(c, d) }))
	d.Admin.POST("/settings/branding/icon-url", auth.Perm("settings:write"), httpx.Handler(func(c *gin.Context) error { return fromURL(c, d) }))
	d.Admin.DELETE("/settings/branding/icon", auth.Perm("settings:write"), httpx.Handler(func(c *gin.Context) error { return reset(c, d) }))
}

func serve(c *gin.Context, d *deps.Deps) {
	v := d.Settings.Site().IconVersion
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	if v == 0 {
		c.Header("ETag", defaultETag)
		if c.GetHeader("If-None-Match") == defaultETag {
			c.AbortWithStatus(http.StatusNotModified)
			return
		}
		c.Data(http.StatusOK, defaultContentType, defaultIcon)
		return
	}
	p := path(d)
	iconMu.RLock()
	ic := iconCache
	iconMu.RUnlock()
	if ic != nil && ic.path == p && ic.version == v {
		c.Header("ETag", ic.etag)
		if c.GetHeader("If-None-Match") == ic.etag {
			c.AbortWithStatus(http.StatusNotModified)
			return
		}
		c.Data(http.StatusOK, ic.contentType, ic.data)
		return
	}
	expectedETag := `"icon-` + strconv.FormatInt(v, 10) + `"`
	if c.GetHeader("If-None-Match") == expectedETag {
		c.Header("ETag", expectedETag)
		c.AbortWithStatus(http.StatusNotModified)
		return
	}
	entry := &cachedIcon{
		path:        p,
		version:     v,
		etag:        defaultETag,
		contentType: defaultContentType,
		data:        defaultIcon,
	}
	if b, err := os.ReadFile(p); err == nil {
		if ct := http.DetectContentType(b); allowed[ct] {
			entry.etag = expectedETag
			entry.contentType = ct
			entry.data = b
		}
	}
	iconMu.Lock()
	iconCache = entry
	iconMu.Unlock()
	c.Header("ETag", entry.etag)
	if c.GetHeader("If-None-Match") == entry.etag {
		c.AbortWithStatus(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, entry.contentType, entry.data)
}

func upload(c *gin.Context, d *deps.Deps) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return httpx.InvalidField("file", "choose an image")
	}
	if fh.Size > MaxBytes {
		return httpx.InvalidField("file", "the image is larger than 1 MB")
	}
	f, err := fh.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return httpx.InvalidField("file", "the image is larger than 1 MB")
	}
	if ct := http.DetectContentType(data); !allowed[ct] {
		return httpx.InvalidField("file", "PNG, JPEG, GIF or WebP only")
	}
	return save(c, d, data, fmt.Sprintf("上传面板图标（%d KB）", (len(data)+1023)/1024))
}

// fromURL takes the icon from an image link (an image host): the panel
// downloads it once (pkg/safehttp: public addresses only, 1 MB, 15 s) and
// serves its own copy, so pages never load it from the image host.
func fromURL(c *gin.Context, d *deps.Deps) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	raw := strings.TrimSpace(in.URL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2048 {
		return httpx.InvalidField("url", "an http(s) image link")
	}
	hc := safehttp.New(safehttp.Options{Timeout: 15 * time.Second, MaxBodyBytes: MaxBytes})
	data, _, status, err := hc.Get(c.Request.Context(), raw, map[string]string{"Accept": "image/*"})
	switch {
	case errors.Is(err, safehttp.ErrTooLarge):
		return httpx.InvalidField("url", "the image is larger than 1 MB")
	case err != nil:
		return httpx.InvalidField("url", "download failed: "+err.Error())
	case status != http.StatusOK:
		return httpx.InvalidField("url", fmt.Sprintf("download failed: HTTP %d", status))
	}
	if ct := http.DetectContentType(data); !allowed[ct] {
		return httpx.InvalidField("url", "PNG, JPEG, GIF or WebP only")
	}
	return save(c, d, data, fmt.Sprintf("从链接设置面板图标（%s，%d KB）", u.Host, (len(data)+1023)/1024))
}

func save(c *gin.Context, d *deps.Deps, data []byte, summary string) error {
	p := path(d)
	if err := writeAtomic(p, data); err != nil {
		return err
	}
	site := d.Settings.Site()
	v := time.Now().UnixMilli()
	if v <= site.IconVersion {
		v = site.IconVersion + 1
	}
	site.IconVersion = v
	err := d.Settings.SetSite(site)
	iconMu.Lock()
	if err == nil {
		iconCache = &cachedIcon{
			path:        p,
			version:     v,
			etag:        `"icon-` + strconv.FormatInt(v, 10) + `"`,
			contentType: http.DetectContentType(data),
			data:        bytes.Clone(data),
		}
	} else {
		iconCache = nil
	}
	iconMu.Unlock()
	audit.Record(c.Request.Context(), d.DB, audit.Entry{Action: "settings.icon", ResourceType: "settings", ResourceID: "site", Summary: summary, Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"icon_version": site.IconVersion})
	return nil
}

func reset(c *gin.Context, d *deps.Deps) error {
	if err := os.Remove(path(d)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	site := d.Settings.Site()
	site.IconVersion = 0
	err := d.Settings.SetSite(site)
	iconMu.Lock()
	iconCache = nil
	iconMu.Unlock()
	audit.Record(c.Request.Context(), d.DB, audit.Entry{Action: "settings.icon", ResourceType: "settings", ResourceID: "site", Summary: "恢复默认面板图标", Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"icon_version": 0})
	return nil
}

func writeAtomic(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Default is the built-in icon (tests).
func Default() []byte { return bytes.Clone(defaultIcon) }
