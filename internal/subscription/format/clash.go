package format

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
)

// clashYAML renders Mihomo (Clash Meta), legacy Clash and Stash documents.
func (g *gen) clashYAML() ([]byte, error) {
	doc := newMap()
	if g.c.Generator != genStash {
		doc.set("mixed-port", 7890)
		doc.set("allow-lan", false)
	}
	doc.set("mode", "rule")
	doc.set("log-level", "info")
	if dns := g.clashDNS(); dns != nil {
		doc.set("dns", dns)
	}
	if g.c.Generator == genMihomo {
		doc.set("sniffer", clashSniffer())
	}
	proxies := make([]any, 0, len(g.nodes))
	for _, n := range g.nodes {
		proxies = append(proxies, g.clashProxy(n))
	}
	doc.set("proxies", proxies)
	groups := make([]any, 0, len(g.groups))
	for _, gr := range g.groups {
		groups = append(groups, g.clashGroup(gr))
	}
	doc.set("proxy-groups", groups)
	providers, emitted := g.clashProviders()
	if providers != nil {
		doc.set("rule-providers", providers)
	}
	doc.set("rules", g.clashRules(emitted))

	if len(g.opt.Override) > 0 {
		ov, err := parseOverride(g.opt.Override, false)
		if err != nil {
			return nil, err
		}
		if ov != nil {
			mergeInto(doc, ov)
		}
	}
	body, err := encodeYAML(doc)
	if err != nil {
		return nil, fmt.Errorf("encode YAML: %w", err)
	}
	if err := validateClashYAML(body); err != nil {
		return nil, fmt.Errorf("generated %s document is invalid: %w", g.c.Name, err)
	}
	return body, nil
}

func (g *gen) clashDNS() *omap {
	if len(g.opt.DNS) == 0 {
		return nil
	}
	src, _ := fromAny(g.opt.DNS).(*omap)
	if src == nil {
		return nil
	}
	var allowed []string
	switch g.c.Generator {
	case genMihomo:
		return src // Options.DNS is Mihomo style already
	case genClash:
		allowed = []string{"enable", "ipv6", "listen", "default-nameserver", "nameserver", "fallback", "fallback-filter",
			"enhanced-mode", "fake-ip-range", "fake-ip-filter", "nameserver-policy", "use-hosts"}
	case genStash:
		allowed = []string{"default-nameserver", "nameserver"}
	}
	out := newMap()
	for _, e := range src.kvs {
		if contains(allowed, e.k) {
			v := e.v
			if g.c.Generator == genClash {
				switch e.k {
				case "nameserver-policy":
					v = filterLegacyDNSPolicy(v)
					if v == nil {
						continue
					}
				case "fake-ip-filter":
					v = filterLegacyFakeIP(v)
					if v == nil {
						continue
					}
				}
			}
			out.set(e.k, v)
		} else if e.k != "enable" { // Stash's resolver is always on
			g.warnf("dns.%s is not supported by %s and was dropped", e.k, g.c.Name)
		}
	}
	if len(out.kvs) == 0 {
		return nil
	}
	return out
}

func clashSniffer() *omap {
	return newMap().
		set("enable", true).
		set("force-dns-mapping", true).
		set("parse-pure-ip", true).
		set("override-destination", true).
		set("sniff", newMap().
			set("HTTP", newMap().set("ports", []any{80, "8080-8880"})).
			set("TLS", newMap().set("ports", []any{443, 8443})).
			set("QUIC", newMap().set("ports", []any{443, 8443}))).
		set("skip-domain", []any{"Mijia Cloud", "dlg.io.mi.com", "+.push.apple.com"})
}

// filterLegacyDNSPolicy drops geosite: keys that legacy Clash cannot parse.
func filterLegacyDNSPolicy(v any) any {
	m, ok := v.(*omap)
	if !ok {
		return v
	}
	out := newMap()
	for _, e := range m.kvs {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(e.k)), "geosite:") {
			continue
		}
		out.set(e.k, e.v)
	}
	if len(out.kvs) == 0 {
		return nil
	}
	return out
}

