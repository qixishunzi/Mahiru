// Package hostguard keeps the panel off the subscription address. With a
// subscription address of its own (系统 → 站点设置 → 订阅地址), that host
// serves subscriptions (and the rule sets they reference) and nothing else:
// the panel, its API and the admin login answer 404 there, without a
// redirect that would name the panel's address. With the user entrance
// (用户入口) on, the user center is served there too, never the admin side;
// users can then be kept off the panel address altogether.
package hostguard

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/publicsuffix"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/settings"
	"mahiru/pkg/safehttp"
)

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return hostKey(u.Host, u.Scheme)
}

func hostKey(host, scheme string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, p, err := net.SplitHostPort(host); err == nil && ((p == "443" && scheme != "http") || (p == "80" && scheme != "https")) {
		return h
	}
	return host
}

// nameKey is the name part of a host for comparisons: lower case, without
// the port, the IPv6 brackets or a trailing dot. "Sub.Example.com.:8443"
// and "sub.example.com" name the same site, so a request must not get
// past the address rules by spelling the host another way.
func nameKey(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return strings.TrimRight(host, ".")
}

// nameOf is the nameKey of a configured URL ("" when unset or invalid).
func nameOf(raw string) string {
	if h := hostOf(raw); h != "" {
		return nameKey(h)
	}
	return ""
}

// Rules decides what a request on host may reach.
type Rules struct {
	SubPrefix string // subscription path prefix (config), e.g. /sub
}

func hasPrefix(p string, prefixes ...string) bool {
	for _, x := range prefixes {
		if p == strings.TrimSuffix(x, "/") || strings.HasPrefix(p, x) {
			return true
		}
	}
	return false
}

// allowedOnSub is what the subscription host serves.
func (r Rules) allowedOnSub(p string, portal bool) bool {
	// subscriptions, short links, the rule sets they point to, ACME checks
	if hasPrefix(p, strings.TrimSuffix(r.SubPrefix, "/")+"/", "/s/", "/rules/", "/.well-known/acme-challenge/") {
		return true
	}
	if !portal {
		return false
	}
	// the user center: everything but the admin side and the agent / setup endpoints
	return !hasPrefix(p, "/admin", "/api/v1/admin", "/api/v1/setup", "/api/agent/", "/install-agent.sh", "/mcp", "/api/openapi.json")
}

// LoginKinds says which accounts may sign in on a request's host with the
// shared login (POST /api/v1/auth/login): never administrators on a separate
// subscription address; users not on the panel address when "no user login
// on the panel address" is on.
func LoginKinds(s settings.Site, reqHost string) (admins, users bool) {
	sub, pub := nameOf(s.SubscriptionURL), nameOf(s.PublicURL)
	if sub == "" || sub == pub {
		return true, true
	}
	if nameKey(reqHost) == sub {
		return false, s.UserPortalOnSubscription
	}
	return true, !(s.UserPortalOnSubscription && s.BlockUserLoginOnPanel)
}

// Middleware applies the rules.
func Middleware(site func() settings.Site, r Rules) gin.HandlerFunc {
	return func(c *gin.Context) {
		s := site()
		sub, pub := nameOf(s.SubscriptionURL), nameOf(s.PublicURL)
		if sub == "" || sub == pub {
			c.Next()
			return
		}
		host := nameKey(c.Request.Host)
		p := c.Request.URL.Path
		switch {
		case host == sub && !r.allowedOnSub(p, s.UserPortalOnSubscription):
			c.AbortWithStatus(http.StatusNotFound)
			return
		case host != sub && s.UserPortalOnSubscription && s.BlockUserLoginOnPanel && p == "/api/v1/user/auth/login":
			// answered like a wrong password: nothing tells there is another address
			httpx.Fail(c, auth.ErrInvalidCredentials)
			c.Abort()
			return
		}
		c.Next()
	}
}

// --- 隐藏主控地址检查 -----------------------------------------------------------

// Item is one check.
type Item struct {
	Key     string `json:"key"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning,omitempty"` // not passing, but not fatal
	Detail  string `json:"detail,omitempty"`
}

// Register mounts the check.
func Register(d *deps.Deps) {
	d.Admin.POST("/settings/hide-panel/check", auth.Perm("settings:read"), httpx.Handler(func(c *gin.Context) error {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
		defer cancel()
		httpx.OK(c, gin.H{"items": Check(ctx, d.Settings.Site())})
		return nil
	}))
}

// Check looks for the ways the subscription address gives the panel away.
// It sends requests out (DNS, a TLS connection to the subscription address),
// so it runs only when asked.
func Check(ctx context.Context, s settings.Site) []Item {
	sub, pub := hostOf(s.SubscriptionURL), hostOf(s.PublicURL)
	subName, pubName := hostname(sub), hostname(pub)
	var out []Item
	separate := Item{Key: "separate", OK: sub != "" && sub != pub && net.ParseIP(subName) == nil}
	if !separate.OK {
		separate.Detail = "set a subscription address with its own domain name (not an IP, not the panel's)"
	}
	out = append(out, separate)
	if !separate.OK || pubName == "" {
		return out
	}
	// different registered domain: certificate transparency logs list every name of a domain
	sd, _ := publicsuffix.EffectiveTLDPlusOne(subName)
	pd, _ := publicsuffix.EffectiveTLDPlusOne(pubName)
	out = append(out, Item{Key: "other_domain", OK: sd == "" || sd != pd, Warning: sd != "" && sd == pd,
		Detail: map[bool]string{true: "", false: "both are under " + sd + ": certificate logs list them together"}[sd == "" || sd != pd]})
	// the subscription name must not resolve to the panel's addresses
	subIPs, err := net.DefaultResolver.LookupHost(ctx, subName)
	dns := Item{Key: "dns"}
	if err != nil {
		dns.Detail = "DNS: " + err.Error()
	} else {
		pubIPs := []string{pubName}
		if net.ParseIP(pubName) == nil {
			pubIPs, _ = net.DefaultResolver.LookupHost(ctx, pubName)
		}
		dns.OK = true
		for _, a := range subIPs {
			for _, b := range pubIPs {
				if a == b {
					dns.OK, dns.Detail = false, a+" is also the panel's address: put a CDN or a front server before it"
				}
			}
		}
	}
	out = append(out, dns)
	// the certificate served on the subscription name must not cover the panel's
	cert := Item{Key: "certificate"}
	if leaf, err := peerCertificate(ctx, "https://"+sub+"/"); err != nil {
		cert.Detail = err.Error()
	} else if leaf.VerifyHostname(pubName) == nil {
		cert.Detail = "the certificate on " + subName + " also covers " + pubName + ": use a certificate of its own"
	} else {
		cert.OK = true
	}
	out = append(out, cert)
	return out
}

func hostname(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(hostport, "[]")
}

// peerCertificate is the leaf certificate a URL presents (verified as usual).
func peerCertificate(ctx context.Context, u string) (*leafCert, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := safehttp.New(safehttp.Options{Timeout: 15 * time.Second, MaxRedirects: 1}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTPS to the subscription address failed: %v", err)
	}
	resp.Body.Close()
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return nil, errors.New("the subscription address does not answer over HTTPS")
	}
	return &leafCert{state: resp.TLS}, nil
}

type leafCert struct{ state *tls.ConnectionState }

// VerifyHostname reports whether the leaf certificate is valid for name.
func (l *leafCert) VerifyHostname(name string) error {
	return l.state.PeerCertificates[0].VerifyHostname(name)
}
