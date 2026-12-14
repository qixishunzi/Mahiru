// Package safehttp provides an HTTP client hardened against SSRF: every dialed
// address is checked after DNS resolution (defeating DNS rebinding), redirects
// are limited and re-checked, and response bodies are size-limited.
package safehttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/http/httpproxy"
)

// ErrBlockedAddress is returned when a destination resolves to a forbidden address.
var ErrBlockedAddress = errors.New("safehttp: destination address is not allowed")

// ErrTooLarge is returned when the response body exceeds the limit.
var ErrTooLarge = errors.New("safehttp: response body too large")

// Options configures a client.
type Options struct {
	Timeout         time.Duration // whole request, default 15s
	MaxBodyBytes    int64         // default 10 MiB
	MaxRedirects    int           // default 3
	AllowPrivate    bool          // allow private/loopback destinations (admin opt-in only)
	DisableEnvProxy bool          // ignore HTTP_PROXY / HTTPS_PROXY environment variables
	UserAgent       string
}

type proxyTargetKey struct{}
type proxyURLKey struct{}

type safeRoundTripper struct {
	tr           *http.Transport
	proxyFunc    func(*url.URL) (*url.URL, error)
	allowPrivate bool
	userAgent    string
}

func (s *safeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, errors.New("safehttp: only http and https are allowed")
	}
	if s.userAgent != "" && req.Header.Get("User-Agent") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", s.userAgent)
	}
	if s.proxyFunc != nil {
		pu, err := s.proxyFunc(req.URL)
		if err != nil {
			return nil, err
		}
		if pu != nil {
			if !s.allowPrivate {
				if err := verifyTargetPublic(req.Context(), req.URL.Hostname()); err != nil {
					return nil, err
				}
			}
			proxyHost := pu.Host
			if pu.Port() == "" {
				defPort := "80"
				if strings.EqualFold(pu.Scheme, "https") {
					defPort = "443"
				} else if strings.HasPrefix(strings.ToLower(pu.Scheme), "socks") {
					defPort = "1080"
				}
				proxyHost = net.JoinHostPort(pu.Hostname(), defPort)
			}
			ctx := context.WithValue(req.Context(), proxyURLKey{}, pu)
			ctx = context.WithValue(ctx, proxyTargetKey{}, proxyHost)
			req = req.WithContext(ctx)
		}
	}
	return s.tr.RoundTrip(req)
}

var (
	fakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

	// FallbackDNSServers are public DNS resolvers queried directly when the host's
	// system DNS returns a Fake-IP (198.18.0.0/15, e.g. Clash/Mihomo/Sing-box TUN).
	FallbackDNSServers = []string{"1.1.1.1:53", "223.5.5.5:53", "8.8.8.8:53"}

	// FallbackDoHURLs are RFC 8484 DNS-over-HTTPS endpoints (literal public IPs)
	// used when port 53 itself is hijacked by a local Fake-IP TUN gateway.
	FallbackDoHURLs = []string{"https://1.1.1.1/dns-query", "https://223.5.5.5/dns-query"}

	// systemLookupIP resolves hostnames via the system resolver (overridden in tests).
	systemLookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
)

// Client wraps http.Client with limits.
type Client struct {
	hc   *http.Client
	opts Options
}

// New creates a client.
func New(o Options) *Client {
	if o.Timeout == 0 {
		o.Timeout = 15 * time.Second
	}
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = 10 << 20
	}
	if o.MaxRedirects == 0 {
		o.MaxRedirects = 3
	}
	if o.UserAgent == "" {
		o.UserAgent = "Mahiru"
	}
	rawDialer := NewDialer(10*time.Second, o.AllowPrivate)
	proxyDialer := NewDialer(10*time.Second, true)
	var proxyFunc func(*url.URL) (*url.URL, error)
	if !o.DisableEnvProxy {
		proxyFunc = httpproxy.FromEnvironment().ProxyFunc()
	}
	tr := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if pu, _ := req.Context().Value(proxyURLKey{}).(*url.URL); pu != nil {
				return pu, nil
			}
			return nil, nil
		},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if authorizedProxy, _ := ctx.Value(proxyTargetKey{}).(string); authorizedProxy != "" && strings.EqualFold(address, authorizedProxy) {
				return proxyDialer.DialContext(ctx, network, address)
			}
			return safeDialContext(ctx, rawDialer, o.AllowPrivate, network, address)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: o.Timeout,
	}
	rt := &safeRoundTripper{
		tr:           tr,
		proxyFunc:    proxyFunc,
		allowPrivate: o.AllowPrivate,
		userAgent:    o.UserAgent,
	}
	hc := &http.Client{
		Transport: rt,
		Timeout:   o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= o.MaxRedirects {
				return fmt.Errorf("safehttp: stopped after %d redirects", o.MaxRedirects)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("safehttp: redirect to unsupported scheme")
			}
			return nil
		},
	}
	return &Client{hc: hc, opts: o}
}

