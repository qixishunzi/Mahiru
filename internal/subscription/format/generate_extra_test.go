package format

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func hasWarning(out *Output, sub string) bool {
	for _, w := range out.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

func renamed(t *testing.T, key, name string) Node {
	n := variantByKey(t, key)
	n.Name = name
	return n
}

func TestGroupPruning(t *testing.T) {
	nodes := []Node{renamed(t, "vmess-ws", "HK"), renamed(t, "trojan-tls", "JP"), renamed(t, "wireguard", "WG-Exit")}
	opt := Options{
		Groups: []Group{
			{Name: "Proxy", Type: "select", Proxies: []string{"Auto", "HK", "JP", "WG-Exit", "Empty", "Nested", "Ghost", "DIRECT"}},
			{Name: "Auto", Type: "url-test", Proxies: []string{"HK", "JP"}, URL: "https://cp.example.com/generate_204", IntervalSec: 600, Tolerance: 80},
			{Name: "Empty", Type: "select", Proxies: []string{"WG-Exit"}},
			{Name: "Nested", Type: "fallback", Proxies: []string{"Empty"}},
		},
		Rules: []string{"DOMAIN,wg.example.com,Empty", "DOMAIN-SUFFIX,example.org,Auto", "MATCH,Proxy"},
	}

	// Surge filters WireGuard: Empty and then Nested become empty and vanish,
	// together with every reference to them.
	out := mustGenerate(t, "surge", nodes, opt)
	text := string(out.Body)
	if len(out.Filtered) != 1 || out.Filtered[0].Node != "WG-Exit" || !strings.Contains(out.Filtered[0].Reason, "protocol wireguard") {
		t.Fatalf("filtered = %+v", out.Filtered)
	}
	for _, want := range []string{
		"Proxy = select, Auto, HK, JP, DIRECT\n",
		"Auto = url-test, HK, JP, url=https://cp.example.com/generate_204, interval=600, tolerance=80\n",
		"DOMAIN-SUFFIX,example.org,Auto\n", "FINAL,Proxy\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("surge output lacks %q:\n%s", want, text)
		}
	}
	for _, gone := range []string{"Empty", "Nested", "wg.example.com", "WG-Exit", "Ghost"} {
		if strings.Contains(text, gone) {
			t.Errorf("surge output still mentions %q:\n%s", gone, text)
		}
	}
	if !hasWarning(out, `references unknown proxy "Ghost"`) || !hasWarning(out, `rule "DOMAIN,wg.example.com,Empty" dropped`) {
		t.Errorf("warnings = %q", out.Warnings)
	}

	// Mihomo supports WireGuard, so every group survives.
	out = mustGenerate(t, "mihomo", nodes, opt)
	doc := decodeYAML(t, out.Body)
	expectFields(t, "mihomo", doc, map[string]any{
		"proxy-groups.0.proxies":  []string{"Auto", "HK", "JP", "WG-Exit", "Empty", "Nested", "DIRECT"},
		"proxy-groups.1.interval": 600, "proxy-groups.1.tolerance": 80,
		"proxy-groups.2.proxies": []string{"WG-Exit"},
		"proxy-groups.3.type":    "fallback", "proxy-groups.3.proxies": []string{"Empty"},
		"proxy-groups.3.url": defaultTestURL, "proxy-groups.3.interval": 300, "proxy-groups.3.tolerance": nil,
		"rules": []string{"DOMAIN,wg.example.com,Empty", "DOMAIN-SUFFIX,example.org,Auto", "MATCH,Proxy"},
	})
}

