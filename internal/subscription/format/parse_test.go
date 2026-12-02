package format

import (
	"encoding/base64"
	"strings"
	"testing"
)

func byName(nodes []Node) map[string]Node {
	m := map[string]Node{}
	for _, n := range nodes {
		m[n.Name] = n
	}
	return m
}

func TestParseSubscriptionURIList(t *testing.T) {
	var lines []string
	for _, key := range []string{"vless-reality-vision", "vmess-ws", "trojan-tls", "ss-2022", "hy2-obfs-hop", "tuic", "anytls"} {
		u, err := ToURI(variantByKey(t, key))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, u)
	}
	lines = append(lines, "", "REMARKS=Example provider", "STATUS=ok",
		"ss://"+b64url("aes-256-gcm:pw")+"@198.51.100.8:8388?plugin=obfs-local%3Bobfs%3Dhttp#obfs")
	plain := strings.Join(lines, "\r\n")
	encodings := map[string]string{
		"plain":          plain,
		"std padded":     base64.StdEncoding.EncodeToString([]byte(plain)),
		"std raw":        base64.RawStdEncoding.EncodeToString([]byte(plain)),
		"url padded":     base64.URLEncoding.EncodeToString([]byte(plain)),
		"url raw":        base64.RawURLEncoding.EncodeToString([]byte(plain)),
		"wrapped + BOM":  utf8BOM + wrap(base64.StdEncoding.EncodeToString([]byte(plain)), 76),
		"nested base64":  base64.StdEncoding.EncodeToString([]byte(base64.StdEncoding.EncodeToString([]byte(plain)))),
		"trailing space": plain + "\n\n  ",
	}
	for name, body := range encodings {
		t.Run(name, func(t *testing.T) {
			nodes, errs := ParseSubscription([]byte(body))
			if len(nodes) != 7 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "plugin") {
				t.Fatalf("nodes = %d, errs = %v", len(nodes), errs)
			}
			got := byName(nodes)
			for _, key := range []string{"vless-reality-vision", "vmess-ws", "trojan-tls", "ss-2022", "hy2-obfs-hop", "tuic", "anytls"} {
				want := variantByKey(t, key)
				if n, ok := got[want.Name]; !ok || keysOf(n.Spec) != keysOf(want.Spec) {
					t.Errorf("%s: got %+v", key, n.Spec)
				}
			}
		})
	}
}

func wrap(s string, width int) string {
	var b strings.Builder
	for len(s) > width {
		b.WriteString(s[:width] + "\n")
		s = s[width:]
	}
	b.WriteString(s)
	return b.String()
}

const clashSample = `# exported by a third-party panel
mixed-port: 7890
proxies:
  - {name: "🇭🇰 HK Reality", type: vless, server: 203.0.113.20, port: 443, uuid: 3f8c2a5e-9b1d-4c7a-8e2f-6d4b1a9c0e57,
     network: tcp, tls: true, udp: true, flow: xtls-rprx-vision, servername: www.example.com,
     reality-opts: {public-key: Zq4mT8vYxR2kLp9wNc3hB6sJdF1gU7eA0oIy5tKrVnM, short-id: "0123"}, client-fingerprint: chrome}
  - name: SG WS
    type: vmess
    server: sg.example.net
    port: 443
    uuid: b1d7e0a4-62c3-4f19-9a85-0c3e7d2f4b61
    alterId: 0
    cipher: auto
    tls: true
    servername: sg.example.net
    network: ws
    ws-opts:
      path: /ray
      headers: {Host: sg.example.net, User-Agent: Mozilla}
      max-early-data: 2048
      early-data-header-name: Sec-WebSocket-Protocol
  - name: Upgrade
    type: vless
    server: up.example.net
    port: 80
    uuid: 3f8c2a5e-9b1d-4c7a-8e2f-6d4b1a9c0e57
    network: ws
    ws-opts: {path: /up, v2ray-http-upgrade: true, headers: {Host: up.example.net}}
  - {name: STLS, type: ss, server: 198.51.100.22, port: 443, cipher: 2022-blake3-aes-128-gcm, password: "pY3x9L2mQ8vR4tZ6wN1kHg==",
     plugin: shadow-tls, plugin-opts: {host: www.example.org, password: outer, version: 3}, dialer-proxy: SG WS}
  - {name: Hy2, type: hysteria2, server: hy.example.net, port: 443, ports: "20000-30000", password: hpw,
     up: "30 Mbps", down: 1 Gbps, obfs: salamander, obfs-password: ob, sni: hy.example.net, skip-cert-verify: true}
  - {name: TUIC, type: tuic, server: tu.example.net, port: 443, uuid: b1d7e0a4-62c3-4f19-9a85-0c3e7d2f4b61, password: tpw,
     congestion-controller: bbr, udp-relay-mode: native, alpn: [h3], reduce-rtt: true}
  - {name: WARP, type: wireguard, server: 198.51.100.40, port: 2408, ip: 172.16.0.2, ipv6: "fd01::2",
     private-key: YNX0iMHk3mWfRp9vQ2c8LsT5bA7dE1gH4jK6nO0rS3U=, public-key: bPfJDTn8Hm3qL5rS7tV9wX1yZ3aC5eG7iK9mO1qS3uW=,
     reserved: [209, 98, 59], mtu: 1280, udp: true}
  - {name: Legacy SSR, type: ssr, server: 198.51.100.60, port: 443, cipher: rc4-md5, password: x, protocol: origin, obfs: plain}
  - {name: Old VMess, type: vmess, server: 198.51.100.61, port: 443, uuid: b1d7e0a4-62c3-4f19-9a85-0c3e7d2f4b61, alterId: 64, cipher: auto}
proxy-groups:
  - {name: Proxy, type: select, proxies: [HK Reality]}
`

