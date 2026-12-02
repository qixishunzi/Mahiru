package format

import (
	"strings"
	"testing"

	"mahiru/internal/model"
)

func TestDetect(t *testing.T) {
	cases := map[string]string{
		"clash.meta":                        "mihomo",
		"mihomo/1.19.2":                     "mihomo",
		"mihomo.party/v1.5.12 (clash.meta)": "mihomo",
		"ClashX Meta/v1.3.6 (com.metacubex.ClashX.meta)":     "mihomo",
		"ClashMetaForAndroid/2.11.2.Meta":                    "mihomo",
		"clash-verge/v2.0.3":                                 "clash-verge",
		"Clash Verge/1.3.8":                                  "clash-verge",
		"FlClash/v0.8.70 clash-verge Platform/android":       "clash-verge",
		"ClashforWindows/0.20.39":                            "clash",
		"ClashForAndroid/2.5.12":                             "clash",
		"Stash/2.4.6 Clash/1.9.0":                            "stash",
		"SFA/1.12.0 (Android 14; sing-box 1.12.0)":           "singbox",
		"SFI/1.12.1 (Build 1; sing-box 1.12.1; language zh)": "singbox",
		"SFM/1.11.4":      "singbox",
		"sing-box 1.12.0": "singbox",
		"Surge iOS/3050":  "surge",
		"Surge Mac/2735":  "surge",
		"Loon/812 CFNetwork/1568.100.1 Darwin/24.0.0":        "loon",
		"Quantumult%20X/1.4.9 (iPhone15,2; iOS 18.0)":        "quanx",
		"Quantumult X/1.5.0":                                 "quanx",
		"Shadowrocket/2103 CFNetwork/1568.100.1 Darwin/24.0": "shadowrocket",
		"v2rayN/7.4.1":   "v2rayn",
		"v2rayNG/1.9.16": "v2rayng",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)": "base64",
		"Balloon/1.0": "base64",
		"curl/8.5.0":  "base64",
		"":            "base64",
	}
	for ua, want := range cases {
		if got := Detect(ua); got != want {
			t.Errorf("Detect(%q) = %q, want %q", ua, got, want)
		}
		if _, ok := LookupClient(Detect(ua)); !ok {
			t.Errorf("Detect(%q) returned an unregistered client", ua)
		}
	}
}

func TestLookupClient(t *testing.T) {
	ids := []string{"mihomo", "clash-verge", "clash", "stash", "singbox", "surge", "loon", "quanx", "shadowrocket", "v2rayn", "v2rayng", "uri", "base64"}
	if len(Clients) != len(ids) {
		t.Fatalf("Clients has %d entries, want %d", len(Clients), len(ids))
	}
	for i, id := range ids {
		c, ok := LookupClient(id)
		if !ok || c.ID != id || Clients[i].ID != id {
			t.Errorf("LookupClient(%q) = %v, %v", id, c.ID, ok)
		}
	}
	for alias, want := range map[string]string{"Clash.Meta": "mihomo", "sing-box": "singbox", "quantumultx": "quanx", " QX ": "quanx"} {
		if c, ok := LookupClient(alias); !ok || c.ID != want {
			t.Errorf("LookupClient(%q) = %q, %v", alias, c.ID, ok)
		}
	}
	if _, ok := LookupClient("netscape"); ok {
		t.Error("unknown client resolved")
	}
	if a, _ := LookupClient("clash-verge"); a.Generator != genMihomo {
		t.Error("clash-verge must use the Mihomo generator")
	}
}

