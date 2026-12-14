package tlspin

import (
	"crypto/tls"
	"net"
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

func TestServedPinNoHairpinVPCFallback(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	wantPin, err := Generate(certFile, keyFile, []string{"192.0.2.55", "panel.vpc.invalid", "panel.vpc.example"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	kp, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	localSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	localSrv.TLS = &tls.Config{Certificates: []tls.Certificate{kp}}
	localSrv.StartTLS()
	defer localSrv.Close()

	_, port, err := net.SplitHostPort(localSrv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	SetLocalTLS(":"+port, certFile)
	t.Cleanup(func() { SetLocalTLS("", "") })

	// panel.vpc.invalid fails external dial immediately (simulating non-hairpin cloud VPC public host),
	// so ServedPin falls back to dialing the local TLS listener on 127.0.0.1:<port>!
	if got := ServedPin("https://panel.vpc.invalid:" + port); got != wantPin {
		t.Fatalf("expected non-hairpin VPC fallback pin %q, got %q", wantPin, got)
	}

	// Even when the local listener is closed (e.g. before Serve starts), matching port falls back to certFile SPKI pin
	localSrv.Close()
	SetLocalTLS(":19443", certFile)
	if got := ServedPin("https://panel.vpc.example:19443"); got != wantPin {
		t.Fatalf("expected certFile fallback pin %q, got %q", wantPin, got)
	}
}
