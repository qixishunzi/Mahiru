package format

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Line based configuration formats (Surge, Loon, Quantumult X). Node and
// group names are sanitised by gen.cleanName (no ',', '=' or '"'); values
// that cannot be expressed are rejected in Client.quirks.

// confDNS extracts plain IP resolvers (and DoH / DoQ URLs when allowed) from
// the Mihomo style DNS section.
func (g *gen) confDNS(allowEncrypted bool) (plain, encrypted []string) {
	if len(g.opt.DNS) == 0 || g.opt.DNS["enable"] == false {
		return nil, nil
	}
	seen := map[string]bool{}
	for _, key := range []string{"default-nameserver", "nameserver"} {
		for _, a := range anyStrings(g.opt.DNS[key]) {
			a = strings.TrimSpace(a)
			if i := strings.IndexByte(a, '#'); i >= 0 {
				a = a[:i]
			}
			lower := strings.ToLower(a)
			if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "quic://") {
				if allowEncrypted && !seen[a] {
					seen[a] = true
					encrypted = append(encrypted, a)
				} else if !allowEncrypted {
					g.warnf("dns server %q is not supported by %s", a, g.c.Name)
				}
				continue
			}
			host, port, err := splitHostPortLoose(strings.TrimPrefix(lower, "udp://"))
			ip, ipErr := netip.ParseAddr(host)
			if err != nil || ipErr != nil || (port != "" && port != "53") {
				g.warnf("dns server %q is not supported by %s", a, g.c.Name)
				continue
			}
			if !seen[ip.String()] {
				seen[ip.String()] = true
				plain = append(plain, ip.String())
			}
		}
	}
	return plain, encrypted
}

// confRules translates rules for Surge and Loon; remote collects Loon's
// [Remote Rule] lines (nil for Surge, which uses inline RULE-SET).
func (g *gen) confRules(remote *[]string) []string {
	var out []string
	final := false
	for _, r := range g.rules() {
		switch r.typ {
		case "MATCH":
			out = append(out, "FINAL,"+r.target)
			final = true
			continue
		case "GEOIP":
			if strings.EqualFold(r.payload, "LAN") {
				g.warnf("rule %q dropped: GEOIP,LAN is not supported by %s", r.raw, g.c.Name)
				continue
			}
		case "DST-PORT":
			if _, err := strconv.Atoi(r.payload); err != nil {
				g.warnf("rule %q dropped: only single ports are supported by %s", r.raw, g.c.Name)
				continue
			}
			r.typ = "DEST-PORT"
		case "RULE-SET":
			rp, ok := g.provider(r.payload)
			if !ok || !strings.EqualFold(rp.Behavior, "classical") || !strings.EqualFold(rp.Format, "text") || !isHTTPURL(rp.URL) {
				g.warnf("rule %q dropped: %s needs a classical text rule provider", r.raw, g.c.Name)
				continue
			}
			if remote != nil {
				*remote = append(*remote, fmt.Sprintf("%s, policy=%s, tag=%s, enabled=true", rp.URL, r.target, g.cleanName(rp.Name)))
				continue
			}
			r.payload = rp.URL
		}
		line := r.typ + "," + r.payload + "," + r.target
		if r.noResolve && contains([]string{"IP-CIDR", "IP-CIDR6", "GEOIP", "RULE-SET"}, r.typ) {
			line += ",no-resolve"
		}
		out = append(out, line)
	}
	if !final {
		out = append(out, "FINAL,DIRECT")
	}
	return out
}

func managedInterval(hours int) int {
	if hours <= 0 {
		hours = 24
	}
	return hours * 3600
}

// ---------------------------------------------------------------------------
// Surge
// ---------------------------------------------------------------------------

func surgeQuote(v string) string {
	if strings.ContainsAny(v, ",=;# ") || strings.TrimSpace(v) != v {
		return `"` + v + `"`
	}
	return v
}

