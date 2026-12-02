package format

import (
	"encoding/base64"
	"strings"
	"testing"
)

// filterMatrix lists, per variant, the clients that must filter the node and a
// substring of the expected reason (docs/PROTOCOLS.md). "URI" stands for
// every URI-list client. Every other client must emit the node.
var filterMatrix = map[string]map[string]string{
	"vless-reality-vision": {"clash": "protocol vless", "surge": "protocol vless", "quanx": "REALITY is not supported"},
	"vless-ws-tls":         {"clash": "protocol vless", "surge": "protocol vless"},
	"vless-grpc":           {"clash": "protocol vless", "surge": "protocol vless", "loon": "transport grpc", "quanx": "transport grpc"},
	"vless-xhttp": {"clash": "protocol vless", "stash": "XHTTP",
		"singbox": "XHTTP", "surge": "protocol vless", "loon": "XHTTP", "quanx": "XHTTP"},
	"vmess-ws":   {},
	"trojan-tls": {},
	"ss-aead":    {},
	"ss-2022":    {"clash": "Shadowsocks 2022", "quanx": "Shadowsocks 2022"},
	"ss-shadowtls": {"clash": "ShadowTLS", "stash": "ShadowTLS", "loon": "ShadowTLS", "quanx": "ShadowTLS",
		"URI": "ShadowTLS"},
	"hy2-obfs-hop": {"clash": "protocol hysteria2", "stash": "obfs", "surge": "obfs", "loon": "obfs", "quanx": "protocol hysteria2"},
	"hy2-hop":      {"clash": "protocol hysteria2", "quanx": "protocol hysteria2"},
	"tuic":         {"clash": "protocol tuic", "loon": "protocol tuic", "quanx": "protocol tuic"},
	"anytls": {"clash": "protocol anytls", "stash": "protocol anytls", "surge": "protocol anytls",
		"loon": "protocol anytls", "quanx": "protocol anytls"},
	"socks": {},
	"http":  {},
	"wireguard": {"clash": "protocol wireguard", "surge": "protocol wireguard", "loon": "protocol wireguard",
		"quanx": "protocol wireguard", "URI": "protocol wireguard"},
}

func expectedFilter(variantKey string, c Client) (string, bool) {
	m, ok := filterMatrix[variantKey]
	if !ok {
		return "", false
	}
	if r, ok := m[c.ID]; ok {
		return r, true
	}
	if c.Generator == genURI {
		if r, ok := m["URI"]; ok {
			return r, true
		}
	}
	return "", false
}

func outputText(t *testing.T, c Client, out *Output) string {
	t.Helper()
	if c.Format != "base64" {
		return string(out.Body)
	}
	raw, err := base64.StdEncoding.DecodeString(string(out.Body))
	if err != nil {
		t.Fatalf("%s: body is not base64: %v", c.ID, err)
	}
	return string(raw)
}

func TestGenerateProtocolMatrix(t *testing.T) {
	for _, v := range variants() {
		if _, ok := filterMatrix[v.key]; !ok {
			t.Fatalf("variant %s has no matrix entry", v.key)
		}
		for _, c := range Clients {
			v, c := v, c
			t.Run(v.key+"/"+c.ID, func(t *testing.T) {
				out := mustGenerate(t, c.ID, []Node{v.node}, Options{})
				text := outputText(t, c, out)
				if reason, filtered := expectedFilter(v.key, c); filtered {
					if len(out.Filtered) != 1 || out.Filtered[0].Node != v.node.Name || !strings.Contains(out.Filtered[0].Reason, reason) {
						t.Fatalf("want filtered with reason containing %q, got %+v", reason, out.Filtered)
					}
					if strings.Contains(text, v.node.Spec.Server) {
						t.Fatalf("filtered node leaked into output:\n%s", text)
					}
					return
				}
				if len(out.Filtered) != 0 {
					t.Fatalf("unexpected filtering: %+v", out.Filtered)
				}
				switch c.Format {
				case "yaml":
					checkYAMLProxy(t, c, v, out.Body)
				case "json":
					checkSingBoxOutbound(t, v, out.Body)
				case "conf":
					checkConfLine(t, c, v, text)
				default:
					checkURIOutput(t, v, text)
				}
			})
		}
	}
}

