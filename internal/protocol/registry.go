// Package protocol is the capability registry: which protocol, transport and
// security combinations each proxy core supports, and which per-user
// capabilities exist. The frontend renders forms from it and the backend
// refuses to save anything it does not allow.
//
// Only verified capabilities are registered. When unsure, a capability is
// registered as unsupported.
package protocol

import (
	"sort"
	"strconv"
	"strings"
)

// Core identifiers. Mahiru runs a single core: Xray (the Mahiru fork, built
// into the agent).
const CoreXray = "xray"

// Cores lists supported core kinds.
var Cores = []string{CoreXray}

// FieldSpec describes a protocol/transport/security parameter.
type FieldSpec struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // string int bool enum tags
	Enum     []string `json:"enum,omitempty"`
	Default  any      `json:"default,omitempty"`
	Required bool     `json:"required,omitempty"`
	Cores    []string `json:"cores,omitempty"` // empty = all cores
	Help     string   `json:"help,omitempty"`
}

// CoreSupport is the capability of one core for a protocol.
type CoreSupport struct {
	Inbound       bool     `json:"inbound"`
	Outbound      bool     `json:"outbound"`
	MinVersion    string   `json:"min_version,omitempty"`
	Transports    []string `json:"transports"`
	Securities    []string `json:"securities"`
	UserStats     string   `json:"user_stats"`      // yes | build_tag | no
	UserHotReload bool     `json:"user_hot_reload"` // add/remove users without restart
	UserRouting   bool     `json:"user_routing"`
	UserSpeed     bool     `json:"user_speed_limit"`
	UserConnLimit bool     `json:"user_conn_limit"`
	DeviceLimit   string   `json:"device_limit"` // none | observe_ip
	UDP           bool     `json:"udp"`
	Mux           bool     `json:"mux"`
	Vision        bool     `json:"vision"`
	Notes         string   `json:"notes,omitempty"`
}

// Protocol describes a proxy protocol.
type Protocol struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Category    string                 `json:"category"` // core compat infra
	Recommended bool                   `json:"recommended"`
	Discouraged bool                   `json:"discouraged"` // allowed but not recommended for new services
	Network     string                 `json:"network"`     // tcp udp both
	Auth        string                 `json:"auth"`        // uuid password uuid_password user_pass psk key
	RequiresTLS bool                   `json:"requires_tls"`
	Cores       map[string]CoreSupport `json:"cores"`
	Settings    []FieldSpec            `json:"settings"`
}

// Transport describes a stream transport.
type Transport struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Network string      `json:"network"`
	Cores   []string    `json:"cores"`
	Fields  []FieldSpec `json:"fields"`
}

// Security describes a security layer.
type Security struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Cores  []string    `json:"cores"`
	Fields []FieldSpec `json:"fields"`
}

// Preset is a ready-made inbound for quick node creation: a protocol,
// transport, security and settings combination that needs nothing beyond a
// server and a name. The port, REALITY keys and short id and the Shadowsocks
// 2022 key are generated when the inbound is saved; a REALITY preset takes
// its target site from RealityTargets.
type Preset struct {
	ID        string         `json:"id"`
	Protocol  string         `json:"protocol"`
	Transport string         `json:"transport"`
	Security  string         `json:"security"`
	Settings  map[string]any `json:"settings,omitempty"`
	// TransportSettings fills transport fields the preset needs (gRPC service name…).
	TransportSettings map[string]any `json:"transport_settings,omitempty"`
	Recommended       bool           `json:"recommended,omitempty"`
	// Certificate: TLS presets take the server's certificate from
	// POST /inbounds/auto-certificate (a trusted one covering the server
	// address, otherwise a self-signed one that clients pin).
	Certificate bool `json:"certificate,omitempty"`
}

// Registry is the full capability registry.
type Registry struct {
	Protocols    []Protocol  `json:"protocols"`
	Transports   []Transport `json:"transports"`
	Securities   []Security  `json:"securities"`
	SSMethods    []string    `json:"ss_methods"`
	Fingerprints []string    `json:"fingerprints"`
	Presets      []Preset    `json:"presets"`
	// RealityTargets are sites a quick REALITY node borrows its TLS from
	// (host names; the target is host:443). Each serves TLS 1.3 with X25519
	// and HTTP/2, as REALITY requires.
	RealityTargets []string `json:"reality_targets"`
}