func TestGroupLoopsDuplicatesAndReservedNames(t *testing.T) {
	nodes := []Node{renamed(t, "vmess-ws", "HK"), renamed(t, "trojan-tls", "HK"), renamed(t, "ss-aead", "DIRECT"), renamed(t, "socks", "Direct")}
	opt := Options{Groups: []Group{
		{Name: "A", Type: "select", Proxies: []string{"B", "HK"}},
		{Name: "B", Type: "select", Proxies: []string{"A", "HK 2", "Direct", "DIRECT"}},
		{Name: "REJECT", Type: "select", Proxies: []string{"HK"}},
		{Name: "PASS", Type: "select", Proxies: []string{"HK"}},
		{Name: "A", Type: "select", Proxies: []string{"HK"}},
	}, Rules: []string{"MATCH,PASS"}}
	out := mustGenerate(t, "mihomo", nodes, opt)
	doc := decodeYAML(t, out.Body)
	expectFields(t, "mihomo", doc, map[string]any{
		"proxies.0.name": "HK", "proxies.1.name": "HK 2", "proxies.2.name": "DIRECT 2", "proxies.3.name": "Direct",
		"proxy-groups.0.name": "A", "proxy-groups.0.proxies": []string{"B", "HK"},
		"proxy-groups.1.name": "B", "proxy-groups.1.proxies": []string{"HK 2", "Direct", "DIRECT"},
		"proxy-groups.2.name": "PASS 2", "proxy-groups.3": nil,
		"rules": []string{"MATCH,PASS 2"},
	})
	for _, w := range []string{"break a loop", `"REJECT" dropped`, `"PASS" renamed to "PASS 2"`, `duplicate proxy group "A"`} {
		if !hasWarning(out, w) {
			t.Errorf("missing warning %q in %q", w, out.Warnings)
		}
	}
}

func TestRelayGroups(t *testing.T) {
	nodes := []Node{renamed(t, "trojan-tls", "Hop"), renamed(t, "vmess-ws", "Exit")}
	opt := Options{Groups: []Group{
		{Name: "Chain", Type: "relay", Proxies: []string{"Hop", "Exit"}},
		{Name: "Proxy", Type: "select", Proxies: []string{"Chain", "Exit"}},
	}}
	out := mustGenerate(t, "mihomo", nodes, opt)
	expectFields(t, "mihomo", decodeYAML(t, out.Body), map[string]any{"proxy-groups.0.name": "Chain", "proxy-groups.0.type": "select"})
	if !hasWarning(out, "rendered as select") {
		t.Errorf("warnings = %q", out.Warnings)
	}
	out = mustGenerate(t, "clash", nodes, opt)
	doc := decodeYAML(t, out.Body)
	expectFields(t, "clash", doc, map[string]any{"proxy-groups.0.name": "Proxy", "proxy-groups.0.proxies": []string{"Exit"}, "proxy-groups.1": nil})
}

func TestDialerEmission(t *testing.T) {
	entry := renamed(t, "trojan-tls", "Entry HK")
	exitUS := renamed(t, "vmess-ws", "Exit US")
	exitUS.Dialer = "Relay"
	exitJP := renamed(t, "ss-aead", "Exit JP")
	exitJP.Dialer = "Entry HK"
	loop := renamed(t, "socks", "Loop")
	loop.Dialer = "Pool"
	lost := renamed(t, "http", "Lost")
	lost.Dialer = "Nowhere"
	nodes := []Node{entry, exitUS, exitJP, loop, lost}
	opt := Options{Groups: []Group{
		{Name: "Relay", Type: "select", Proxies: []string{"Entry HK"}},
		{Name: "Pool", Type: "select", Proxies: []string{"Loop", "Entry HK"}},
		{Name: "Proxy", Type: "select", Proxies: []string{"Exit US", "Exit JP", "Pool"}},
	}}
	reasons := func(out *Output) map[string]string {
		m := map[string]string{}
		for _, f := range out.Filtered {
			m[f.Node] = f.Reason
		}
		return m
	}

	out := mustGenerate(t, "mihomo", nodes, opt)
	doc := decodeYAML(t, out.Body)
	if p := findNamed(doc["proxies"], "name", "Exit US"); p == nil || p["dialer-proxy"] != "Relay" {
		t.Errorf("Exit US = %v", p)
	}
	if p := findNamed(doc["proxies"], "name", "Exit JP"); p == nil || p["dialer-proxy"] != "Entry HK" {
		t.Errorf("Exit JP = %v", p)
	}
	if p := findNamed(doc["proxies"], "name", "Entry HK"); p == nil || p["dialer-proxy"] != nil {
		t.Errorf("Entry HK = %v", p)
	}
	r := reasons(out)
	if !strings.Contains(r["Loop"], "loops back") || !strings.Contains(r["Lost"], `dialer "Nowhere" is not available`) || len(r) != 2 {
		t.Errorf("filtered = %+v", out.Filtered)
	}
	expectFields(t, "mihomo", doc, map[string]any{"proxy-groups.1.name": "Pool", "proxy-groups.1.proxies": []string{"Entry HK"}})

	out = mustGenerate(t, "singbox", nodes, opt)
	sb := decodeJSON(t, out.Body)
	if o := findNamed(sb["outbounds"], "tag", "Exit US"); o == nil || o["detour"] != "Relay" {
		t.Errorf("sing-box Exit US = %v", o)
	}
	if o := findNamed(sb["outbounds"], "tag", "Exit JP"); o == nil || o["detour"] != "Entry HK" {
		t.Errorf("sing-box Exit JP = %v", o)
	}

	out = mustGenerate(t, "surge", nodes, opt)
	if !strings.Contains(string(out.Body), "Exit US = vmess,") || !strings.Contains(string(out.Body), "underlying-proxy=Relay") {
		t.Errorf("surge output lacks underlying-proxy:\n%s", out.Body)
	}

	out = mustGenerate(t, "clash", nodes, opt)
	r = reasons(out)
	for _, n := range []string{"Exit US", "Exit JP", "Loop", "Lost"} {
		if !strings.Contains(r[n], "client-side chain") {
			t.Errorf("clash: %s reason = %q", n, r[n])
		}
	}
	if bytes.Contains(out.Body, []byte("dialer-proxy")) {
		t.Errorf("clash output carries dialer-proxy:\n%s", out.Body)
	}
}