func checkYAMLProxy(t *testing.T, c Client, v variant, body []byte) {
	t.Helper()
	doc := decodeYAML(t, body)
	noEmptyStrings(t, c.ID, "", doc)
	p := findNamed(doc["proxies"], "name", v.node.Name)
	if p == nil {
		t.Fatalf("proxy %q missing:\n%s", v.node.Name, body)
	}
	s := v.node.Spec
	typ := map[string]string{"shadowsocks": "ss", "socks": "socks5"}[s.Protocol]
	if typ == "" {
		typ = s.Protocol
	}
	meta := c.Generator == genMihomo
	want := map[string]any{"type": typ, "server": s.Server, "port": s.Port}
	switch v.key {
	case "vless-reality-vision":
		want["uuid"], want["flow"], want["tls"] = uuidA, "xtls-rprx-vision", true
		want["servername"], want["reality-opts.public-key"], want["reality-opts.short-id"] = "www.example.com", realityPBK, "a1b2c3d4"
		if meta {
			want["client-fingerprint"] = "chrome"
		} else {
			want["client-fingerprint"] = nil
		}
	case "vless-xhttp": // mihomo only
		want["uuid"], want["network"], want["xhttp-opts.path"], want["xhttp-opts.mode"] = uuidA, "xhttp", "/xh", "auto"
		want["reality-opts.public-key"], want["reality-opts.support-x25519mlkem768"] = realityPBK, true
	case "vless-ws-tls":
		want["network"], want["ws-opts.path"], want["ws-opts.headers.Host"] = "ws", "/vl-ws", "cdn.example.net"
		want["servername"], want["alpn"], want["tls"] = "cdn.example.net", []string{"http/1.1"}, true
	case "vless-grpc":
		want["network"], want["grpc-opts.grpc-service-name"], want["servername"] = "grpc", "vl-grpc", "grpc.example.net"
	case "vmess-ws":
		want["uuid"], want["cipher"], want["alterId"], want["tls"] = uuidB, "auto", 0, true
		want["network"], want["ws-opts.path"], want["ws-opts.headers.Host"] = "ws", "/vm", "vm.example.net"
	case "trojan-tls":
		want["password"], want["sni"], want["alpn"], want["udp"] = "tj-Pass_7Lm2", "tj.example.net", []string{"h2", "http/1.1"}, true
	case "ss-aead":
		want["cipher"], want["password"], want["udp"] = "aes-256-gcm", "aead-Pass_3Qw", true
	case "ss-2022":
		want["cipher"], want["password"] = "2022-blake3-aes-128-gcm", psk16a+":"+psk16b
	case "ss-shadowtls":
		want["password"], want["plugin"], want["plugin-opts.version"] = "stls-Inner_5Rt", "shadow-tls", 3
		want["plugin-opts.host"], want["plugin-opts.password"] = "www.example.org", "stls-Outer_8Yu"
		want["udp-over-tcp"], want["udp-over-tcp-version"] = true, 2
	case "hy2-obfs-hop":
		want["password"], want["ports"], want["hop-interval"] = hy2Pass, "20000-30000", 30
		want["obfs"], want["obfs-password"], want["up"], want["down"] = "salamander", obfsPass, "50 Mbps", "200 Mbps"
		want["sni"], want["alpn"] = "hy.example.net", []string{"h3"}
	case "hy2-hop":
		want["password"], want["sni"] = hy2Pass, "hy.example.net"
		if meta {
			want["ports"] = "20000-30000"
		} else { // Stash: no verified port hopping, credential also as "auth"
			want["ports"], want["auth"] = nil, hy2Pass
		}
	case "tuic":
		want["uuid"], want["password"], want["congestion-controller"] = uuidB, "tuic-Pass_2Ws", "bbr"
		want["udp-relay-mode"], want["reduce-rtt"], want["alpn"] = "native", true, []string{"h3"}
		if c.Generator == genStash {
			want["version"] = 5
		}
	case "anytls":
		want["password"], want["sni"], want["client-fingerprint"], want["udp"] = "any-Pass_6Hj", "at.example.net", "chrome", true
	case "socks":
		want["username"], want["password"], want["udp"] = "alice", "socks-Pass_1Zx", true
	case "http":
		want["username"], want["password"], want["tls"] = "bob", "http-Pass_4Cv", nil
	case "wireguard":
		want["private-key"], want["public-key"], want["ip"], want["ipv6"] = wgPriv, wgPub, "10.66.0.2", "fd00:66::2"
		want["mtu"], want["udp"] = 1420, true
	default:
		t.Fatalf("no YAML expectations for %s", v.key)
	}
	expectFields(t, c.ID, p, want)
	sel := findNamed(doc["proxy-groups"], "name", defaultGroupSel)
	if sel == nil || !strings.Contains(strings.Join(anyStrings(sel["proxies"]), "|"), v.node.Name) {
		t.Fatalf("default select group does not reference the node:\n%s", body)
	}
	if rules := anyStrings(doc["rules"]); len(rules) != 1 || rules[0] != "MATCH,"+defaultGroupSel {
		t.Fatalf("default rules = %v", rules)
	}
}

