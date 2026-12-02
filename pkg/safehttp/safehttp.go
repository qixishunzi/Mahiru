// Package safehttp provides an HTTP client hardened against SSRF: every dialed
// address is checked after DNS resolution (defeating DNS rebinding), redirects
// are limited and re-checked, and response bodies are size-limited.
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlockedAddress is returned when a destination resolves to a forbidden address.
var ErrBlockedAddress = errors.New("safehttp: destination address is not allowed")

// ErrTooLarge is returned when the response body exceeds the limit.
var ErrTooLarge = errors.New("safehttp: response body too large")

// Options configures a client.
type Options struct {
	Timeout      time.Duration // whole request, default 15s
	MaxBodyBytes int64         // default 10 MiB
	MaxRedirects int           // default 3
	AllowPrivate bool          // allow private/loopback destinations (admin opt-in only)
	UserAgent    string
}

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
	dialer := NewDialer(10*time.Second, o.AllowPrivate)
	tr := &http.Transport{
		Proxy:                 nil, // never use environment proxies for outbound fetches
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: o.Timeout,
	}
	hc := &http.Client{
		Transport: tr,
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