func TestOverrideMerge(t *testing.T) {
	nodes := []Node{variantByKey(t, "trojan-tls")}
	opt := Options{
		DNS: map[string]any{"enable": true, "ipv6": false, "nameserver": []any{"223.5.5.5"}},
		Override: []byte("dns:\n  nameserver: [https://dns.example.com/dns-query]\n  enhanced-mode: fake-ip\n" +
			"rules:\n  - MATCH,DIRECT\nmixed-port: null\nlog-level: warning\nsniffer:\n  enable: true\n"),
	}
	doc := decodeYAML(t, mustGenerate(t, "mihomo", nodes, opt).Body)
	expectFields(t, "override", doc, map[string]any{
		"dns.enable": true, "dns.ipv6": false, "dns.nameserver": []string{"https://dns.example.com/dns-query"},
		"dns.enhanced-mode": "fake-ip", "rules": []string{"MATCH,DIRECT"}, "mixed-port": nil,
		"log-level": "warning", "sniffer.enable": true, "proxies.0.name": "Trojan",
	})

	opt = Options{Override: []byte(`{"log":{"level":"warn","timestamp":true},"route":{"final":"DIRECT"},"experimental":{"cache_file":{"enabled":true}}}`)}
	sb := decodeJSON(t, mustGenerate(t, "singbox", nodes, opt).Body)
	expectFields(t, "override", sb, map[string]any{"log.level": "warn", "log.timestamp": true, "route.final": "DIRECT",
		"experimental.cache_file.enabled": true, "route.default_domain_resolver": "local"})

	for _, bad := range []struct{ client, override, want string }{
		{"mihomo", "proxies: [", "not valid YAML"},
		{"mihomo", "- just\n- a list\n", "mapping"},
		{"singbox", `{"log": }`, "not valid JSON"},
		{"singbox", `{"route": {"final": "nowhere"}}`, "route.final"},
		{"mihomo", "rules:\n  - MATCH,nowhere\n", "unknown policy"},
	} {
		_, err := Generate(bad.client, nodes, Options{Override: []byte(bad.override)})
		if err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s override %q: err = %v, want %q", bad.client, bad.override, err, bad.want)
		}
	}
	out := mustGenerate(t, "surge", nodes, Options{Override: []byte("a: b")})
	if !hasWarning(out, "override ignored") {
		t.Errorf("warnings = %q", out.Warnings)
	}
}

