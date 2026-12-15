package format

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"mahiru/internal/model"
)

// sing-box output targets the 1.12 schema:
//   - DNS servers use the typed format ({"type":"udp","server":...}); servers
//     addressed by domain get a domain_resolver, route.default_domain_resolver is set;
//   - no legacy special outbounds: REJECT becomes the "reject" rule action
//     (the block outbound is deprecated since 1.11);
//   - geoip / geosite are only usable as rule sets (route.rule_set, remote, binary);
//   - WireGuard is rendered as an endpoint (the outbound form is deprecated);
//   - Hysteria 2 port hopping uses server_ports (≥1.11).
const sbInbound = "mixed-in"

func (g *gen) singBox() ([]byte, error) {
	doc := newMap()
	doc.set("log", newMap().set("level", "info"))
	dns, resolver := g.sbDNS()
	doc.set("dns", dns)
	doc.set("inbounds", []any{newMap().set("type", "mixed").set("tag", sbInbound).set("listen", "127.0.0.1").set("listen_port", 2080)})

	used := map[string]bool{"DIRECT": true}
	for _, gr := range g.groups {
		used[gr.name] = true
	}
	for _, n := range g.nodes {
		used[n.final] = true
	}
	outbounds := []any{}
	for _, gr := range g.groups {
		outbounds = append(outbounds, g.sbGroup(gr))
	}
	var endpoints []any
	for _, n := range g.nodes {
		if n.proto == "wireguard" {
			endpoints = append(endpoints, g.sbWireGuard(n))
			continue
		}
		main, extra := g.sbOutbound(n, used)
		outbounds = append(outbounds, main)
		if extra != nil {
			outbounds = append(outbounds, extra)
		}
	}
	outbounds = append(outbounds, newMap().set("type", "direct").set("tag", "DIRECT"))
	if len(endpoints) > 0 {
		doc.set("endpoints", endpoints)
	}
	doc.set("outbounds", outbounds)
	route, emittedSets := g.sbRoute(resolver)
	g.sbAttachDNSRules(dns, emittedSets)
	doc.set("route", route)

	if len(g.opt.Override) > 0 {
		ov, err := parseOverride(g.opt.Override, true)
		if err != nil {
			return nil, err
		}
		if ov != nil {
			mergeInto(doc, ov)
		}
	}
	body, err := encodeJSON(doc)
	if err != nil {
		return nil, fmt.Errorf("encode JSON: %w", err)
	}
	if err := validateSingBox(body); err != nil {
		return nil, fmt.Errorf("generated sing-box document is invalid: %w", err)
	}
	return body, nil
}

func (g *gen) sbGroup(gr *ggroup) *omap {
	if gr.typ == "select" {
		return newMap().set("type", "selector").set("tag", gr.name).set("outbounds", gr.members)
	}
	if gr.typ != "url-test" {
		g.warnf("proxy group %q: %s is approximated by urltest in sing-box", gr.name, gr.typ)
	}
	m := newMap().set("type", "urltest").set("tag", gr.name).set("outbounds", gr.members)
	m.set("url", groupURL(gr)).set("interval", fmt.Sprintf("%ds", groupInterval(gr)))
	if gr.typ == "url-test" {
		m.num("tolerance", gr.src.Tolerance)
	}
	return m
}

func (g *gen) sbTLS(s model.ProxySpec, proto string) *omap {
	sec := securityOf(s)
	if sec == "none" {
		return nil
	}
	t := newMap().set("enabled", true)
	t.str("server_name", sniOf(s))
	t.flag("insecure", s.TLS.AllowInsecure)
	t.list("alpn", s.TLS.ALPN)
	quic := proto == "hysteria2" || proto == "tuic"
	if !quic {
		fp := strings.ToLower(s.TLS.Fingerprint)
		if fp == "" && sec == "reality" {
			fp = "chrome" // uTLS is required for REALITY clients
		}
		if fp != "" {
			t.set("utls", newMap().set("enabled", true).set("fingerprint", fp))
		}
		if s.TLS.ECH {
			t.set("ech", newMap().set("enabled", true))
		}
	}
	if sec == "reality" {
		t.set("reality", newMap().set("enabled", true).set("public_key", s.TLS.Reality.PublicKey).str("short_id", shortIDOf(s)))
	}
	return t
}