// NewHTTPClient returns a plain *http.Client with the same protections as
// New (public-address check at dial time, no environment proxies, limited
// redirects to http(s) only) for libraries that need an *http.Client.
// Response bodies are not size-limited: read them with ReadLimited.
func NewHTTPClient(o Options) *http.Client { return New(o).hc }

// DialControl is a net.Dialer Control function that refuses connections to
// non-public addresses (unless allowPrivate). It runs after DNS resolution,
// so it also covers DNS rebinding.
func DialControl(allowPrivate bool) func(network, address string, _ syscall.RawConn) error {
	return func(network, address string, _ syscall.RawConn) error {
		if allowPrivate {
			return nil
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return ErrBlockedAddress
		}
		if !IsPublic(ip) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
		}
		return nil
	}
}

// NewDialer returns a TCP dialer that applies DialControl.
func NewDialer(timeout time.Duration, allowPrivate bool) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: DialControl(allowPrivate)}
}

// Do performs a request, enforcing scheme restrictions.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, errors.New("safehttp: only http and https are allowed")
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.opts.UserAgent)
	}
	return c.hc.Do(req)
}

// Get fetches a URL and returns the body (size-limited) and response headers.
func (c *Client) Get(ctx context.Context, url string, headers map[string]string) ([]byte, http.Header, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	body, err := ReadLimited(resp.Body, c.opts.MaxBodyBytes)
	return body, resp.Header, resp.StatusCode, err
}

// ReadLimited reads at most limit bytes, returning ErrTooLarge if exceeded.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/96", // IPv4-compatible (deprecated; covers :: and ::1)
		"::/128", "::1/128", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
		"2001::/23", "2001:db8::/32",
		"2002::/16", // 6to4: embeds an IPv4 address that may be private
		"fc00::/7", "fe80::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsPublic reports whether ip is a globally routable unicast address.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("") // zoned addresses never match a prefix
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func isFakeIP(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return ip.IsValid() && fakeIPPrefix.Contains(ip)
}

func allowFakeIPEnv() bool {
	v := strings.TrimSpace(os.Getenv("MAHIRU_ALLOW_FAKEIP"))
	return v == "1" || strings.EqualFold(v, "true")
}

// verifyTargetPublic ensures a target hostname or IP literal does not resolve
// to a private/loopback/metadata address before routing through an env proxy.
func verifyTargetPublic(ctx context.Context, host string) error {
	if host == "" {
		return ErrBlockedAddress
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsPublic(ip) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
		}
		return nil
	}
	addrs, err := resolveDomainAddrs(ctx, host)
	if err != nil {
		if errors.Is(err, ErrBlockedAddress) {
			return err
		}
		// When an explicit HTTP(S)_PROXY is configured and local DNS cannot resolve
		// external domains (common behind restricted firewalls), let the proxy resolve
		// the non-literal external hostname remotely.
		return nil
	}
	for _, ip := range addrs {
		if !IsPublic(ip) && !(isFakeIP(ip) && allowFakeIPEnv()) {
			return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
		}
	}
	return nil
}

func safeDialContext(ctx context.Context, d *net.Dialer, allowPrivate bool, network, address string) (net.Conn, error) {
	if allowPrivate {
		return d.DialContext(ctx, network, address)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	// Literal IP addresses never trigger Fake-IP DNS fallback: http://198.18.0.1/ stays blocked.
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsPublic(ip) {
			return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
		}
		return d.DialContext(ctx, network, address)
	}
	addrs, err := resolveDomainAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range addrs {
		dialer := d
		if isFakeIP(ip) && allowFakeIPEnv() {
			dialer = NewDialer(d.Timeout, true)
		} else if !IsPublic(ip) {
			lastErr = fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrBlockedAddress
}

// resolveDomainAddrs resolves a domain hostname and transparently recovers real
// public IPs via fallback DNS / DoH when system DNS is poisoned with Fake-IP (198.18.0.0/15).
func resolveDomainAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, err := systemLookupIP(ctx, host)
	if err != nil {
		return nil, err
	}
	hasFake := false
	var pub []netip.Addr
	var blocked netip.Addr
	for _, ip := range addrs {
		ip = ip.Unmap().WithZone("")
		if IsPublic(ip) {
			pub = append(pub, ip)
		} else if isFakeIP(ip) {
			hasFake = true
		} else if !blocked.IsValid() {
			blocked = ip
		}
	}
	// Any non-FakeIP private/loopback/link-local/metadata record blocks immediately.
	if blocked.IsValid() {
		return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, blocked)
	}
	if len(pub) > 0 {
		return pub, nil
	}
	if !hasFake {
		return nil, ErrBlockedAddress
	}

	// System DNS returned Fake-IP (198.18.0.0/15) for this domain: query real public DNS!
	realAddrs, ferr := fallbackLookupPublicDNS(ctx, host)
	if ferr == nil && len(realAddrs) > 0 {
		var realPub []netip.Addr
		for _, ip := range realAddrs {
			ip = ip.Unmap().WithZone("")
			if !IsPublic(ip) {
				return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
			}
			realPub = append(realPub, ip)
		}
		return realPub, nil
	}
	if errors.Is(ferr, ErrBlockedAddress) {
		return nil, ferr
	}
	if allowFakeIPEnv() {
		return addrs, nil
	}
	return nil, fmt.Errorf("%w: fake-ip %v (fallback DNS failed: %v)", ErrBlockedAddress, addrs[0], ferr)
}

