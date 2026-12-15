package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"
	"mahiru/internal/model"
)

func inbound(proto, transport, sec string, settings map[string]any) model.Inbound {
	inb := model.Inbound{Name: proto, Tag: "in-" + proto, Protocol: proto, Port: 443, Sniffing: true,
		Transport: model.J(model.TransportSpec{Type: transport, Path: "/ws", ServiceName: "grpc-svc"}),
		Security:  model.J(model.SecuritySpec{Type: sec, ServerNames: []string{"example.com"}}),
		Settings:  model.J(settings)}
	if sec == "reality" {
		inb.Security.V.Reality = &model.RealitySpec{Dest: "www.example.org:443", ServerNames: []string{"www.example.org"}, ShortIDs: []string{"abcd"}}
	}
	return inb
}

func users() []UserCred {
	return []UserCred{
		{Identity: "u.usr_a.nod_1", UUID: "11111111-1111-4111-8111-111111111111", Password: "pw-a", Username: "u.usr_a.nod_1"},
		{Identity: "u.usr_b.nod_1", UUID: "22222222-2222-4222-8222-222222222222", Password: "pw-b", Username: "u.usr_b.nod_1"},
	}
}

func compile(t *testing.T, kind string, in *CompileInput) map[string]any {
	t.Helper()
	a, err := Get(kind)
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Compile(in)
	if err != nil {
		t.Fatalf("compile %s: %v", kind, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Config, &m); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	return m
}

func get(m any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			mm, ok := m.(map[string]any)
			if !ok {
				return nil
			}
			m = mm[k]
		case int:
			l, ok := m.([]any)
			if !ok || k >= len(l) {
				return nil
			}
			m = l[k]
		}
	}
	return m
}

func baseOutbounds() []OutboundInput {
	return []OutboundInput{
		{Tag: "direct", Kind: model.OutboundDirect},
		{Tag: "block", Kind: model.OutboundBlock},
		{Tag: "landing", Kind: model.OutboundProxy, Proxy: &model.ProxySpec{Protocol: "vless", Server: "10.0.0.2", Port: 8443, UUID: "33333333-3333-4333-8333-333333333333",
			TLS: model.SecuritySpec{Type: "reality", SNI: "www.example.org", Fingerprint: "chrome", Reality: &model.RealitySpec{PublicKey: "pub", ShortID: "abcd"}}, Flow: "xtls-rprx-vision"}},
	}
}

