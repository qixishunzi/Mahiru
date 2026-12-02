package certificate

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-acme/lego/v4/lego"

	"mahiru/pkg/safehttp"
)

func TestValidateCAURL(t *testing.T) {
	for _, ok := range []string{"", "https://acme-v02.api.letsencrypt.org/directory", "https://acme.zerossl.com/v2/DV90"} {
		if err := validateCAURL(ok); err != nil {
			t.Errorf("validateCAURL(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{
		"http://acme.example/directory",
		"ftp://acme.example/",
		"acme.example/directory",
		"https:///directory",
		"https://user:pass@acme.example/directory",
		"https://127.0.0.1:14000/dir",
		"https://[::1]/dir",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.5/dir",
		"https://localhost/dir",
		"https://ca.localhost/dir",
	} {
		if err := validateCAURL(bad); err == nil {
			t.Errorf("validateCAURL(%q) accepted", bad)
		}
	}
}

// The ACME client must not reach private addresses even when the URL itself
// passed validation (a public-looking name resolving to a private address).
func TestACMEClientRefusesPrivateDial(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer srv.Close()

	hc := acmeHTTPClient()
	if _, err := hc.Get(srv.URL); !errors.Is(err, safehttp.ErrBlockedAddress) {
		t.Fatalf("direct request: err = %v, want ErrBlockedAddress", err)
	}

	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := lego.NewConfig(&acmeUser{Email: "a@example.com", key: pk})
	cfg.CADirURL = srv.URL + "/directory"
	cfg.HTTPClient = acmeHTTPClient()
	if _, err := lego.NewClient(cfg); err == nil || !errors.Is(err, safehttp.ErrBlockedAddress) {
		t.Fatalf("lego.NewClient: err = %v, want ErrBlockedAddress", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("private CA was contacted %d times", n)
	}
}
