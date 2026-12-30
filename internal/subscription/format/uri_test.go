package format

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"mahiru/internal/model"
)

// uriRoundTripNodes only use fields that share links can carry; ParseURI
// defaults (UDP on except for HTTP, explicit TLS types) are spelled out.
func uriRoundTripNodes() []Node {
	reality := model.SecuritySpec{Type: "reality", SNI: "www.example.com", Fingerprint: "chrome",
		Reality: &model.RealitySpec{PublicKey: realityPBK, ShortID: "a1b2c3d4", SpiderX: "/"}}
	tlsSpec := func(sni string, alpn ...string) model.SecuritySpec {
		return model.SecuritySpec{Type: "tls", SNI: sni, ALPN: alpn}
	}
	return []Node{
		{Name: "🇯🇵 Tokyo Reality", Spec: model.ProxySpec{Protocol: "vless", Server: "203.0.113.10", Port: 443, UUID: uuidA,
			Flow: "xtls-rprx-vision", TLS: reality, UDP: true}},
		{Name: "VLESS WS ED", Spec: model.ProxySpec{Protocol: "vless", Server: "cdn.example.net", Port: 2053, UUID: uuidA,
			Transport: model.TransportSpec{Type: "ws", Path: "/vl", Host: "cdn.example.net", MaxEarlyData: 2048, EarlyDataHeader: "Sec-WebSocket-Protocol"},
			TLS:       model.SecuritySpec{Type: "tls", SNI: "cdn.example.net", ALPN: []string{"h2", "http/1.1"}, Fingerprint: "firefox", AllowInsecure: true},
			UDP:       true}},
		{Name: "VLESS gRPC", Spec: model.ProxySpec{Protocol: "vless", Server: "grpc.example.net", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "grpc", ServiceName: "svc"}, TLS: tlsSpec("grpc.example.net"), UDP: true}},
		{Name: "VLESS XHTTP", Spec: model.ProxySpec{Protocol: "vless", Server: "203.0.113.11", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "xhttp", Path: "/xh", Host: "x.example.net", Mode: "packet-up"}, TLS: reality, UDP: true}},
		{Name: "VLESS XHTTP advanced", Spec: model.ProxySpec{Protocol: "vless", Server: "cdn.example.net", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "xhttp", Path: "/xa", Host: "cdn.example.net", Mode: "auto", XPaddingBytes: "200-800",
				ScMaxEachPostBytes: "500000", NoGRPCHeader: true, ExtraHeaders: []string{"X-A: 1", "X-B: two"},
				XmuxMaxConnections: "3", XmuxMaxRequests: "600-900", DownloadAddress: "203.0.113.30", DownloadPort: 8443},
			TLS: tlsSpec("cdn.example.net"), UDP: true}},
		{Name: "VLESS H2", Spec: model.ProxySpec{Protocol: "vless", Server: "h2.example.net", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "h2", Path: "/h2", Host: "h2.example.net"}, TLS: tlsSpec("h2.example.net"), UDP: true}},
		{Name: "VLESS HTTPUpgrade", Spec: model.ProxySpec{Protocol: "vless", Server: "hu.example.net", Port: 80, UUID: uuidA,
			Transport: model.TransportSpec{Type: "httpupgrade", Path: "/up", Host: "hu.example.net"}, TLS: model.SecuritySpec{Type: "none"}, UDP: true}},
		{Name: "VMess WS", Spec: model.ProxySpec{Protocol: "vmess", Server: "vm.example.net", Port: 8443, UUID: uuidB, Security: "auto",
			Transport: model.TransportSpec{Type: "ws", Path: "/vm", Host: "vm.example.net"},
			TLS:       model.SecuritySpec{Type: "tls", SNI: "vm.example.net", ALPN: []string{"http/1.1"}, Fingerprint: "chrome"}, UDP: true}},
		{Name: "VMess TCP-HTTP", Spec: model.ProxySpec{Protocol: "vmess", Server: "198.51.100.50", Port: 80, UUID: uuidB, Security: "aes-128-gcm",
			Transport: model.TransportSpec{Type: "http", Path: "/", Host: "obfs.example.net"}, TLS: model.SecuritySpec{Type: "none"}, UDP: true}},
		{Name: "VMess gRPC", Spec: model.ProxySpec{Protocol: "vmess", Server: "vg.example.net", Port: 443, UUID: uuidB, Security: "auto",
			Transport: model.TransportSpec{Type: "grpc", ServiceName: "vm-grpc"}, TLS: tlsSpec("vg.example.net"), UDP: true}},
		{Name: "Trojan", Spec: model.ProxySpec{Protocol: "trojan", Server: "tj.example.net", Port: 443, Password: "p@ss/w:rd?#&+=",
			TLS: tlsSpec("tj.example.net", "h2", "http/1.1"), UDP: true}},
		{Name: "Trojan WS", Spec: model.ProxySpec{Protocol: "trojan", Server: "tw.example.net", Port: 443, Password: "tw-Pass",
			Transport: model.TransportSpec{Type: "ws", Path: "/tw", Host: "tw.example.net"}, TLS: tlsSpec("tw.example.net"), UDP: true}},
		{Name: "SS AEAD", Spec: model.ProxySpec{Protocol: "shadowsocks", Server: "198.51.100.20", Port: 8388, Method: "aes-256-gcm",
			Password: "p@ss:w/rd+=?#", UDP: true}},
		{Name: "SS 2022 EIH", Spec: model.ProxySpec{Protocol: "shadowsocks", Server: "2001:db8::20", Port: 8388, Method: "2022-blake3-aes-256-gcm",
			Password: psk32 + ":" + psk32, UDP: true}},
		{Name: "Hy2", Spec: model.ProxySpec{Protocol: "hysteria2", Server: "hy.example.net", Port: 443, Ports: "20000-30000,40000-41000",
			Password: "hy:pa/ss", Obfs: "salamander", ObfsPassword: obfsPass,
			TLS: model.SecuritySpec{Type: "tls", SNI: "hy.example.net", ALPN: []string{"h3"}, AllowInsecure: true}, UDP: true}},
		{Name: "TUIC", Spec: model.ProxySpec{Protocol: "tuic", Server: "tu.example.net", Port: 443, UUID: uuidB, Password: "tu:pass",
			CongestionControl: "bbr", UDPRelayMode: "quic", ZeroRTT: true, TLS: tlsSpec("tu.example.net", "h3"), UDP: true}},
		{Name: "AnyTLS", Spec: model.ProxySpec{Protocol: "anytls", Server: "at.example.net", Port: 8443, Password: "any-Pass",
			TLS: model.SecuritySpec{Type: "tls", SNI: "at.example.net", Fingerprint: "chrome"}, UDP: true}},
		{Name: "SOCKS", Spec: model.ProxySpec{Protocol: "socks", Server: "198.51.100.30", Port: 1080, Username: "alice", Password: "s3cr:et", UDP: true}},
		{Name: "SOCKS open", Spec: model.ProxySpec{Protocol: "socks", Server: "198.51.100.31", Port: 1080, UDP: true}},
		{Name: "HTTP", Spec: model.ProxySpec{Protocol: "http", Server: "198.51.100.32", Port: 3128, Username: "bob", Password: "h77p"}},
	}
}

