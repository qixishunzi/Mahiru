package safehttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestIsPublic(t *testing.T) {
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"8.8.8.8", true},
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"10.1.2.3", false},
		{"::1", false},
		{"::ffff:127.0.0.1", false},
		{"2002:7f00:1::", false},     // 6to4 for 127.0.0.1
		{"2002:0808:0808::1", false}, // 6to4 is refused as a whole
		{"::7f00:1", false},          // IPv4-compatible 127.0.0.1
		{"::a00:1", false},           // IPv4-compatible 10.0.0.1
		{"::808:808", false},         // IPv4-compatible, even for a public IPv4
		{"fe80::1%eth0", false},
		{"fd00::1%1", false},
	} {
		if got := IsPublic(netip.MustParseAddr(tc.ip)); got != tc.want {
			t.Errorf("IsPublic(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestDialControlRefusesPrivate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := NewDialer(time.Second, false).DialContext(ctx, "tcp", ln.Addr().String()); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("dial to loopback: err = %v, want ErrBlockedAddress", err)
	}
	c, err := NewDialer(time.Second, true).DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial with allowPrivate: %v", err)
	}
	c.Close()
}

func TestNewHTTPClientRefusesPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	hc := NewHTTPClient(Options{Timeout: 5 * time.Second})
	resp, err := hc.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("request to loopback succeeded")
	}
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	resp, err = NewHTTPClient(Options{AllowPrivate: true}).Get(srv.URL)
	if err != nil {
		t.Fatalf("allow private: %v", err)
	}
	resp.Body.Close()
}

func startMockDNSServer(t *testing.T, records map[string]netip.Addr) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if err := msg.Unpack(buf[:n]); err != nil || len(msg.Questions) == 0 {
				continue
			}
			q := msg.Questions[0]
			resp := dnsmessage.Message{
				Header: dnsmessage.Header{
					ID:       msg.Header.ID,
					Response: true,
				},
				Questions: msg.Questions,
			}
			host := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
			if ip, ok := records[host]; ok {
				if q.Type == dnsmessage.TypeA && ip.Is4() {
					resp.Answers = append(resp.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AResource{A: ip.As4()},
					})
				} else if q.Type == dnsmessage.TypeAAAA && ip.Is6() {
					resp.Answers = append(resp.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AAAAResource{AAAA: ip.As16()},
					})
				}
			}
			if pkt, err := resp.Pack(); err == nil {
				_, _ = pc.WriteTo(pkt, addr)
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestFakeIPFallbackResolvesPublicAndBlocksSSRF(t *testing.T) {
	dnsAddr := startMockDNSServer(t, map[string]netip.Addr{
		"github.example.com":   netip.MustParseAddr("140.82.121.6"),
		"loopback.attacker.io": netip.MustParseAddr("127.0.0.1"),
		"private.attacker.io":  netip.MustParseAddr("10.0.0.1"),
		"metadata.attacker.io": netip.MustParseAddr("169.254.169.254"),
		"fakeip.attacker.io":   netip.MustParseAddr("198.18.0.1"),
	})

	origLookup := systemLookupIP
	origFallback := FallbackDNSServers
	origDoH := FallbackDoHURLs
	t.Cleanup(func() {
		systemLookupIP = origLookup
		FallbackDNSServers = origFallback
		FallbackDoHURLs = origDoH
	})

	// Simulate Clash/Mihomo/Sing-box TUN Fake-IP poisoning system DNS to 198.18.0.x
	systemLookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.18.0.42")}, nil
	}
	FallbackDNSServers = []string{dnsAddr}
	FallbackDoHURLs = nil

	ctx := context.Background()
	// 1. Legitimate public domain poisoned by Fake-IP resolves to its real public IP!
	addrs, err := resolveDomainAddrs(ctx, "github.example.com")
	if err != nil || len(addrs) != 1 || addrs[0] != netip.MustParseAddr("140.82.121.6") {
		t.Fatalf("expected real public IP 140.82.121.6 from fallback DNS, got %v (err=%v)", addrs, err)
	}

	// 2. Attacker domains whose real A records point to loopback, RFC1918, cloud metadata, or 198.18.0.1 MUST be blocked!
	for _, badHost := range []string{"loopback.attacker.io", "private.attacker.io", "metadata.attacker.io", "fakeip.attacker.io"} {
		if got, err := resolveDomainAddrs(ctx, badHost); !errors.Is(err, ErrBlockedAddress) {
			t.Fatalf("host %s should be blocked with ErrBlockedAddress, got addrs=%v err=%v", badHost, got, err)
		}
	}

	// 3. Literal Fake-IP URL (http://198.18.0.1/) MUST always be blocked even without touching DNS
	if _, err := safeDialContext(ctx, NewDialer(time.Second, false), false, "tcp", "198.18.0.1:80"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("literal 198.18.0.1 must be blocked, got %v", err)
	}
}

func TestEnvProxyAllowedForPublicAndBlockedForSSRF(t *testing.T) {
	proxyHit := false
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHit = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-proxy:" + r.URL.Host))
	}))
	defer proxySrv.Close()

	origLookup := systemLookupIP
	t.Cleanup(func() { systemLookupIP = origLookup })
	systemLookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host == "public.example.org" {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
		if host == "internal.attacker.org" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		}
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}

	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("NO_PROXY", "")

	c := New(Options{Timeout: 5 * time.Second})
	// Public hostname goes cleanly through local HTTP_PROXY
	body, _, code, err := c.Get(context.Background(), "http://public.example.org/hello", nil)
	if err != nil || code != 200 || !proxyHit || string(body) != "via-proxy:public.example.org" {
		t.Fatalf("expected request via HTTP_PROXY to succeed, got code=%d body=%q err=%v", code, string(body), err)
	}

	// Private / metadata targets MUST still be blocked with ErrBlockedAddress (no SSRF via local proxy!)
	for _, blockedURL := range []string{"http://169.254.169.254/latest/meta-data", "http://10.0.0.1/admin", "http://internal.attacker.org/secret"} {
		if _, _, _, err := c.Get(context.Background(), blockedURL, nil); !errors.Is(err, ErrBlockedAddress) {
			t.Fatalf("SSRF target %s via HTTP_PROXY should fail with ErrBlockedAddress, got %v", blockedURL, err)
		}
	}
}