func TestXrayVLESSRealityVision(t *testing.T) {
	in := &CompileInput{
		Instance:  model.CoreInstance{Kind: "xray"},
		Inbounds:  []InboundInput{{Inbound: inbound("vless", "raw", "reality", map[string]any{"flow": "xtls-rprx-vision"}), Users: users(), RealityPrivateKey: "priv"}},
		Outbounds: baseOutbounds(),
		Rules: []Rule{
			{Name: "ai", Match: model.RouteMatch{DomainSuffix: []string{"openai.com"}}, OutboundTag: "landing"},
			{Name: "user-b", Match: model.RouteMatch{Users: []string{"usr_b"}}, Identities: []string{"u.usr_b.nod_1"}, OutboundTag: "landing"},
			{Name: "ads", Match: model.RouteMatch{GeoSite: []string{"category-ads-all"}}, Block: true},
		},
		FinalTag: "direct",
	}
	m := compile(t, "xray", in)
	if get(m, "api") != nil || get(m, "stats") == nil || get(m, "policy", "levels", "0", "statsUserDownlink") != true {
		t.Fatalf("embedded core: stats without an API port expected: api=%v stats=%v", get(m, "api"), get(m, "stats"))
	}
	if get(m, "policy", "levels", "0", "handshake") != float64(8) ||
		get(m, "policy", "levels", "0", "connIdle") != float64(300) ||
		get(m, "policy", "levels", "0", "uplinkOnly") != float64(5) ||
		get(m, "policy", "levels", "0", "downlinkOnly") != float64(10) {
		t.Fatalf("policy.levels.0 timeouts wrong: %v", get(m, "policy", "levels", "0"))
	}
	var blockOK bool
	for _, o := range m["outbounds"].([]any) {
		if get(o, "tag") == "block" {
			if get(o, "settings", "firewall", 0, "action") == "block" && get(o, "settings", "firewall", 0, "delay") == float64(0) {
				blockOK = true
			}
		}
	}
	if !blockOK {
		t.Fatalf("block outbound missing delay=0: %v", m["outbounds"])
	}
	ib := get(m, "inbounds", 0)
	if get(ib, "protocol") != "vless" || get(ib, "listen") != "::" {
		t.Fatalf("bad inbound %v", ib)
	}
	if get(ib, "settings", "clients", 0, "flow") != "xtls-rprx-vision" || get(ib, "settings", "clients", 1, "email") != "u.usr_b.nod_1" {
		t.Fatalf("bad clients %v", get(ib, "settings"))
	}
	if get(ib, "streamSettings", "security") != "reality" || get(ib, "streamSettings", "realitySettings", "privateKey") != "priv" {
		t.Fatalf("bad reality %v", get(ib, "streamSettings"))
	}
	// mihomo / Clash announce client version 1.8.2: accepted
	if get(ib, "streamSettings", "realitySettings", "minClientVer") != "1.8.2" {
		t.Fatalf("minClientVer: %v", get(ib, "streamSettings", "realitySettings"))
	}
	// traffic that is not REALITY is throttled after 1 MiB (no free relay to the target site)
	if lf, _ := get(ib, "streamSettings", "realitySettings", "limitFallbackDownload").(map[string]any); lf == nil ||
		lf["afterBytes"] != float64(1<<20) || lf["bytesPerSec"] != float64(DefaultRealityFallbackKbps*1000/8) {
		t.Fatalf("fallback limit: %v", get(ib, "streamSettings", "realitySettings"))
	}
	if realityFallbackLimit(-1) != nil || realityFallbackLimit(8000)["bytesPerSec"] != uint64(1_000_000) {
		t.Fatal("fallback limit override")
	}
	if get(m, "outbounds", 0, "tag") != "direct" {
		t.Fatalf("final outbound must be first, got %v", get(m, "outbounds", 0))
	}
	// rules 0 and 1 belong to the REALITY guard (TestXrayRealityGuard)
	if get(m, "routing", "rules", 2, "domain", 0) != "domain:openai.com" {
		t.Fatalf("bad rule 2 %v", get(m, "routing", "rules", 2))
	}
	if get(m, "routing", "rules", 3, "user", 0) != "u.usr_b.nod_1" {
		t.Fatalf("bad user rule %v", get(m, "routing", "rules", 3))
	}
	if get(m, "routing", "rules", 4, "outboundTag") != "block" {
		t.Fatalf("bad block rule %v", get(m, "routing", "rules", 4))
	}
	lo := get(m, "outbounds", 2)
	if get(lo, "streamSettings", "realitySettings", "publicKey") != "pub" || get(lo, "settings", "flow") != "xtls-rprx-vision" ||
		get(lo, "settings", "address") != "10.0.0.2" || get(lo, "settings", "vnext") != nil {
		t.Fatalf("bad landing outbound %v", lo)
	}
}