func TestParseSubscriptionClashYAML(t *testing.T) {
	nodes, errs := ParseSubscription([]byte(clashSample))
	if len(nodes) != 7 || len(errs) != 2 {
		t.Fatalf("nodes = %d, errs = %v", len(nodes), errs)
	}
	if !strings.Contains(errs[0].Error(), `"ssr"`) || !strings.Contains(errs[1].Error(), "alterId") {
		t.Errorf("errs = %v", errs)
	}
	got := byName(nodes)
	hk := got["🇭🇰 HK Reality"].Spec
	if hk.TLS.Type != "reality" || hk.TLS.Reality.ShortID != "0123" || hk.TLS.SNI != "www.example.com" || hk.Flow != "xtls-rprx-vision" || !hk.UDP {
		t.Errorf("HK = %+v", hk)
	}
	sg := got["SG WS"].Spec
	if sg.Transport.Type != "ws" || sg.Transport.Host != "sg.example.net" || sg.Transport.Headers["User-Agent"] != "Mozilla" ||
		sg.Transport.MaxEarlyData != 2048 || sg.Security != "auto" || sg.UDP {
		t.Errorf("SG = %+v", sg)
	}
	if up := got["Upgrade"].Spec; up.Transport.Type != "httpupgrade" || up.Transport.Path != "/up" || up.TLS.Type != "none" {
		t.Errorf("Upgrade = %+v", up)
	}
	stls := got["STLS"]
	if stls.Spec.ShadowTLS == nil || stls.Spec.ShadowTLS.Handshake != "www.example.org" || stls.Dialer != "SG WS" {
		t.Errorf("STLS = %+v", stls)
	}
	if hy := got["Hy2"].Spec; hy.Ports != "20000-30000" || hy.UpMbps != 30 || hy.DownMbps != 1000 || hy.ObfsPassword != "ob" || !hy.TLS.AllowInsecure {
		t.Errorf("Hy2 = %+v", hy)
	}
	if tu := got["TUIC"].Spec; tu.CongestionControl != "bbr" || !tu.ZeroRTT || tu.TLS.ALPN[0] != "h3" {
		t.Errorf("TUIC = %+v", tu)
	}
	if w := got["WARP"].Spec.WireGuard; w == nil || len(w.Address) != 2 || len(w.Reserved) != 3 || w.Reserved[0] != 209 || w.MTU != 1280 {
		t.Errorf("WARP = %+v", got["WARP"].Spec)
	}
}

const singBoxSample = `{
  "log": {"level": "warn"},
  "outbounds": [
    {"type": "selector", "tag": "proxy", "outbounds": ["jp", "ss-stls"]},
    {"type": "vless", "tag": "jp", "server": "203.0.113.30", "server_port": 443, "uuid": "3f8c2a5e-9b1d-4c7a-8e2f-6d4b1a9c0e57",
     "flow": "xtls-rprx-vision", "tls": {"enabled": true, "server_name": "www.example.com", "utls": {"enabled": true, "fingerprint": "chrome"},
     "reality": {"enabled": true, "public_key": "Zq4mT8vYxR2kLp9wNc3hB6sJdF1gU7eA0oIy5tKrVnM", "short_id": "a1b2"}}},
    {"type": "trojan", "tag": "h2-node", "server": "h2.example.net", "server_port": 443, "password": "tp", "network": "tcp",
     "tls": {"enabled": true, "server_name": "h2.example.net"}, "transport": {"type": "http", "host": ["h2.example.net"], "path": "/h2"},
     "multiplex": {"enabled": true, "protocol": "h2mux", "max_connections": 4, "padding": true}, "detour": "jp"},
    {"type": "shadowsocks", "tag": "ss-stls", "method": "2022-blake3-aes-128-gcm", "password": "pY3x9L2mQ8vR4tZ6wN1kHg==", "detour": "stls-out"},
    {"type": "shadowtls", "tag": "stls-out", "server": "198.51.100.22", "server_port": 443, "version": 3, "password": "outer",
     "tls": {"enabled": true, "server_name": "www.example.org", "utls": {"enabled": true, "fingerprint": "chrome"}}},
    {"type": "hysteria2", "tag": "hy", "server": "hy.example.net", "server_ports": ["20000:30000"], "hop_interval": "45s",
     "password": "hpw", "up_mbps": 20, "obfs": {"type": "salamander", "password": "ob"}, "tls": {"enabled": true, "server_name": "hy.example.net"}},
    {"type": "shadowsocks", "tag": "plugin-node", "server": "198.51.100.9", "server_port": 8388, "method": "aes-128-gcm", "password": "x", "plugin": "obfs-local"},
    {"type": "direct", "tag": "direct"},
    {"type": "block", "tag": "block"}
  ],
  "endpoints": [
    {"type": "wireguard", "tag": "wg", "address": ["10.66.0.2/32"], "private_key": "YNX0iMHk3mWfRp9vQ2c8LsT5bA7dE1gH4jK6nO0rS3U=",
     "peers": [{"address": "198.51.100.40", "port": 51820, "public_key": "bPfJDTn8Hm3qL5rS7tV9wX1yZ3aC5eG7iK9mO1qS3uW=", "allowed_ips": ["0.0.0.0/0"], "reserved": [1, 2, 3]}]}
  ]
}`