func TestFlag(t *testing.T) {
	for in, want := range map[string]string{"hk": "🇭🇰", "JP": "🇯🇵", " us ": "🇺🇸", "UK": "🇬🇧", "x": "", "12": "", "USA": "", "": ""} {
		if got := Flag(in); got != want {
			t.Errorf("Flag(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStableKey(t *testing.T) {
	base := variantByKey(t, "vless-ws-tls").Spec
	k := StableKey(base)
	if len(k) != 64 || strings.Trim(k, "0123456789abcdef") != "" {
		t.Fatalf("StableKey = %q, want 64 hex chars", k)
	}
	same := base
	same.Server = " CDN.Example.NET "
	same.TLS.SNI = "other.example.net" // not part of the identity
	same.Protocol = "VLESS"
	if StableKey(same) != k {
		t.Error("cosmetic differences changed the key")
	}
	for name, mutate := range map[string]func(*model.ProxySpec){
		"port":      func(s *model.ProxySpec) { s.Port++ },
		"uuid":      func(s *model.ProxySpec) { s.UUID = uuidB },
		"path":      func(s *model.ProxySpec) { s.Transport.Path = "/other" },
		"transport": func(s *model.ProxySpec) { s.Transport.Type = "httpupgrade" },
		"protocol":  func(s *model.ProxySpec) { s.Protocol = "vmess" },
	} {
		s := base
		mutate(&s)
		if StableKey(s) == k {
			t.Errorf("changing %s kept the key", name)
		}
	}
	// Field boundaries are unambiguous.
	a := model.ProxySpec{Protocol: "trojan", Server: "a", Port: 1, Password: "x|y"}
	b := model.ProxySpec{Protocol: "trojan", Server: "a", Port: 1, Password: "x", Username: "y"}
	if StableKey(a) == StableKey(b) {
		t.Error("separator collision")
	}
	if StableKey(model.ProxySpec{Protocol: "ss", Server: "h", Port: 1}) != StableKey(model.ProxySpec{Protocol: "shadowsocks", Server: "h", Port: 1}) {
		t.Error("protocol aliases must share a key")
	}
}

func TestSupportsEdgeCases(t *testing.T) {
	mihomo, _ := LookupClient("mihomo")
	singbox, _ := LookupClient("singbox")
	quanx, _ := LookupClient("quanx")
	stash, _ := LookupClient("stash")
	cases := []struct {
		name   string
		c      Client
		mutate func(*model.ProxySpec)
		key    string
		reason string
	}{
		{"trojan without TLS", mihomo, func(s *model.ProxySpec) { s.TLS.Type = "none" }, "trojan-tls", "without TLS"},
		{"vision over ws", mihomo, func(s *model.ProxySpec) { s.Flow = "xtls-rprx-vision" }, "vless-ws-tls", "RAW transport"},
		{"deprecated flow", mihomo, func(s *model.ProxySpec) { s.Flow = "xtls-rprx-direct" }, "vless-reality-vision", "flow xtls-rprx-direct"},
		{"stream cipher", singbox, func(s *model.ProxySpec) { s.Method = "rc4-md5" }, "ss-aead", "cipher rc4-md5"},
		{"reality over ws", singbox, func(s *model.ProxySpec) {
			s.TLS = variantByKey(t, "vless-reality-vision").Spec.TLS
		}, "vless-ws-tls", "REALITY over ws"},
		{"reality with trojan", singbox, func(s *model.ProxySpec) {
			s.TLS = variantByKey(t, "vless-reality-vision").Spec.TLS
		}, "trojan-tls", "REALITY with trojan"},
		{"reality without key", mihomo, func(s *model.ProxySpec) { s.TLS.Reality.PublicKey = "" }, "vless-reality-vision", "public key"},
		{"incomplete wireguard", mihomo, func(s *model.ProxySpec) { s.WireGuard.PeerPublicKey = "" }, "wireguard", "incomplete WireGuard"},
		{"wireguard psk on stash", stash, func(s *model.ProxySpec) { s.WireGuard.PresharedKey = psk32 }, "wireguard", "Stash"},
		{"missing uuid", mihomo, func(s *model.ProxySpec) { s.UUID = "" }, "vmess-ws", "missing UUID"},
		{"bad port", mihomo, func(s *model.ProxySpec) { s.Port = 70000 }, "ss-aead", "invalid server"},
		{"bad hopping range", mihomo, func(s *model.ProxySpec) { s.Ports = "30000-20000" }, "hy2-hop", "port hopping"},
		{"unknown obfs", singbox, func(s *model.ProxySpec) { s.Obfs = "gecko" }, "hy2-obfs-hop", "obfs gecko"},
		{"socks over tls", mihomo, func(s *model.ProxySpec) { s.TLS.Type = "tls" }, "socks", "SOCKS over TLS"},
		{"quanx comma password", quanx, func(s *model.ProxySpec) { s.Password = "a,b" }, "trojan-tls", "cannot be expressed"},
		{"quanx plain vless", quanx, func(s *model.ProxySpec) { s.Transport, s.TLS.Type = model.TransportSpec{}, "none" }, "vless-ws-tls", "VLESS without TLS"},
		{"quanx host != sni", quanx, func(s *model.ProxySpec) { s.Transport.Host = "front.example.net" }, "vless-ws-tls", "Host header"},
		{"shadowtls type without spec", singbox, func(s *model.ProxySpec) { s.TLS.Type = "shadowtls" }, "ss-aead", "ShadowTLS"},
		{"naive", singbox, func(s *model.ProxySpec) { s.Protocol = "naive" }, "http", "protocol naive"},
	}
	for _, tc := range cases {
		s := variantByKey(t, tc.key).Spec
		if s.TLS.Reality != nil {
			r := *s.TLS.Reality
			s.TLS.Reality = &r
		}
		if s.WireGuard != nil {
			w := *s.WireGuard
			s.WireGuard = &w
		}
		tc.mutate(&s)
		ok, reason := tc.c.Supports(s)
		if ok || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: Supports = %v, %q; want reason containing %q", tc.name, ok, reason, tc.reason)
		}
	}
	// Degradable features never filter.
	hy := variantByKey(t, "hy2-hop").Spec
	loon, _ := LookupClient("loon")
	if ok, reason := loon.Supports(hy); !ok {
		t.Errorf("port hopping must degrade for Loon, got %q", reason)
	}
	vm := variantByKey(t, "vmess-ws").Spec
	vm.Mux = &model.MuxSpec{Enabled: true, Protocol: "h2mux"}
	vm.TLS.ECH = true
	vm.TLS.Fingerprint = "chrome"
	clash, _ := LookupClient("clash")
	if ok, reason := clash.Supports(vm); !ok {
		t.Errorf("mux / ECH / fingerprint must degrade for Clash, got %q", reason)
	}
}

// Values that look like other YAML types must stay strings.
func TestYAMLStringTyping(t *testing.T) {
	n := variantByKey(t, "vless-reality-vision")
	n.Name = "true"
	n.Spec.TLS.Reality.ShortID = "0123"
	n.Spec.UUID = "1e10"
	pw := variantByKey(t, "trojan-tls")
	pw.Name = "null"
	pw.Spec.Password = "00123"
	out := mustGenerate(t, "mihomo", []Node{n, pw}, Options{})
	doc := decodeYAML(t, out.Body)
	for path, want := range map[string]string{"proxies.0.name": "true", "proxies.0.reality-opts.short-id": "0123",
		"proxies.0.uuid": "1e10", "proxies.1.name": "null", "proxies.1.password": "00123"} {
		if got, ok := dig(doc, path).(string); !ok || got != want {
			t.Errorf("%s = %#v, want string %q", path, dig(doc, path), want)
		}
	}
}

func TestOutputHasNoEmptyValues(t *testing.T) {
	var nodes []Node
	for _, v := range variants() {
		n := v.node
		n.Spec.Transport.Headers = map[string]string{"X-Empty": ""}
		n.Spec.TLS.ALPN = append(n.Spec.TLS.ALPN, "")
		nodes = append(nodes, n)
	}
	opt := Options{Groups: []Group{{Name: "G", Type: "url-test", Proxies: []string{"VMess WS", "Trojan"}, Icon: ""}},
		DNS: map[string]any{"enable": true, "nameserver": []any{"1.1.1.1"}}}
	for _, id := range []string{"mihomo", "stash", "clash"} {
		noEmptyStrings(t, id, "", decodeYAML(t, mustGenerate(t, id, nodes, opt).Body))
	}
	noEmptyStrings(t, "singbox", "", decodeJSON(t, mustGenerate(t, "singbox", nodes, opt).Body))
}