func sbTransport(t model.TransportSpec) *omap {
	switch t.TransportType() {
	case "ws":
		m := newMap().set("type", "ws").str("path", t.Path).sub("headers", transportHeaders(t))
		if t.MaxEarlyData > 0 {
			m.set("max_early_data", t.MaxEarlyData).str("early_data_header_name", t.EarlyDataHeader)
		}
		return m
	case "httpupgrade":
		h := transportHeaders(t)
		h.del("Host")
		return newMap().set("type", "httpupgrade").str("host", t.Host).str("path", t.Path).sub("headers", h)
	case "grpc":
		return newMap().set("type", "grpc").str("service_name", t.ServiceName)
	case "h2":
		m := newMap().set("type", "http")
		if t.Host != "" {
			m.set("host", []string{t.Host})
		}
		return m.str("path", t.Path)
	case "quic":
		return newMap().set("type", "quic")
	}
	return nil
}

func sbMux(s model.ProxySpec) *omap {
	m := s.Mux
	if m == nil || !m.Enabled || s.Flow != "" {
		return nil
	}
	o := newMap().set("enabled", true)
	if contains([]string{"smux", "yamux", "h2mux"}, m.Protocol) {
		o.set("protocol", m.Protocol)
	}
	o.num("max_connections", m.MaxConnections)
	if m.MaxConnections == 0 {
		o.num("max_streams", m.MaxStreams)
	}
	return o.flag("padding", m.Padding)
}

// sbOutbound renders one node; extra is the helper shadowtls outbound.
func (g *gen) sbOutbound(n *gnode, used map[string]bool) (main, extra *omap) {
	s := n.Spec
	o := newMap().set("type", n.proto).set("tag", n.final)
	server := func() { o.set("server", s.Server).set("server_port", s.Port) }
	tcpOnly := func() {
		if !s.UDP {
			o.set("network", "tcp")
		}
	}
	switch n.proto {
	case "vless":
		server()
		o.set("uuid", s.UUID).str("flow", s.Flow)
		tcpOnly()
	case "vmess":
		server()
		sec := strings.ToLower(s.Security)
		if sec == "" {
			sec = "auto"
		}
		o.set("uuid", s.UUID).set("security", sec)
		tcpOnly()
	case "trojan":
		server()
		o.set("password", s.Password)
		tcpOnly()
	case "shadowsocks":
		if s.ShadowTLS == nil {
			server()
		}
		o.set("method", strings.ToLower(s.Method)).set("password", s.Password)
		tcpOnly()
	case "hysteria2":
		if s.Ports != "" {
			var ranges []string
			for _, part := range strings.Split(s.Ports, ",") {
				part = strings.TrimSpace(part)
				lo, hi, ok := strings.Cut(part, "-")
				if !ok {
					hi = lo
				}
				ranges = append(ranges, strings.TrimSpace(lo)+":"+strings.TrimSpace(hi))
			}
			// server_ports conflicts with server_port; hopping ports are
			// redirected to the listening port on the server.
			o.set("server", s.Server).set("server_ports", ranges)
			if s.HopIntervalSec > 0 {
				o.set("hop_interval", fmt.Sprintf("%ds", s.HopIntervalSec))
			}
		} else {
			server()
		}
		o.num("up_mbps", s.UpMbps).num("down_mbps", s.DownMbps)
		if s.Obfs != "" {
			o.set("obfs", newMap().set("type", strings.ToLower(s.Obfs)).set("password", s.ObfsPassword))
		}
		o.set("password", s.Password)
	case "tuic":
		server()
		o.set("uuid", s.UUID).set("password", s.Password)
		o.str("congestion_control", s.CongestionControl).str("udp_relay_mode", s.UDPRelayMode)
		o.flag("zero_rtt_handshake", s.ZeroRTT)
	case "anytls":
		server()
		o.set("password", s.Password)
	case "socks":
		server()
		o.set("version", "5").str("username", s.Username).str("password", s.Password)
		tcpOnly()
	case "http":
		server()
		o.str("username", s.Username).str("password", s.Password)
	}
	if n.proto != "shadowsocks" && n.proto != "socks" {
		o.sub("tls", g.sbTLS(s, n.proto))
	}
	if contains([]string{"vless", "vmess", "trojan"}, n.proto) {
		o.sub("transport", sbTransport(s.Transport))
	}
	if contains([]string{"vless", "vmess", "trojan", "shadowsocks"}, n.proto) {
		o.sub("multiplex", sbMux(s))
	}
	if n.proto == "shadowsocks" && s.ShadowTLS != nil {
		tag := n.final + " (ShadowTLS)"
		for i := 2; used[tag]; i++ {
			tag = fmt.Sprintf("%s (ShadowTLS %d)", n.final, i)
		}
		used[tag] = true
		if s.UDP && (s.Mux == nil || !s.Mux.Enabled) {
			// ShadowTLS carries TCP only; tunnel UDP with UoT v2.
			o.set("udp_over_tcp", newMap().set("enabled", true).set("version", 2))
		}
		o.set("detour", tag)
		fp := strings.ToLower(s.TLS.Fingerprint)
		if fp == "" {
			fp = "chrome"
		}
		extra = newMap().set("type", "shadowtls").set("tag", tag).set("server", s.Server).set("server_port", s.Port)
		extra.set("version", 3).set("password", s.ShadowTLS.Password)
		extra.set("tls", newMap().set("enabled", true).set("server_name", stlsSNI(s)).
			set("utls", newMap().set("enabled", true).set("fingerprint", fp)))
		if n.dialer != "" {
			extra.set("detour", n.dialer)
		}
		return o, extra
	}
	if n.dialer != "" {
		o.set("detour", n.dialer)
	}
	return o, nil
}