func TestParseSubscriptionSingBoxJSON(t *testing.T) {
	nodes, errs := ParseSubscription([]byte(singBoxSample))
	if len(nodes) != 5 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "plugin") {
		t.Fatalf("nodes = %d, errs = %v", len(nodes), errs)
	}
	got := byName(nodes)
	if jp := got["jp"].Spec; jp.TLS.Type != "reality" || jp.TLS.Reality.ShortID != "a1b2" || jp.TLS.Fingerprint != "chrome" || !jp.UDP {
		t.Errorf("jp = %+v", jp)
	}
	h2 := got["h2-node"]
	if h2.Spec.Transport.Type != "h2" || h2.Spec.Transport.Host != "h2.example.net" || h2.Spec.UDP || h2.Dialer != "jp" ||
		h2.Spec.Mux == nil || h2.Spec.Mux.MaxConnections != 4 || !h2.Spec.Mux.Padding {
		t.Errorf("h2-node = %+v", h2)
	}
	ss := got["ss-stls"]
	if ss.Spec.ShadowTLS == nil || ss.Spec.ShadowTLS.Password != "outer" || ss.Spec.Server != "198.51.100.22" || ss.Spec.Port != 443 || ss.Dialer != "" {
		t.Errorf("ss-stls = %+v", ss)
	}
	if hy := got["hy"].Spec; hy.Ports != "20000-30000" || hy.Port != 20000 || hy.HopIntervalSec != 45 || hy.Obfs != "salamander" || hy.UpMbps != 20 {
		t.Errorf("hy = %+v", hy)
	}
	if wg := got["wg"].Spec; wg.Server != "198.51.100.40" || wg.Port != 51820 || wg.WireGuard.PeerPublicKey != wgPub || len(wg.WireGuard.Reserved) != 3 {
		t.Errorf("wg = %+v", wg)
	}
}

// Generated documents must parse back to the same endpoints.
func TestParseGeneratedDocuments(t *testing.T) {
	var nodes []Node
	for _, v := range variants() {
		nodes = append(nodes, v.node)
	}
	nodes[5].Dialer = "VMess WS" // Trojan dialed through VMess WS
	for _, id := range []string{"mihomo", "singbox", "base64", "uri"} {
		t.Run(id, func(t *testing.T) {
			c, _ := LookupClient(id)
			out := mustGenerate(t, id, nodes, Options{})
			parsed, errs := ParseSubscription(out.Body)
			if len(errs) != 0 {
				t.Fatalf("errs = %v", errs)
			}
			got := byName(parsed)
			if len(got) != len(nodes)-len(out.Filtered) {
				t.Fatalf("parsed %d nodes, generated %d", len(got), len(nodes)-len(out.Filtered))
			}
			for _, n := range nodes {
				p, ok := got[n.Name]
				if ok2, _ := c.Supports(n.Spec); !ok2 || n.Dialer != "" && c.Chain == "" {
					continue
				}
				if !ok {
					t.Errorf("%s missing after parse", n.Name)
					continue
				}
				want := keysOf(n.Spec)
				if id == "singbox" && n.Spec.Ports != "" {
					want.Port = 20000 // server_port conflicts with server_ports and is not emitted
				}
				if keysOf(p.Spec) != want {
					t.Errorf("%s:\n got  %+v\n want %+v", n.Name, keysOf(p.Spec), want)
				}
				if c.Chain != "" && p.Dialer != n.Dialer {
					t.Errorf("%s dialer = %q, want %q", n.Name, p.Dialer, n.Dialer)
				}
			}
		})
	}
}

func TestParseSubscriptionErrors(t *testing.T) {
	for _, body := range []string{"", "   \n", "this is not a subscription", "{not json", "proxies:\n  - [broken"} {
		nodes, errs := ParseSubscription([]byte(body))
		if len(nodes) != 0 || len(errs) == 0 {
			t.Errorf("%q: nodes = %v, errs = %v", body, nodes, errs)
		}
	}
}
