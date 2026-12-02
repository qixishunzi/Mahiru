package agentaddr

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// The agent address is recognised however the Host header spells it.
func TestGuardHostSpellings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(Guard(func() (string, string) { return "https://Agent.example.com", "https://panel.example.com" }))
	e.NoRoute(func(c *gin.Context) { c.String(200, "ok") })
	try := func(host, path string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	for _, h := range []string{"agent.example.com.", "AGENT.example.com", "agent.example.com:8443", "agent.example.com.:443", "agent.example.com:1"} {
		if try(h, "/admin") != 404 || try(h, "/api/v1/admin/auth/me") != 404 {
			t.Errorf("%q: the agent address must not show the panel", h)
		}
		if try(h, "/api/agent/v1/ws") != 200 {
			t.Errorf("%q: agent traffic must pass", h)
		}
	}
	if try("panel.example.com.", "/admin") != 200 {
		t.Fatal("the panel address serves the panel")
	}
	if !sameHost("Agent.Example.com.", "agent.example.com") || !sameHost("agent.example.com.:8443", "agent.example.com:8443") {
		t.Error("a trailing dot or another case names the same host")
	}
	if sameHost("agent.example.com:8443", "agent.example.com") {
		t.Error("the switch check still tells ports apart")
	}
}