// Presets offered by quick node creation, the recommended one first. None
// needs a domain: Hysteria 2 and Trojan get a certificate automatically
// (self-signed and pinned when the server has no trusted one).
var Presets = []Preset{
	{ID: "vless-reality-vision", Protocol: "vless", Transport: "raw", Security: "reality",
		Settings: map[string]any{"flow": "xtls-rprx-vision"}, Recommended: true},
	{ID: "vless-reality-xhttp", Protocol: "vless", Transport: "xhttp", Security: "reality"},
	{ID: "vless-reality-grpc", Protocol: "vless", Transport: "grpc", Security: "reality",
		TransportSettings: map[string]any{"service_name": "grpc"}},
	{ID: "vmess-ws", Protocol: "vmess", Transport: "ws", Security: "none"},
	{ID: "vmess-tcp", Protocol: "vmess", Transport: "raw", Security: "none"},
	{ID: "trojan", Protocol: "trojan", Transport: "raw", Security: "tls", Certificate: true},
	{ID: "shadowsocks-2022", Protocol: "shadowsocks", Transport: "raw", Security: "none",
		Settings: map[string]any{"method": "2022-blake3-aes-128-gcm"}},
	{ID: "shadowsocks", Protocol: "shadowsocks", Transport: "raw", Security: "none",
		Settings: map[string]any{"method": "aes-256-gcm"}},
	{ID: "hysteria2", Protocol: "hysteria2", Transport: "raw", Security: "tls", Certificate: true},
	{ID: "socks5", Protocol: "socks", Transport: "raw", Security: "none", Settings: map[string]any{"udp": true}},
	{ID: "http", Protocol: "http", Transport: "raw", Security: "none"},
}

// RealityTargets for quick REALITY nodes: large CDN-hosted sites. Checked on
// 2026-12-01 for TLS 1.3, X25519 and h2. Apple / iCloud / Microsoft and
// .cn / .ru / .ir names are left out: Xray warns that they make blocking more
// likely (infra/conf REALITY target check).
var RealityTargets = []string{
	"www.nvidia.com", "www.amd.com", "www.samsung.com", "www.cisco.com", "www.intel.com", "www.oracle.com",
}

// Shadowsocks methods (AEAD and 2022 only).
var SSMethods = []string{
	"aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305",
	"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305",
}