func TestHeaders(t *testing.T) {
	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	opt := Options{
		Userinfo:    &Userinfo{Upload: 1024, Download: 2048, Total: 1 << 40, Expire: &exp},
		ProfileName: "Mahiru 订阅", UpdateIntervalHours: 12,
		Rules: []string{"DOMAIN,a.example.com,不存在", "MATCH,DIRECT"},
	}
	nodes := []Node{variantByKey(t, "trojan-tls")}
	out := mustGenerate(t, "mihomo", nodes, opt)
	want := map[string]string{
		"Subscription-Userinfo":   fmt.Sprintf("upload=1024; download=2048; total=%d; expire=%d", int64(1)<<40, exp.Unix()),
		"Profile-Update-Interval": "12",
		"Content-Disposition":     "attachment; filename*=UTF-8''Mahiru%20%E8%AE%A2%E9%98%85",
	}
	for k, v := range want {
		if out.Headers[k] != v {
			t.Errorf("%s = %q, want %q", k, out.Headers[k], v)
		}
	}
	if out.ContentType != "text/yaml; charset=utf-8" {
		t.Errorf("content type = %q", out.ContentType)
	}
	w := out.Headers["X-Mahiru-Warnings"]
	for _, r := range w {
		if r > 0x7e || r < 0x20 {
			t.Fatalf("warning header is not printable ASCII: %q", w)
		}
	}
	var decoded []string
	if err := json.Unmarshal([]byte(w), &decoded); err != nil || len(decoded) != 1 || !strings.Contains(decoded[0], "不存在") {
		t.Errorf("warning header %q decodes to %q (%v)", w, decoded, err)
	}

	out = mustGenerate(t, "base64", nodes, Options{})
	if _, ok := out.Headers["Content-Disposition"]; ok {
		t.Error("base64 output must not be an attachment")
	}
	if _, ok := out.Headers["Subscription-Userinfo"]; ok {
		t.Error("Subscription-Userinfo without Userinfo")
	}
	if out.Headers["Profile-Update-Interval"] != "24" || out.ContentType != "text/plain; charset=utf-8" {
		t.Errorf("headers = %v, content type %q", out.Headers, out.ContentType)
	}
	for _, id := range []string{"singbox", "surge"} {
		if out := mustGenerate(t, id, nodes, Options{}); out.Headers["Content-Disposition"] != "attachment; filename*=UTF-8''Mahiru" {
			t.Errorf("%s Content-Disposition = %q", id, out.Headers["Content-Disposition"])
		}
	}
}

