// Package realip finds the address of the visitor behind reverse proxies and
// CDNs (Cloudflare, EdgeOne, Alibaba ESA, any header) without letting a
// visitor choose it.
//
// The connection's peer and the X-Forwarded-For hops (right to left) form a
// chain. Local proxies (loopback and config trusted_proxies) are skipped;
// the first other hop is the edge. When the edge is a trusted
// CDN address (Cloudflare's published ranges in auto / cloudflare mode, the
// ranges the administrator entered, or anyone with "trust all"), the CDN's
// client header names the visitor; otherwise the edge is the visitor. The
// middleware writes the result into Request.RemoteAddr, so gin's ClientIP
// (with no trusted proxies of its own) returns it everywhere.
package realip

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/pkg/safehttp"
)

// Modes.
const (
	ModeAuto       = ""           // proxies + Cloudflare
	ModeDirect     = "direct"     // no proxy: the connection's address
	ModeProxy      = "proxy"      // Nginx / Caddy / …: X-Forwarded-For, X-Real-IP
	ModeCloudflare = "cloudflare" // CF-Connecting-IP
	ModeEdgeOne    = "edgeone"    // EO-Connecting-IP
	ModeESA        = "esa"        // ali-real-client-ip (Alibaba ESA)
	ModeHeader     = "header"     // a header of the administrator's choice
)

// Modes lists the valid modes (auto is "").
var Modes = []string{ModeAuto, ModeDirect, ModeProxy, ModeCloudflare, ModeEdgeOne, ModeESA, ModeHeader}

// Config is the administrator's choice (site settings).
type Config struct {
	Mode     string
	Header   string   // ModeHeader
	Trusted  []string // CDN / proxy ranges (CIDR or address)
	TrustAll bool     // the origin only accepts the CDN (firewall)
}

const (
	peerKey  = "mahiru.peer"
	httpsKey = "mahiru.https"
	maxHops  = 20
)

//go:embed cloudflare.txt
var cloudflareDefault []byte

// Resolver resolves visitor addresses.
type Resolver struct {
	config func() Config
	local  []*net.IPNet // config file trusted_proxies
	cf     atomic.Pointer[[]*net.IPNet]
	cache  string // file keeping the last downloaded Cloudflare ranges
}

// New creates a resolver; trustedProxies come from the config file.
func New(config func() Config, trustedProxies []string, dataDir string) *Resolver {
	r := &Resolver{config: config, local: ParseNets(trustedProxies)}
	if dataDir != "" {
		r.cache = filepath.Join(dataDir, "cloudflare-ips.txt")
	}
	cf := ParseNets(lines(cloudflareDefault))
	if r.cache != "" {
		if b, err := os.ReadFile(r.cache); err == nil {
			if n := ParseNets(lines(b)); len(n) > 0 {
				cf = n
			}
		}
	}
	r.cf.Store(&cf)
	return r
}

// ParseNets parses CIDRs and single addresses; invalid entries are skipped.
func ParseNets(list []string) []*net.IPNet {
	var out []*net.IPNet
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if !strings.Contains(s, "/") {
			if ip := net.ParseIP(s); ip != nil {
				if ip.To4() != nil {
					s += "/32"
				} else {
					s += "/128"
				}
			}
		}
		if _, n, err := net.ParseCIDR(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ValidNets reports the first entry that is neither a CIDR nor an address.
func ValidNets(list []string) (bad string, ok bool) {
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if len(ParseNets([]string{s})) == 0 {
			return s, false
		}
	}
	return "", true
}

func lines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func contains(nets []*net.IPNet, ip net.IP) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (r *Resolver) isLocal(ip net.IP) bool {
	return ip.IsLoopback() || contains(r.local, ip)
}

// headers are the client headers of a mode, in order.
func headers(c Config) []string {
	switch c.Mode {
	case ModeAuto, ModeCloudflare:
		return []string{"CF-Connecting-IP"}
	case ModeEdgeOne:
		return []string{"EO-Connecting-IP"}
	case ModeESA:
		return []string{"Ali-Real-Client-IP", "Ali-CDN-Real-IP"}
	case ModeHeader:
		if h := strings.TrimSpace(c.Header); h != "" {
			return []string{h}
		}
	}
	return nil
}

func parseIP(s string) net.IP {
	s = strings.TrimSpace(s)
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	return net.ParseIP(strings.Trim(s, "[]"))
}

// Result is how a request was resolved.
type Result struct {
	IP     net.IP
	Peer   net.IP
	Edge   net.IP // first hop that is not a local proxy
	ViaCDN bool   // the CDN header was used
}

// Resolve finds the visitor of a request.
func (r *Resolver) Resolve(req *http.Request) Result {
	cfg := r.config()
	peer := parseIP(req.RemoteAddr)
	res := Result{IP: peer, Peer: peer, Edge: peer}
	if peer == nil || cfg.Mode == ModeDirect {
		return res
	}
	trusted := ParseNets(cfg.Trusted)
	isCDN := func(ip net.IP) bool {
		if cfg.TrustAll || contains(trusted, ip) {
			return true
		}
		return (cfg.Mode == ModeAuto || cfg.Mode == ModeCloudflare) && contains(*r.cf.Load(), ip)
	}
	// peer, then X-Forwarded-For right to left
	chain := []net.IP{peer}
	if xff := req.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(strings.Join(xff, ","), ",")
		for i := len(parts) - 1; i >= 0 && len(chain) < maxHops; i-- {
			ip := parseIP(parts[i])
			if ip == nil {
				break // a malformed hop ends what can be believed
			}
			chain = append(chain, ip)
		}
	}
	i := 0
	for i < len(chain) && r.isLocal(chain[i]) {
		i++
	}
	if i == len(chain) {
		// only local proxies: X-Real-IP from a trusted local proxy, or the last hop named
		if r.isLocal(peer) {
			if xr := parseIP(req.Header.Get("X-Real-IP")); xr != nil {
				res.IP, res.Edge = xr, xr
				return res
			}
		}
		res.IP, res.Edge = chain[len(chain)-1], chain[len(chain)-1]
		return res
	}
	edge := chain[i]
	res.Edge, res.IP = edge, edge
	if !isCDN(edge) {
		return res
	}
	for _, h := range headers(cfg) {
		if ip := parseIP(req.Header.Get(h)); ip != nil {
			res.IP, res.ViaCDN = ip, true
			return res
		}
	}
	// no usable CDN header: keep walking right-to-left past trusted proxy/CDN hops
	for j := i; j < len(chain); j++ {
		if !r.isLocal(chain[j]) && !isCDN(chain[j]) {
			res.IP = chain[j]
			return res
		}
	}
	if cfg.Mode == ModeProxy || cfg.Mode == ModeAuto {
		if xr := parseIP(req.Header.Get("X-Real-IP")); xr != nil {
			res.IP = xr
		}
	}
	return res
}

