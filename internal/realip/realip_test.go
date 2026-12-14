package realip

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

const cfIP = "172.70.1.2" // inside 172.64.0.0/13

func req(peer string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = peer + ":40000"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		name    string
		cfg     Config
		peer    string
		headers map[string]string
		want    string
	}{
		{"direct, nothing forwarded", Config{}, "8.8.4.4", nil, "8.8.4.4"},
		{"direct mode ignores every header", Config{Mode: ModeDirect}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "1.1.1.1", "CF-Connecting-IP": "1.1.1.1"}, "127.0.0.1"},
		{"a visitor cannot claim an address", Config{}, "8.8.4.4",
			map[string]string{"X-Forwarded-For": "1.2.3.4", "X-Real-IP": "1.2.3.4", "CF-Connecting-IP": "1.2.3.4"}, "8.8.4.4"},
		{"cloudflare to the panel", Config{}, cfIP, map[string]string{"CF-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"cloudflare without its header", Config{}, cfIP, map[string]string{"X-Forwarded-For": "203.0.113.7"}, "203.0.113.7"},
		{"nginx on the same machine", Config{}, "127.0.0.1", map[string]string{"X-Forwarded-For": "203.0.113.7"}, "203.0.113.7"},
		{"nginx: forged hops on the left are ignored", Config{}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "1.1.1.1, 203.0.113.7"}, "203.0.113.7"},
		{"nginx with only X-Real-IP", Config{}, "127.0.0.1", map[string]string{"X-Real-IP": "203.0.113.7"}, "203.0.113.7"},
		{"cloudflare then nginx", Config{}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "203.0.113.7, " + cfIP, "CF-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"forged cloudflare header through nginx", Config{}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "198.51.100.9", "CF-Connecting-IP": "203.0.113.7"}, "198.51.100.9"},
		{"edgeone from its ranges", Config{Mode: ModeEdgeOne, Trusted: []string{"43.152.0.0/16"}}, "43.152.3.4",
			map[string]string{"EO-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"edgeone header from elsewhere", Config{Mode: ModeEdgeOne, Trusted: []string{"43.152.0.0/16"}}, "8.8.4.4",
			map[string]string{"EO-Connecting-IP": "203.0.113.7"}, "8.8.4.4"},
		{"esa with trust all", Config{Mode: ModeESA, TrustAll: true}, "47.100.1.1",
			map[string]string{"Ali-Real-Client-IP": "203.0.113.7"}, "203.0.113.7"},
		{"custom header", Config{Mode: ModeHeader, Header: "X-Client-IP", Trusted: []string{"47.100.1.1"}}, "47.100.1.1",
			map[string]string{"X-Client-IP": "2001:db8::5"}, "2001:db8::5"},
		{"cloudflare mode does not trust edgeone headers", Config{Mode: ModeCloudflare}, cfIP,
			map[string]string{"EO-Connecting-IP": "1.2.3.4", "CF-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"a malformed hop stops the walk", Config{}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "203.0.113.7, not-an-ip"}, "127.0.0.1"},
		{"a garbage CDN header falls back to the hops", Config{}, cfIP,
			map[string]string{"CF-Connecting-IP": "<script>", "X-Forwarded-For": "203.0.113.7"}, "203.0.113.7"},
		{"private RFC1918 peer is NOT trusted when trusted_proxies is empty", Config{}, "10.0.0.5",
			map[string]string{"X-Forwarded-For": "1.2.3.4", "X-Real-IP": "1.2.3.4", "CF-Connecting-IP": "1.2.3.4"}, "10.0.0.5"},
		{"private 192.168 peer is NOT trusted when trusted_proxies is empty", Config{}, "192.168.1.9",
			map[string]string{"X-Forwarded-For": "8.8.8.8", "X-Real-IP": "8.8.8.8"}, "192.168.1.9"},
		{"nginx on loopback stops right-to-left XFF walk at untrusted private hop", Config{}, "127.0.0.1",
			map[string]string{"X-Forwarded-For": "8.8.8.8, 10.0.0.5", "X-Real-IP": "10.0.0.5"}, "10.0.0.5"},
	} {
		r := New(func() Config { return c.cfg }, nil, "")
		got := r.Resolve(req(c.peer, c.headers)).IP
		if got == nil || got.String() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, got, c.want)
		}
	}

	// Private CIDRs ARE trusted when explicitly listed in trusted_proxies.
	rTrusted := New(func() Config { return Config{} }, []string{"172.18.0.0/16"}, "")
	if got := rTrusted.Resolve(req("172.18.0.2", map[string]string{"X-Forwarded-For": "1.1.1.1, 203.0.113.7"})).IP; got == nil || got.String() != "203.0.113.7" {
		t.Fatalf("configured trusted_proxies: got %v, want 203.0.113.7", got)
	}
	if got := rTrusted.Resolve(req("172.18.0.2", map[string]string{"X-Real-IP": "203.0.113.9"})).IP; got == nil || got.String() != "203.0.113.9" {
		t.Fatalf("configured trusted_proxies X-Real-IP: got %v, want 203.0.113.9", got)
	}
	// Another private range outside trusted_proxies remains untrusted.
	if got := rTrusted.Resolve(req("10.0.0.5", map[string]string{"X-Forwarded-For": "203.0.113.7"})).IP; got == nil || got.String() != "10.0.0.5" {
		t.Fatalf("unconfigured private range: got %v, want 10.0.0.5", got)
	}
}

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := New(func() Config { return Config{} }, nil, "")
	run := func(peer string, h map[string]string) (ip, peerSeen string, https bool) {
		e := gin.New()
		_ = e.SetTrustedProxies(nil)
		e.Use(r.Middleware())
		e.GET("/", func(c *gin.Context) {
			ip, peerSeen, https = c.ClientIP(), Peer(c).String(), HTTPS(c)
		})
		e.ServeHTTP(httptest.NewRecorder(), req(peer, h))
		return
	}
	ip, peer, https := run(cfIP, map[string]string{"CF-Connecting-IP": "203.0.113.7", "X-Forwarded-Proto": "https"})
	if ip != "203.0.113.7" || peer != cfIP || !https {
		t.Fatalf("through cloudflare: ip=%s peer=%s https=%v", ip, peer, https)
	}
	// a visitor connecting directly cannot claim HTTPS (secure cookies,
	// agent transport) or a loopback address
	ip, peer, https = run("8.8.4.4", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "127.0.0.1"})
	if ip != "8.8.4.4" || peer != "8.8.4.4" || https {
		t.Fatalf("direct visitor: ip=%s peer=%s https=%v", ip, peer, https)
	}
	if _, _, https = run("127.0.0.1", map[string]string{"X-Forwarded-Proto": "https"}); !https {
		t.Fatal("a local proxy may say the visitor used HTTPS")
	}
	if ip, peer, https = run("10.0.0.9", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "127.0.0.1"}); ip != "10.0.0.9" || peer != "10.0.0.9" || https {
		t.Fatalf("untrusted private peer cannot spoof HTTPS or IP: ip=%s peer=%s https=%v", ip, peer, https)
	}
}

func TestValidNets(t *testing.T) {
	if _, ok := ValidNets([]string{"10.0.0.0/8", "2001:db8::/32", "1.2.3.4", " "}); !ok {
		t.Fatal("valid list refused")
	}
	if bad, ok := ValidNets([]string{"1.2.3.0/24", "example.com"}); ok || bad != "example.com" {
		t.Fatalf("invalid entry accepted: %q", bad)
	}
	if n := len(ParseNets(lines(cloudflareDefault))); n < 20 {
		t.Fatalf("built-in Cloudflare ranges: %d", n)
	}
}