// SS2022MultiUser are 2022 methods that support multiple users (EIH).
var SS2022MultiUser = map[string]bool{"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true}

// SS2022KeyLen returns the PSK length for 2022 methods (0 for legacy AEAD).
func SS2022KeyLen(method string) int {
	switch method {
	case "2022-blake3-aes-128-gcm":
		return 16
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		return 32
	}
	return 0
}

// Fingerprints are uTLS client fingerprints.
var Fingerprints = []string{"chrome", "firefox", "safari", "ios", "android", "edge", "random", "randomized"}

// Users of these protocols carry an identity (email) in Xray, so the embedded
// core accounts their traffic, changes them without a restart and enforces
// speed, connection and device limits on them.
var xrayUser = CoreSupport{UserStats: "yes", UserHotReload: true, UserRouting: true, UserSpeed: true,
	UserConnLimit: true, DeviceLimit: "enforced"}

// Account-only protocols (HTTP) are not verified to carry a per-user identity.
var xrayAccount = CoreSupport{UserStats: "no", DeviceLimit: "none"}

// Xray names a SOCKS connection after the account's user name, which Mahiru
// sets to the user identity: traffic is accounted and limits apply, but users
// change with a restart (no live user manager). Verified by
// internal/agent/xrayrt TestEmbeddedXraySocksUsers.
var xraySocksUser = CoreSupport{UserStats: "yes", UserRouting: true, UserSpeed: true, UserConnLimit: true, DeviceLimit: "enforced"}

func with(base CoreSupport, f func(*CoreSupport)) CoreSupport {
	c := base
	c.Inbound, c.Outbound = true, true
	f(&c)
	return c
}

var xrayOnly = []string{CoreXray}

var registry = Registry{
	SSMethods:      SSMethods,
	Fingerprints:   Fingerprints,
	Presets:        Presets,
	RealityTargets: RealityTargets,
	Transports: []Transport{
		{ID: "raw", Name: "TCP / RAW", Network: "tcp", Cores: xrayOnly},
		{ID: "ws", Name: "WebSocket", Network: "tcp", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "path", Type: "string", Default: "/"}, {Name: "host", Type: "string"},
			{Name: "max_early_data", Type: "int"}, {Name: "early_data_header", Type: "string"},
		}},
		{ID: "grpc", Name: "gRPC", Network: "tcp", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "service_name", Type: "string", Required: true},
		}},
		{ID: "xhttp", Name: "XHTTP", Network: "tcp", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "path", Type: "string", Default: "/"}, {Name: "host", Type: "string"},
			{Name: "mode", Type: "enum", Enum: []string{"auto", "packet-up", "stream-up", "stream-one"}, Default: "auto", Help: "xhttp_mode"},
			// advanced, on the server and in subscriptions
			{Name: "x_padding_bytes", Type: "string", Help: "xhttp_padding"},
			{Name: "sc_max_each_post_bytes", Type: "string", Help: "xhttp_post_bytes"},
			{Name: "no_sse_header", Type: "bool", Help: "xhttp_no_sse"},
			// subscriptions only
			{Name: "extra_headers", Type: "tags", Help: "xhttp_headers"},
			{Name: "no_grpc_header", Type: "bool", Help: "xhttp_no_grpc"},
			{Name: "xmux_max_connections", Type: "string", Help: "xhttp_xmux"},
			{Name: "xmux_max_concurrency", Type: "string", Help: "xhttp_xmux"},
			{Name: "xmux_max_requests", Type: "string", Help: "xhttp_xmux"},
			{Name: "xmux_max_reuse_secs", Type: "string", Help: "xhttp_xmux"},
			{Name: "download_address", Type: "string", Help: "xhttp_download"},
			{Name: "download_port", Type: "int", Help: "xhttp_download_port"},
		}},
		{ID: "httpupgrade", Name: "HTTPUpgrade", Network: "tcp", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "path", Type: "string", Default: "/"}, {Name: "host", Type: "string"},
		}},
	},
	Securities: []Security{
		{ID: "none", Name: "None", Cores: xrayOnly},
		{ID: "tls", Name: "TLS", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "certificate_id", Type: "string", Required: true},
			{Name: "server_names", Type: "tags"}, {Name: "alpn", Type: "tags"},
			{Name: "min_version", Type: "enum", Enum: []string{"1.2", "1.3"}, Default: "1.2"},
			{Name: "fingerprint", Type: "enum", Enum: Fingerprints, Default: "chrome", Help: "client_fingerprint"},
		}},
		{ID: "reality", Name: "REALITY", Cores: xrayOnly, Fields: []FieldSpec{
			{Name: "reality.dest", Type: "string", Required: true, Help: "reality_dest"},
			{Name: "reality.server_names", Type: "tags", Required: true},
			{Name: "reality.short_ids", Type: "tags"},
			{Name: "reality.fallback_limit_kbps", Type: "int", Help: "reality_fallback_limit"},
			{Name: "reality.guard", Type: "bool", Default: true, Help: "reality_guard"},
			{Name: "fingerprint", Type: "enum", Enum: Fingerprints, Default: "chrome"},
		}},
	},
	Protocols: []Protocol{
		{
			ID: "vless", Name: "VLESS", Category: "core", Recommended: true, Network: "tcp", Auth: "uuid",
			Cores: map[string]CoreSupport{CoreXray: with(xrayUser, func(c *CoreSupport) {
				c.Transports = []string{"raw", "ws", "grpc", "xhttp", "httpupgrade"}
				c.Securities = []string{"none", "tls", "reality"}
				c.Vision, c.UDP = true, true
			})},
			Settings: []FieldSpec{{Name: "flow", Type: "enum", Enum: []string{"", "xtls-rprx-vision"}, Default: ""}},
		},
		{
			ID: "vmess", Name: "VMess (AEAD)", Category: "compat", Discouraged: true, Network: "tcp", Auth: "uuid",
			Cores: map[string]CoreSupport{CoreXray: with(xrayUser, func(c *CoreSupport) {
				c.Transports = []string{"raw", "ws", "grpc", "httpupgrade"}
				c.Securities = []string{"none", "tls"}
				c.UDP = true
			})},
		},
		{
			ID: "trojan", Name: "Trojan", Category: "core", Recommended: true, Network: "tcp", Auth: "password", RequiresTLS: true,
			Cores: map[string]CoreSupport{CoreXray: with(xrayUser, func(c *CoreSupport) {
				c.Transports = []string{"raw", "ws", "grpc", "httpupgrade"}
				c.Securities = []string{"tls", "reality"}
				c.UDP = true
			})},
		},
		{
			ID: "shadowsocks", Name: "Shadowsocks", Category: "core", Recommended: true, Network: "both", Auth: "psk",
			Cores: map[string]CoreSupport{CoreXray: with(xrayUser, func(c *CoreSupport) {
				c.Transports = []string{"raw"}
				c.Securities = []string{"none"}
				c.UDP = true
			})},
			Settings: []FieldSpec{
				{Name: "method", Type: "enum", Enum: SSMethods, Default: "2022-blake3-aes-128-gcm", Required: true},
			},
		},
		{
			ID: "hysteria2", Name: "Hysteria 2", Category: "core", Recommended: true, Network: "udp", Auth: "password", RequiresTLS: true,
			Cores: map[string]CoreSupport{CoreXray: with(xrayUser, func(c *CoreSupport) {
				c.Transports = []string{"raw"}
				c.Securities = []string{"tls"}
				c.UDP = true
				c.Notes = "QUIC based; Xray hysteria protocol + transport"
			})},
			Settings: []FieldSpec{
				{Name: "obfs", Type: "enum", Enum: []string{"", "salamander"}},
				{Name: "obfs_password", Type: "string"},
				{Name: "port_hopping", Type: "string", Help: "port_hopping_range"},
			},
		},
		{
			// listens on TCP only: Xray answers UDP ASSOCIATE with a fresh
			// random UDP port per association (UDP still works, through the
			// firewall's high ports)
			ID: "socks", Name: "SOCKS5", Category: "infra", Network: "tcp", Auth: "user_pass",
			Cores: map[string]CoreSupport{CoreXray: with(xraySocksUser, func(c *CoreSupport) {
				c.Transports, c.Securities, c.UDP = []string{"raw"}, []string{"none"}, true
				c.Notes = "unencrypted; user changes restart Xray"
			})},
			Settings: []FieldSpec{{Name: "udp", Type: "bool", Default: true}},
		},
		{
			ID: "http", Name: "HTTP CONNECT", Category: "infra", Network: "tcp", Auth: "user_pass",
			Cores: map[string]CoreSupport{CoreXray: with(xrayAccount, func(c *CoreSupport) {
				c.Transports, c.Securities = []string{"raw"}, []string{"none"}
			})},
		},
	},
}