func checkSingBoxOutbound(t *testing.T, v variant, body []byte) {
	t.Helper()
	doc := decodeJSON(t, body)
	noEmptyStrings(t, "singbox", "", doc)
	s := v.node.Spec
	list := doc["outbounds"]
	if v.key == "wireguard" {
		list = doc["endpoints"]
	}
	o := findNamed(list, "tag", v.node.Name)
	if o == nil {
		t.Fatalf("outbound %q missing:\n%s", v.node.Name, body)
	}
	want := map[string]any{"type": s.Protocol}
	switch v.key {
	case "vless-reality-vision":
		want["server"], want["server_port"], want["uuid"], want["flow"] = s.Server, s.Port, uuidA, "xtls-rprx-vision"
		want["tls.enabled"], want["tls.server_name"], want["tls.utls.fingerprint"] = true, "www.example.com", "chrome"
		want["tls.reality.enabled"], want["tls.reality.public_key"], want["tls.reality.short_id"] = true, realityPBK, "a1b2c3d4"
		want["multiplex"] = nil
	case "vless-ws-tls":
		want["transport.type"], want["transport.path"], want["transport.headers.Host"] = "ws", "/vl-ws", "cdn.example.net"
		want["tls.alpn"], want["tls.server_name"] = []string{"http/1.1"}, "cdn.example.net"
	case "vless-grpc":
		want["transport.type"], want["transport.service_name"] = "grpc", "vl-grpc"
	case "vmess-ws":
		want["uuid"], want["security"], want["transport.type"], want["tls.server_name"] = uuidB, "auto", "ws", "vm.example.net"
	case "trojan-tls":
		want["password"], want["tls.server_name"], want["tls.alpn"] = "tj-Pass_7Lm2", "tj.example.net", []string{"h2", "http/1.1"}
	case "ss-aead":
		want["server"], want["method"], want["password"], want["network"] = s.Server, "aes-256-gcm", "aead-Pass_3Qw", nil
	case "ss-2022":
		want["method"], want["password"] = "2022-blake3-aes-128-gcm", psk16a+":"+psk16b
	case "ss-shadowtls":
		helper := v.node.Name + " (ShadowTLS)"
		want["server"], want["detour"], want["udp_over_tcp.enabled"], want["udp_over_tcp.version"] = nil, helper, true, 2
		st := findNamed(doc["outbounds"], "tag", helper)
		if st == nil {
			t.Fatalf("shadowtls helper outbound missing:\n%s", body)
		}
		expectFields(t, "shadowtls", st, map[string]any{"type": "shadowtls", "server": s.Server, "server_port": s.Port,
			"version": 3, "password": "stls-Outer_8Yu", "tls.server_name": "www.example.org", "tls.utls.fingerprint": "chrome"})
	case "hy2-obfs-hop":
		want["server_ports"], want["server_port"], want["hop_interval"] = []string{"20000:30000"}, nil, "30s"
		want["obfs.type"], want["obfs.password"], want["up_mbps"], want["down_mbps"] = "salamander", obfsPass, 50, 200
		want["password"], want["tls.server_name"], want["tls.utls"] = hy2Pass, "hy.example.net", nil
	case "hy2-hop":
		want["server_ports"], want["password"] = []string{"20000:30000"}, hy2Pass
	case "tuic":
		want["uuid"], want["password"], want["congestion_control"] = uuidB, "tuic-Pass_2Ws", "bbr"
		want["udp_relay_mode"], want["zero_rtt_handshake"], want["tls.alpn"] = "native", true, []string{"h3"}
	case "anytls":
		want["password"], want["tls.utls.fingerprint"], want["tls.server_name"] = "any-Pass_6Hj", "chrome", "at.example.net"
	case "socks":
		want["version"], want["username"], want["password"] = "5", "alice", "socks-Pass_1Zx"
	case "http":
		want["username"], want["password"], want["tls"] = "bob", "http-Pass_4Cv", nil
	case "wireguard":
		want["private_key"], want["address.0"], want["address.1"], want["mtu"] = wgPriv, "10.66.0.2/32", "fd00:66::2/128", 1420
		want["peers.0.address"], want["peers.0.port"], want["peers.0.public_key"] = s.Server, s.Port, wgPub
		want["peers.0.allowed_ips"] = []string{"0.0.0.0/0", "::/0"}
	default:
		t.Fatalf("no sing-box expectations for %s", v.key)
	}
	expectFields(t, "singbox", o, want)
	expectFields(t, "singbox", doc, map[string]any{"route.final": defaultGroupSel, "inbounds.0.type": "mixed",
		"inbounds.0.listen": "127.0.0.1", "inbounds.0.listen_port": 2080, "route.default_domain_resolver": "local"})
	if findNamed(doc["outbounds"], "type", "block") != nil {
		t.Fatal("legacy block outbound emitted")
	}
}