// A guarded REALITY inbound hands what it does not authenticate to a local
// tunnel that lets only its server names on to the target.
func TestXrayRealityGuard(t *testing.T) {
	inb := inbound("vless", "raw", "reality", nil)
	inb.Security.V.Reality.ServerNames = []string{"www.example.org", " WWW.Example.NET "}
	in := &CompileInput{Inbounds: []InboundInput{{Inbound: inb, Users: users(), RealityPrivateKey: "priv"}},
		Outbounds: baseOutbounds(), FinalTag: "direct",
		Rules: []Rule{{Name: "all", Match: model.RouteMatch{Network: "tcp"}, OutboundTag: "landing"}}}
	m := compile(t, "xray", in)
	if d := get(m, "inbounds", 0, "streamSettings", "realitySettings", "dest"); d != "@mahiru-guard-in-vless" {
		t.Fatalf("REALITY target must be the guard, got %v", d)
	}
	g := get(m, "inbounds", 1)
	if get(g, "listen") != "@mahiru-guard-in-vless" || get(g, "port") != nil || get(g, "protocol") != "tunnel" ||
		get(g, "settings", "address") != "www.example.org" || get(g, "settings", "port") != float64(443) ||
		get(g, "sniffing", "routeOnly") != true || get(g, "sniffing", "destOverride", 0) != "tls" {
		t.Fatalf("bad guard inbound %v", g)
	}
	r0, r1 := get(m, "routing", "rules", 0), get(m, "routing", "rules", 1)
	if get(r0, "inboundTag", 0) != "mahiru-guard-in-vless" || get(r0, "outboundTag") != guardDirect || get(r0, "protocol", 0) != "tls" ||
		get(r0, "domain", 0) != "full:www.example.org" || get(r0, "domain", 1) != "full:www.example.net" {
		t.Fatalf("bad guard pass rule %v", r0)
	}
	if get(r1, "inboundTag", 0) != "mahiru-guard-in-vless" || get(r1, "outboundTag") != guardBlock || get(r1, "domain") != nil {
		t.Fatalf("bad guard block rule %v", r1)
	}
	if get(m, "routing", "rules", 2, "outboundTag") != "landing" {
		t.Fatalf("admin rules follow the guard: %v", get(m, "routing", "rules", 2))
	}
	if get(m, "outbounds", 0, "tag") != "direct" {
		t.Fatalf("the guard's outbounds must not become the default: %v", get(m, "outbounds", 0))
	}
	var blocked bool
	for _, o := range m["outbounds"].([]any) {
		if get(o, "tag") == guardBlock && get(o, "settings", "firewall", 0, "action") == "block" && get(o, "settings", "firewall", 0, "delay") == float64(0) {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("guard block outbound missing: %v", m["outbounds"])
	}

	// without the guard the target is the site itself and nothing is added
	off := false
	inb.Security.V.Reality.Guard = &off
	m = compile(t, "xray", &CompileInput{Inbounds: []InboundInput{{Inbound: inb, Users: users(), RealityPrivateKey: "priv"}},
		Outbounds: baseOutbounds(), FinalTag: "direct"})
	if get(m, "inbounds", 0, "streamSettings", "realitySettings", "dest") != "www.example.org:443" || get(m, "inbounds", 1) != nil ||
		get(m, "routing", "rules") != nil {
		t.Fatalf("unguarded inbound changed: %v", m)
	}
}

func TestXraySS2022AndWS(t *testing.T) {
	ss := inbound("shadowsocks", "raw", "none", map[string]any{"method": "2022-blake3-aes-128-gcm"})
	ss.Port = 8388
	vm := inbound("vmess", "ws", "tls", nil)
	in := &CompileInput{
		Instance: model.CoreInstance{Kind: "xray"},
		Inbounds: []InboundInput{
			{Inbound: ss, Users: users(), SSServerKey: "c2VydmVya2V5MTIzNDU2Nw=="},
			{Inbound: vm, Users: users(), CertPath: "{{MAHIRU_CERT_DIR}}/c/fullchain.pem", KeyPath: "{{MAHIRU_CERT_DIR}}/c/key.pem"},
		},
		Outbounds: baseOutbounds(), FinalTag: "direct",
	}
	a, _ := Get("xray")
	out, err := a.Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Listen) != 3 { // ss tcp+udp, vmess tcp
		t.Fatalf("listen ports: %+v", out.Listen)
	}
	var m map[string]any
	json.Unmarshal(out.Config, &m)
	if get(m, "inbounds", 0, "settings", "password") != "c2VydmVya2V5MTIzNDU2Nw==" {
		t.Fatalf("ss server key missing")
	}
	if get(m, "inbounds", 1, "streamSettings", "wsSettings", "path") != "/ws" {
		t.Fatalf("ws path missing %v", get(m, "inbounds", 1))
	}
	if _, ok := m["api"]; ok {
		t.Fatalf("api must not be emitted without stats feature")
	}
}

