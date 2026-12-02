package panel

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChallengeHandler(t *testing.T) {
	panel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("token-proof")) })
	for _, c := range []struct {
		port, host, path, want string
		code                   int
	}{
		{"443", "test.example", "/.well-known/acme-challenge/abc", "", 200},
		{"443", "test.example", "/admin?x=1", "https://test.example/admin?x=1", 301},
		{"443", "test.example:80", "/", "https://test.example/", 301},
		{"1206", "203.0.113.5", "/login", "https://203.0.113.5:1206/login", 301},
		{"443", "[2001:db8::1]:80", "/", "https://[2001:db8::1]/", 301},
	} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		challengeHandler(panel, c.port).ServeHTTP(w, r)
		if w.Code != c.code {
			t.Fatalf("%s %s: code %d", c.host, c.path, w.Code)
		}
		if c.code == 200 && w.Body.String() != "token-proof" {
			t.Fatalf("challenge not passed to the panel: %q", w.Body.String())
		}
		if c.code == 301 && w.Header().Get("Location") != c.want {
			t.Fatalf("%s %s: redirect to %q, want %q", c.host, c.path, w.Header().Get("Location"), c.want)
		}
	}
}