func (g *gen) sbWireGuard(n *gnode) *omap {
	w := n.Spec.WireGuard
	var addrs []string
	for _, a := range w.Address {
		a = strings.TrimSpace(a)
		if _, err := netip.ParsePrefix(a); err == nil {
			addrs = append(addrs, a)
		} else if ip, err := netip.ParseAddr(a); err == nil {
			addrs = append(addrs, netip.PrefixFrom(ip, ip.BitLen()).String())
		}
	}
	allowed := w.AllowedIPs
	if len(allowed) == 0 {
		allowed = []string{"0.0.0.0/0", "::/0"}
	}
	peer := newMap().set("address", n.Spec.Server).set("port", n.Spec.Port).set("public_key", w.PeerPublicKey)
	peer.str("pre_shared_key", w.PresharedKey).list("allowed_ips", allowed)
	peer.num("persistent_keepalive_interval", w.Keepalive)
	if len(w.Reserved) > 0 {
		peer.set("reserved", w.Reserved)
	}
	m := newMap().set("type", "wireguard").set("tag", n.final)
	m.num("mtu", w.MTU).list("address", addrs).set("private_key", w.PrivateKey)
	m.set("peers", []any{peer})
	if n.dialer != "" {
		m.set("detour", n.dialer)
	}
	return m
}

// ---------------------------------------------------------------------------
// DNS
// ---------------------------------------------------------------------------