func TestXrayRejectsUnsupported(t *testing.T) {
	in := &CompileInput{Inbounds: []InboundInput{{Inbound: inbound("tuic", "raw", "tls", nil), Users: users()}}}
	a, _ := Get("xray")
	if _, err := a.Compile(in); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected unsupported error, got %v", err)
	}
}

func TestXraySplitsDomainAndIP(t *testing.T) {
	in := &CompileInput{Outbounds: baseOutbounds(), FinalTag: "direct", Rules: []Rule{{Name: "x",
		Match: model.RouteMatch{Domain: []string{"a.com"}, IPCIDR: []string{"1.1.1.1/32"}, Port: []string{"443"}}, OutboundTag: "landing"}}}
	m := compile(t, "xray", in)
	r0, r1 := get(m, "routing", "rules", 0), get(m, "routing", "rules", 1)
	if get(r0, "domain", 0) != "full:a.com" || get(r0, "ip") != nil || get(r1, "ip", 0) != "1.1.1.1/32" || get(r1, "domain") != nil {
		t.Fatalf("expected split rules, got %v / %v", r0, r1)
	}
	if get(r1, "port") != "443" || get(r1, "outboundTag") != "landing" {
		t.Fatalf("shared conditions lost: %v", r1)
	}
}

func TestXrayBalancer(t *testing.T) {
	obs := append(baseOutbounds(), OutboundInput{Tag: "grp", Kind: model.OutboundGroup, Members: []string{"landing", "direct"}, Strategy: "failover"})
	in := &CompileInput{Outbounds: obs, Rules: []Rule{{Name: "r", Match: model.RouteMatch{DomainSuffix: []string{"x.com"}}, OutboundTag: "grp"}}, FinalTag: "direct"}
	m := compile(t, "xray", in)
	if get(m, "routing", "balancers", 0, "fallbackTag") != "direct" || get(m, "routing", "rules", 0, "balancerTag") != "grp" {
		t.Fatalf("bad balancer %v", get(m, "routing"))
	}
	if get(m, "observatory", "subjectSelector", 0) != "landing" {
		t.Fatalf("observatory missing")
	}
}

// least_load and lowest_latency pick from probe results too: they need the
// observatory, random and round robin do not.
func TestXrayBalancerObservatory(t *testing.T) {
	for strategy, want := range map[string]bool{"least_load": true, "lowest_latency": true, "least_ping": true, "random": false, "round_robin": false} {
		obs := append(baseOutbounds(), OutboundInput{Tag: "grp", Kind: model.OutboundGroup, Members: []string{"landing", "direct"}, Strategy: strategy})
		in := &CompileInput{Outbounds: obs, Rules: []Rule{{Name: "r", Match: model.RouteMatch{DomainSuffix: []string{"x.com"}}, OutboundTag: "grp"}}, FinalTag: "direct"}
		m := compile(t, "xray", in)
		if got := get(m, "observatory") != nil; got != want {
			t.Errorf("%s: observatory %v, want %v", strategy, got, want)
		}
	}
}