func TestSingBoxRulesAndDNS(t *testing.T) {
	nodes := []Node{renamed(t, "trojan-tls", "JP")}
	opt := Options{
		Groups: []Group{{Name: "Proxy", Type: "select", Proxies: []string{"JP", "DIRECT", "REJECT"}}},
		Rules: []string{
			"DOMAIN,api.example.com,Proxy",
			"DOMAIN-SUFFIX,example.org,Proxy",
			"DOMAIN-SUFFIX,example.net,Proxy",
			"DOMAIN-KEYWORD,tracker,REJECT",
			"DOMAIN-REGEX,^ads[0-9]+\\.example\\.com$,REJECT-DROP",
			"GEOSITE,cn,DIRECT",
			"GEOSITE,netflix,Proxy",
			"GEOIP,LAN,DIRECT,no-resolve",
			"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
			"GEOIP,CN,DIRECT",
			"DST-PORT,22,DIRECT",
			"DST-PORT,6000-7000,Proxy",
			"NETWORK,udp,Proxy",
			"SRC-IP-CIDR,192.168.1.0/24,DIRECT",
			"PROCESS-NAME,foo.exe,DIRECT",
			"RULE-SET,streaming,Proxy",
			"MATCH,Proxy",
			"DOMAIN,after-match.example.com,DIRECT",
		},
		RuleProviders: []RuleProvider{
			{Name: "geosite-cn", Behavior: "domain", URL: "https://rules.example.com/geosite-cn.srs", Format: "srs", IntervalSec: 86400},
			{Name: "geoip-cn", Behavior: "ipcidr", URL: "https://rules.example.com/geoip-cn.srs", Format: "srs"},
			{Name: "streaming", Behavior: "classical", URL: "https://rules.example.com/streaming.yaml", Format: "yaml"},
		},
		DNS: map[string]any{"enable": true, "ipv6": false, "default-nameserver": []any{"223.5.5.5"},
			"nameserver":    []any{"https://dns.alidns.com/dns-query", "tls://1.1.1.1:853", "8.8.8.8", "quic://dns.example.net:784#Proxy"},
			"enhanced-mode": "fake-ip"},
	}
	out := mustGenerate(t, "singbox", nodes, opt)
	doc := decodeJSON(t, out.Body)
	expectFields(t, "singbox", doc, map[string]any{
		"route.final": "Proxy", "route.default_domain_resolver": "bootstrap-1",
		"route.rules.0.action": "sniff",
		"route.rules.1.domain": []string{"api.example.com"}, "route.rules.1.outbound": "Proxy", "route.rules.1.action": "route",
		"route.rules.2.domain_suffix":  []string{"example.org", "example.net"},
		"route.rules.3.domain_keyword": []string{"tracker"}, "route.rules.3.action": "reject", "route.rules.3.outbound": nil,
		"route.rules.4.domain_regex": []string{`^ads[0-9]+\.example\.com$`}, "route.rules.4.method": "drop",
		"route.rules.5.rule_set": []string{"geosite-cn"}, "route.rules.5.outbound": "DIRECT",
		"route.rules.6.ip_is_private": true,
		"route.rules.7.ip_cidr":       []string{"10.0.0.0/8"},
		"route.rules.8.action":        "resolve", "route.rules.8.inbound": []string{"mixed-in"},
		"route.rules.9.rule_set": []string{"geoip-cn"},
		"route.rules.10.port":    []int{22}, "route.rules.11.port_range": []string{"6000:7000"},
		"route.rules.12.network": []string{"udp"}, "route.rules.13.source_ip_cidr": []string{"192.168.1.0/24"},
		"route.rules.14":       nil,
		"route.rule_set.0.tag": "geosite-cn", "route.rule_set.0.format": "binary", "route.rule_set.0.update_interval": "86400s",
		"route.rule_set.1.tag": "geoip-cn", "route.rule_set.2": nil,
		"dns.servers.0.type": "udp", "dns.servers.0.tag": "bootstrap-1", "dns.servers.0.server": "223.5.5.5",
		"dns.servers.1.type": "https", "dns.servers.1.server": "dns.alidns.com", "dns.servers.1.domain_resolver": "bootstrap-1",
		"dns.servers.1.path": nil,
		"dns.servers.2.type": "tls", "dns.servers.2.server": "1.1.1.1", "dns.servers.2.server_port": nil, "dns.servers.2.domain_resolver": nil,
		"dns.servers.3.type": "udp", "dns.servers.3.server": "8.8.8.8",
		"dns.servers.4.type": "quic", "dns.servers.4.server_port": 784, "dns.servers.4.detour": "Proxy",
		"dns.final": "dns-1", "dns.strategy": "ipv4_only",
		"outbounds.0.outbounds": []string{"JP", "DIRECT"},
	})
	for _, w := range []string{`"GEOSITE,netflix,Proxy" dropped`, `"PROCESS-NAME,foo.exe,DIRECT" dropped`, `"RULE-SET,streaming,Proxy" dropped`,
		"dns.enhanced-mode is not translated", "REJECT removed"} {
		if !hasWarning(out, w) {
			t.Errorf("missing warning %q in %q", w, out.Warnings)
		}
	}
	if strings.Contains(string(out.Body), "after-match") {
		t.Error("rules after MATCH must be dropped")
	}

	// Mihomo keeps GEOSITE and DOMAIN-REGEX, drops srs providers and RULE-SET references to them.
	out = mustGenerate(t, "mihomo", nodes, opt)
	ydoc := decodeYAML(t, out.Body)
	rules := anyStrings(ydoc["rules"])
	joined := strings.Join(rules, "\n")
	for _, want := range []string{"GEOSITE,netflix,Proxy", "GEOIP,LAN,DIRECT,no-resolve", "RULE-SET,streaming,Proxy", "MATCH,Proxy"} {
		if !strings.Contains(joined, want) {
			t.Errorf("mihomo rules lack %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "PROCESS-NAME") || dig(ydoc, "rule-providers.geosite-cn") != nil || dig(ydoc, "rule-providers.streaming.format") != "yaml" {
		t.Errorf("mihomo rule providers / rules wrong:\n%s", out.Body)
	}

	// MATCH to REJECT becomes a catch-all reject rule; sing-box final stays DIRECT.
	opt.Rules = []string{"DOMAIN,ok.example.com,Proxy", "MATCH,REJECT"}
	doc = decodeJSON(t, mustGenerate(t, "singbox", nodes, opt).Body)
	expectFields(t, "singbox", doc, map[string]any{"route.final": "DIRECT", "route.rules.0.action": "sniff",
		"route.rules.2.action": "reject", "route.rules.2.inbound": []string{"mixed-in"}})
}

func TestSurgeManagedConfigAndDNS(t *testing.T) {
	opt := Options{
		ManagedURL: "https://sub.example.com/sub/tok?format=surge", UpdateIntervalHours: 12,
		DNS: map[string]any{"enable": true, "nameserver": []any{"223.5.5.5", "https://dns.alidns.com/dns-query", "tls://1.1.1.1"}},
	}
	out := mustGenerate(t, "surge", []Node{variantByKey(t, "trojan-tls")}, opt)
	text := string(out.Body)
	if !strings.HasPrefix(text, "#!MANAGED-CONFIG https://sub.example.com/sub/tok?format=surge interval=43200 strict=false\n") {
		t.Errorf("managed header missing:\n%s", text)
	}
	for _, want := range []string{"dns-server = 223.5.5.5\n", "encrypted-dns-server = https://dns.alidns.com/dns-query\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("surge output lacks %q:\n%s", want, text)
		}
	}
	if !hasWarning(out, `"tls://1.1.1.1" is not supported by Surge`) {
		t.Errorf("warnings = %q", out.Warnings)
	}
	out = mustGenerate(t, "surge", []Node{variantByKey(t, "trojan-tls")}, Options{ManagedURL: "javascript:alert(1)"})
	if strings.Contains(string(out.Body), "MANAGED-CONFIG") || !hasWarning(out, "managed config URL ignored") {
		t.Errorf("unsafe managed URL accepted:\n%s", out.Body)
	}
}

func TestConfNameSanitising(t *testing.T) {
	n := variantByKey(t, "trojan-tls")
	n.Name = "HK, Premium=1"
	opt := Options{Groups: []Group{{Name: "Pick, one", Type: "select", Proxies: []string{"HK, Premium=1"}}}, Rules: []string{"MATCH,Pick, one"}}
	out := mustGenerate(t, "surge", []Node{n}, opt)
	text := string(out.Body)
	for _, want := range []string{"HK， Premium＝1 = trojan,", "Pick， one = select, HK， Premium＝1\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("surge output lacks %q:\n%s", want, text)
		}
	}
	// "MATCH,Pick, one" is split at the comma: the rule targets "Pick".
	if !hasWarning(out, `target "Pick" is not available`) || !strings.Contains(text, "FINAL,DIRECT") {
		t.Errorf("warnings = %q\n%s", out.Warnings, text)
	}
}

func TestGenerateErrorsAndDeterminism(t *testing.T) {
	if _, err := Generate("netscape", nil, Options{}); err == nil {
		t.Error("unknown client accepted")
	}
	var nodes []Node
	for _, v := range variants() {
		nodes = append(nodes, v.node)
	}
	opt := Options{DNS: map[string]any{"enable": true, "nameserver": []any{"1.1.1.1"}, "fallback": []any{"8.8.8.8"}}}
	for _, c := range Clients {
		a := mustGenerate(t, c.ID, nodes, opt)
		b := mustGenerate(t, c.ID, nodes, opt)
		if !bytes.Equal(a.Body, b.Body) {
			t.Errorf("%s output is not deterministic", c.ID)
		}
	}
	// No nodes at all still yields a valid document.
	for _, id := range []string{"mihomo", "singbox", "surge", "loon", "quanx", "base64"} {
		out := mustGenerate(t, id, nil, Options{})
		if id == "mihomo" {
			expectFields(t, id, decodeYAML(t, out.Body), map[string]any{"proxy-groups.0.proxies": []string{"DIRECT"}, "proxy-groups.1": nil})
		}
	}
}