func anyStrings(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []string:
		return t
	case []any:
		var out []string
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

var sbDNSDefaultPort = map[string]int{"udp": 53, "tcp": 53, "tls": 853, "https": 443, "quic": 853, "h3": 443}

// sbDNSServer converts one Mihomo nameserver address; needsResolver reports
// whether the server is addressed by domain name.
func (g *gen) sbDNSServer(raw, tag string) (srv *omap, needsResolver bool, err error) {
	addr := strings.TrimSpace(raw)
	h3, detour := false, ""
	if i := strings.IndexByte(addr, '#'); i >= 0 {
		for _, part := range strings.Split(addr[i+1:], "&") {
			if k, v, ok := strings.Cut(part, "="); ok {
				h3 = h3 || k == "h3" && v == "true"
			} else if part != "" && !strings.EqualFold(part, "RULES") {
				detour = part
			}
		}
		addr = addr[:i]
	}
	lower := strings.ToLower(addr)
	switch {
	case lower == "system" || lower == "system://" || lower == "local":
		return newMap().set("type", "local").set("tag", tag), false, nil
	case strings.HasPrefix(lower, "dhcp://"):
		m := newMap().set("type", "dhcp").set("tag", tag)
		if iface := addr[len("dhcp://"):]; iface != "" && !strings.EqualFold(iface, "system") && iface != "auto" {
			m.set("interface", iface)
		}
		return m, false, nil
	}
	scheme, rest := "udp", addr
	if s, r, ok := strings.Cut(addr, "://"); ok {
		scheme, rest = strings.ToLower(s), r
	}
	path := ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		path, rest = rest[i:], rest[:i]
	}
	if scheme == "https" && h3 {
		scheme = "h3"
	}
	if _, ok := sbDNSDefaultPort[scheme]; !ok {
		return nil, false, fmt.Errorf("unsupported scheme %q", scheme)
	}
	host, portStr, err := splitHostPortLoose(rest)
	if err != nil || host == "" {
		return nil, false, errors.New("invalid address")
	}
	m := newMap().set("type", scheme).set("tag", tag).set("server", host)
	if portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || !validPort(port) {
			return nil, false, errors.New("invalid port")
		}
		if port != sbDNSDefaultPort[scheme] {
			m.set("server_port", port)
		}
	}
	if (scheme == "https" || scheme == "h3") && path != "" && path != "/dns-query" {
		m.set("path", path)
	}
	if detour != "" {
		if t, ok := g.resolveTarget(detour); ok && t != "DIRECT" && t != "REJECT" && t != "REJECT-DROP" {
			m.set("detour", t)
		} else if !ok {
			g.warnf("dns server %q: proxy %q is not available, connecting directly", tag, detour)
		}
	}
	_, ipErr := netip.ParseAddr(host)
	return m, ipErr != nil, nil
}

func (g *gen) sbDNS() (*omap, string) {
	dns := g.opt.DNS
	local := func() *omap { return newMap().set("type", "local").set("tag", "local") }
	if len(dns) == 0 || dns["enable"] == false {
		return newMap().set("servers", []any{local()}).set("final", "local"), "local"
	}
	keys := make([]string, 0, len(dns))
	for k := range dns {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch k {
		case "enable", "ipv6", "default-nameserver", "nameserver", "listen", "fallback", "nameserver-policy",
			"proxy-server-nameserver", "direct-nameserver", "respect-rules", "fallback-filter":
		default:
			g.warnf("dns.%s is not translated for sing-box", k)
		}
	}
	type entry struct {
		srv          *omap
		needResolver bool
	}
	var entries []entry
	var tags []string
	resolver := ""
	for i, a := range anyStrings(dns["default-nameserver"]) {
		tag := fmt.Sprintf("bootstrap-%d", i+1)
		srv, needs, err := g.sbDNSServer(a, tag)
		if err != nil || needs {
			g.warnf("dns default-nameserver %q skipped: must be an IP address", a)
			continue
		}
		entries = append(entries, entry{srv, false})
		if resolver == "" {
			resolver = tag
		}
	}
	for i, a := range anyStrings(dns["nameserver"]) {
		tag := fmt.Sprintf("dns-%d", i+1)
		srv, needs, err := g.sbDNSServer(a, tag)
		if err != nil {
			g.warnf("dns nameserver %q skipped: %v", a, err)
			continue
		}
		entries = append(entries, entry{srv, needs})
		tags = append(tags, tag)
	}
	if resolver == "" {
		for _, e := range entries {
			if v, ok := e.srv.get("type"); ok && !e.needResolver && v != "dhcp" {
				t, _ := e.srv.get("tag")
				resolver, _ = t.(string)
				break
			}
		}
	}
	servers := []any{}
	needLocal := len(tags) == 0
	if resolver == "" {
		resolver, needLocal = "local", true
	}
	for _, e := range entries {
		if e.needResolver {
			e.srv.set("domain_resolver", resolver)
		}
		servers = append(servers, e.srv)
	}
	if needLocal {
		servers = append(servers, local())
	}
	final := "local"
	if len(tags) > 0 {
		final = tags[0]
	}
	out := newMap().set("servers", servers).set("final", final)
	if v, ok := dns["ipv6"].(bool); ok && !v {
		out.set("strategy", "ipv4_only")
	}
	return out, resolver
}

// ---------------------------------------------------------------------------
// Route
// ---------------------------------------------------------------------------