func TestURIRoundTrip(t *testing.T) {
	for _, n := range uriRoundTripNodes() {
		u, err := ToURI(n)
		if err != nil {
			t.Errorf("%s: ToURI: %v", n.Name, err)
			continue
		}
		got, err := ParseURI(u)
		if err != nil {
			t.Errorf("%s: ParseURI(%q): %v", n.Name, u, err)
			continue
		}
		if !reflect.DeepEqual(got, n) {
			t.Errorf("%s: round trip mismatch\n uri  %s\n got  %+v\n want %+v", n.Name, u, got.Spec, n.Spec)
		}
	}
}

func TestSOCKS5ShareLinks(t *testing.T) {
	for _, s := range []model.ProxySpec{
		{Protocol: "socks", Server: "198.51.100.5", Port: 1080, Username: "alice", Password: "a:b@c/+#?%"},
		{Protocol: "socks", Server: "2001:db8::5", Port: 1080, Username: "a:b@c", Password: "密 码"},
		{Protocol: "socks", Server: "proxy.example.org", Port: 1080},
	} {
		link, err := ToURI(Node{Name: "HK #1", Spec: s})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(link)
		if err != nil || u.Scheme != "socks5" || u.Hostname() != s.Server || u.Port() != "1080" || u.Fragment != "HK #1" {
			t.Fatal("invalid SOCKS5 proxy address")
		}
		pass, hasPassword := u.User.Password()
		if u.User.Username() != s.Username || pass != s.Password || hasPassword != (s.Username != "") {
			t.Fatal("proxy URL credentials did not round trip")
		}
		parsed, err := ParseURI(link)
		if err != nil || parsed.Spec.Username != s.Username || parsed.Spec.Password != s.Password || parsed.Spec.Protocol != "socks" {
			t.Fatal("failed to reimport SOCKS5 URL")
		}
	}
}

