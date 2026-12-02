package hostguard

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/settings"
)

func TestSubscriptionHost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	site := settings.Site{PublicURL: "https://panel.example.com", SubscriptionURL: "https://sub.another.net"}
	e := gin.New()
	e.Use(Middleware(func() settings.Site { return site }, Rules{SubPrefix: "/sub"}))
	e.NoRoute(func(c *gin.Context) { c.String(200, "ok") })
	try := func(host, method, path string) int {
		r := httptest.NewRequest(method, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	sub, panel := "sub.another.net", "panel.example.com"
	for _, p := range []string{"/sub/tok123", "/s/abc", "/rules/geoip-cn.srs", "/.well-known/acme-challenge/x"} {
		if try(sub, "GET", p) != 200 {
			t.Errorf("%s must be served on the subscription host", p)
		}
	}
	for _, p := range []string{"/", "/admin", "/admin/login", "/api/v1/admin/auth/me", "/api/v1/system/info", "/user", "/api/v1/user/auth/login"} {
		if try(sub, "GET", p) != 404 {
			t.Errorf("%s must be hidden on the subscription host", p)
		}
	}
	if try(panel, "GET", "/admin") != 200 || try(panel, "POST", "/api/v1/user/auth/login") != 200 {
		t.Fatal("the panel host serves everything")
	}
	// user entrance: the user center moves to the subscription host
	site.UserPortalOnSubscription = true
	for _, p := range []string{"/user", "/login", "/assets/index.js", "/api/v1/user/auth/login", "/api/v1/system/info"} {
		if try(sub, "GET", p) != 200 {
			t.Errorf("%s must be served with the user entrance", p)
		}
	}
	for _, p := range []string{"/admin", "/api/v1/admin/servers", "/api/v1/setup", "/install-agent.sh", "/mcp"} {
		if try(sub, "GET", p) != 404 {
			t.Errorf("%s must stay hidden with the user entrance", p)
		}
	}
	site.BlockUserLoginOnPanel = true
	if try(panel, "POST", "/api/v1/user/auth/login") != 401 {
		t.Fatal("user login on the panel host must be refused like a wrong password")
	}
	if try(sub, "POST", "/api/v1/user/auth/login") != 200 {
		t.Fatal("user login on the entrance stays open")
	}
}

func TestCheckWithoutSeparateHost(t *testing.T) {
	items := Check(t.Context(), settings.Site{PublicURL: "https://panel.example.com", SubscriptionURL: "https://203.0.113.5"})
	if len(items) != 1 || items[0].OK {
		t.Fatalf("an IP is not a separate subscription domain: %+v", items)
	}
}

func TestLoginKinds(t *testing.T) {
	site := settings.Site{PublicURL: "https://panel.example.com", SubscriptionURL: "https://sub.another.net"}
	check := func(host string, wa, wu bool) {
		t.Helper()
		if a, u := LoginKinds(site, host); a != wa || u != wu {
			t.Errorf("%s: admins=%v users=%v, want %v %v", host, a, u, wa, wu)
		}
	}
	check("panel.example.com", true, true)
	check("sub.another.net", false, false) // no user entrance: nothing signs in there
	site.UserPortalOnSubscription = true
	check("sub.another.net", false, true) // never administrators
	site.BlockUserLoginOnPanel = true
	check("panel.example.com", true, false)
	check("sub.another.net:443", false, true)
	if a, u := LoginKinds(settings.Site{PublicURL: "https://p.example.com"}, "anything"); !a || !u {
		t.Error("without a separate subscription address everyone signs in everywhere")
	}
}
