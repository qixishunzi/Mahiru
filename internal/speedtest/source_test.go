package speedtest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/settings"
)

// TestPanelDownload: the panel's download serves only its own one-off
// tokens, and the bytes asked for.
func TestPanelDownload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/speedtest/download", serveDownload)
	get := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/speedtest/download?"+q, nil))
		return w
	}
	if w := get("size=1000&t=bogus"); w.Code != http.StatusForbidden {
		t.Fatalf("bogus token: %d", w.Code)
	}
	u := speedDownloadURL(settings.Site{PublicURL: "https://panel.example.com", SpeedSource: SpeedPanel})
	tok := u[strings.LastIndex(u, "t=")+2:]
	if !strings.HasPrefix(u, "https://panel.example.com/speedtest/download?size=") {
		t.Fatalf("url: %s", u)
	}
	if w := get("size=200000&t=" + tok); w.Code != http.StatusOK || w.Body.Len() != 200000 {
		t.Fatalf("download: %d %d", w.Code, w.Body.Len())
	}
	if u := speedDownloadURL(settings.Site{SpeedSource: SpeedCloudflare}); u != CloudflareURL {
		t.Fatalf("cloudflare: %s", u)
	}
	if u := speedDownloadURL(settings.Site{}); u != "" {
		t.Fatalf("default should be the agent's Speedtest: %s", u)
	}
}

func TestLatencyCheck(t *testing.T) {
	site := settings.Site{PublicURL: "https://panel.example.com"}
	for _, c := range []struct{ typ, target, kind, want string }{
		{"", "", "tcp_ping", "panel.example.com:443"},
		{"icmp", "", "icmp", "panel.example.com"},
		{"http", "", "http", "https://panel.example.com/readyz"},
		{"tcp", "1.1.1.1:53", "tcp_ping", "1.1.1.1:53"},
	} {
		site.LatencyType, site.LatencyTarget = c.typ, c.target
		kind, target, err := latencyCheck(site, "", "")
		if err != nil || kind != c.kind || target != c.want {
			t.Fatalf("%+v: %s %s %v", c, kind, target, err)
		}
	}
	if _, target, _ := latencyCheck(settings.Site{PublicURL: "https://cdn.example.com"}, "203.0.113.9", "443"); target != "203.0.113.9:443" {
		t.Fatalf("the panel's own address should come first: %s", target)
	}
	for _, bad := range [][2]string{{"tcp", "nohost"}, {"icmp", "-f"}, {"http", "ftp://x"}, {"udp", ""}} {
		if ValidLatency(bad[0], bad[1]) == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}
