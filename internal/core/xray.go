package core

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

type xrayAdapter struct{}

func init() { register(xrayAdapter{}) }

func (xrayAdapter) Kind() string { return protocol.CoreXray }

type obj = map[string]any

func listenOf(inb model.Inbound) []string {
	addrs := []string{inb.Listen}
	if addrs[0] == "" {
		addrs[0] = "::"
	}
	for _, a := range inb.ExtraListen.V {
		if a != "" && a != addrs[0] {
			addrs = append(addrs, a)
		}
	}
	return addrs
}

func setting(inb model.Inbound, k string) string {
	if v, ok := inb.Settings.V[k]; ok {
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(t)
		}
	}
	return ""
}

func (x xrayAdapter) Compile(in *CompileInput) (*Output, error) {
	out := &Output{}
	logLevel := in.LogLevel
	if logLevel == "" {
		logLevel = "warning"
	}
	cfg := obj{
		"log": obj{"loglevel": logLevel, "access": "none", "dnsLog": false},
	}
	// Xray runs inside the agent: counters are read in-process (no API port).
	cfg["stats"] = obj{}
	cfg["policy"] = obj{
		"levels": obj{"0": obj{
			"handshake":         8,
			"connIdle":          300,
			"uplinkOnly":        5,
			"downlinkOnly":      10,
			"statsUserUplink":   true,
			"statsUserDownlink": true,
		}},
		"system": obj{"statsInboundUplink": true, "statsInboundDownlink": true, "statsOutboundUplink": true, "statsOutboundDownlink": true},
	}
	var inbounds []any
	var guardRules []any
	sniff := sniffingFor(in.Rules)
	for _, ii := range in.Inbounds {
		ibs, ports, err := x.inbound(ii, sniff)
		if err != nil {
			return nil, err
		}
		inbounds = append(inbounds, ibs...)
		if len(ibs) > 0 {
			gib, grules, err := realityGuard(ii)
			if err != nil {
				return nil, err
			}
			if gib != nil {
				inbounds = append(inbounds, gib)
				guardRules = append(guardRules, grules...)
			}
		}
		out.Listen = append(out.Listen, ports...)
		for _, u := range ii.Users {
			out.Identities = append(out.Identities, u.Identity)
		}
	}
	cfg["inbounds"] = inbounds

	var outbounds []any
	var balancers []any
	var observe []string
	tags := map[string]bool{}
	for _, o := range in.Outbounds {
		if tags[o.Tag] {
			return nil, cerr(o.Tag, "duplicate outbound tag")
		}
		tags[o.Tag] = true
	}
	// final outbound must be first in Xray (default route)
	ordered := append([]OutboundInput(nil), in.Outbounds...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Tag == in.FinalTag && ordered[j].Tag != in.FinalTag })
	for _, o := range ordered {
		if o.Kind == model.OutboundGroup {
			b, err := x.balancer(o, tags)
			if err != nil {
				return nil, err
			}
			balancers = append(balancers, b)
			// every strategy but random / round robin picks from probe results
			if o.Strategy != "" && o.Strategy != "random" && o.Strategy != "round_robin" {
				observe = append(observe, o.Members...)
			}
			continue
		}
		ob, err := x.outbound(o, tags)
		if err != nil {
			return nil, err
		}
		outbounds = append(outbounds, ob)
	}
	if len(outbounds) == 0 {
		outbounds = append(outbounds, obj{"tag": "direct", "protocol": "freedom"})
	}
	if len(guardRules) > 0 {
		for _, t := range []string{guardDirect, guardBlock} {
			if tags[t] {
				return nil, cerr(t, "outbound tag is reserved")
			}
		}
		outbounds = append(outbounds,
			obj{"tag": guardDirect, "protocol": "freedom"},
			// delay 0: closed at once instead of held open for 30-90 s
			obj{"tag": guardBlock, "protocol": "freedom", "settings": obj{"firewall": []any{obj{"action": "block", "delay": 0}}}})
	}
	cfg["outbounds"] = outbounds

	routing := obj{"domainStrategy": "AsIs"}
	// the guards' rules come first: nothing else may route their traffic
	rules := guardRules
	balancerTags := map[string]bool{}
	for _, o := range in.Outbounds {
		if o.Kind == model.OutboundGroup {
			balancerTags[o.Tag] = true
		}
	}
	if in.DNS != nil {
		d, dnsRules, dnsWarns, err := x.dns(in.DNS, in.RuleSets, tags, balancerTags)
		if err != nil {
			return nil, err
		}
		cfg["dns"] = d
		rules = append(rules, dnsRules...)
		out.Warnings = append(out.Warnings, dnsWarns...)
	}
	ipRules := false
	for _, r := range in.Rules {
		rs, err := x.rule(r, in.RuleSets, tags, balancerTags)
		if err != nil {
			return nil, err
		}
		for _, rule := range rs {
			rules = append(rules, rule)
			if _, ok := rule["ip"]; ok {
				ipRules = true
			}
		}
	}
	// IP conditions (geoip:cn, private ranges, IP lists) only see the address
	// a client sends, and clients mostly send names: with AsIs "block
	// geoip:cn" never meets a name that resolves into China, and a name that
	// resolves to 127.0.0.1 gets past "block geoip:private". IPIfNonMatch
	// resolves a name no rule matched and tries the IP rules on its address.
	if ipRules {
		routing["domainStrategy"] = "IPIfNonMatch"
	}
	if in.FinalTag != "" && balancerTags[in.FinalTag] {
		rules = append(rules, obj{"type": "field", "network": "tcp,udp", "balancerTag": in.FinalTag, "ruleTag": "final"})
	}
	if len(rules) > 0 {
		routing["rules"] = rules
	}
	if len(balancers) > 0 {
		routing["balancers"] = balancers
	}
	cfg["routing"] = routing
	if len(observe) > 0 {
		cfg["observatory"] = obj{"subjectSelector": dedupe(observe), "probeURL": "https://www.gstatic.com/generate_204",
			"probeInterval": "1m", "enableConcurrency": true}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	out.Config = raw
	return out, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// sniffNeed is what the routing rules need from sniffing.
type sniffNeed struct {
	on   bool // rules match domains or sniffed protocols: sniff whatever the inbound says
	dest bool // domain rules send traffic to another server: it gets the domain, not the client's IP
}

// sniffingFor reads the routing rules: rules on domains and protocols only
// work when connections are sniffed (clients often send resolved IPs), and
// traffic sent to another server by domain must carry the domain there, so
// that server resolves it itself (the client's address may be IPv6, or an
// address only this server can use, e.g. from an unlock DNS).
func sniffingFor(rules []Rule) sniffNeed {
	var n sniffNeed
	for _, r := range rules {
		m := r.Match
		byDomain := len(m.Domain)+len(m.DomainSuffix)+len(m.DomainKeyword)+len(m.DomainRegex)+len(m.GeoSite)+len(m.RuleSets) > 0
		if byDomain || len(m.Protocol) > 0 {
			n.on = true
		}
		if byDomain && !r.Block && (r.BalancerTag != "" || (r.OutboundTag != "" && r.OutboundTag != "direct" && r.OutboundTag != "block")) {
			n.dest = true
		}
	}
	return n
}

func (x xrayAdapter) inbound(ii InboundInput, need sniffNeed) ([]any, []PortSpec, error) {
	inb := ii.Inbound
	ref := "inbound " + inb.Name
	// Xray's HTTP inbound treats an empty account list as "no
	// authentication": an HTTP / SOCKS inbound nobody may use yet is not
	// opened at all rather than running as an open proxy.
	if (inb.Protocol == "http" || inb.Protocol == "socks") && !inb.AllowAnonymous && len(ii.Users) == 0 {
		return nil, nil, nil
	}
	var settings obj
	sniff := obj{"enabled": inb.Sniffing || need.on, "destOverride": []string{"http", "tls", "quic"}, "routeOnly": !need.dest}
	switch inb.Protocol {
	case "vless":
		flow := setting(inb, "flow")
		var clients []any
		for _, u := range ii.Users {
			c := obj{"id": u.UUID, "email": u.Identity}
			if flow != "" {
				c["flow"] = flow
			}
			clients = append(clients, c)
		}
		settings = obj{"clients": nonNil(clients), "decryption": "none"}
	case "vmess":
		var clients []any
		for _, u := range ii.Users {
			clients = append(clients, obj{"id": u.UUID, "email": u.Identity})
		}
		settings = obj{"clients": nonNil(clients)}
	case "trojan":
		var clients []any
		for _, u := range ii.Users {
			clients = append(clients, obj{"password": u.Password, "email": u.Identity})
		}
		settings = obj{"clients": nonNil(clients)}
	case "shadowsocks":
		method := setting(inb, "method")
		var clients []any
		if protocol.SS2022KeyLen(method) > 0 {
			if ii.SSServerKey == "" {
				return nil, nil, cerr(ref, "missing Shadowsocks 2022 server key")
			}
			for _, u := range ii.Users {
				clients = append(clients, obj{"password": u.Password, "email": u.Identity})
			}
			settings = obj{"method": method, "password": ii.SSServerKey, "clients": nonNil(clients), "network": "tcp,udp"}
		} else {
			for _, u := range ii.Users {
				clients = append(clients, obj{"password": u.Password, "method": method, "email": u.Identity})
			}
			settings = obj{"clients": nonNil(clients), "network": "tcp,udp"}
		}
	case "hysteria2":
		var clients []any
		for _, u := range ii.Users {
			clients = append(clients, obj{"auth": u.Password, "email": u.Identity})
		}
		settings = obj{"version": 2, "clients": nonNil(clients)}
	case "socks":
		var accts []any
		for _, u := range ii.Users {
			accts = append(accts, obj{"user": u.Username, "pass": u.Password})
		}
		settings = obj{"udp": setting(inb, "udp") != "false", "auth": "password", "accounts": nonNil(accts)}
		if inb.AllowAnonymous {
			settings["auth"] = "noauth"
			delete(settings, "accounts")
		}
	case "http":
		var accts []any
		for _, u := range ii.Users {
			accts = append(accts, obj{"user": u.Username, "pass": u.Password})
		}
		settings = obj{"accounts": nonNil(accts)}
		if inb.AllowAnonymous {
			settings = obj{}
		}
	default:
		return nil, nil, cerr(ref, "protocol %s is not supported by Xray", inb.Protocol)
	}
	stream, err := x.serverStream(ii)
	if err != nil {
		return nil, nil, err
	}
	network := protocol.ListenNetwork(inb.Protocol, inb.Transport.V.Type)
	var out []any
	var ports []PortSpec
	for i, addr := range listenOf(inb) {
		tag := inb.Tag
		if i > 0 {
			tag = fmt.Sprintf("%s-%d", inb.Tag, i)
		}
		ib := obj{"tag": tag, "listen": addr, "port": inb.Port, "protocol": xrayProtocol(inb.Protocol), "settings": settings, "sniffing": sniff}
		if stream != nil {
			ib["streamSettings"] = stream
		}
		out = append(out, ib)
	}
	if protocol.UsesTCP(network) {
		ports = append(ports, PortSpec{"tcp", inb.Port})
	}
	if protocol.UsesUDP(network) && (inb.Protocol != "socks" || setting(inb, "udp") != "false") {
		ports = append(ports, PortSpec{"udp", inb.Port})
	}
	return out, ports, nil
}

func nonNil(a []any) []any {
	if a == nil {
		return []any{}
	}
	return a
}

// xrayProtocol maps registry protocol ids to Xray protocol names.
func xrayProtocol(p string) string {
	if p == "hysteria2" {
		return "hysteria"
	}
	return p
}

// hysteriaStream adds the Hysteria 2 transport (QUIC) and its optional
// salamander obfuscation to stream settings.
func hysteriaStream(st obj, auth, obfs, obfsPassword string) {
	st["network"] = "hysteria"
	hs := obj{"version": 2}
	if auth != "" {
		hs["auth"] = auth
	}
	st["hysteriaSettings"] = hs
	if obfs == "salamander" && obfsPassword != "" {
		st["finalmask"] = obj{"udp": []any{obj{"type": "salamander", "settings": obj{"password": obfsPassword}}}}
	}
}

func xrayNetwork(t string) string {
	switch t {
	case "", "tcp", "raw":
		return "raw"
	}
	return t
}

func (x xrayAdapter) transportSettings(st obj, t model.TransportSpec, client bool) {
	switch xrayNetwork(t.Type) {
	case "ws":
		ws := obj{"path": orDefault(t.Path, "/")}
		if t.Host != "" {
			ws["host"] = t.Host
		}
		if len(t.Headers) > 0 {
			ws["headers"] = t.Headers
		}
		st["wsSettings"] = ws
	case "grpc":
		st["grpcSettings"] = obj{"serviceName": t.ServiceName}
	case "xhttp":
		st["xhttpSettings"] = xhttpSettings(t, client)
	case "httpupgrade":
		hu := obj{"path": orDefault(t.Path, "/")}
		if t.Host != "" {
			hu["host"] = t.Host
		}
		st["httpupgradeSettings"] = hu
	}
}

// xhttpSettings is Xray's xhttpSettings. The server takes the padding range,
// the packet-up request cap and the SSE switch; a client also gets its
// headers, the gRPC switch and connection reuse (the download of an up/down
// split is added by clientStream, which knows the security layer).
func xhttpSettings(t model.TransportSpec, client bool) obj {
	xh := obj{"path": orDefault(t.Path, "/"), "mode": orDefault(t.Mode, "auto")}
	if t.Host != "" {
		xh["host"] = t.Host
	}
	if t.XPaddingBytes != "" {
		xh["xPaddingBytes"] = t.XPaddingBytes
	}
	if t.ScMaxEachPostBytes != "" {
		xh["scMaxEachPostBytes"] = t.ScMaxEachPostBytes
	}
	if !client {
		if t.NoSSEHeader {
			xh["noSSEHeader"] = true
		}
		return xh
	}
	if h := t.XHTTPHeaders(); len(h) > 0 {
		xh["headers"] = h
	}
	if t.NoGRPCHeader {
		xh["noGRPCHeader"] = true
	}
	if m := t.XMux(); m != nil {
		xh["xmux"] = obj(m)
	}
	return xh
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (x xrayAdapter) serverStream(ii InboundInput) (obj, error) {
	inb := ii.Inbound
	t, s := inb.Transport.V, inb.Security.V
	switch inb.Protocol {
	case "shadowsocks", "socks", "http":
		return nil, nil
	}
	st := obj{"network": xrayNetwork(t.Type)}
	x.transportSettings(st, t, false)
	if inb.Protocol == "hysteria2" {
		if s.Type != "tls" {
			return nil, cerr("inbound "+inb.Name, "Hysteria 2 requires TLS")
		}
		hysteriaStream(st, "", setting(inb, "obfs"), setting(inb, "obfs_password"))
	}
	switch s.Type {
	case "", "none":
		st["security"] = "none"
	case "tls":
		if ii.CertPath == "" {
			return nil, cerr("inbound "+inb.Name, "TLS certificate is not available")
		}
		// oneTimeLoading: the agent restarts Xray when certificate versions
		// change, so Xray's own file watcher (one goroutine per certificate
		// and start, never stopped, racing with handshakes) is not needed.
		tls := obj{"certificates": []any{obj{"certificateFile": ii.CertPath, "keyFile": ii.KeyPath, "oneTimeLoading": true}}}
		if len(s.ALPN) > 0 {
			tls["alpn"] = s.ALPN
		} else if inb.Protocol == "hysteria2" {
			tls["alpn"] = []string{"h3"}
		}
		if s.MinVersion != "" {
			tls["minVersion"] = s.MinVersion
		}
		if len(s.ServerNames) > 0 {
			tls["serverName"] = s.ServerNames[0]
		}
		st["security"] = "tls"
		st["tlsSettings"] = tls
	case "reality":
		r := s.Reality
		if r == nil || ii.RealityPrivateKey == "" {
			return nil, cerr("inbound "+inb.Name, "REALITY settings incomplete")
		}
		shortIDs := r.ShortIDs
		if len(shortIDs) == 0 {
			shortIDs = []string{""}
		}
		st["security"] = "reality"
		dest := r.Dest
		if r.GuardOn() {
			dest = realityGuardSocket(inb.Tag)
		}
		rs := obj{"show": false, "dest": dest, "xver": 0, "serverNames": r.ServerNames,
			"privateKey": ii.RealityPrivateKey, "shortIds": shortIDs}
		if lf := realityFallbackLimit(r.FallbackLimitKbps); lf != nil {
			rs["limitFallbackUpload"], rs["limitFallbackDownload"] = lf, lf
		}
		// Xray 26.7.11+ requires client version 26.3.27 when minClientVer is
		// unset, which turns away mihomo / Clash (they announce 1.8.2) with
		// "REALITY authentication failed".
		rs["minClientVer"] = realityMinClientVer
		st["realitySettings"] = rs
	default:
		return nil, cerr("inbound "+inb.Name, "security %s not supported by Xray", s.Type)
	}
	return st, nil
}

func (x xrayAdapter) clientStream(p *model.ProxySpec) obj {
	st := obj{"network": xrayNetwork(p.Transport.Type)}
	x.transportSettings(st, p.Transport, true)
	switch p.TLS.Type {
	case "tls":
		tls := obj{}
		if p.TLS.SNI != "" {
			tls["serverName"] = p.TLS.SNI
		}
		if len(p.TLS.ALPN) > 0 {
			tls["alpn"] = p.TLS.ALPN
		}
		if p.TLS.Fingerprint != "" {
			tls["fingerprint"] = p.TLS.Fingerprint
		}
		if p.TLS.PinnedCertSHA256 != "" {
			tls["pinnedPeerCertSha256"] = p.TLS.PinnedCertSHA256
		}
		st["security"] = "tls"
		st["tlsSettings"] = tls
	case "reality":
		r := p.TLS.Reality
		rs := obj{"serverName": p.TLS.SNI, "fingerprint": orDefault(p.TLS.Fingerprint, "chrome")}
		if r != nil {
			rs["publicKey"] = r.PublicKey
			rs["shortId"] = r.ShortID
			if r.SpiderX != "" {
				rs["spiderX"] = r.SpiderX
			}
		}
		st["security"] = "reality"
		st["realitySettings"] = rs
	default:
		st["security"] = "none"
	}
	// up/down split: the download is another XHTTP connection to the same
	// inbound at another address, with the same security (SNI unchanged)
	if t := p.Transport; t.SplitDownload() {
		port := t.DownloadPort
		if port == 0 {
			port = p.Port
		}
		dl := obj{"address": t.DownloadAddress, "port": port, "network": "xhttp", "security": st["security"],
			"xhttpSettings": obj{"path": orDefault(t.Path, "/"), "host": t.Host}}
		for _, k := range []string{"tlsSettings", "realitySettings"} {
			if v, ok := st[k]; ok {
				dl[k] = v
			}
		}
		if xh, ok := st["xhttpSettings"].(obj); ok {
			xh["downloadSettings"] = dl
		}
	}
	return st
}

func (x xrayAdapter) outbound(o OutboundInput, tags map[string]bool) (obj, error) {
	ob := obj{"tag": o.Tag}
	sockopt := obj{}
	if o.Interface != "" {
		sockopt["interface"] = o.Interface
	}
	if o.Via != "" {
		if !tags[o.Via] {
			return nil, cerr("outbound "+o.Tag, "dial-through outbound %s does not exist", o.Via)
		}
		sockopt["dialerProxy"] = o.Via
	}
	if o.SourceIP != "" {
		ob["sendThrough"] = o.SourceIP
	}
	switch o.Kind {
	case model.OutboundDirect:
		ob["protocol"] = "freedom"
		ds := "AsIs"
		switch o.DomainStrategy {
		case "ipv4":
			ds = "UseIPv4"
		case "ipv6":
			ds = "UseIPv6"
		case "prefer_ipv4":
			ds = "UseIPv4v6"
		case "prefer_ipv6":
			ds = "UseIPv6v4"
		}
		ob["settings"] = obj{"domainStrategy": ds}
		if len(sockopt) > 0 {
			ob["streamSettings"] = obj{"sockopt": sockopt}
		}
		return ob, nil
	case model.OutboundBlock:
		// "blackhole" is deprecated upstream: a freedom outbound whose first
		// firewall rule blocks everything behaves the same.
		// delay 0: close immediately instead of holding connections open for 30-90 s.
		ob["protocol"] = "freedom"
		ob["settings"] = obj{"firewall": []any{obj{"action": "block", "delay": 0}}}
		return ob, nil
	case model.OutboundDNS:
		ob["protocol"] = "dns"
		return ob, nil
	case model.OutboundCustom:
		if o.Custom == nil {
			return nil, cerr("outbound "+o.Tag, "custom outbound is empty")
		}
		c := obj{}
		for k, v := range o.Custom {
			c[k] = v
		}
		c["tag"] = o.Tag
		if _, ok := c["protocol"]; !ok {
			return nil, cerr("outbound "+o.Tag, "custom Xray outbound requires a protocol field")
		}
		return c, nil
	}
	p := o.Proxy
	if p == nil {
		return nil, cerr("outbound "+o.Tag, "proxy specification missing")
	}
	ref := "outbound " + o.Tag
	if p.TLS.Type == "tls" && p.TLS.AllowInsecure && p.TLS.PinnedCertSHA256 == "" {
		return nil, cerr(ref, "Xray no longer skips certificate verification (allowInsecure was removed): pin the server certificate (pinned_cert_sha256) or use a trusted certificate")
	}
	switch p.Protocol {
	case "vless":
		u := obj{"id": p.UUID, "encryption": "none"}
		if p.Flow != "" {
			u["flow"] = p.Flow
		}
		// Xray (2026+) takes the flat outbound format; the nested
		// vnext / servers lists were removed upstream.
		u["address"], u["port"] = p.Server, p.Port
		ob["protocol"] = "vless"
		ob["settings"] = u
	case "vmess":
		ob["protocol"] = "vmess"
		ob["settings"] = obj{"address": p.Server, "port": p.Port, "id": p.UUID, "security": orDefault(p.Security, "auto")}
	case "trojan":
		ob["protocol"] = "trojan"
		ob["settings"] = obj{"address": p.Server, "port": p.Port, "password": p.Password}
	case "shadowsocks":
		if !containsStr(protocol.SSMethods, p.Method) {
			return nil, cerr(ref, "unsupported shadowsocks method %q", p.Method)
		}
		ob["protocol"] = "shadowsocks"
		ob["settings"] = obj{"address": p.Server, "port": p.Port, "method": p.Method, "password": p.Password}
	case "socks", "http":
		srv := obj{"address": p.Server, "port": p.Port}
		if p.Username != "" {
			srv["user"], srv["pass"] = p.Username, p.Password
		}
		ob["protocol"] = p.Protocol
		ob["settings"] = srv
	case "hysteria2":
		ob["protocol"] = "hysteria"
		ob["settings"] = obj{"version": 2, "address": p.Server, "port": p.Port}
	case "wireguard":
		w := p.WireGuard
		if w == nil {
			return nil, cerr(ref, "wireguard parameters missing")
		}
		peer := obj{"publicKey": w.PeerPublicKey, "endpoint": fmt.Sprintf("%s:%d", hostForAddr(p.Server), p.Port)}
		if w.PresharedKey != "" {
			peer["preSharedKey"] = w.PresharedKey
		}
		if len(w.AllowedIPs) > 0 {
			peer["allowedIPs"] = w.AllowedIPs
		}
		if w.Keepalive > 0 {
			peer["keepAlive"] = w.Keepalive
		}
		s := obj{"secretKey": w.PrivateKey, "address": w.Address, "peers": []any{peer}}
		if w.MTU > 0 {
			s["mtu"] = w.MTU
		}
		if len(w.Reserved) > 0 {
			s["reserved"] = w.Reserved
		}
		// which address family the tunnel resolves domains to (WARP: warp-v4 / warp-v6)
		switch o.DomainStrategy {
		case "ipv4":
			s["domainStrategy"] = "ForceIPv4"
		case "ipv6":
			s["domainStrategy"] = "ForceIPv6"
		case "prefer_ipv4":
			s["domainStrategy"] = "ForceIPv4v6"
		case "prefer_ipv6":
			s["domainStrategy"] = "ForceIPv6v4"
		}
		ob["protocol"] = "wireguard"
		ob["settings"] = s
		if len(sockopt) > 0 {
			ob["streamSettings"] = obj{"sockopt": sockopt}
		}
		return ob, nil
	default:
		return nil, cerr(ref, "protocol %s is not available as an Xray outbound", p.Protocol)
	}
	st := x.clientStream(p)
	if p.Protocol == "shadowsocks" || p.Protocol == "socks" || p.Protocol == "http" {
		st = obj{}
	}
	if p.Protocol == "hysteria2" {
		if p.TLS.Type != "tls" {
			return nil, cerr(ref, "Hysteria 2 requires TLS")
		}
		hysteriaStream(st, p.Password, p.Obfs, p.ObfsPassword)
		if tls, ok := st["tlsSettings"].(obj); ok && tls["alpn"] == nil {
			tls["alpn"] = []string{"h3"}
		}
	}
	if len(sockopt) > 0 {
		st["sockopt"] = sockopt
	}
	if len(st) > 0 {
		ob["streamSettings"] = st
	}
	return ob, nil
}

func hostForAddr(h string) string {
	if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
		return "[" + h + "]"
	}
	return h
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func (x xrayAdapter) balancer(o OutboundInput, tags map[string]bool) (obj, error) {
	if len(o.Members) == 0 {
		return nil, cerr("outbound group "+o.Tag, "has no members")
	}
	for _, m := range o.Members {
		if !tags[m] {
			return nil, cerr("outbound group "+o.Tag, "member %s does not exist", m)
		}
	}
	b := obj{"tag": o.Tag}
	switch o.Strategy {
	case "", "random":
		b["selector"] = o.Members
		b["strategy"] = obj{"type": "random"}
	case "round_robin":
		b["selector"] = o.Members
		b["strategy"] = obj{"type": "roundRobin"}
	case "least_ping", "url_test", "lowest_latency":
		b["selector"] = o.Members
		b["strategy"] = obj{"type": "leastPing"}
	case "least_load":
		b["selector"] = o.Members
		b["strategy"] = obj{"type": "leastLoad"}
	case "failover":
		// primary first; fall back to the remaining members when the primary is unhealthy
		b["selector"] = o.Members[:1]
		b["strategy"] = obj{"type": "leastPing"}
		if len(o.Members) > 1 {
			b["fallbackTag"] = o.Members[1]
		}
	default:
		return nil, cerr("outbound group "+o.Tag, "strategy %s is not supported by Xray", o.Strategy)
	}
	if o.Fallback != "" && o.Strategy != "failover" {
		if !tags[o.Fallback] {
			return nil, cerr("outbound group "+o.Tag, "fallback %s does not exist", o.Fallback)
		}
		b["fallbackTag"] = o.Fallback
	}
	return b, nil
}

func (x xrayAdapter) rule(r Rule, sets map[string]RuleSetRef, tags, balancers map[string]bool) ([]obj, error) {
	m := r.Match
	rule := obj{"type": "field"}
	if r.Name != "" {
		rule["ruleTag"] = r.Name
	}
	var domains, ips []string
	for _, d := range m.Domain {
		domains = append(domains, "full:"+d)
	}
	for _, d := range m.DomainSuffix {
		domains = append(domains, "domain:"+d)
	}
	domains = append(domains, m.DomainKeyword...)
	for _, d := range m.DomainRegex {
		domains = append(domains, "regexp:"+d)
	}
	for _, g := range m.GeoSite {
		domains = append(domains, "geosite:"+strings.ToLower(g))
	}
	ips = append(ips, m.IPCIDR...)
	for _, g := range m.GeoIP {
		ips = append(ips, "geoip:"+strings.ToLower(g))
	}
	for _, tag := range m.RuleSets {
		rs, ok := sets[tag]
		if !ok {
			return nil, cerr("rule "+r.Name, "rule set %s not found", tag)
		}
		for _, d := range rs.Domains {
			domains = append(domains, "full:"+d)
		}
		for _, d := range rs.Suffix {
			domains = append(domains, "domain:"+d)
		}
		domains = append(domains, rs.Keyword...)
		for _, d := range rs.Regex {
			domains = append(domains, "regexp:"+d)
		}
		ips = append(ips, rs.CIDRs...)
		if rs.Kind == "geoip" && rs.GeoCode != "" {
			ips = append(ips, "geoip:"+rs.GeoCode)
		}
		if rs.Kind == "geosite" && rs.GeoCode != "" {
			domains = append(domains, "geosite:"+rs.GeoCode)
		}
	}
	if len(m.RuleSets) > 0 && len(domains) == 0 && len(ips) == 0 {
		// Rule sets expanded to zero conditions (e.g. unfetched remote or binary srs/mrs)
		// and the rule has no other destination conditions: never turn it into match-all.
		return nil, nil
	}
	if len(m.ASN) > 0 {
		return nil, cerr("rule "+r.Name, "ASN conditions must be compiled to rule sets before reaching the core compiler")
	}
	// Mahiru semantics: destination conditions (domains, IPs, geo, rule sets) are OR-ed
	// (sing-box style). Xray ANDs fields inside a rule, so a rule carrying both
	// domain and IP conditions is emitted twice (see the end of this function).
	splitIPs := len(domains) > 0 && len(ips) > 0
	if len(domains) > 0 {
		rule["domain"] = domains
	} else if len(ips) > 0 {
		rule["ip"] = ips
	}
	if m.IPVersion != 0 && len(ips) == 0 {
		if m.IPVersion == 4 {
			rule["ip"] = []string{"0.0.0.0/0"}
		} else {
			rule["ip"] = []string{"::/0"}
		}
	}
	if len(m.Port) > 0 {
		rule["port"] = strings.Join(m.Port, ",")
	}
	if len(m.SourcePort) > 0 {
		rule["sourcePort"] = strings.Join(m.SourcePort, ",")
	}
	if m.Network != "" {
		rule["network"] = m.Network
	}
	if len(m.SourceIP) > 0 {
		rule["source"] = m.SourceIP
	}
	if len(r.Identities) > 0 {
		rule["user"] = r.Identities
	} else if len(m.Users) > 0 || len(m.UserGroups) > 0 {
		// users that currently have no identities on this core: the rule can never match
		return nil, nil
	}
	if len(m.InboundTags) > 0 {
		rule["inboundTag"] = m.InboundTags
	}
	if len(m.Protocol) > 0 {
		rule["protocol"] = m.Protocol
	}
	hasCond := len(domains) > 0 || len(ips) > 0 || m.IPVersion != 0 || len(m.Port) > 0 ||
		len(m.SourcePort) > 0 || m.Network != "" || len(m.SourceIP) > 0 ||
		len(r.Identities) > 0 || len(m.InboundTags) > 0 || len(m.Protocol) > 0
	if !hasCond {
		if !r.IsDefault {
			return nil, nil
		}
		rule["network"] = "tcp,udp" // policy default_action match-all rule
	}
	switch {
	case r.Block:
		if !tags["block"] {
			return nil, cerr("rule "+r.Name, "block outbound missing")
		}
		rule["outboundTag"] = "block"
	case r.BalancerTag != "":
		if !balancers[r.BalancerTag] {
			return nil, cerr("rule "+r.Name, "balancer %s does not exist", r.BalancerTag)
		}
		rule["balancerTag"] = r.BalancerTag
	default:
		if balancers[r.OutboundTag] {
			rule["balancerTag"] = r.OutboundTag
		} else {
			if !tags[r.OutboundTag] {
				return nil, cerr("rule "+r.Name, "outbound %s does not exist", r.OutboundTag)
			}
			rule["outboundTag"] = r.OutboundTag
		}
	}
	if splitIPs {
		ipRule := obj{}
		for k, v := range rule {
			ipRule[k] = v
		}
		delete(ipRule, "domain")
		ipRule["ip"] = ips
		if n, ok := rule["ruleTag"].(string); ok {
			ipRule["ruleTag"] = n + "#ip"
		}
		return []obj{rule, ipRule}, nil
	}
	return []obj{rule}, nil
}

func xrayQueryStrategy(s string) string {
	switch s {
	case "ipv4_only", "prefer_ipv4":
		return "UseIPv4"
	case "ipv6_only", "prefer_ipv6":
		return "UseIPv6"
	default:
		return "UseIP"
	}
}

func (x xrayAdapter) dns(d *DNSInput, sets map[string]RuleSetRef, tags, balancers map[string]bool) (obj, []any, []string, error) {
	var servers []any
	var detourRules []any
	var warnings []string
	// rules sending names to the system resolver ("local")
	var localDomains []string
	for _, r := range d.Rules {
		if r.Server == "local" {
			localDomains = append(localDomains, dnsDomains(r.Match, sets)...)
		}
	}
	if len(localDomains) > 0 {
		servers = append(servers, obj{"address": "localhost", "domains": localDomains, "skipFallback": true})
	}
	// Xray asks the servers in order: the default (final) server goes first
	list := append([]model.DNSServerSpec(nil), d.Servers...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Tag == d.Final && list[j].Tag != d.Final })
	if d.Final == "local" {
		servers = append(servers, obj{"address": "localhost"})
	}
	topQS := xrayQueryStrategy(d.Strategy)
	conflictQS := false
	if topQS != "UseIP" {
		for _, s := range list {
			if s.ClientSide || s.Strategy == "" {
				continue
			}
			if sqs := xrayQueryStrategy(s.Strategy); sqs != "UseIP" && sqs != topQS {
				conflictQS = true
				break
			}
		}
	}
	hasDetour := false
	usedServerTags := map[string]bool{}
	for _, s := range list {
		if !s.ClientSide && s.Tag != "" {
			usedServerTags[s.Tag] = true
		}
	}
	dnsOutClaimed := usedServerTags["dns-out"]
	for _, s := range list {
		if s.ClientSide {
			continue
		}
		addr := s.Address
		isLocalOnlyQuic := false
		switch {
		case strings.HasPrefix(addr, "udp://"):
			addr = strings.TrimPrefix(addr, "udp://")
		case strings.HasPrefix(addr, "tcp://"):
			if s.DetourID == "" {
				addr = "tcp+local://" + strings.TrimPrefix(addr, "tcp://")
			}
		case strings.HasPrefix(addr, "tls://"):
			return nil, nil, nil, cerr("dns "+s.Tag, "DNS over TLS is not supported by Xray; use DoH or DoQ")
		case strings.HasPrefix(addr, "https://"):
			if s.DetourID == "" {
				addr = "https+local://" + strings.TrimPrefix(addr, "https://")
			}
		case strings.HasPrefix(addr, "quic://"):
			// Xray-core's DNS config parser only supports "quic+local://" for DoQ
			// (it has no proxied "quic://" scheme and rejects bare "quic://").
			addr = "quic+local://" + strings.TrimPrefix(addr, "quic://")
			if s.DetourID != "" {
				isLocalOnlyQuic = true
				warnings = append(warnings, fmt.Sprintf("dns %s: Xray only supports quic+local:// for DoQ; use https:// or tcp:// to detour DNS", s.Tag))
			}
		case addr == "local" || addr == "system":
			addr = "localhost"
		}
		entry := obj{"address": addr}
		if s.Tag != "" {
			entry["tag"] = s.Tag
		}
		if s.Strategy != "" {
			entry["queryStrategy"] = xrayQueryStrategy(s.Strategy)
		} else if conflictQS {
			entry["queryStrategy"] = topQS
		}
		var domains []string
		for _, r := range d.Rules {
			if r.Server == s.Tag && s.Tag != "" {
				domains = append(domains, dnsDomains(r.Match, sets)...)
			}
		}
		if len(domains) > 0 {
			entry["domains"] = domains
			entry["skipFallback"] = true
		}
		if s.DetourID != "" && !isLocalOnlyQuic {
			if !tags[s.DetourID] && !balancers[s.DetourID] {
				return nil, nil, nil, cerr("dns "+s.Tag, "detour outbound %s does not exist", s.DetourID)
			}
			hasDetour = true
			var inTags []string
			if s.Tag != "" {
				inTags = append(inTags, s.Tag)
			}
			if !dnsOutClaimed {
				inTags = append(inTags, "dns-out")
				dnsOutClaimed = true
			}
			ruleTag := "dns-detour"
			if s.Tag != "" {
				ruleTag = "dns-detour:" + s.Tag
			}
			dr := obj{"type": "field", "inboundTag": inTags, "ruleTag": ruleTag}
			if balancers[s.DetourID] {
				dr["balancerTag"] = s.DetourID
			} else {
				dr["outboundTag"] = s.DetourID
			}
			detourRules = append(detourRules, dr)
		}
		servers = append(servers, entry)
	}
	out := obj{"servers": servers, "disableCache": d.DisableCache}
	if hasDetour {
		out["tag"] = "dns-out"
	}
	for k, on := range map[string]bool{"serveStale": d.ServeStale, "enableParallelQuery": d.ParallelQuery,
		"disableFallback": d.DisableFallback, "disableFallbackIfMatch": d.DisableFallbackIfMatch, "useSystemHosts": d.UseSystemHosts} {
		if on {
			out[k] = true
		}
	}
	if d.ClientIP != "" {
		out["clientIp"] = d.ClientIP
	}
	if conflictQS {
		out["queryStrategy"] = "UseIP"
	} else {
		out["queryStrategy"] = topQS
	}

	hosts := map[string][]string{}
	for _, r := range d.Rules {
		if r.Server != "hosts" {
			continue
		}
		var ips []string
		for _, c := range r.Match.IPCIDR {
			ip := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(c), "/32"), "/128")
			if ip != "" && !strings.Contains(ip, "/") {
				ips = append(ips, ip)
			}
		}
		if len(ips) == 0 {
			ips = []string{"127.0.0.1"}
		}
		for _, dom := range dnsDomains(r.Match, sets) {
			hosts[dom] = ips
		}
	}
	for k, v := range d.Hosts {
		if len(v) > 0 {
			hosts[k] = v
		}
	}
	if len(hosts) > 0 {
		h := obj{}
		for k, v := range hosts {
			if len(v) == 1 {
				h[k] = v[0]
			} else {
				h[k] = v
			}
		}
		out["hosts"] = h
	}
	return out, detourRules, warnings, nil
}

