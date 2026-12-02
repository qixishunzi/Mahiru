package certificate

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-acme/lego/v4/challenge/http01"
)

// The challenge route must match real tokens (lego's ChallengePath turns a
// route pattern like ":token" into ".../invalid", which matched nothing).
func TestChallengeRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	m := &module{}
	e := gin.New()
	e.GET(http01.PathPrefix+":token", m.serveChallenge)
	e.NoRoute(func(c *gin.Context) { c.String(200, "<!doctype html>") })
	const token = "7BhcX2k8VANQqtzA49z2x6KufrhpPNK3qSSWQ8ixn2A"
	if err := (http01Provider{m: m}).Present("test.example", token, token+".thumbprint"); err != nil {
		t.Fatal(err)
	}
	get := func(p string) (int, string) {
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w.Code, w.Body.String()
	}
	if code, body := get(http01.ChallengePath(token)); code != 200 || body != token+".thumbprint" {
		t.Fatalf("pending challenge: %d %q", code, body)
	}
	if code, body := get(http01.PathPrefix + "unknown-token"); code != 404 || body != "" {
		t.Fatalf("unknown token: %d %q", code, body)
	}
	if err := (http01Provider{m: m}).CleanUp("test.example", token, ""); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(http01.ChallengePath(token)); code != 404 {
		t.Fatalf("after cleanup: %d", code)
	}
}