// filterLegacyFakeIP drops geosite: entries that legacy Clash cannot parse.
func filterLegacyFakeIP(v any) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	var out []any
	for _, item := range list {
		if s, ok := item.(string); ok && strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "geosite:") {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (g *gen) clashFingerprint(s model.ProxySpec, sec string) string {
	if !g.c.Fingerprint {
		return ""
	}
	fp := strings.ToLower(s.TLS.Fingerprint)
	if fp == "randomized" {
		fp = "random"
	}
	if fp == "" && sec == "reality" {
		fp = "chrome"
	}
	return fp
}

// clashPin pins a self-signed server certificate (Mihomo "fingerprint":
// SHA-256 of the certificate, checked even with skip-cert-verify). Other
// Clash variants only skip verification.
func (g *gen) clashPin(p *omap, s model.ProxySpec) {
	if g.c.Generator == genMihomo {
		p.str("fingerprint", s.TLS.PinnedCertSHA256)
	}
}

// clashTLS writes the TLS fields shared by vless / vmess / trojan / anytls / http.
// vless and vmess (sniKey "servername") need an explicit tls: true.
func (g *gen) clashTLS(p *omap, s model.ProxySpec, sniKey string) {
	sec := securityOf(s)
	if sec == "none" {
		return
	}
	if sniKey == "servername" {
		p.set("tls", true)
	}
	p.str(sniKey, sniOf(s))
	p.list("alpn", s.TLS.ALPN)
	p.flag("skip-cert-verify", s.TLS.AllowInsecure)
	g.clashPin(p, s)
	if normProto(s.Protocol) != "http" {
		p.str("client-fingerprint", g.clashFingerprint(s, sec))
	}
	if sec == "reality" {
		ro := newMap().str("public-key", s.TLS.Reality.PublicKey).str("short-id", shortIDOf(s))
		// Xray 26.9.9+ REALITY servers turn mihomo away ("REALITY
		// authentication failed") unless its X25519MLKEM768 key share is on
		ro.flag("support-x25519mlkem768", g.c.RealityMLKEM)
		p.set("reality-opts", ro)
	}
	if s.TLS.ECH && g.c.ECH {
		p.set("ech-opts", newMap().set("enable", true))
	}
}

func transportHeaders(t model.TransportSpec) *omap {
	h := newMap()
	keys := make([]string, 0, len(t.Headers))
	for k := range t.Headers {
		if !strings.EqualFold(k, "host") || t.Host == "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if t.Host != "" {
		h.set("Host", t.Host)
	}
	for _, k := range keys {
		h.str(k, t.Headers[k])
	}
	return h
}

func (g *gen) clashTransport(p *omap, t model.TransportSpec) {
	switch t.TransportType() {
	case "ws", "httpupgrade":
		p.set("network", "ws")
		o := newMap().str("path", t.Path).sub("headers", transportHeaders(t))
		o.num("max-early-data", t.MaxEarlyData)
		if t.MaxEarlyData > 0 {
			o.str("early-data-header-name", t.EarlyDataHeader)
		}
		if t.TransportType() == "httpupgrade" {
			o.set("v2ray-http-upgrade", true)
		}
		p.sub("ws-opts", o)
	case "grpc":
		p.set("network", "grpc")
		p.sub("grpc-opts", newMap().str("grpc-service-name", t.ServiceName))
	case "h2":
		p.set("network", "h2")
		o := newMap()
		if t.Host != "" {
			o.set("host", []string{t.Host})
		}
		p.sub("h2-opts", o.str("path", t.Path))
	case "xhttp": // mihomo
		p.set("network", "xhttp")
		o := newMap().str("path", orDefaultStr(t.Path, "/")).str("host", t.Host).str("mode", t.Mode)
		if h := t.XHTTPHeaders(); len(h) > 0 {
			hm := newMap()
			keys := make([]string, 0, len(h))
			for k := range h {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				hm.str(k, h[k])
			}
			o.sub("headers", hm)
		}
		o.flag("no-grpc-header", t.NoGRPCHeader)
		o.str("x-padding-bytes", t.XPaddingBytes)
		p.sub("xhttp-opts", o)
	case "http": // TCP with HTTP/1.1 header obfuscation
		p.set("network", "http")
		path := t.Path
		if path == "" {
			path = "/"
		}
		o := newMap().set("method", "GET").set("path", []string{path})
		if t.Host != "" {
			o.set("headers", newMap().set("Host", []string{t.Host}))
		}
		p.set("http-opts", o)
	}
}

func (g *gen) clashMux(p *omap, s model.ProxySpec) {
	m := s.Mux
	if !g.c.Mux || m == nil || !m.Enabled || s.Flow != "" ||
		!contains([]string{"vless", "vmess", "trojan", "shadowsocks"}, normProto(s.Protocol)) {
		return
	}
	o := newMap().set("enabled", true)
	if contains([]string{"smux", "yamux", "h2mux"}, m.Protocol) {
		o.set("protocol", m.Protocol)
	}
	o.num("max-connections", m.MaxConnections)
	if m.MaxConnections == 0 {
		o.num("max-streams", m.MaxStreams)
	}
	o.flag("padding", m.Padding)
	p.set("smux", o)
}

func mbps(v int) string { return fmt.Sprintf("%d Mbps", v) }

func (g *gen) clashProxy(n *gnode) *omap {
	s := n.Spec
	sec := securityOf(s)
	p := newMap().set("name", n.final)
	base := func(typ string) {
		p.set("type", typ).set("server", s.Server).set("port", s.Port)
	}
	switch n.proto {
	case "vless":
		base("vless")
		p.set("uuid", s.UUID).str("flow", s.Flow)
		p.flag("udp", s.UDP)
		g.clashTLS(p, s, "servername")
		g.clashTransport(p, s.Transport)
	case "vmess":
		base("vmess")
		cipher := strings.ToLower(s.Security)
		if !contains([]string{"auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero"}, cipher) {
			cipher = "auto"
		}
		p.set("uuid", s.UUID).set("alterId", 0).set("cipher", cipher)
		p.flag("udp", s.UDP)
		g.clashTLS(p, s, "servername")
		g.clashTransport(p, s.Transport)
	case "trojan":
		base("trojan")
		p.set("password", s.Password)
		p.flag("udp", s.UDP)
		g.clashTLS(p, s, "sni")
		g.clashTransport(p, s.Transport)
	case "shadowsocks":
		base("ss")
		p.set("cipher", strings.ToLower(s.Method)).set("password", s.Password)
		p.flag("udp", s.UDP)
		if s.ShadowTLS != nil {
			p.str("client-fingerprint", g.clashFingerprint(s, sec))
			p.set("plugin", "shadow-tls")
			p.set("plugin-opts", newMap().set("host", stlsSNI(s)).set("password", s.ShadowTLS.Password).set("version", 3))
			if s.UDP && (s.Mux == nil || !s.Mux.Enabled) {
				// ShadowTLS only carries TCP: tunnel UDP with UoT v2, which
				// sing-box servers accept on every inbound.
				p.set("udp-over-tcp", true).set("udp-over-tcp-version", 2)
			}
		}
	case "hysteria2":
		base("hysteria2")
		if s.Ports != "" && g.c.PortHopping {
			p.set("ports", s.Ports)
			p.num("hop-interval", s.HopIntervalSec)
		}
		if g.c.Generator == genStash {
			// Stash documents the Hysteria 2 credential as "auth" while Mihomo
			// uses "password"; both are written so either spelling is honoured.
			p.set("auth", s.Password)
		}
		p.set("password", s.Password)
		if g.c.Generator == genMihomo {
			if s.UpMbps > 0 {
				p.set("up", mbps(s.UpMbps))
			}
			if s.DownMbps > 0 {
				p.set("down", mbps(s.DownMbps))
			}
		}
		if s.Obfs != "" {
			p.set("obfs", strings.ToLower(s.Obfs)).set("obfs-password", s.ObfsPassword)
		}
		p.str("sni", sniOf(s)).list("alpn", s.TLS.ALPN).flag("skip-cert-verify", s.TLS.AllowInsecure)
		g.clashPin(p, s)
	case "tuic":
		base("tuic")
		if g.c.Generator == genStash {
			p.set("version", 5)
		}
		p.set("uuid", s.UUID).set("password", s.Password)
		p.str("sni", sniOf(s)).list("alpn", s.TLS.ALPN).flag("skip-cert-verify", s.TLS.AllowInsecure)
		p.str("congestion-controller", s.CongestionControl).str("udp-relay-mode", s.UDPRelayMode)
		p.flag("reduce-rtt", s.ZeroRTT)
	case "anytls":
		base("anytls")
		p.set("password", s.Password)
		p.flag("udp", s.UDP)
		g.clashTLS(p, s, "sni")
	case "wireguard":
		base("wireguard")
		w := s.WireGuard
		v4, v6 := splitAddrs(w.Address)
		p.str("ip", v4).str("ipv6", v6)
		p.set("private-key", w.PrivateKey).set("public-key", w.PeerPublicKey)
		if g.c.Generator == genMihomo {
			p.str("pre-shared-key", w.PresharedKey)
			if len(w.Reserved) > 0 {
				p.set("reserved", w.Reserved)
			}
			p.list("allowed-ips", w.AllowedIPs)
		}
		p.num("mtu", w.MTU)
		p.set("udp", true)
	case "socks":
		base("socks5")
		p.str("username", s.Username).str("password", s.Password)
		p.flag("udp", s.UDP)
	case "http":
		base("http")
		p.str("username", s.Username).str("password", s.Password)
		g.clashTLS(p, s, "sni")
		if sec == "tls" {
			p.set("tls", true)
		}
	}
	g.clashMux(p, s)
	if n.dialer != "" && g.c.Chain == "dialer-proxy" {
		p.set("dialer-proxy", n.dialer)
	}
	return p
}

// splitAddrs returns the first IPv4 and IPv6 address (prefix length removed).
func splitAddrs(addrs []string) (v4, v6 string) {
	for _, a := range addrs {
		a = strings.TrimSpace(a)
		if pfx, err := netip.ParsePrefix(a); err == nil {
			a = pfx.Addr().String()
		}
		ip, err := netip.ParseAddr(a)
		if err != nil {
			continue
		}
		if ip.Is4() && v4 == "" {
			v4 = ip.String()
		} else if ip.Is6() && v6 == "" {
			v6 = ip.String()
		}
	}
	return v4, v6
}

func (g *gen) clashGroup(gr *ggroup) *omap {
	m := newMap().set("name", gr.name).set("type", gr.typ).set("proxies", gr.members)
	if gr.typ != "select" {
		m.set("url", groupURL(gr)).set("interval", groupInterval(gr))
	}
	if gr.typ == "url-test" {
		m.num("tolerance", gr.src.Tolerance)
	}
	if gr.typ == "load-balance" && g.c.Generator != genStash {
		st := strings.ToLower(gr.src.Strategy)
		valid := []string{"consistent-hashing", "round-robin"}
		if g.c.Generator == genMihomo {
			valid = append(valid, "sticky-sessions")
		}
		if contains(valid, st) {
			m.set("strategy", st)
		} else if st != "" {
			g.warnf("proxy group %q: load-balance strategy %q is not supported by %s", gr.name, gr.src.Strategy, g.c.Name)
		}
	}
	if g.c.Generator == genMihomo {
		m.flag("hidden", gr.src.Hidden)
		m.str("icon", gr.src.Icon)
	}
	return m
}

// clashProviders renders rule-providers usable by the client; emitted holds
// the provider names that rules may reference.
func (g *gen) clashProviders() (*omap, map[string]string) {
	emitted := map[string]string{}
	if len(g.c.RuleProviderFormats) == 0 {
		if len(g.opt.RuleProviders) > 0 {
			g.warnf("rule providers are not supported by %s and were dropped", g.c.Name)
		}
		return nil, emitted
	}
	out := newMap()
	for _, rp := range g.opt.RuleProviders {
		name := strings.TrimSpace(rp.Name)
		format := strings.ToLower(rp.Format)
		if format == "" {
			format = "yaml"
		}
		behavior := strings.ToLower(rp.Behavior)
		switch {
		case name == "" || !isHTTPURL(rp.URL):
			g.warnf("rule provider %q dropped: missing name or http(s) URL", rp.Name)
			continue
		case !contains([]string{"domain", "ipcidr", "classical"}, behavior):
			g.warnf("rule provider %q dropped: unknown behavior %q", name, rp.Behavior)
			continue
		case !contains(g.c.RuleProviderFormats, format):
			g.warnf("rule provider %q dropped: format %q is not supported by %s", name, format, g.c.Name)
			continue
		case format == "mrs" && behavior == "classical":
			g.warnf("rule provider %q dropped: mrs format requires domain or ipcidr behavior", name)
			continue
		}
		m := newMap().set("type", "http").set("behavior", behavior)
		if g.c.Generator == genMihomo {
			m.set("format", format)
		}
		m.set("url", rp.URL).num("interval", rp.IntervalSec)
		out.set(name, m)
		emitted[strings.ToLower(name)] = name
	}
	if len(out.kvs) == 0 {
		return nil, emitted
	}
	return out, emitted
}

func isHTTPURL(u string) bool {
	u = strings.ToLower(strings.TrimSpace(u))
	return (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) && !strings.ContainsAny(u, " \r\n\t")
}

func (g *gen) clashRules(providers map[string]string) []string {
	out := []string{}
	for _, r := range g.rules() {
		switch r.typ {
		case "MATCH":
			out = append(out, "MATCH,"+r.target)
			continue
		case "RULE-SET":
			name, ok := providers[strings.ToLower(r.payload)]
			if !ok {
				g.warnf("rule %q dropped: rule provider %q is not available for %s", r.raw, r.payload, g.c.Name)
				continue
			}
			r.payload = name
		}
		line := r.typ + "," + r.payload + "," + r.target
		if r.noResolve && contains([]string{"IP-CIDR", "IP-CIDR6", "GEOIP", "RULE-SET"}, r.typ) {
			line += ",no-resolve"
		}
		out = append(out, line)
	}
	return out
}

// validateClashYAML parses the rendered document back and checks references.
func validateClashYAML(body []byte) error {
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return err
	}
	if doc == nil {
		return errors.New("empty document")
	}
	// GLOBAL is built in unless the profile defines its own group by that name
	names := map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true}
	proxies, ok := doc["proxies"].([]any)
	if !ok && doc["proxies"] != nil {
		return errors.New("proxies is not a list")
	}
	for i, p := range proxies {
		m, ok := p.(map[string]any)
		if !ok {
			return fmt.Errorf("proxies[%d] is not a mapping", i)
		}
		name, _ := m["name"].(string)
		typ, _ := m["type"].(string)
		serverless := typ == "direct" || typ == "dns" || typ == "reject" || typ == "pass"
		if name == "" || typ == "" || !serverless && (m["server"] == nil || m["port"] == nil) {
			return fmt.Errorf("proxies[%d] lacks name, type, server or port", i)
		}
		if names[name] {
			return fmt.Errorf("duplicate proxy name %q", name)
		}
		names[name] = true
	}
	groups, ok := doc["proxy-groups"].([]any)
	if !ok && doc["proxy-groups"] != nil {
		return errors.New("proxy-groups is not a list")
	}
	for i, gr := range groups {
		m, ok := gr.(map[string]any)
		if !ok {
			return fmt.Errorf("proxy-groups[%d] is not a mapping", i)
		}
		name, _ := m["name"].(string)
		if name == "" || names[name] {
			return fmt.Errorf("proxy-groups[%d] has an empty or duplicate name", i)
		}
		names[name] = true
	}
	names["GLOBAL"] = true
	for _, gr := range groups {
		m := gr.(map[string]any)
		list, _ := m["proxies"].([]any)
		for _, ref := range list {
			if s, _ := ref.(string); !names[s] {
				return fmt.Errorf("proxy group %q references unknown proxy %v", m["name"], ref)
			}
		}
	}
	for _, p := range proxies {
		m := p.(map[string]any)
		if d, ok := m["dialer-proxy"]; ok {
			if s, _ := d.(string); !names[s] {
				return fmt.Errorf("proxy %q has unknown dialer-proxy %v", m["name"], d)
			}
		}
	}
	rules, _ := doc["rules"].([]any)
	for _, r := range rules {
		line, ok := r.(string)
		if !ok {
			return fmt.Errorf("rule %v is not a string", r)
		}
		if strings.Contains(line, "(") { // logical rules from overrides are not inspected
			continue
		}
		parts := strings.Split(line, ",")
		target := ""
		switch {
		case strings.EqualFold(strings.TrimSpace(parts[0]), "MATCH") && len(parts) >= 2:
			target = parts[1]
		case len(parts) >= 3:
			target = parts[2]
		default:
			return fmt.Errorf("malformed rule %q", line)
		}
		if !names[strings.TrimSpace(target)] {
			return fmt.Errorf("rule %q targets unknown policy", line)
		}
	}
	return nil
}
