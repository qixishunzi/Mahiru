package tlspin

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// An agent may only pin the panel's certificate when the address it uses
// serves that certificate (not a CDN's or a proxy's).
func TestServedPin(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	want := Pin(srv.Certificate())
	if got := ServedPin(srv.URL); got != want {
		t.Fatalf("served pin %q, want %q", got, want)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	if _, err := Generate(certFile, keyFile, []string{"127.0.0.1"}, 1); err != nil {
		t.Fatal(err)
	}
	kp, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	other.TLS = &tls.Config{Certificates: []tls.Certificate{kp}}
	other.StartTLS()
	defer other.Close()
	if ServedPin(other.URL) == want {
		t.Fatal("another server's certificate matched")
	}
	if ServedPin("http://127.0.0.1:1") != "" || ServedPin("https://127.0.0.1:1") != "" {
		t.Fatal("plain http or an unreachable address has no pin")
	}
}