func TestToURIEncodings(t *testing.T) {
	aead, _ := ToURI(variantByKey(t, "ss-aead"))
	user := strings.TrimPrefix(aead[:strings.IndexByte(aead, '@')], "ss://")
	if raw, err := base64.RawURLEncoding.DecodeString(user); err != nil || string(raw) != "aes-256-gcm:aead-Pass_3Qw" {
		t.Errorf("AEAD userinfo must be unpadded base64url: %q", aead)
	}
	ss2022, _ := ToURI(variantByKey(t, "ss-2022"))
	if !strings.HasPrefix(ss2022, "ss://2022-blake3-aes-128-gcm:"+pctEncode(psk16a)+"%3A") {
		t.Errorf("2022 userinfo must be percent-encoded: %q", ss2022)
	}
	vm, _ := ToURI(variantByKey(t, "vmess-ws"))
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(vm, "vmess://"))
	var share map[string]any
	if err != nil || json.Unmarshal(raw, &share) != nil {
		t.Fatalf("vmess link is not base64 JSON: %q", vm)
	}
	expectFields(t, "vmess", share, map[string]any{"v": "2", "port": "8443", "aid": "0", "scy": "auto", "net": "ws",
		"tls": "tls", "path": "/vm", "host": "vm.example.net", "ps": "VMess WS"})
	if hy, _ := ToURI(variantByKey(t, "hy2-obfs-hop")); !strings.HasPrefix(hy, "hysteria2://"+hy2Pass+"@hy.example.net:443/?") ||
		!strings.Contains(hy, "mport=20000-30000") {
		t.Errorf("hysteria2 link = %q", hy)
	}
	for _, key := range []string{"wireguard", "ss-shadowtls"} {
		if _, err := ToURI(variantByKey(t, key)); err == nil {
			t.Errorf("%s must not have a share link", key)
		}
	}
	https := variantByKey(t, "http")
	https.Spec.TLS.Type = "tls"
	naive := Node{Name: "naive", Spec: model.ProxySpec{Protocol: "naive", Server: "n.example.net", Port: 443, Username: "u", Password: "p"}}
	for _, n := range []Node{https, naive} {
		if _, err := ToURI(n); err == nil {
			t.Errorf("%s must not have a share link", n.Spec.Protocol)
		}
	}
}