// confExpect holds the substrings each emitted proxy line must contain.
var confExpect = map[string]map[string][]string{
	genSurge: {
		"vmess-ws": {"VMess WS = vmess, vm.example.net, 8443", "username=" + uuidB, "ws=true", "ws-path=/vm",
			"ws-headers=Host:vm.example.net", "tls=true", "sni=vm.example.net", "vmess-aead=true"},
		"trojan-tls":   {"Trojan = trojan, tj.example.net, 443", "password=tj-Pass_7Lm2", "sni=tj.example.net"},
		"ss-aead":      {"SS AEAD = ss, 198.51.100.20, 8388", "encrypt-method=aes-256-gcm", "password=aead-Pass_3Qw", "udp-relay=true"},
		"ss-2022":      {"encrypt-method=2022-blake3-aes-128-gcm", `password="` + psk16a + ":" + psk16b + `"`},
		"ss-shadowtls": {"SS ShadowTLS = ss, 198.51.100.22, 443", "shadow-tls-password=stls-Outer_8Yu", "shadow-tls-sni=www.example.org", "shadow-tls-version=3"},
		"hy2-hop": {"Hy2 = hysteria2, hy.example.net, 443", "password=" + hy2Pass, `port-hopping="20000-30000"`,
			"port-hopping-interval=30", "download-bandwidth=200", "sni=hy.example.net"},
		"tuic":  {"TUIC = tuic-v5, tu.example.net, 443", "password=tuic-Pass_2Ws", "uuid=" + uuidB, "alpn=h3"},
		"socks": {"SOCKS = socks5, 198.51.100.30, 1080, alice, socks-Pass_1Zx", "udp-relay=true"},
		"http":  {"HTTP = http, 198.51.100.31, 3128, bob, http-Pass_4Cv"},
	},
	genLoon: {
		"vless-reality-vision": {`VLESS Reality = VLESS,203.0.113.10,443,"` + uuidA + `"`, "transport=tcp", "flow=xtls-rprx-vision",
			`public-key="` + realityPBK + `"`, "short-id=a1b2c3d4", "over-tls=true", "sni=www.example.com", "udp=true"},
		"vless-ws-tls": {"transport=ws", "path=/vl-ws", "host=cdn.example.net", "over-tls=true", "sni=cdn.example.net"},
		"vmess-ws":     {`VMess WS = vmess,vm.example.net,8443,auto,"` + uuidB + `"`, "transport=ws", "path=/vm", "alterId=0", "over-tls=true"},
		"trojan-tls":   {`Trojan = trojan,tj.example.net,443,"tj-Pass_7Lm2"`, "sni=tj.example.net"},
		"ss-aead":      {`SS AEAD = Shadowsocks,198.51.100.20,8388,aes-256-gcm,"aead-Pass_3Qw"`, "udp=true"},
		"ss-2022":      {`SS 2022 = Shadowsocks,198.51.100.21,9000,2022-blake3-aes-128-gcm,"` + psk16a + ":" + psk16b + `"`},
		"hy2-hop":      {`Hy2 = Hysteria2,hy.example.net,443,"` + hy2Pass + `"`, "sni=hy.example.net", "udp=true"},
		"socks":        {`SOCKS = socks5,198.51.100.30,1080,alice,"socks-Pass_1Zx"`},
		"http":         {`HTTP = http,198.51.100.31,3128,bob,"http-Pass_4Cv"`},
	},
	genQuanX: {
		"vless-ws-tls": {"vless=cdn.example.net:443", "method=none", "password=" + uuidA, "obfs=wss",
			"obfs-host=cdn.example.net", "obfs-uri=/vl-ws", "tls-verification=true"},
		"vmess-ws":   {"vmess=vm.example.net:8443", "method=chacha20-ietf-poly1305", "password=" + uuidB, "obfs=wss", "obfs-uri=/vm", "aead=true"},
		"trojan-tls": {"trojan=tj.example.net:443", "password=tj-Pass_7Lm2", "over-tls=true", "tls-host=tj.example.net"},
		"ss-aead":    {"shadowsocks=198.51.100.20:8388", "method=aes-256-gcm", "password=aead-Pass_3Qw", "udp-relay=true"},
		"socks":      {"socks5=198.51.100.30:1080", "username=alice", "password=socks-Pass_1Zx"},
		"http":       {"http=198.51.100.31:3128", "username=bob", "password=http-Pass_4Cv"},
	},
}

