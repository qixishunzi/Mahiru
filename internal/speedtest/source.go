package speedtest

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/settings"
)

// 测速来源 of node speed tests (settings.Site.SpeedSource): where a test
// downloads from, through the node.
const (
	SpeedSpeedtest  = "speedtest"  // the Speedtest (Ookla) server nearest the node's exit (default)
	SpeedCloudflare = "cloudflare" // a 100 MB file from Cloudflare's edge
	SpeedPanel      = "panel"      // this panel (GET /speedtest/download, a one-off token)
)

// SpeedSources are the accepted sources ("" = speedtest).
var SpeedSources = []string{"", SpeedSpeedtest, SpeedCloudflare, SpeedPanel}

// CloudflareURL is the Cloudflare test file (100 MB).
const CloudflareURL = "https://speed.cloudflare.com/__down?bytes=100000000"

// downloadTokens are the panel download's one-off tokens (valid 10 minutes).
var downloadTokens = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func newDownloadToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand does not fail on supported platforms
	tok := hex.EncodeToString(b)
	now := time.Now()
	downloadTokens.Lock()
	defer downloadTokens.Unlock()
	for k, exp := range downloadTokens.m {
		if now.After(exp) {
			delete(downloadTokens.m, k)
		}
	}
	downloadTokens.m[tok] = now.Add(10 * time.Minute)
	return tok
}

func validDownloadToken(tok string) bool {
	downloadTokens.Lock()
	defer downloadTokens.Unlock()
	exp, ok := downloadTokens.m[tok]
	return ok && time.Now().Before(exp)
}

// speedDownloadURL is the download a speed test uses ("" = the agent's
// default: Speedtest, then Cloudflare).
func speedDownloadURL(site settings.Site) string {
	switch site.SpeedSource {
	case SpeedCloudflare:
		return CloudflareURL
	case SpeedPanel:
		base := strings.TrimSuffix(firstNon(site.PublicURL, site.AgentURL), "/")
		if base == "" {
			return ""
		}
		return base + "/speedtest/download?size=104857600&t=" + newDownloadToken()
	}
	return ""
}

// downloadChunk is what the panel download repeats (random: a proxy or CDN
// on the way cannot compress it).
var downloadChunk = func() []byte {
	b := make([]byte, 64<<10)
	_, _ = rand.Read(b) // see newDownloadToken
	return b
}()

// serveDownload answers GET /speedtest/download?size=N&t=TOKEN with N bytes
// (at most 100 MiB); only tokens the panel handed to its own speed tests are
// accepted, so it is no free bandwidth source.
func serveDownload(c *gin.Context) {
	if !validDownloadToken(c.Query("t")) {
		c.Status(http.StatusForbidden)
		return
	}
	size, err := strconv.ParseInt(c.Query("size"), 10, 64)
	if err != nil || size <= 0 || size > 100<<20 {
		size = 100 << 20
	}
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Length", strconv.FormatInt(size, 10))
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Encoding", "identity")
	c.Status(http.StatusOK)
	for size > 0 {
		n := int64(len(downloadChunk))
		if size < n {
			n = size
		}
		if _, err := c.Writer.Write(downloadChunk[:n]); err != nil {
			return
		}
		size -= n
	}
}
