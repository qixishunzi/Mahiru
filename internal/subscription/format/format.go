// Package format renders client subscription documents (Mihomo / Clash / Stash
// YAML, sing-box JSON, Surge / Loon / Quantumult X configuration files and URI
// lists) from normalised proxy specifications, and parses third-party
// subscriptions back into the same model.
//
// Client capabilities follow docs/PROTOCOLS.md ("保守登记"): a combination
// that has not been verified for a client is registered as unsupported and the
// node is filtered with a human readable reason instead of being emitted.
// Optional features that do not affect connectivity (uTLS fingerprint, ECH,
// multiplex, port hopping) are silently dropped for clients that lack them,
// because the server side keeps accepting plain connections.
package format

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mahiru/internal/model"
)

// Node is one proxy endpoint offered in a subscription.
type Node struct {
	ID          string          `json:"id,omitempty"`
	Name        string          `json:"name"`
	Spec        model.ProxySpec `json:"spec"` // Server/Port/credentials already final
	Region      string          `json:"region,omitempty"`
	CountryCode string          `json:"country_code,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	ServerID    string          `json:"server_id,omitempty"`
	Type        string          `json:"type,omitempty"`
	Enabled     *bool           `json:"enabled,omitempty"`
	Health      string          `json:"health,omitempty"`
	// Dialer is the name of a node or group this node must be dialed through
	// (client side chain); "" = none.
	Dialer string `json:"dialer,omitempty"`
}

// Group is a client side proxy group. Type: select url-test fallback load-balance relay.
type Group struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Proxies     []string `json:"proxies"`
	URL         string   `json:"url,omitempty"`
	IntervalSec int      `json:"interval_sec,omitempty"`
	Tolerance   int      `json:"tolerance,omitempty"`
	Strategy    string   `json:"strategy,omitempty"`
	Hidden      bool     `json:"hidden,omitempty"`
	Icon        string   `json:"icon,omitempty"`
}

// RuleProvider is a remote rule set. Behavior: domain ipcidr classical;
// Format: yaml text mrs srs.
type RuleProvider struct {
	Name        string `json:"name"`
	Behavior    string `json:"behavior"`
	URL         string `json:"url"`
	Format      string `json:"format"`
	IntervalSec int    `json:"interval_sec,omitempty"`
}

// The Subscription-Userinfo header has no way to say "unlimited" or "never":
// clients show usage only when total > 0 and an expiry only when expire > 0
// (FlClash), so unlimited traffic is sent as 1 PiB and no expiry as
// 2100-01-01, the convention other panels use.
const UnlimitedTotal int64 = 1 << 50

// NeverExpires is the expiry sent for accounts without one.
var NeverExpires = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)

// Userinfo feeds the Subscription-Userinfo header.
type Userinfo struct {
	Upload   int64      `json:"upload"`
	Download int64      `json:"download"`
	Total    int64      `json:"total"`
	Expire   *time.Time `json:"expire,omitempty"`
}

// Options controls document generation.
type Options struct {
	// Groups may reference node names, other groups, DIRECT and REJECT.
	// References to filtered nodes are dropped, empty groups are dropped
	// (together with references to them).
	Groups []Group
	// Rules are Clash classical lines (TYPE,PAYLOAD,TARGET[,no-resolve] / MATCH,TARGET).
	Rules         []string
	RuleProviders []RuleProvider
	// DNS is a Mihomo style dns section; translated best-effort for sing-box,
	// Surge, Loon and Quantumult X.
	DNS                 map[string]any
	Userinfo            *Userinfo
	ProfileName         string
	UpdateIntervalHours int
	// Override is YAML (yaml formats) or JSON (json formats) deep-merged into
	// the final document: maps merge, lists and scalars replace, null deletes.
	Override []byte
	// ManagedURL is the subscription URL written into Surge's #!MANAGED-CONFIG header.
	ManagedURL string
	// GeoRules is where the panel serves geosite / geoip lists
	// ("https://panel/rules/"): clients that cannot read geo codes get their
	// GEOSITE / GEOIP rules as rule sets from there (see expandGeo).
	GeoRules string
}

// Filtered is a node left out of a document and why.
type Filtered struct {
	Node   string `json:"node"`
	Reason string `json:"reason"`
}

// Output is a rendered subscription.
type Output struct {
	ContentType string            `json:"content_type"`
	Body        []byte            `json:"-"`
	Filtered    []Filtered        `json:"filtered"`
	Headers     map[string]string `json:"headers"`
	// Warnings lists dropped rules / groups / settings (also exposed, ASCII
	// escaped and truncated, in Headers["X-Mahiru-Warnings"]).
	Warnings []string `json:"warnings,omitempty"`
}

// Generator identifiers.
const (
	genMihomo  = "mihomo"
	genClash   = "clash"
	genStash   = "stash"
	genSingBox = "singbox"
	genSurge   = "surge"
	genLoon    = "loon"
	genQuanX   = "quanx"
	genURI     = "uri"
)

// Client describes a subscription client and its registered capabilities.
type Client struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Format    string `json:"format"`    // yaml json conf uri base64
	Generator string `json:"generator"` // mihomo clash stash singbox surge loon quanx uri

	Protocols []string `json:"protocols"`
	// Transports lists the supported transports for vless / vmess / trojan;
	// every other protocol must use the raw transport.
	Transports        map[string][]string `json:"transports"`
	Reality           bool                `json:"reality"` // VLESS + REALITY only
	RealityTransports []string            `json:"reality_transports,omitempty"`
	Vision            bool                `json:"vision"`
	SS2022            bool                `json:"ss2022"`
	SSMethods         []string            `json:"ss_methods"`
	ShadowTLS         bool                `json:"shadow_tls"`
	Hy2Obfs           bool                `json:"hy2_obfs"`
	HTTPSProxy        bool                `json:"https_proxy"` // HTTP proxy over TLS
	// Degradable features: emitted when true, silently dropped otherwise.
	PortHopping bool `json:"port_hopping"`
	Mux         bool `json:"mux"`
	Fingerprint bool `json:"fingerprint"`
	ECH         bool `json:"ech"`
	// Chain is the client side chaining mechanism ("" = unsupported).
	Chain string `json:"chain,omitempty"`
	// Groups reports whether the format carries proxy groups and rules.
	Groups              bool     `json:"groups"`
	RuleTypes           []string `json:"rule_types,omitempty"`
	RuleProviderFormats []string `json:"rule_provider_formats,omitempty"`
	// RealityMLKEM: REALITY proxies carry support-x25519mlkem768 (mihomo)
	RealityMLKEM bool `json:"reality_mlkem,omitempty"`
	// XHTTPBasic: XHTTP without the up/down split and XMUX tuning (mihomo)
	XHTTPBasic bool `json:"xhttp_basic,omitempty"`
}

var (
	aeadCommon = []string{"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305"}
	aeadAll    = []string{"aes-128-gcm", "aes-192-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "xchacha20-ietf-poly1305"}
	ss2022AES  = []string{"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm"}
	ss2022All  = []string{"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305"}

	rulesAll   = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-REGEX", "IP-CIDR", "IP-CIDR6", "GEOIP", "GEOSITE", "DST-PORT", "SRC-IP-CIDR", "NETWORK", "RULE-SET", "MATCH"}
	rulesClash = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP", "DST-PORT", "SRC-IP-CIDR", "MATCH"}
	rulesStash = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP", "DST-PORT", "SRC-IP-CIDR", "RULE-SET", "MATCH"}
	rulesSurge = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP", "DST-PORT", "RULE-SET", "MATCH"}
	rulesLoon  = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP", "RULE-SET", "MATCH"}
	rulesQuanX = []string{"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP", "RULE-SET", "MATCH"}
)

func cat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func mihomoClient(id, name string) Client {
	return Client{
		ID: id, Name: name, Format: "yaml", Generator: genMihomo,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "anytls", "wireguard", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws", "grpc", "h2", "httpupgrade", "xhttp"},
			"vmess":  {"raw", "ws", "grpc", "h2", "httpupgrade", "http"},
			"trojan": {"raw", "ws", "grpc", "httpupgrade"},
		},
		Reality: true, RealityTransports: []string{"raw", "grpc", "xhttp"}, Vision: true, RealityMLKEM: true, XHTTPBasic: true,
		SS2022: true, SSMethods: cat(aeadAll, ss2022All), ShadowTLS: true, Hy2Obfs: true, HTTPSProxy: true,
		PortHopping: true, Mux: true, Fingerprint: true, ECH: true,
		Chain: "dialer-proxy", Groups: true, RuleTypes: rulesAll, RuleProviderFormats: []string{"yaml", "text", "mrs"},
	}
}

func uriClient(id, name, format string) Client {
	return Client{
		ID: id, Name: name, Format: format, Generator: genURI,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "anytls", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws", "grpc", "httpupgrade", "xhttp", "http"},
			"vmess":  {"raw", "ws", "grpc", "httpupgrade", "http"},
			"trojan": {"raw", "ws", "grpc", "httpupgrade"},
		},
		Reality: true, RealityTransports: []string{"raw", "grpc", "xhttp"}, Vision: true,
		SS2022: true, SSMethods: cat(aeadAll, ss2022All), Hy2Obfs: true,
		PortHopping: true, Fingerprint: true,
	}
}

// Clients is the registry of supported subscription clients (docs/PROTOCOLS.md).
// It is read-only: LookupClient returns values that share its slices and maps.
var Clients = []Client{
	mihomoClient("mihomo", "Mihomo / Clash Meta"),
	mihomoClient("clash-verge", "Clash Verge Rev"),
	{
		ID: "clash", Name: "Clash", Format: "yaml", Generator: genClash,
		Protocols: []string{"vmess", "trojan", "shadowsocks", "socks", "http"},
		Transports: map[string][]string{
			"vmess":  {"raw", "ws", "grpc", "h2", "http"},
			"trojan": {"raw", "ws", "grpc"},
		},
		SSMethods: aeadAll, HTTPSProxy: true,
		Groups: true, RuleTypes: rulesClash,
	},
	{
		ID: "stash", Name: "Stash", Format: "yaml", Generator: genStash,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "wireguard", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws", "grpc"},
			"vmess":  {"raw", "ws", "grpc"},
			"trojan": {"raw", "ws", "grpc"},
		},
		Reality: true, RealityTransports: []string{"raw"}, Vision: true,
		SS2022: true, SSMethods: cat(aeadAll, ss2022AES), HTTPSProxy: true,
		Groups: true, RuleTypes: rulesStash, RuleProviderFormats: []string{"yaml"},
	},
	{
		ID: "singbox", Name: "sing-box", Format: "json", Generator: genSingBox,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "anytls", "wireguard", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws", "grpc", "h2", "httpupgrade", "quic"},
			"vmess":  {"raw", "ws", "grpc", "h2", "httpupgrade", "quic"},
			"trojan": {"raw", "ws", "grpc", "h2", "httpupgrade", "quic"},
		},
		Reality: true, RealityTransports: []string{"raw", "grpc"}, Vision: true,
		SS2022: true, SSMethods: cat(aeadAll, ss2022All), ShadowTLS: true, Hy2Obfs: true, HTTPSProxy: true,
		PortHopping: true, Mux: true, Fingerprint: true, ECH: true,
		Chain: "detour", Groups: true, RuleTypes: rulesAll, RuleProviderFormats: []string{"srs"},
	},
	{
		ID: "surge", Name: "Surge", Format: "conf", Generator: genSurge,
		Protocols: []string{"vmess", "trojan", "shadowsocks", "hysteria2", "tuic", "socks", "http"},
		Transports: map[string][]string{
			"vmess":  {"raw", "ws"},
			"trojan": {"raw", "ws"},
		},
		SS2022: true, SSMethods: cat(aeadAll, ss2022AES), ShadowTLS: true, HTTPSProxy: true,
		PortHopping: true,
		Chain:       "underlying-proxy", Groups: true, RuleTypes: rulesSurge, RuleProviderFormats: []string{"text"},
	},
	{
		ID: "loon", Name: "Loon", Format: "conf", Generator: genLoon,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria2", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws"},
			"vmess":  {"raw", "ws"},
			"trojan": {"raw", "ws"},
		},
		Reality: true, RealityTransports: []string{"raw"}, Vision: true,
		SS2022: true, SSMethods: cat(aeadCommon, ss2022AES),
		Groups: true, RuleTypes: rulesLoon, RuleProviderFormats: []string{"text"},
	},
	{
		ID: "quanx", Name: "Quantumult X", Format: "conf", Generator: genQuanX,
		Protocols: []string{"vless", "vmess", "trojan", "shadowsocks", "socks", "http"},
		Transports: map[string][]string{
			"vless":  {"raw", "ws"},
			"vmess":  {"raw", "ws"},
			"trojan": {"raw", "ws"},
		},
		SSMethods: aeadCommon, HTTPSProxy: true,
		Groups: true, RuleTypes: rulesQuanX,
	},
	uriClient("shadowrocket", "Shadowrocket", "base64"),
	uriClient("v2rayn", "v2rayN", "base64"),
	uriClient("v2rayng", "v2rayNG", "base64"),
	uriClient("uri", "URI list", "uri"),
	uriClient("base64", "Base64 URI list", "base64"),
}

var clientAliases = map[string]string{
	"clash.meta": "mihomo", "clash-meta": "mihomo", "clashmeta": "mihomo", "meta": "mihomo",
	"clashverge": "clash-verge", "sing-box": "singbox",
	"quantumultx": "quanx", "quantumult-x": "quanx", "qx": "quanx",
}

// LookupClient returns the client registered under id (or a known alias).
func LookupClient(id string) (Client, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if a, ok := clientAliases[id]; ok {
		id = a
	}
	for _, c := range Clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// normProto maps protocol aliases to the model's canonical names.
func normProto(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	switch p {
	case "ss":
		return "shadowsocks"
	case "hy2":
		return "hysteria2"
	case "socks5", "socks5h":
		return "socks"
	case "https":
		return "http"
	case "wg":
		return "wireguard"
	}
	return p
}

// securityOf returns the effective security layer: none, tls or reality.
func securityOf(s model.ProxySpec) string {
	t := strings.ToLower(strings.TrimSpace(s.TLS.Type))
	switch normProto(s.Protocol) {
	case "hysteria2", "tuic", "anytls", "naive":
		if t == "reality" {
			return t
		}
		return "tls" // these protocols cannot run without TLS
	case "trojan":
		if t == "" {
			return "tls"
		}
	}
	if t == "" || t == "shadowtls" { // the ShadowTLS wrapper is described by ProxySpec.ShadowTLS
		return "none"
	}
	return t
}

// sniOf returns the TLS server name a client should send.
func sniOf(s model.ProxySpec) string {
	if v := strings.TrimSpace(s.TLS.SNI); v != "" {
		return v
	}
	for _, v := range s.TLS.ServerNames {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	if s.TLS.Reality != nil {
		for _, v := range s.TLS.Reality.ServerNames {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// shortIDOf returns the REALITY short id a client should use.
func shortIDOf(s model.ProxySpec) string {
	r := s.TLS.Reality
	if r == nil {
		return ""
	}
	if r.ShortID != "" {
		return r.ShortID
	}
	for _, v := range r.ShortIDs {
		if v != "" {
			return v
		}
	}
	return ""
}

// stlsSNI returns the ShadowTLS handshake server name (port stripped).
func stlsSNI(s model.ProxySpec) string {
	if s.ShadowTLS == nil {
		return ""
	}
	h := strings.TrimSpace(s.ShadowTLS.Handshake)
	if host, _, err := splitHostPortLoose(h); err == nil && host != "" {
		h = host
	}
	if h == "" {
		h = sniOf(s)
	}
	return h
}

func is2022(method string) bool { return strings.HasPrefix(strings.ToLower(method), "2022-") }

func validPort(p int) bool { return p > 0 && p <= 65535 }

// Supports reports whether the client can use spec; reason explains a refusal.
func (c Client) Supports(spec model.ProxySpec) (bool, string) {
	p := normProto(spec.Protocol)
	if p == "" {
		return false, "missing protocol"
	}
	if !contains(c.Protocols, p) {
		return false, fmt.Sprintf("protocol %s is not supported by %s", p, c.Name)
	}
	if strings.TrimSpace(spec.Server) == "" || !validPort(spec.Port) {
		return false, "invalid server address or port"
	}
	if r := credentialProblem(p, spec); r != "" {
		return false, r
	}
	tr := spec.Transport.TransportType()
	sec := securityOf(spec)
	switch p {
	case "vless", "vmess", "trojan":
		if tr == "xhttp" && c.XHTTPBasic && (spec.Transport.SplitDownload() || spec.Transport.XMux() != nil || spec.Transport.ScMaxEachPostBytes != "") {
			return false, "XHTTP up/down split and XMUX settings are not supported by " + c.Name
		}
		if !contains(c.Transports[p], tr) {
			if tr == "xhttp" {
				return false, "XHTTP transport is not supported by " + c.Name
			}
			return false, fmt.Sprintf("transport %s is not supported for %s by %s", tr, p, c.Name)
		}
	default:
		if tr != "raw" {
			return false, fmt.Sprintf("transport %s is not supported for %s", tr, p)
		}
	}
	switch sec {
	case "none":
		if p == "trojan" {
			return false, "trojan without TLS is not supported"
		}
	case "tls":
		if p == "socks" {
			return false, "SOCKS over TLS is not supported"
		}
		if p == "http" && !c.HTTPSProxy {
			return false, "HTTP proxy over TLS is not supported by " + c.Name
		}
		if p == "shadowsocks" || p == "wireguard" {
			return false, fmt.Sprintf("TLS security is not supported for %s", p)
		}
	case "reality":
		if !c.Reality {
			return false, "REALITY is not supported by " + c.Name
		}
		if p != "vless" {
			return false, fmt.Sprintf("REALITY with %s is not supported by %s", p, c.Name)
		}
		if !contains(c.RealityTransports, tr) {
			return false, fmt.Sprintf("REALITY over %s transport is not supported by %s", tr, c.Name)
		}
		if spec.TLS.Reality == nil || spec.TLS.Reality.PublicKey == "" {
			return false, "REALITY public key is missing"
		}
	default:
		return false, fmt.Sprintf("security %q is not supported", spec.TLS.Type)
	}
	if spec.Flow != "" {
		switch {
		case p != "vless":
			return false, "flow is only supported with VLESS"
		case spec.Flow != "xtls-rprx-vision":
			return false, fmt.Sprintf("flow %s is not supported", spec.Flow)
		case tr != "raw" || sec == "none":
			return false, "XTLS Vision requires the RAW transport with TLS or REALITY"
		case !c.Vision:
			return false, "XTLS Vision flow is not supported by " + c.Name
		}
	}
	if strings.EqualFold(spec.TLS.Type, "shadowtls") && spec.ShadowTLS == nil {
		return false, "ShadowTLS password or handshake server name is missing"
	}
	if p == "shadowsocks" {
		m := strings.ToLower(spec.Method)
		if is2022(m) && !c.SS2022 {
			return false, "Shadowsocks 2022 is not supported by " + c.Name
		}
		if !contains(c.SSMethods, m) {
			return false, fmt.Sprintf("cipher %s is not supported by %s", m, c.Name)
		}
		if spec.ShadowTLS != nil {
			if !c.ShadowTLS {
				return false, "ShadowTLS is not supported by " + c.Name
			}
			if spec.ShadowTLS.Password == "" || stlsSNI(spec) == "" {
				return false, "ShadowTLS password or handshake server name is missing"
			}
		}
	} else if spec.ShadowTLS != nil {
		return false, "ShadowTLS is only supported as a Shadowsocks wrapper"
	}
	if p == "hysteria2" && spec.Obfs != "" {
		if !strings.EqualFold(spec.Obfs, "salamander") {
			return false, fmt.Sprintf("Hysteria2 obfs %s is not supported", spec.Obfs)
		}
		if spec.ObfsPassword == "" {
			return false, "Hysteria2 obfs password is missing"
		}
		if !c.Hy2Obfs {
			return false, "Hysteria2 obfs is not verified for " + c.Name
		}
	}
	if spec.Ports != "" && !validPortList(spec.Ports) {
		return false, fmt.Sprintf("invalid port hopping range %q", spec.Ports)
	}
	return c.quirks(p, tr, sec, spec)
}

// credentialProblem reports missing credentials for a protocol.
func credentialProblem(p string, s model.ProxySpec) string {
	switch p {
	case "vless", "vmess":
		if s.UUID == "" {
			return "missing UUID"
		}
	case "trojan", "hysteria2", "anytls":
		if s.Password == "" {
			return "missing password"
		}
	case "shadowsocks":
		if s.Method == "" || s.Password == "" {
			return "missing cipher or password"
		}
	case "tuic":
		if s.UUID == "" || s.Password == "" {
			return "missing UUID or password"
		}
	case "socks", "http":
		if (s.Username == "") != (s.Password == "") {
			return "incomplete username / password"
		}
	case "naive":
		if s.Username == "" || s.Password == "" {
			return "missing username or password"
		}
	case "wireguard":
		w := s.WireGuard
		if w == nil || w.PrivateKey == "" || w.PeerPublicKey == "" || len(w.Address) == 0 {
			return "incomplete WireGuard configuration"
		}
	}
	return ""
}

// quirks holds per-generator restrictions that are not expressible as simple
// capability flags.
func (c Client) quirks(p, tr, sec string, s model.ProxySpec) (bool, string) {
	switch c.Generator {
	case genStash:
		if p == "wireguard" && (s.WireGuard.PresharedKey != "" || len(s.WireGuard.Reserved) > 0) {
			return false, "WireGuard pre-shared key / reserved bytes are not verified for Stash"
		}
	case genSurge, genLoon, genQuanX:
		forbidden := "\"\r\n"
		if c.Generator == genQuanX || c.Generator == genLoon {
			forbidden += ","
		}
		values := []string{s.UUID, s.Password, s.Username, s.ObfsPassword, s.Transport.Path, s.Transport.Host, sniOf(s)}
		if s.ShadowTLS != nil {
			values = append(values, s.ShadowTLS.Password, s.ShadowTLS.Handshake)
		}
		if s.TLS.Reality != nil {
			values = append(values, s.TLS.Reality.PublicKey, shortIDOf(s))
		}
		for _, v := range values {
			if v != "" && strings.ContainsAny(v, forbidden) {
				return false, "credentials or transport settings contain characters that cannot be expressed in " + c.Name + " configuration"
			}
		}
		if c.Generator == genQuanX {
			if p == "vless" && tr == "raw" && sec != "tls" {
				return false, "VLESS without TLS is not supported by Quantumult X"
			}
			if tr == "ws" && sec == "tls" && s.Transport.Host != "" && sniOf(s) != "" && !strings.EqualFold(s.Transport.Host, sniOf(s)) {
				return false, "WebSocket Host header differing from the TLS server name is not supported by Quantumult X"
			}
		}
	}
	return true, ""
}

// validPortList accepts "443", "20000-30000" and comma separated combinations.
func validPortList(s string) bool {
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil || !validPort(a) {
			return false
		}
		if isRange {
			b, err := strconv.Atoi(strings.TrimSpace(hi))
			if err != nil || !validPort(b) || b < a {
				return false
			}
		}
	}
	return true
}

var (
	reSingBoxApp = regexp.MustCompile(`(^|[^a-z])sf[aimt]/`)
	reLoon       = regexp.MustCompile(`(^|[^a-z])loon([^a-z]|$)`)
)

// Detect maps a User-Agent to a client id; unknown agents get "base64".
func Detect(userAgent string) string {
	u := strings.ToLower(strings.TrimSpace(userAgent))
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(u, s) {
				return true
			}
		}
		return false
	}
	switch {
	case u == "":
		return "base64"
	case has("stash"):
		return "stash"
	case has("clash-verge", "clash verge", "clashverge"):
		return "clash-verge"
	case has("mihomo", "clash.meta", "clash-meta", "clashmeta", "flclash", "nyanpasu"),
		has("clash") && has("meta"):
		return "mihomo"
	case has("sing-box", "singbox") || reSingBoxApp.MatchString(u):
		return "singbox"
	case has("shadowrocket"):
		return "shadowrocket"
	case has("quantumult%20x", "quantumult x", "quantumult-x", "quantumultx"):
		return "quanx"
	case has("surge"):
		return "surge"
	case reLoon.MatchString(u):
		return "loon"
	case has("v2rayng"):
		return "v2rayng"
	case has("v2rayn"):
		return "v2rayn"
	case has("clash"):
		return "clash"
	}
	return "base64"
}

// Flag returns the regional indicator emoji for an ISO 3166-1 alpha-2 code.
func Flag(countryCode string) string {
	cc := strings.ToUpper(strings.TrimSpace(countryCode))
	if cc == "UK" {
		cc = "GB"
	}
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return ""
	}
	return string([]rune{0x1F1E6 + rune(cc[0]-'A'), 0x1F1E6 + rune(cc[1]-'A')})
}

// StableKey is a sha256 based identity of a proxy endpoint, stable across
// renames: protocol|server|port|uuid|password|username|transport|path|service.
func StableKey(spec model.ProxySpec) string {
	parts := []string{
		normProto(spec.Protocol),
		strings.ToLower(strings.Trim(strings.TrimSpace(spec.Server), "[]")),
		strconv.Itoa(spec.Port),
		spec.UUID, spec.Password, spec.Username,
		spec.Transport.TransportType(), spec.Transport.Path, spec.Transport.ServiceName,
	}
	for i, p := range parts {
		parts[i] = strconv.Quote(p) // unambiguous separation
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}