func checkConfLine(t *testing.T, c Client, v variant, text string) {
	t.Helper()
	var line string
	for _, l := range strings.Split(text, "\n") {
		if c.Generator == genQuanX && strings.HasSuffix(l, ", tag="+v.node.Name) ||
			c.Generator != genQuanX && strings.HasPrefix(l, v.node.Name+" = ") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("proxy line for %q missing:\n%s", v.node.Name, text)
	}
	wants, ok := confExpect[c.Generator][v.key]
	if !ok {
		t.Fatalf("no %s expectations for %s (line %q)", c.Generator, v.key, line)
	}
	for _, w := range wants {
		if !strings.Contains(line, w) {
			t.Errorf("line %q lacks %q", line, w)
		}
	}
	if c.Generator == genLoon && strings.Contains(line, "port-hopping") {
		t.Errorf("Loon line carries unverified port hopping: %q", line)
	}
	sections := map[string][]string{
		genSurge: {"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "FINAL," + defaultGroupSel},
		genLoon:  {"[General]", "[Proxy]", "[Proxy Group]", "[Rule]", "FINAL," + defaultGroupSel},
		genQuanX: {"[general]", "[policy]", "[server_local]", "[filter_local]", "final, " + defaultGroupSel, "static=" + defaultGroupSel},
	}[c.Generator]
	for _, s := range sections {
		if !strings.Contains(text, s) {
			t.Errorf("%s output lacks %q:\n%s", c.ID, s, text)
		}
	}
}

func checkURIOutput(t *testing.T, v variant, text string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one URI, got %q", text)
	}
	n, err := ParseURI(lines[0])
	if err != nil {
		t.Fatalf("ParseURI(%q): %v", lines[0], err)
	}
	if n.Name != v.node.Name {
		t.Errorf("name = %q, want %q", n.Name, v.node.Name)
	}
	if got, want := keysOf(n.Spec), keysOf(v.node.Spec); got != want {
		t.Errorf("URI lost fields:\n got %+v\nwant %+v", got, want)
	}
}