func sbAction(m *omap, target string) *omap {
	switch target {
	case "REJECT":
		return m.set("action", "reject")
	case "REJECT-DROP":
		return m.set("action", "reject").set("method", "drop")
	}
	return m.set("action", "route").set("outbound", target)
}

func parsePorts(payload string) (key string, val any, ok bool) {
	var singles []int
	var ranges []string
	for _, part := range strings.FieldsFunc(payload, func(r rune) bool { return r == '/' || r == ';' }) {
		part = strings.TrimSpace(part)
		if lo, hi, isRange := strings.Cut(part, "-"); isRange {
			a, err1 := strconv.Atoi(strings.TrimSpace(lo))
			b, err2 := strconv.Atoi(strings.TrimSpace(hi))
			if err1 != nil || err2 != nil || !validPort(a) || !validPort(b) || b < a {
				return "", nil, false
			}
			ranges = append(ranges, fmt.Sprintf("%d:%d", a, b))
			continue
		}
		p, err := strconv.Atoi(part)
		if err != nil || !validPort(p) {
			return "", nil, false
		}
		singles = append(singles, p)
	}
	switch {
	case len(singles) > 0 && len(ranges) == 0:
		return "port", singles, true
	case len(ranges) > 0 && len(singles) == 0:
		return "port_range", ranges, true
	}
	return "", nil, false
}

func (g *gen) sbRoute(resolver string) (*omap, map[string]bool) {
	final := "DIRECT"
	var rules []any
	sets := newMap()
	emittedSets := map[string]bool{}
	ruleSet := func(name string) (string, bool) {
		rp, ok := g.provider(name)
		format := map[string]string{"srs": "binary", "source": "source"}[strings.ToLower(rp.Format)]
		if !ok || format == "" || !isHTTPURL(rp.URL) {
			return "", false
		}
		tag := strings.TrimSpace(rp.Name)
		if _, exists := sets.get(tag); !exists {
			m := newMap().set("type", "remote").set("tag", tag).set("format", format).set("url", rp.URL)
			if rp.IntervalSec > 0 {
				m.set("update_interval", fmt.Sprintf("%ds", rp.IntervalSec))
			}
			sets.set(tag, m)
		}
		emittedSets[strings.ToLower(tag)] = true
		return tag, true
	}
	var last *omap
	lastKey, lastTarget := "", ""
	resolved := false
	parsed := g.rules()
	if len(parsed) > 1 || (len(parsed) == 1 && parsed[0].typ != "MATCH") {
		rules = append(rules, newMap().set("action", "sniff"))
	}
	for _, r := range parsed {
		if r.typ == "MATCH" {
			if r.target == "REJECT" || r.target == "REJECT-DROP" {
				rules = append(rules, sbAction(newMap().set("inbound", []string{sbInbound}), r.target))
			} else {
				final = r.target
			}
			break
		}
		key, val, needResolve := "", any(nil), false
		switch r.typ {
		case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-REGEX":
			key = map[string]string{"DOMAIN": "domain", "DOMAIN-SUFFIX": "domain_suffix", "DOMAIN-KEYWORD": "domain_keyword", "DOMAIN-REGEX": "domain_regex"}[r.typ]
			val = []string{r.payload}
		case "IP-CIDR", "IP-CIDR6":
			if _, err := netip.ParsePrefix(r.payload); err != nil {
				g.warnf("rule %q dropped: invalid CIDR", r.raw)
				continue
			}
			key, val, needResolve = "ip_cidr", []string{r.payload}, !r.noResolve
		case "SRC-IP-CIDR":
			key, val = "source_ip_cidr", []string{r.payload}
		case "DST-PORT":
			var ok bool
			if key, val, ok = parsePorts(r.payload); !ok {
				g.warnf("rule %q dropped: unsupported port expression", r.raw)
				continue
			}
		case "NETWORK":
			nw := strings.ToLower(r.payload)
			if nw != "tcp" && nw != "udp" {
				g.warnf("rule %q dropped: network must be tcp or udp", r.raw)
				continue
			}
			key, val = "network", []string{nw}
		case "GEOIP", "GEOSITE", "RULE-SET":
			if r.typ == "GEOIP" && strings.EqualFold(r.payload, "LAN") {
				key, val, needResolve = "ip_is_private", true, !r.noResolve
				break
			}
			name := r.payload
			if r.typ != "RULE-SET" {
				name = strings.ToLower(r.typ) + "-" + strings.ToLower(r.payload)
			}
			tag, ok := ruleSet(name)
			if !ok {
				g.warnf("rule %q dropped: no sing-box rule set (srs) named %q in rule providers", r.raw, name)
				continue
			}
			key, val = "rule_set", []string{tag}
			if rp, _ := g.provider(name); r.typ == "GEOIP" || strings.EqualFold(rp.Behavior, "ipcidr") {
				needResolve = !r.noResolve
			}
		default:
			g.warnf("rule %q dropped: unsupported by sing-box", r.raw)
			continue
		}
		if needResolve && !resolved {
			// Clash resolves the destination for IP rules without no-resolve;
			// sing-box needs an explicit resolve action for the same effect.
			rules = append(rules, newMap().set("inbound", []string{sbInbound}).set("action", "resolve"))
			resolved, last = true, nil
		}
		if last != nil && key == lastKey && r.target == lastTarget {
			cur, _ := last.get(key)
			switch c := cur.(type) {
			case []string:
				last.set(key, append(c, val.([]string)...))
				continue
			case []int:
				last.set(key, append(c, val.([]int)...))
				continue
			}
		}
		m := sbAction(newMap().set(key, val), r.target)
		rules = append(rules, m)
		last, lastKey, lastTarget = m, key, r.target
	}
	route := newMap()
	if len(rules) > 0 {
		route.set("rules", rules)
	}
	if len(sets.kvs) > 0 {
		var list []any
		for _, e := range sets.kvs {
			list = append(list, e.v)
		}
		route.set("rule_set", list)
	}
	route.set("final", final)
	route.set("default_domain_resolver", resolver)
	return route, emittedSets
}