// dnsDomains is a DNS rule's match in Xray's domain syntax.
func dnsDomains(m model.RouteMatch, sets map[string]RuleSetRef) []string {
	var out []string
	for _, x := range m.Domain {
		out = append(out, "full:"+x)
	}
	for _, x := range m.DomainSuffix {
		out = append(out, "domain:"+x)
	}
	out = append(out, m.DomainKeyword...)
	for _, x := range m.DomainRegex {
		out = append(out, "regexp:"+x)
	}
	for _, g := range m.GeoSite {
		out = append(out, "geosite:"+strings.ToLower(g))
	}
	for _, tag := range m.RuleSets {
		rs, ok := sets[tag]
		if !ok && sets != nil {
			rs, ok = sets["rset-"+tag]
		}
		if !ok {
			continue
		}
		for _, d := range rs.Domains {
			out = append(out, "full:"+d)
		}
		for _, d := range rs.Suffix {
			out = append(out, "domain:"+d)
		}
		out = append(out, rs.Keyword...)
		for _, d := range rs.Regex {
			out = append(out, "regexp:"+d)
		}
		if rs.Kind == "geosite" && rs.GeoCode != "" {
			out = append(out, "geosite:"+rs.GeoCode)
		}
	}
	return out
}

// DefaultRealityFallbackKbps is the rate unauthenticated REALITY traffic
// (forwarded to the target site) is limited to after its first MiB.
const DefaultRealityFallbackKbps = 512

