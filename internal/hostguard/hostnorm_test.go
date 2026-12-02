package hostguard

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/settings"
)

// The subscription host is recognised however the Host header spells it:
// case, a trailing dot, any port.
func TestSubscriptionHostSpellings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	site := settings.Site{PublicURL: "https://panel.example.com", SubscriptionURL: "https://Sub.Another.net."}
	e := gin.New()
	e.Use(Middleware(func() settings.Site { return site }, Rules{SubPrefix: "/sub"}))
	e.NoRoute(func(c *gin.Context) { c.String(200, "ok") })
	try := func(host, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	for _, h := range []string{"sub.another.net", "sub.another.net.", "SUB.another.NET", "sub.another.net:8443", "sub.another.net.:443", "sub.another.net..:1"} {
		if try(h, "/admin") != 404 || try(h, "/api/v1/admin/auth/me") != 404 {
			t.Errorf("%q: the admin side must stay hidden on the subscription host", h)
		}
		if try(h, "/sub/tok") != 200 {
			t.Errorf("%q: subscriptions must be served", h)
		}
		if a, _ := LoginKinds(site, h); a {
			t.Errorf("%q: administrators must not sign in on the subscription host", h)
		}
	}
	if try("panel.example.com.", "/admin") != 200 {
		t.Fatal("the panel host serves the panel")
	}
	// the same name as the panel (another port) is not a separate address
	same := settings.Site{PublicURL: "https://panel.example.com", SubscriptionURL: "https://PANEL.example.com.:8443"}
	if a, u := LoginKinds(same, "panel.example.com"); !a || !u {
		t.Error("a subscription URL on the panel's own name hides nothing")
	}
}

func TestNameKey(t *testing.T) {
	for in, want := range map[string]string{
		"Example.COM": "example.com", "example.com.": "example.com", "example.com:8080": "example.com",
		"example.com.:443": "example.com", "[::1]:443": "::1", "[::1]": "::1", "203.0.113.5:1206": "203.0.113.5", "": "",
	} {
		if got := nameKey(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