// sbAttachDNSRules routes CN/private geosite rule sets to the domestic DNS
// server and sends remaining lookups through a proxied remote DNS server when
// fallback / geolocation-!cn nameservers and a proxy group are available.
func (g *gen) sbAttachDNSRules(dns *omap, emittedSets map[string]bool) {
	if len(g.opt.DNS) == 0 || g.opt.DNS["enable"] == false || len(g.groups) == 0 {
		return
	}
	// collect candidate overseas DNS servers from fallback or nameserver-policy
	var remoteRaw []string
	remoteRaw = append(remoteRaw, anyStrings(g.opt.DNS["fallback"])...)
	if pol, ok := g.opt.DNS["nameserver-policy"].(map[string]any); ok {
		remoteRaw = append(remoteRaw, anyStrings(pol["geosite:geolocation-!cn"])...)
	}
	if len(remoteRaw) == 0 {
		return
	}
	var cnSets []string
	for _, tag := range []string{"geosite-private", "geosite-cn"} {
		if emittedSets[tag] {
			cnSets = append(cnSets, tag)
		}
	}
	if len(cnSets) == 0 {
		return
	}
	detour := g.groups[0].name
	if detour == "" || detour == "DIRECT" || detour == "REJECT" {
		return
	}
	rawServers, _ := dns.get("servers")
	servers, _ := rawServers.([]any)
	localTag, _ := dns.get("final")
	localStr, _ := localTag.(string)
	if localStr == "" {
		localStr = "local"
	}
	// find an IP-based resolver tag for remote DoH hostnames (e.g. dns.google)
	resolver := ""
	for _, s := range servers {
		if sm, ok := s.(*omap); ok {
			t, _ := sm.get("tag")
			if ts, _ := t.(string); strings.HasPrefix(ts, "bootstrap-") {
				resolver = ts
				break
			}
		}
	}
	if resolver == "" {
		resolver = localStr
	}
	seenAddr := map[string]bool{}
	var remoteTag string
	idx := 1
	for _, raw := range remoteRaw {
		a := strings.TrimSpace(raw)
		if a == "" || seenAddr[a] {
			continue
		}
		seenAddr[a] = true
		tag := fmt.Sprintf("remote-%d", idx)
		srv, needs, err := g.sbDNSServer(a, tag)
		if err != nil {
			continue
		}
		if _, hasDetour := srv.get("detour"); !hasDetour {
			srv.set("detour", detour)
		}
		if needs {
			srv.set("domain_resolver", resolver)
		}
		servers = append(servers, srv)
		if remoteTag == "" {
			remoteTag = tag
		}
		idx++
	}
	if remoteTag == "" {
		return
	}
	dns.set("servers", servers)
	dns.set("rules", []any{
		newMap().set("rule_set", cnSets).set("server", localStr),
	})
	dns.set("final", remoteTag)
}