func (g *gen) surge() ([]byte, error) {
	var b strings.Builder
	if u := strings.TrimSpace(g.opt.ManagedURL); u != "" {
		if isHTTPURL(u) {
			fmt.Fprintf(&b, "#!MANAGED-CONFIG %s interval=%d strict=false\n\n", u, managedInterval(g.opt.UpdateIntervalHours))
		} else {
			g.warnf("managed config URL ignored: not an http(s) URL")
		}
	}
	plain, encrypted := g.confDNS(true)
	if len(plain) == 0 {
		plain = []string{"system"}
	}
	b.WriteString("[General]\nloglevel = notify\n")
	b.WriteString("dns-server = " + strings.Join(plain, ", ") + "\n")
	if len(encrypted) > 0 {
		b.WriteString("encrypted-dns-server = " + strings.Join(encrypted, ", ") + "\n")
	}
	b.WriteString("\n[Proxy]\n")
	for _, n := range g.nodes {
		b.WriteString(g.surgeProxy(n) + "\n")
	}
	b.WriteString("\n[Proxy Group]\n")
	for _, gr := range g.groups {
		line := gr.name + " = " + gr.typ + ", " + strings.Join(gr.members, ", ")
		if gr.typ != "select" {
			line += fmt.Sprintf(", url=%s, interval=%d", groupURL(gr), groupInterval(gr))
		}
		if gr.typ == "url-test" && gr.src.Tolerance > 0 {
			line += fmt.Sprintf(", tolerance=%d", gr.src.Tolerance)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n[Rule]\n")
	for _, l := range g.confRules(nil) {
		b.WriteString(l + "\n")
	}
	return []byte(b.String()), nil
}

func (g *gen) surgeProxy(n *gnode) string {
	s := n.Spec
	sec := securityOf(s)
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+surgeQuote(v))
		}
	}
	head := func(typ string) string { return fmt.Sprintf("%s = %s, %s, %d", n.final, typ, s.Server, s.Port) }
	ws := func() {
		if s.Transport.TransportType() != "ws" {
			return
		}
		add("ws", "true")
		add("ws-path", s.Transport.Path)
		if s.Transport.Host != "" {
			add("ws-headers", "Host:"+s.Transport.Host)
		}
	}
	tlsOpts := func() {
		add("sni", sniOf(s))
		if s.TLS.AllowInsecure {
			add("skip-cert-verify", "true")
		}
		if s.TLS.PinnedCertSHA256 != "" {
			add("server-cert-fingerprint-sha256", s.TLS.PinnedCertSHA256)
		}
	}
	var line string
	switch n.proto {
	case "shadowsocks":
		line = head("ss")
		add("encrypt-method", strings.ToLower(s.Method))
		add("password", s.Password)
		if s.ShadowTLS != nil {
			add("shadow-tls-password", s.ShadowTLS.Password)
			add("shadow-tls-sni", stlsSNI(s))
			add("shadow-tls-version", "3")
		} else if s.UDP {
			add("udp-relay", "true")
		}
	case "vmess":
		line = head("vmess")
		add("username", s.UUID)
		ws()
		if sec == "tls" {
			add("tls", "true")
			tlsOpts()
		}
		add("vmess-aead", "true")
	case "trojan":
		line = head("trojan")
		add("password", s.Password)
		ws()
		tlsOpts()
	case "hysteria2":
		line = head("hysteria2")
		add("password", s.Password)
		tlsOpts()
		if s.DownMbps > 0 {
			add("download-bandwidth", strconv.Itoa(s.DownMbps))
		}
		if s.Ports != "" {
			parts = append(parts, `port-hopping="`+strings.ReplaceAll(s.Ports, ",", ";")+`"`)
			if s.HopIntervalSec > 0 {
				add("port-hopping-interval", strconv.Itoa(s.HopIntervalSec))
			}
		}
	case "tuic":
		line = head("tuic-v5")
		add("password", s.Password)
		add("uuid", s.UUID)
		tlsOpts()
		if len(s.TLS.ALPN) > 0 {
			add("alpn", s.TLS.ALPN[0])
		}
	case "socks", "http":
		typ := "socks5"
		if n.proto == "http" {
			typ = "http"
			if sec == "tls" {
				typ = "https"
			}
		}
		line = head(typ)
		if s.Username != "" {
			line += ", " + surgeQuote(s.Username) + ", " + surgeQuote(s.Password)
		}
		if sec == "tls" {
			tlsOpts()
		}
		if n.proto == "socks" && s.UDP {
			add("udp-relay", "true")
		}
	}
	if n.dialer != "" {
		add("underlying-proxy", n.dialer)
	}
	if len(parts) > 0 {
		line += ", " + strings.Join(parts, ", ")
	}
	return line
}

// ---------------------------------------------------------------------------
// Loon
// ---------------------------------------------------------------------------

func (g *gen) loon() ([]byte, error) {
	var b strings.Builder
	plain, _ := g.confDNS(false)
	if len(plain) == 0 {
		plain = []string{"system"}
	}
	b.WriteString("[General]\ndns-server = " + strings.Join(plain, ",") + "\n")
	b.WriteString("\n[Proxy]\n")
	for _, n := range g.nodes {
		b.WriteString(g.loonProxy(n) + "\n")
	}
	b.WriteString("\n[Proxy Group]\n")
	for _, gr := range g.groups {
		line := gr.name + " = " + gr.typ + "," + strings.Join(gr.members, ",")
		if gr.typ != "select" {
			line += fmt.Sprintf(",url=%s,interval=%d", groupURL(gr), groupInterval(gr))
		}
		if gr.typ == "url-test" && gr.src.Tolerance > 0 {
			line += fmt.Sprintf(",tolerance=%d", gr.src.Tolerance)
		}
		b.WriteString(line + "\n")
	}
	var remote []string
	rules := g.confRules(&remote)
	if len(remote) > 0 {
		b.WriteString("\n[Remote Rule]\n")
		for _, l := range remote {
			b.WriteString(l + "\n")
		}
	}
	b.WriteString("\n[Rule]\n")
	for _, l := range rules {
		b.WriteString(l + "\n")
	}
	return []byte(b.String()), nil
}