func b64(s string) string    { return base64.StdEncoding.EncodeToString([]byte(s)) }
func b64url(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestParseURISamples(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"🇸🇬 SG ws","add":"sg.example.net","port":443,"id":"` + uuidB + `","aid":0,"scy":"",` +
		`"net":"ws","type":"none","host":"sg-cdn.example.net","path":"/ray?ed=2048","tls":"tls","sni":"sg-cdn.example.net","alpn":"","fp":"safari"}`
	cases := []struct {
		name, uri string
		check     func(t *testing.T, n Node)
	}{
		{"vless reality", "vless://" + uuidA + "@198.51.100.7:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.example.org&fp=chrome&pbk=" +
			realityPBK + "&sid=0123abcd&type=tcp&headerType=none#%F0%9F%87%AF%F0%9F%87%B5%20Tokyo%2001", func(t *testing.T, n Node) {
			expectFields(t, "vless", map[string]any{"name": n.Name, "sec": n.Spec.TLS.Type, "pbk": n.Spec.TLS.Reality.PublicKey,
				"sid": n.Spec.TLS.Reality.ShortID, "tr": n.Spec.Transport.TransportType(), "flow": n.Spec.Flow},
				map[string]any{"name": "🇯🇵 Tokyo 01", "sec": "reality", "pbk": realityPBK, "sid": "0123abcd", "tr": "raw", "flow": "xtls-rprx-vision"})
		}},
		{"vmess json with numeric fields", "vmess://" + b64(vmessJSON), func(t *testing.T, n Node) {
			s := n.Spec
			if n.Name != "🇸🇬 SG ws" || s.Port != 443 || s.Transport.Path != "/ray" || s.Transport.MaxEarlyData != 2048 ||
				s.Transport.Host != "sg-cdn.example.net" || s.TLS.Type != "tls" || s.TLS.Fingerprint != "safari" || s.TLS.ALPN != nil {
				t.Errorf("vmess = %+v", n)
			}
		}},
		{"vmess shadowrocket legacy", "vmess://" + b64url("auto:"+uuidB+"@hk.example.net:443") +
			"?remarks=HK%20Legacy&obfs=websocket&obfsParam=hk-cdn.example.net&path=/ws&tls=1&peer=hk-cdn.example.net", func(t *testing.T, n Node) {
			s := n.Spec
			if n.Name != "HK Legacy" || s.UUID != uuidB || s.Transport.Type != "ws" || s.Transport.Host != "hk-cdn.example.net" ||
				s.Transport.Path != "/ws" || s.TLS.Type != "tls" || s.TLS.SNI != "hk-cdn.example.net" || s.Security != "auto" {
				t.Errorf("vmess legacy = %+v", n)
			}
		}},
		{"trojan grpc with peer", "trojan://tj%40pass@tj.example.net:443?peer=edge.example.net&allowInsecure=1&type=grpc&serviceName=tj-svc#TJ", func(t *testing.T, n Node) {
			s := n.Spec
			if s.Password != "tj@pass" || s.TLS.Type != "tls" || s.TLS.SNI != "edge.example.net" || !s.TLS.AllowInsecure ||
				s.Transport.Type != "grpc" || s.Transport.ServiceName != "tj-svc" {
				t.Errorf("trojan = %+v", n)
			}
		}},
		{"ss sip002 padded std base64", "ss://" + b64("chacha20-ietf-poly1305:pa+ss/word") + "@198.51.100.8:8388/?#SS%20one", func(t *testing.T, n Node) {
			if n.Name != "SS one" || n.Spec.Method != "chacha20-ietf-poly1305" || n.Spec.Password != "pa+ss/word" || n.Spec.Port != 8388 {
				t.Errorf("ss = %+v", n)
			}
		}},
		{"ss legacy whole-body base64", "ss://" + b64("aes-128-gcm:legacy-pw@198.51.100.9:8443") + "#Old", func(t *testing.T, n Node) {
			if n.Name != "Old" || n.Spec.Server != "198.51.100.9" || n.Spec.Port != 8443 || n.Spec.Password != "legacy-pw" {
				t.Errorf("ss legacy = %+v", n)
			}
		}},
		{"ss 2022 ipv6", "ss://2022-blake3-aes-128-gcm:" + pctEncode(psk16a) + "@[2001:db8::7]:8388#v6", func(t *testing.T, n Node) {
			if n.Spec.Server != "2001:db8::7" || n.Spec.Password != psk16a || n.Spec.Method != "2022-blake3-aes-128-gcm" {
				t.Errorf("ss 2022 = %+v", n)
			}
		}},
		{"ss shadow-tls plugin", "ss://" + b64url("aes-128-gcm:inner") + "@198.51.100.10:443?plugin=shadow-tls%3Bhost%3Dwww.example.org%3Bpassword%3Douter%3Bversion%3D3#STLS", func(t *testing.T, n Node) {
			if n.Spec.ShadowTLS == nil || n.Spec.ShadowTLS.Password != "outer" || n.Spec.ShadowTLS.Handshake != "www.example.org" {
				t.Errorf("ss shadow-tls = %+v", n)
			}
		}},
		{"hy2 short scheme user:pass", "hy2://user:pa%24s@hy.example.net:8443?insecure=1&obfs=salamander&obfs-password=ob&sni=real.example.net#hy", func(t *testing.T, n Node) {
			s := n.Spec
			if s.Protocol != "hysteria2" || s.Password != "user:pa$s" || s.Port != 8443 || !s.TLS.AllowInsecure || s.Obfs != "salamander" ||
				s.ObfsPassword != "ob" || s.TLS.SNI != "real.example.net" {
				t.Errorf("hy2 = %+v", n)
			}
		}},
		{"hysteria2 multi-port authority", "hysteria2://pw@hy.example.net:443,20000-30000/?sni=hy.example.net", func(t *testing.T, n Node) {
			if n.Spec.Port != 443 || n.Spec.Ports != "20000-30000" {
				t.Errorf("hy2 ports = %d %q", n.Spec.Port, n.Spec.Ports)
			}
		}},
		{"hysteria2 range only", "hysteria2://pw@hy.example.net:20000-30000?upmbps=30&downmbps=100%20Mbps", func(t *testing.T, n Node) {
			if n.Spec.Port != 20000 || n.Spec.Ports != "20000-30000" || n.Spec.UpMbps != 30 || n.Spec.DownMbps != 100 {
				t.Errorf("hy2 = %+v", n.Spec)
			}
		}},
		{"tuic", "tuic://" + uuidB + ":tu%3Apw@tu.example.net:443?congestion_control=cubic&udp_relay_mode=native&alpn=h3&allow_insecure=1#t", func(t *testing.T, n Node) {
			s := n.Spec
			if s.UUID != uuidB || s.Password != "tu:pw" || s.CongestionControl != "cubic" || !s.TLS.AllowInsecure || s.TLS.ALPN[0] != "h3" {
				t.Errorf("tuic = %+v", n)
			}
		}},
		{"anytls default port", "anytls://letmein@at.example.net/?sni=real.example.net&insecure=0", func(t *testing.T, n Node) {
			if n.Spec.Port != 443 || n.Spec.Password != "letmein" || n.Spec.TLS.SNI != "real.example.net" || n.Spec.TLS.AllowInsecure {
				t.Errorf("anytls = %+v", n)
			}
		}},
		{"socks5 plain userinfo", "socks5://carol:pw%3A1@198.51.100.11:1080#S5", func(t *testing.T, n Node) {
			if n.Spec.Protocol != "socks" || n.Spec.Username != "carol" || n.Spec.Password != "pw:1" {
				t.Errorf("socks = %+v", n)
			}
		}},
		{"socks shadowrocket whole base64", "socks://" + b64("dave:pw@198.51.100.12:1081") + "#SR", func(t *testing.T, n Node) {
			if n.Spec.Server != "198.51.100.12" || n.Spec.Port != 1081 || n.Spec.Username != "dave" || n.Name != "SR" {
				t.Errorf("socks = %+v", n)
			}
		}},
		{"https proxy", "https://erin:pw@proxy.example.net:8443#H", func(t *testing.T, n Node) {
			if n.Spec.Protocol != "http" || n.Spec.TLS.Type != "tls" || n.Spec.Username != "erin" || n.Spec.UDP {
				t.Errorf("https = %+v", n)
			}
		}},
		{"wireguard", "wireguard://" + pctEncode(wgPriv) + "@198.51.100.40:51820?publickey=" + pctEncode(wgPub) +
			"&address=10.66.0.2%2F32,fd00:66::2%2F128&reserved=1,2,3&mtu=1280#WG", func(t *testing.T, n Node) {
			w := n.Spec.WireGuard
			if w == nil || w.PrivateKey != wgPriv || w.PeerPublicKey != wgPub || len(w.Address) != 2 || !reflect.DeepEqual(w.Reserved, []int{1, 2, 3}) || w.MTU != 1280 {
				t.Errorf("wireguard = %+v", n)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := ParseURI(c.uri)
			if err != nil {
				t.Fatalf("ParseURI(%q): %v", c.uri, err)
			}
			c.check(t, n)
		})
	}
}

func TestParseURIErrors(t *testing.T) {
	const secret = "TopSecret99"
	cases := []struct{ uri, want string }{
		{"ss://" + b64url("aes-256-gcm:"+secret) + "@198.51.100.8:8388?plugin=obfs-local%3Bobfs%3Dhttp#x", "plugin"},
		{"vless://" + uuidA + "@198.51.100.7:443?encryption=mlkem768x25519plus.native.0rtt." + secret + "&security=tls", "encryption"},
		{"vmess://" + b64(`{"v":"2","add":"a.example.net","port":"443","id":"`+uuidA+`","aid":"64","net":"tcp"}`), "alterId"},
		{"vless://" + uuidA + "@198.51.100.7:443?security=reality&sni=x", "pbk"},
		{"vless://" + uuidA + "@198.51.100.7:443?type=kcp", "transport"},
		{"tuic://" + secret + "@tu.example.net:443", "v5"},
		{"https://example.com/sub?token=" + secret, "web URL"},
		{"ssr://" + b64("whatever"), "unsupported scheme"},
		{"trojan://" + secret + "@tj.example.net", "port"},
		{"not a link", "not a URI"},
	}
	for _, c := range cases {
		_, err := ParseURI(c.uri)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ParseURI(%q) err = %v, want %q", c.uri, err, c.want)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks credentials: %v", err)
		}
	}
}