// Middleware resolves every request: Request.RemoteAddr becomes the visitor
// (gin's ClientIP then returns it); the connection's own address stays
// available through Peer.
func (r *Resolver) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		res := r.Resolve(c.Request)
		c.Set(peerKey, res.Peer)
		https := c.Request.TLS != nil
		if !https && res.Peer != nil && (r.isLocal(res.Peer) || !res.Edge.Equal(res.Peer) || res.ViaCDN) {
			// only proxies we believe may say the visitor used HTTPS
			https = strings.EqualFold(firstValue(c.GetHeader("X-Forwarded-Proto")), "https")
		}
		c.Set(httpsKey, https)
		if res.IP != nil && !res.IP.Equal(res.Peer) {
			c.Request.RemoteAddr = net.JoinHostPort(res.IP.String(), "0")
		}
		c.Next()
	}
}

func firstValue(s string) string {
	v, _, _ := strings.Cut(s, ",")
	return strings.TrimSpace(v)
}

// Peer is the address of the connection itself (a proxy, a CDN or the
// visitor); nil outside the middleware.
func Peer(c *gin.Context) net.IP {
	if v, ok := c.Get(peerKey); ok {
		ip, _ := v.(net.IP)
		return ip
	}
	return parseIP(c.Request.RemoteAddr)
}

// HTTPS reports whether the visitor reached the panel over HTTPS (directly
// or through a proxy we believe).
func HTTPS(c *gin.Context) bool {
	if v, ok := c.Get(httpsKey); ok {
		b, _ := v.(bool)
		return b
	}
	return c.Request.TLS != nil
}

// CloudflareNets returns the Cloudflare ranges in use.
func (r *Resolver) CloudflareNets() []*net.IPNet { return *r.cf.Load() }

// RefreshCloudflare downloads Cloudflare's published ranges once a day.
func (r *Resolver) RefreshCloudflare(ctx context.Context) {
	for {
		if err := r.refreshCloudflare(ctx); err != nil {
			slog.Debug("cloudflare ranges not refreshed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (r *Resolver) refreshCloudflare(ctx context.Context) error {
	hc := safehttp.New(safehttp.Options{Timeout: 20 * time.Second, MaxBodyBytes: 64 << 10})
	var all []string
	for _, u := range []string{"https://www.cloudflare.com/ips-v4", "https://www.cloudflare.com/ips-v6"} {
		body, _, code, err := hc.Get(ctx, u, nil)
		if err != nil {
			return err
		}
		if code != http.StatusOK {
			return &codeError{code}
		}
		all = append(all, lines(body)...)
	}
	nets := ParseNets(all)
	if len(nets) < 10 { // a broken answer must not drop the ranges
		return &codeError{0}
	}
	r.cf.Store(&nets)
	if r.cache != "" {
		_ = os.WriteFile(r.cache, []byte(strings.Join(all, "\n")+"\n"), 0o600) // a missing cache only means the built-in list next start
	}
	return nil
}

type codeError struct{ code int }

func (e *codeError) Error() string {
	if e.code == 0 {
		return "unexpected answer"
	}
	return "HTTP " + http.StatusText(e.code)
}