// realityMinClientVer is the oldest client version a REALITY inbound
// accepts: the version mihomo reports, so every common client connects.
const realityMinClientVer = "1.8.2"

// realityFallbackLimit is Xray's limitFallback{Upload,Download} for a
// REALITY inbound: anyone may still load the target site through the port
// (probes see a real site), but nobody can use the server as a free relay
// to it ("偷跑流量"). nil = unlimited.
func realityFallbackLimit(kbps int) obj {
	if kbps < 0 {
		return nil
	}
	if kbps == 0 {
		kbps = DefaultRealityFallbackKbps
	}
	bps := uint64(kbps) * 1000 / 8
	return obj{"afterBytes": 1 << 20, "bytesPerSec": bps, "burstBytesPerSec": bps * 2}
}

// Outbounds of the REALITY guards (see realityGuard).
const (
	guardDirect = "mahiru-guard-direct"
	guardBlock  = "mahiru-guard-block"
)

// realityGuardSocket is the abstract Unix socket of a REALITY inbound's
// guard: only processes on this host can reach it and it needs no port.
func realityGuardSocket(inboundTag string) string { return "@mahiru-guard-" + inboundTag }

// realityGuard protects a REALITY inbound whose target is someone else's
// front (a CDN, or the admin's own site behind one) from being used to reach
// any other site there: REALITY hands every connection it does not
// authenticate to its target, whatever server name the client sent. With
// the guard the target is a local tunnel instead, which sniffs the TLS
// server name and lets only the inbound's serverNames on to the real
// target; any other name, or anything that is not TLS, is dropped. It
// returns nothing when the inbound has no guard.
func realityGuard(ii InboundInput) (obj, []any, error) {
	inb := ii.Inbound
	s := inb.Security.V
	if s.Type != "reality" || s.Reality == nil || !s.Reality.GuardOn() {
		return nil, nil, nil
	}
	ref := "inbound " + inb.Name
	host, port, err := net.SplitHostPort(s.Reality.Dest)
	p, perr := strconv.Atoi(port)
	if err != nil || host == "" || perr != nil || p < 1 || p > 65535 {
		return nil, nil, cerr(ref, "the REALITY target must be host:port to guard it")
	}
	var names []string
	for _, n := range s.Reality.ServerNames {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			names = append(names, "full:"+n)
		}
	}
	if len(names) == 0 {
		return nil, nil, cerr(ref, "REALITY server names are required")
	}
	tag := "mahiru-guard-" + inb.Tag
	ib := obj{"tag": tag, "listen": realityGuardSocket(inb.Tag), "protocol": "tunnel",
		"settings": obj{"address": strings.Trim(host, "[]"), "port": p, "network": "tcp"},
		// routeOnly: the name only decides; the connection always goes to the target
		"sniffing": obj{"enabled": true, "destOverride": []string{"tls"}, "routeOnly": true}}
	// protocol tls: with nothing sniffed (plain HTTP…) Xray matches the
	// domain against the tunnel's own destination, i.e. the target itself
	rules := []any{
		obj{"type": "field", "inboundTag": []string{tag}, "protocol": []string{"tls"}, "domain": names, "outboundTag": guardDirect},
		obj{"type": "field", "inboundTag": []string{tag}, "network": "tcp,udp", "outboundTag": guardBlock},
	}
	return ib, rules, nil
}