func (g *gen) loonProxy(n *gnode) string {
	s := n.Spec
	sec := securityOf(s)
	q := func(v string) string { return `"` + v + `"` }
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	transport := func() {
		if s.Transport.TransportType() == "ws" {
			add("transport", "ws")
			path := s.Transport.Path
			if path == "" {
				path = "/"
			}
			add("path", path)
			add("host", s.Transport.Host)
		} else {
			add("transport", "tcp")
		}
	}
	tlsOpts := func(overTLS bool) {
		if sec == "none" {
			return
		}
		if overTLS {
			add("over-tls", "true")
		}
		add("sni", sniOf(s))
		if s.TLS.AllowInsecure {
			add("skip-cert-verify", "true")
		}
	}
	var head string
	switch n.proto {
	case "shadowsocks":
		head = fmt.Sprintf("%s = Shadowsocks,%s,%d,%s,%s", n.final, s.Server, s.Port, strings.ToLower(s.Method), q(s.Password))
	case "vmess":
		cipher := strings.ToLower(s.Security)
		if !contains([]string{"auto", "aes-128-gcm", "chacha20-poly1305", "none"}, cipher) {
			cipher = "auto"
		}
		head = fmt.Sprintf("%s = vmess,%s,%d,%s,%s", n.final, s.Server, s.Port, cipher, q(s.UUID))
		transport()
		add("alterId", "0")
		tlsOpts(true)
	case "vless":
		head = fmt.Sprintf("%s = VLESS,%s,%d,%s", n.final, s.Server, s.Port, q(s.UUID))
		transport()
		add("flow", s.Flow)
		if sec == "reality" {
			add("public-key", q(s.TLS.Reality.PublicKey))
			add("short-id", shortIDOf(s))
		}
		tlsOpts(true)
	case "trojan":
		head = fmt.Sprintf("%s = trojan,%s,%d,%s", n.final, s.Server, s.Port, q(s.Password))
		transport()
		tlsOpts(false)
	case "hysteria2":
		head = fmt.Sprintf("%s = Hysteria2,%s,%d,%s", n.final, s.Server, s.Port, q(s.Password))
		tlsOpts(false)
	case "socks", "http":
		typ := "socks5"
		if n.proto == "http" {
			typ = "http"
		}
		head = fmt.Sprintf("%s = %s,%s,%d", n.final, typ, s.Server, s.Port)
		if s.Username != "" {
			head += "," + s.Username + "," + q(s.Password)
		}
	}
	if s.UDP && n.proto != "http" || n.proto == "hysteria2" {
		add("udp", "true")
	}
	if len(parts) == 0 {
		return head
	}
	return head + "," + strings.Join(parts, ",")
}

// ---------------------------------------------------------------------------
// Quantumult X
// ---------------------------------------------------------------------------

