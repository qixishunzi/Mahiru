package agentaddr

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNormalize(t *testing.T) {
	cases := map[string][2]string{
		"https://Agent.Example.com/":      {"https://Agent.Example.com", "agent.example.com"},
		"https://agent.example.com:443":   {"https://agent.example.com:443", "agent.example.com"},
		"http://203.0.113.5:1206":         {"http://203.0.113.5:1206", "203.0.113.5:1206"},
		"https://agent.example.com:8443/": {"https://agent.example.com:8443", "agent.example.com:8443"},
	}
	for in, want := range cases {
		base, host, err := Normalize(in)
		if err != nil || base != want[0] || host != want[1] {
			t.Errorf("%s: %q %q %v", in, base, host, err)
		}
	}
	for _, bad := range []string{"agent.example.com", "https://a.example/path", "ftp://a.example", "https://u@a.example"} {
		if _, _, err := Normalize(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	agentURL, publicURL := "https://agent.example.com", "https://panel.example.com"
	e := gin.New()
	e.Use(Guard(func() (string, string) { return agentURL, publicURL }))
	e.NoRoute(func(c *gin.Context) { c.String(200, "ok") })
	try := func(host, path string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	if try("agent.example.com", "/admin") != 404 || try("agent.example.com", "/") != 404 {
		t.Fatal("the agent address must not show the panel")
	}
	if try("agent.example.com", "/api/agent/v1/ws") != 200 || try("agent.example.com:443", "/install-agent.sh") != 200 {
		t.Fatal("agent traffic must pass on the agent address")
	}
	if try("panel.example.com", "/admin") != 200 || try("panel.example.com", "/api/agent/v1/poll") != 200 {
		t.Fatal("the panel address serves everything, agents included (fallback)")
	}
	// same host for both: nothing is hidden
	agentURL = publicURL
	if try("panel.example.com", "/admin") != 200 {
		t.Fatal("an agent address equal to the panel address hides nothing")
	}
}