func fallbackLookupPublicDNS(ctx context.Context, host string) ([]netip.Addr, error) {
	qName, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return nil, err
	}
	qTypes := []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}
	var lastErr error

	// 1. Try direct UDP/TCP queries to FallbackDNSServers
	for _, srv := range FallbackDNSServers {
		var found []netip.Addr
		hijackedFake := false
		for _, qt := range qTypes {
			ips, err := queryDNSServer(ctx, srv, qName, qt)
			if err != nil {
				lastErr = err
				continue
			}
			for _, ip := range ips {
				if isFakeIP(ip) {
					hijackedFake = true
					continue
				}
				if !IsPublic(ip) {
					return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
				}
				found = append(found, ip)
			}
		}
		if len(found) > 0 && !hijackedFake {
			return found, nil
		}
	}

	// 2. If port 53 is also intercepted by TUN dns-hijack, query DoH on port 443
	for _, dohURL := range FallbackDoHURLs {
		var found []netip.Addr
		for _, qt := range qTypes {
			ips, err := queryDoHServer(ctx, dohURL, qName, qt)
			if err != nil {
				lastErr = err
				continue
			}
			for _, ip := range ips {
				if !IsPublic(ip) {
					return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
				}
				found = append(found, ip)
			}
		}
		if len(found) > 0 {
			return found, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no public A/AAAA records")
	}
	return nil, lastErr
}

func buildDNSQuery(name dnsmessage.Name, qtype dnsmessage.Type) ([]byte, error) {
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{ID: 0x4d68, RecursionDesired: true},
		Questions: []dnsmessage.Question{{
			Name:  name,
			Type:  qtype,
			Class: dnsmessage.ClassINET,
		}},
	}
	return msg.Pack()
}

func parseDNSAnswers(pkt []byte) ([]netip.Addr, error) {
	var p dnsmessage.Parser
	hdr, err := p.Start(pkt)
	if err != nil {
		return nil, err
	}
	if hdr.RCode != dnsmessage.RCodeSuccess && hdr.RCode != dnsmessage.RCodeNameError {
		return nil, fmt.Errorf("dns rcode %v", hdr.RCode)
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, err
	}
	var out []netip.Addr
	for {
		ah, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch ah.Type {
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom4(r.A))
		case dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom16(r.AAAA))
		default:
			if err := p.SkipAnswer(); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func queryDNSServer(ctx context.Context, server string, name dnsmessage.Name, qtype dnsmessage.Type) ([]netip.Addr, error) {
	pkt, err := buildDNSQuery(name, qtype)
	if err != nil {
		return nil, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(qctx, "udp", server)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := qctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(pkt); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return parseDNSAnswers(buf[:n])
}

func queryDoHServer(ctx context.Context, dohURL string, name dnsmessage.Name, qtype dnsmessage.Type) ([]netip.Addr, error) {
	pkt, err := buildDNSQuery(name, qtype)
	if err != nil {
		return nil, err
	}
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(qctx, http.MethodPost, dohURL, bytes.NewReader(pkt))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	tr := &http.Transport{
		Proxy:             nil,
		DialContext:       NewDialer(3*time.Second, false).DialContext,
		ForceAttemptHTTP2: true,
	}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr, Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh http %d", resp.StatusCode)
	}
	raw, err := ReadLimited(resp.Body, 64<<10)
	if err != nil {
		return nil, err
	}
	return parseDNSAnswers(raw)
}