func (g *gen) quanX() ([]byte, error) {
	var b strings.Builder
	checkURL := ""
	for _, gr := range g.groups {
		if gr.typ != "select" {
			checkURL = groupURL(gr)
			break
		}
	}
	b.WriteString("[general]\n")
	if checkURL != "" {
		b.WriteString("server_check_url=" + checkURL + "\n")
	}
	if plain, _ := g.confDNS(false); len(plain) > 0 {
		b.WriteString("\n[dns]\n")
		for _, ip := range plain {
			b.WriteString("server=" + ip + "\n")
		}
	}
	b.WriteString("\n[policy]\n")
	for _, gr := range g.groups {
		var line string
		members := strings.Join(gr.members, ", ")
		switch gr.typ {
		case "url-test":
			line = fmt.Sprintf("url-latency-benchmark=%s, %s, check-interval=%d", gr.name, members, groupInterval(gr))
			if gr.src.Tolerance > 0 {
				line += fmt.Sprintf(", tolerance=%d", gr.src.Tolerance)
			}
		case "fallback":
			line = fmt.Sprintf("available=%s, %s", gr.name, members)
		case "load-balance":
			line = fmt.Sprintf("round-robin=%s, %s", gr.name, members)
		default:
			line = fmt.Sprintf("static=%s, %s", gr.name, members)
		}
		if icon := strings.TrimSpace(gr.src.Icon); isHTTPURL(icon) && !strings.Contains(icon, ",") {
			line += ", img-url=" + icon
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n[server_local]\n")
	for _, n := range g.nodes {
		b.WriteString(g.quanXProxy(n) + "\n")
	}
	// rule lists go to [filter_remote] (force-policy sets their target)
	var local, remote strings.Builder
	final := false
	for _, r := range g.rules() {
		if r.target != "direct" && r.target != "reject" && g.groupIdx[r.target] == nil {
			g.warnf("rule %q dropped: Quantumult X rules must target a policy group, direct or reject", r.raw)
			continue
		}
		var typ string
		switch r.typ {
		case "MATCH":
			local.WriteString("final, " + r.target + "\n")
			final = true
			continue
		case "RULE-SET":
			rp, ok := g.provider(r.payload)
			if !ok || !isHTTPURL(rp.URL) || strings.Contains(rp.URL, ",") {
				g.warnf("rule %q dropped: %s needs a rule list URL", r.raw, g.c.Name)
				continue
			}
			fmt.Fprintf(&remote, "%s, tag=%s, force-policy=%s, update-interval=86400, opt-parser=false, enabled=true\n",
				rp.URL, g.cleanName(rp.Name), r.target)
			continue
		case "DOMAIN":
			typ = "host"
		case "DOMAIN-SUFFIX":
			typ = "host-suffix"
		case "DOMAIN-KEYWORD":
			typ = "host-keyword"
		case "IP-CIDR":
			typ = "ip-cidr"
		case "IP-CIDR6":
			typ = "ip6-cidr"
		case "GEOIP":
			if strings.EqualFold(r.payload, "LAN") {
				g.warnf("rule %q dropped: GEOIP,LAN is not supported by %s", r.raw, g.c.Name)
				continue
			}
			typ = "geoip"
		default:
			continue
		}
		local.WriteString(typ + ", " + r.payload + ", " + r.target + "\n")
	}
	if !final {
		local.WriteString("final, direct\n")
	}
	if remote.Len() > 0 {
		b.WriteString("\n[filter_remote]\n" + remote.String())
	}
	b.WriteString("\n[filter_local]\n" + local.String())
	return []byte(b.String()), nil
}

func (g *gen) quanXProxy(n *gnode) string {
	s := n.Spec
	sec := securityOf(s)
	tr := s.Transport.TransportType()
	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	verify := func() { add("tls-verification", strconv.FormatBool(!s.TLS.AllowInsecure)) }
	wsHost := s.Transport.Host
	if wsHost == "" {
		wsHost = sniOf(s)
	}
	wsPath := s.Transport.Path
	if wsPath == "" {
		wsPath = "/"
	}
	hp := net.JoinHostPort(s.Server, strconv.Itoa(s.Port))
	var head string
	switch n.proto {
	case "shadowsocks":
		head = "shadowsocks=" + hp
		add("method", strings.ToLower(s.Method))
		add("password", s.Password)
		add("udp-relay", strconv.FormatBool(s.UDP))
	case "vmess", "vless":
		head = n.proto + "=" + hp
		method := "none"
		if n.proto == "vmess" {
			switch strings.ToLower(s.Security) {
			case "aes-128-gcm":
				method = "aes-128-gcm"
			case "none", "zero":
				method = "none"
			default:
				method = "chacha20-ietf-poly1305"
			}
		}
		add("method", method)
		add("password", s.UUID)
		switch {
		case tr == "ws" && sec == "tls":
			add("obfs", "wss")
			add("obfs-host", wsHost)
			add("obfs-uri", wsPath)
		case tr == "ws":
			add("obfs", "ws")
			add("obfs-host", s.Transport.Host)
			add("obfs-uri", wsPath)
		case sec == "tls":
			add("obfs", "over-tls")
			add("obfs-host", sniOf(s))
		}
		if sec == "tls" {
			verify()
		}
		if n.proto == "vmess" {
			add("aead", "true")
		}
	case "trojan":
		head = "trojan=" + hp
		add("password", s.Password)
		if tr == "ws" {
			add("obfs", "wss")
			add("obfs-host", wsHost)
			add("obfs-uri", wsPath)
		} else {
			add("over-tls", "true")
			add("tls-host", sniOf(s))
		}
		verify()
		if s.UDP {
			add("udp-relay", "true")
		}
	case "socks":
		head = "socks5=" + hp
		add("username", s.Username)
		add("password", s.Password)
		if s.UDP {
			add("udp-relay", "true")
		}
	case "http":
		head = "http=" + hp
		add("username", s.Username)
		add("password", s.Password)
		if sec == "tls" {
			add("over-tls", "true")
			add("tls-host", sniOf(s))
			verify()
		}
	}
	add("tag", n.final)
	return head + ", " + strings.Join(parts, ", ")
}