func TestXrayHysteria2(t *testing.T) {
	hy := inbound("hysteria2", "raw", "tls", map[string]any{"obfs": "salamander", "obfs_password": "ob"})
	in := &CompileInput{
		Inbounds: []InboundInput{{Inbound: hy, Users: users(), CertPath: "/c.pem", KeyPath: "/k.pem"}},
		Outbounds: append(baseOutbounds(), OutboundInput{Tag: "hy", Kind: model.OutboundProxy, Proxy: &model.ProxySpec{Protocol: "hysteria2", Server: "203.0.113.4",
			Port: 443, Password: "pw", Obfs: "salamander", ObfsPassword: "ob2", TLS: model.SecuritySpec{Type: "tls", SNI: "hy.example"}}}),
		FinalTag: "direct",
	}
	m := compile(t, "xray", in)
	h := get(m, "inbounds", 0)
	if get(h, "protocol") != "hysteria" || get(h, "settings", "version") != float64(2) || get(h, "settings", "clients", 0, "email") != "u.usr_a.nod_1" {
		t.Fatalf("bad hysteria inbound %v", h)
	}
	if get(h, "streamSettings", "network") != "hysteria" || get(h, "streamSettings", "tlsSettings", "alpn", 0) != "h3" ||
		get(h, "streamSettings", "finalmask", "udp", 0, "settings", "password") != "ob" {
		t.Fatalf("bad hysteria stream %v", get(h, "streamSettings"))
	}
	o := get(m, "outbounds", 3)
	if get(o, "protocol") != "hysteria" || get(o, "streamSettings", "hysteriaSettings", "auth") != "pw" || get(o, "settings", "address") != "203.0.113.4" {
		t.Fatalf("bad hysteria outbound %v", o)
	}
	if !strings.Contains(string(mustJSON(t, m)), `"udp"`) {
		t.Fatal("hysteria listens on udp")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An HTTP / SOCKS inbound without users is not opened: Xray's HTTP inbound
// would accept anyone with an empty account list.
func TestXrayNoOpenProxyWithoutUsers(t *testing.T) {
	a, _ := Get("xray")
	inboundCount := func(cfg []byte, proto string) int {
		var c struct {
			Inbounds []struct {
				Protocol string `json:"protocol"`
			} `json:"inbounds"`
		}
		if err := json.Unmarshal(cfg, &c); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, ib := range c.Inbounds {
			if ib.Protocol == proto {
				n++
			}
		}
		return n
	}
	for _, p := range []string{"http", "socks"} {
		out, err := a.Compile(&CompileInput{Inbounds: []InboundInput{{Inbound: inbound(p, "raw", "none", nil)}}})
		if err != nil {
			t.Fatal(err)
		}
		if inboundCount(out.Config, p) != 0 || len(out.Listen) != 0 {
			t.Fatalf("%s without users must not listen: %s", p, out.Config)
		}
		out, err = a.Compile(&CompileInput{Inbounds: []InboundInput{{Inbound: inbound(p, "raw", "none", nil), Users: users()}}})
		if err != nil || inboundCount(out.Config, p) != 1 {
			t.Fatalf("%s with users: %v %s", p, err, out.Config)
		}
	}
}

// Domain rules work even when a client sends resolved IPs: connections are
// sniffed whatever the inbound's switch says, and when such a rule sends
// traffic to another server the domain (not the client's IP) goes there.
func TestSniffingFollowsRules(t *testing.T) {
	inb := inbound("shadowsocks", "raw", "none", map[string]any{"method": "2022-blake3-aes-128-gcm"})
	inb.Sniffing = false
	sniff := func(rules []Rule) map[string]any {
		t.Helper()
		m := compile(t, "xray", &CompileInput{Inbounds: []InboundInput{{Inbound: inb, Users: users(), SSServerKey: "c2VydmVya2V5MTIzNDU2Nw=="}},
			Outbounds: baseOutbounds(), FinalTag: "direct", Rules: rules})
		return get(m, "inbounds", 0, "sniffing").(map[string]any)
	}
	if s := sniff(nil); s["enabled"] != false {
		t.Fatalf("no rules, switch off: %v", s)
	}
	if s := sniff([]Rule{{Name: "bt", Match: model.RouteMatch{Protocol: []string{"bittorrent"}}, Block: true}}); s["enabled"] != true || s["routeOnly"] != true {
		t.Fatalf("protocol rule: %v", s)
	}
	if s := sniff([]Rule{{Name: "cn", Match: model.RouteMatch{GeoSite: []string{"cn"}}, OutboundTag: "direct"}}); s["enabled"] != true || s["routeOnly"] != true {
		t.Fatalf("domain rule staying here: %v", s)
	}
	if s := sniff([]Rule{{Name: "ai", Match: model.RouteMatch{GeoSite: []string{"openai"}}, OutboundTag: "landing"}}); s["enabled"] != true || s["routeOnly"] != false {
		t.Fatalf("domain rule to another server: %v", s)
	}
}

// The default DNS server is asked first, rules to "local" use the system
// resolver, and the policy's options reach Xray.
func TestXrayDNS(t *testing.T) {
	in := &CompileInput{Outbounds: baseOutbounds(), FinalTag: "direct", DNS: &DNSInput{
		Servers: []model.DNSServerSpec{{Tag: "google", Address: "https://8.8.8.8/dns-query"}, {Tag: "cf", Address: "https://1.1.1.1/dns-query"}},
		Rules: []model.DNSRuleSpec{{Server: "local", Match: model.RouteMatch{DomainSuffix: []string{"lan"}}},
			{Server: "google", Match: model.RouteMatch{GeoSite: []string{"google"}}}},
		Final: "cf", ServeStale: true, ParallelQuery: true, ClientIP: "203.0.113.1"}}
	m := compile(t, "xray", in)
	if get(m, "dns", "servers", 0, "address") != "localhost" || get(m, "dns", "servers", 0, "domains", 0) != "domain:lan" {
		t.Fatalf("local rule: %v", get(m, "dns", "servers", 0))
	}
	if get(m, "dns", "servers", 1, "tag") != "cf" || get(m, "dns", "servers", 2, "domains", 0) != "geosite:google" {
		t.Fatalf("default server must come first: %v", get(m, "dns", "servers"))
	}
	if get(m, "dns", "serveStale") != true || get(m, "dns", "enableParallelQuery") != true || get(m, "dns", "clientIp") != "203.0.113.1" ||
		get(m, "dns", "disableFallback") != nil {
		t.Fatalf("options: %v", get(m, "dns"))
	}
}

// A group's fallback becomes the balancer's fallbackTag.
func TestXrayBalancerFallback(t *testing.T) {
	obs := append(baseOutbounds(), OutboundInput{Tag: "grp", Kind: model.OutboundGroup, Members: []string{"landing"}, Strategy: "least_load", Fallback: "direct"})
	in := &CompileInput{Outbounds: obs, Rules: []Rule{{Name: "r", Match: model.RouteMatch{DomainSuffix: []string{"x.com"}}, OutboundTag: "grp"}}, FinalTag: "direct"}
	m := compile(t, "xray", in)
	if get(m, "routing", "balancers", 0, "fallbackTag") != "direct" {
		t.Fatalf("fallback missing: %v", get(m, "routing", "balancers"))
	}
}

// IP rules make routing resolve names no rule matched; without IP rules
// nothing is resolved.
func TestXrayIPRulesResolve(t *testing.T) {
	in := &CompileInput{Outbounds: baseOutbounds(), FinalTag: "direct",
		Rules: []Rule{{Name: "ai", Match: model.RouteMatch{GeoSite: []string{"openai"}}, OutboundTag: "landing"}}}
	if m := compile(t, "xray", in); get(m, "routing", "domainStrategy") != "AsIs" {
		t.Fatalf("names only: %v", get(m, "routing", "domainStrategy"))
	}
	in.Rules = append(in.Rules, Rule{Name: "no-cn", Match: model.RouteMatch{GeoSite: []string{"cn"}, GeoIP: []string{"cn"}}, Block: true})
	m := compile(t, "xray", in)
	if get(m, "routing", "domainStrategy") != "IPIfNonMatch" {
		t.Fatalf("IP rules: %v", get(m, "routing", "domainStrategy"))
	}
}

func TestXraySkipsEmptyRuleSetAndNonDefaultEmptyRule(t *testing.T) {
	in := &CompileInput{
		Outbounds: baseOutbounds(),
		FinalTag:  "direct",
		RuleSets: map[string]RuleSetRef{
			"rset-unfetched": {Tag: "rset-unfetched", Kind: "domain"}, // 0 entries
			"rset-srs":       {Tag: "rset-srs", Kind: "mixed"},        // binary non-geo, 0 entries
		},
		Rules: []Rule{
			{Name: "unfetched-global", Match: model.RouteMatch{RuleSets: []string{"rset-unfetched"}}, Block: true},
			{Name: "unfetched-scoped", Match: model.RouteMatch{RuleSets: []string{"rset-srs"}, InboundTags: []string{"in-1"}}, Block: true},
			{Name: "accidental-empty", Match: model.RouteMatch{}, Block: true, IsDefault: false},
			{Name: "default:srv-pol", Match: model.RouteMatch{}, OutboundTag: "landing", IsDefault: true},
		},
	}
	m := compile(t, "xray", in)
	rules, _ := get(m, "routing", "rules").([]any)
	if len(rules) != 1 {
		t.Fatalf("expected only the explicit IsDefault rule to be emitted, got %d rules: %v", len(rules), rules)
	}
	if get(rules, 0, "ruleTag") != "default:srv-pol" || get(rules, 0, "network") != "tcp,udp" || get(rules, 0, "outboundTag") != "landing" {
		t.Fatalf("unexpected default rule: %v", rules[0])
	}
}

func TestXrayDNSPolicyDetourStrategyHostsAndRuleSets(t *testing.T) {
	outs := []OutboundInput{
		{Tag: "direct", Kind: model.OutboundDirect},
		{Tag: "block", Kind: model.OutboundBlock},
		{Tag: "landing", Kind: model.OutboundProxy, Proxy: &model.ProxySpec{Protocol: "socks", Server: "10.0.0.2", Port: 1080}},
	}
	in := &CompileInput{
		Outbounds: outs,
		FinalTag:  "direct",
		RuleSets: map[string]RuleSetRef{
			"rset-ai": {Tag: "rset-ai", Kind: "domain", Domains: []string{"api.openai.com"}, Suffix: []string{"claude.ai"}},
		},
		DNS: &DNSInput{
			Strategy: "prefer_ipv4",
			Final:    "remote-tcp",
			Hosts:    map[string][]string{"router.lan": {"192.168.1.1"}},
			Servers: []model.DNSServerSpec{
				{Tag: "remote-tcp", Address: "tcp://8.8.8.8:53", DetourID: "landing", Strategy: "prefer_ipv4"},
				{Tag: "remote-doh", Address: "https://1.1.1.1/dns-query", DetourID: "landing", Strategy: "prefer_ipv6"},
				{Tag: "local-tcp", Address: "tcp://223.5.5.5:53"},
				{Tag: "local-quic", Address: "quic://dns.adguard-dns.com"},
			},
			Rules: []model.DNSRuleSpec{
				{Server: "remote-doh", Match: model.RouteMatch{RuleSets: []string{"rset-ai"}, DomainRegex: []string{`^.*\.chatgpt\.com$`}}},
				{Server: "hosts", Match: model.RouteMatch{DomainSuffix: []string{"ads.example"}, IPCIDR: []string{"0.0.0.0/32"}}},
			},
		},
	}
	a, err := Get("xray")
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Compile(in)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if err := xrayrt.Validate(out.Config); err != nil {
		t.Fatalf("Xray rejected compiled DNS config: %v\n%s", err, out.Config)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Config, &m); err != nil {
		t.Fatal(err)
	}
	if get(m, "dns", "tag") != "dns-out" || get(m, "dns", "queryStrategy") != "UseIP" {
		t.Fatalf("dns top-level (relaxed to UseIP when a server overrides UseIPv6): %v", get(m, "dns"))
	}
	// Also verify pure policy-level prefer_ipv4 / prefer_ipv6 without conflicting server override
	mV4 := compile(t, "xray", &CompileInput{Outbounds: outs, FinalTag: "direct", DNS: &DNSInput{Strategy: "prefer_ipv4", Servers: []model.DNSServerSpec{{Tag: "cf", Address: "https://1.1.1.1/dns-query"}}}})
	if get(mV4, "dns", "queryStrategy") != "UseIPv4" {
		t.Fatalf("prefer_ipv4 must map to UseIPv4, got %v", get(mV4, "dns", "queryStrategy"))
	}
	mV6 := compile(t, "xray", &CompileInput{Outbounds: outs, FinalTag: "direct", DNS: &DNSInput{Strategy: "prefer_ipv6", Servers: []model.DNSServerSpec{{Tag: "cf", Address: "https://1.1.1.1/dns-query"}}}})
	if get(mV6, "dns", "queryStrategy") != "UseIPv6" {
		t.Fatalf("prefer_ipv6 must map to UseIPv6, got %v", get(mV6, "dns", "queryStrategy"))
	}
	// Detoured tcp:// and https:// must NOT be rewritten to +local://, whereas non-detoured tcp:// becomes tcp+local://
	if get(m, "dns", "servers", 0, "address") != "tcp://8.8.8.8:53" || get(m, "dns", "servers", 0, "queryStrategy") != "UseIPv4" {
		t.Fatalf("detoured tcp server: %v", get(m, "dns", "servers", 0))
	}
	s1 := get(m, "dns", "servers", 1)
	if get(s1, "address") != "https://1.1.1.1/dns-query" || get(s1, "queryStrategy") != "UseIPv6" {
		t.Fatalf("detoured doh server: %v", s1)
	}
	domsStr := string(mustJSON(t, get(s1, "domains")))
	for _, want := range []string{"full:api.openai.com", "domain:claude.ai", `regexp:^.*\\.chatgpt\\.com$`} {
		if !strings.Contains(domsStr, want) {
			t.Errorf("DNS server domains missing %q: %s", want, domsStr)
		}
	}
	if get(m, "dns", "servers", 2, "address") != "tcp+local://223.5.5.5:53" {
		t.Fatalf("non-detoured tcp server should use tcp+local://, got %v", get(m, "dns", "servers", 2))
	}
	if get(m, "dns", "servers", 3, "address") != "quic+local://dns.adguard-dns.com" {
		t.Fatalf("quic server should use Xray-valid quic+local://, got %v", get(m, "dns", "servers", 3))
	}
	// hosts rule merged with static Hosts
	if get(m, "dns", "hosts", "domain:ads.example") != "0.0.0.0" || get(m, "dns", "hosts", "router.lan") != "192.168.1.1" {
		t.Fatalf("dns hosts: %v", get(m, "dns", "hosts"))
	}
	// Routing rules route DNS inbound tags (including dns-out) to the detour outbound
	r0 := get(m, "routing", "rules", 0)
	if get(r0, "outboundTag") != "landing" || !strings.Contains(string(mustJSON(t, get(r0, "inboundTag"))), "remote-tcp") ||
		!strings.Contains(string(mustJSON(t, get(r0, "inboundTag"))), "dns-out") {
		t.Fatalf("missing DNS detour routing rule: %v", get(m, "routing", "rules"))
	}
}

// Validates that Xray accepts policy.levels.0 timeouts, OutboundBlock delay:0,
// and node-scoped inboundTag-only rules without user enumeration.
func TestXrayPolicyTimeoutsBlockDelayAndInboundTagRule(t *testing.T) {
	inb := inbound("vless", "raw", "none", nil)
	in := &CompileInput{
		Instance:  model.CoreInstance{Kind: "xray"},
		Inbounds:  []InboundInput{{Inbound: inb, Users: users()}},
		Outbounds: []OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}, {Tag: "landing", Kind: model.OutboundProxy, Proxy: &model.ProxySpec{Protocol: "socks", Server: "10.0.0.2", Port: 1080}}},
		Rules:     []Rule{{Name: "node:n1", Match: model.RouteMatch{InboundTags: []string{inb.Tag}}, OutboundTag: "landing"}},
		FinalTag:  "direct",
	}
	a, err := Get("xray")
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Compile(in)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if err := xrayrt.Validate(out.Config); err != nil {
		t.Fatalf("Xray rejected compiled config: %v\n%s", err, out.Config)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Config, &m); err != nil {
		t.Fatal(err)
	}
	r0 := get(m, "routing", "rules", 0)
	if get(r0, "inboundTag", 0) != inb.Tag || get(r0, "user") != nil || get(r0, "outboundTag") != "landing" {
		t.Fatalf("unexpected inboundTag node rule: %v", r0)
	}
}