// Get returns the registry (read-only; callers must not mutate it).
func Get() *Registry { return &registry }

// Lookup returns a protocol by id.
func Lookup(id string) (*Protocol, bool) {
	for i := range registry.Protocols {
		if registry.Protocols[i].ID == id {
			return &registry.Protocols[i], true
		}
	}
	return nil, false
}

// LookupTransport returns a transport by id.
func LookupTransport(id string) (*Transport, bool) {
	for i := range registry.Transports {
		if registry.Transports[i].ID == id {
			return &registry.Transports[i], true
		}
	}
	return nil, false
}

// CoresFor returns cores able to serve protocol as inbound, sorted.
func CoresFor(proto string) []string {
	p, ok := Lookup(proto)
	if !ok {
		return nil
	}
	var out []string
	for k, v := range p.Cores {
		if v.Inbound {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// ListenNetwork returns which socket types an inbound listens on.
func ListenNetwork(proto, transport string) string {
	p, ok := Lookup(proto)
	if !ok {
		return "tcp"
	}
	return p.Network
}

// UsesTCP / UsesUDP helpers.
func UsesTCP(network string) bool { return network == "tcp" || network == "both" }
func UsesUDP(network string) bool { return network == "udp" || network == "both" }

// CompareVersions compares dotted versions ("1.12.0" vs "v1.11.4"). Unknown
// segments compare as 0. Pre-release suffixes are ignored.
func CompareVersions(a, b string) int {
	pa, pb := splitVer(a), splitVer(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func splitVer(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out [3]int
	for i, s := range strings.SplitN(v, ".", 3) {
		n, _ := strconv.Atoi(s)
		out[i] = n
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