// ---------------------------------------------------------------------------
// Validation
// ---------------------------------------------------------------------------

func validateSingBox(body []byte) error {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return err
	}
	tags := map[string]bool{}
	var all []map[string]any
	for _, key := range []string{"outbounds", "endpoints"} {
		raw, ok := doc[key]
		if !ok {
			continue
		}
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s is not a list", key)
		}
		for i, e := range list {
			m, ok := e.(map[string]any)
			if !ok {
				return fmt.Errorf("%s[%d] is not an object", key, i)
			}
			tag, _ := m["tag"].(string)
			if tag == "" || tags[tag] {
				return fmt.Errorf("%s[%d] has an empty or duplicate tag", key, i)
			}
			tags[tag] = true
			all = append(all, m)
		}
	}
	for _, m := range all {
		if list, ok := m["outbounds"].([]any); ok {
			if len(list) == 0 {
				return fmt.Errorf("group %q has no outbounds", m["tag"])
			}
			for _, ref := range list {
				if s, _ := ref.(string); !tags[s] {
					return fmt.Errorf("group %q references unknown outbound %v", m["tag"], ref)
				}
			}
		}
		if d, ok := m["detour"]; ok {
			if s, _ := d.(string); !tags[s] {
				return fmt.Errorf("outbound %q has unknown detour %v", m["tag"], d)
			}
		}
	}
	dnsTags := map[string]bool{}
	if dns, ok := doc["dns"].(map[string]any); ok {
		servers, _ := dns["servers"].([]any)
		for i, s := range servers {
			m, ok := s.(map[string]any)
			tag, _ := m["tag"].(string)
			if !ok || tag == "" || dnsTags[tag] {
				return fmt.Errorf("dns.servers[%d] has an empty or duplicate tag", i)
			}
			dnsTags[tag] = true
		}
		for _, s := range servers {
			m := s.(map[string]any)
			if r, ok := m["domain_resolver"]; ok {
				if v, _ := r.(string); !dnsTags[v] {
					return fmt.Errorf("dns server %q has unknown domain_resolver", m["tag"])
				}
			}
			if d, ok := m["detour"]; ok {
				if v, _ := d.(string); !tags[v] {
					return fmt.Errorf("dns server %q has unknown detour", m["tag"])
				}
			}
		}
		if f, ok := dns["final"]; ok {
			if v, _ := f.(string); !dnsTags[v] {
				return fmt.Errorf("dns.final %v is unknown", f)
			}
		}
	}
	if route, ok := doc["route"].(map[string]any); ok {
		if f, ok := route["final"]; ok {
			if v, _ := f.(string); !tags[v] {
				return fmt.Errorf("route.final %v is unknown", f)
			}
		}
		if r, ok := route["default_domain_resolver"]; ok {
			if v, _ := r.(string); !dnsTags[v] {
				return fmt.Errorf("route.default_domain_resolver %v is unknown", r)
			}
		}
		sets := map[string]bool{}
		ruleSets, _ := route["rule_set"].([]any)
		for _, s := range ruleSets {
			if m, ok := s.(map[string]any); ok {
				// sing-box 1.14 lets one entry declare several tags
				for _, tag := range anyStrings(m["tag"]) {
					sets[tag] = true
				}
			}
		}
		rules, _ := route["rules"].([]any)
		for i, r := range rules {
			m, ok := r.(map[string]any)
			if !ok {
				return fmt.Errorf("route.rules[%d] is not an object", i)
			}
			if o, ok := m["outbound"]; ok {
				if v, _ := o.(string); !tags[v] {
					return fmt.Errorf("route.rules[%d] targets unknown outbound %v", i, o)
				}
			}
			for _, ref := range anyStrings(m["rule_set"]) {
				if !sets[ref] {
					return fmt.Errorf("route.rules[%d] references unknown rule set %q", i, ref)
				}
			}
		}
	}
	return nil
}
