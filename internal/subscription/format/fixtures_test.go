package format

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
)

// Fixture values are invented for tests (documentation address ranges and
// example.* domains); they do not identify real servers.
const (
	uuidA      = "3f8c2a5e-9b1d-4c7a-8e2f-6d4b1a9c0e57"
	uuidB      = "b1d7e0a4-62c3-4f19-9a85-0c3e7d2f4b61"
	realityPBK = "Zq4mT8vYxR2kLp9wNc3hB6sJdF1gU7eA0oIy5tKrVnM"
	psk16a     = "pY3x9L2mQ8vR4tZ6wN1kHg=="
	psk16b     = "Jc7Vn2Xq5Rb8Tz1Lm4Kw0A=="
	psk32      = "k3J9xV2pL7qR1sT8uW4yZ6aB0cD5eF3gH9iJ2kL4mN0="
	wgPriv     = "YNX0iMHk3mWfRp9vQ2c8LsT5bA7dE1gH4jK6nO0rS3U="
	wgPub      = "bPfJDTn8Hm3qL5rS7tV9wX1yZ3aC5eG7iK9mO1qS3uW="
	hy2Pass    = "h2-Secret_9xPq"
	obfsPass   = "salt-Obfs_4Kd"
)

type variant struct {
	key  string
	node Node
}

func variants() []variant {
	return []variant{
		{"vless-reality-vision", Node{Name: "VLESS Reality", Spec: model.ProxySpec{
			Protocol: "vless", Server: "203.0.113.10", Port: 443, UUID: uuidA, Flow: "xtls-rprx-vision",
			TLS: model.SecuritySpec{Type: "reality", SNI: "www.example.com", Fingerprint: "chrome",
				Reality: &model.RealitySpec{PublicKey: realityPBK, ShortID: "a1b2c3d4"}},
			UDP: true}}},
		{"vless-ws-tls", Node{Name: "VLESS WS", Spec: model.ProxySpec{
			Protocol: "vless", Server: "cdn.example.net", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "ws", Path: "/vl-ws", Host: "cdn.example.net"},
			TLS:       model.SecuritySpec{Type: "tls", SNI: "cdn.example.net", ALPN: []string{"http/1.1"}, Fingerprint: "chrome"},
			UDP:       true}}},
		{"vless-grpc", Node{Name: "VLESS gRPC", Spec: model.ProxySpec{
			Protocol: "vless", Server: "grpc.example.net", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "grpc", ServiceName: "vl-grpc"},
			TLS:       model.SecuritySpec{Type: "tls", SNI: "grpc.example.net"},
			UDP:       true}}},
		{"vless-xhttp", Node{Name: "VLESS XHTTP", Spec: model.ProxySpec{
			Protocol: "vless", Server: "203.0.113.11", Port: 443, UUID: uuidA,
			Transport: model.TransportSpec{Type: "xhttp", Path: "/xh", Mode: "auto"},
			TLS: model.SecuritySpec{Type: "reality", SNI: "www.example.com", Fingerprint: "chrome",
				Reality: &model.RealitySpec{PublicKey: realityPBK, ShortID: "a1b2c3d4"}},
			UDP: true}}},
		{"vmess-ws", Node{Name: "VMess WS", Spec: model.ProxySpec{
			Protocol: "vmess", Server: "vm.example.net", Port: 8443, UUID: uuidB, Security: "auto",
			Transport: model.TransportSpec{Type: "ws", Path: "/vm", Host: "vm.example.net"},
			TLS:       model.SecuritySpec{Type: "tls", SNI: "vm.example.net"},
			UDP:       true}}},
		{"trojan-tls", Node{Name: "Trojan", Spec: model.ProxySpec{
			Protocol: "trojan", Server: "tj.example.net", Port: 443, Password: "tj-Pass_7Lm2",
			TLS: model.SecuritySpec{Type: "tls", SNI: "tj.example.net", ALPN: []string{"h2", "http/1.1"}},
			UDP: true}}},
		{"ss-aead", Node{Name: "SS AEAD", Spec: model.ProxySpec{
			Protocol: "shadowsocks", Server: "198.51.100.20", Port: 8388, Method: "aes-256-gcm", Password: "aead-Pass_3Qw", UDP: true}}},
		{"ss-2022", Node{Name: "SS 2022", Spec: model.ProxySpec{
			Protocol: "shadowsocks", Server: "198.51.100.21", Port: 9000, Method: "2022-blake3-aes-128-gcm",
			Password: psk16a + ":" + psk16b, UDP: true}}},
		{"ss-shadowtls", Node{Name: "SS ShadowTLS", Spec: model.ProxySpec{
			Protocol: "shadowsocks", Server: "198.51.100.22", Port: 443, Method: "aes-128-gcm", Password: "stls-Inner_5Rt",
			ShadowTLS: &model.ShadowTLSSpec{Password: "stls-Outer_8Yu", Handshake: "www.example.org"}, UDP: true}}},
		{"hy2-obfs-hop", Node{Name: "Hy2 Obfs", Spec: model.ProxySpec{
			Protocol: "hysteria2", Server: "hy.example.net", Port: 443, Ports: "20000-30000", HopIntervalSec: 30,
			Password: hy2Pass, Obfs: "salamander", ObfsPassword: obfsPass, UpMbps: 50, DownMbps: 200,
			TLS: model.SecuritySpec{Type: "tls", SNI: "hy.example.net", ALPN: []string{"h3"}}, UDP: true}}},
		{"hy2-hop", Node{Name: "Hy2", Spec: model.ProxySpec{
			Protocol: "hysteria2", Server: "hy.example.net", Port: 443, Ports: "20000-30000", HopIntervalSec: 30,
			Password: hy2Pass, DownMbps: 200,
			TLS: model.SecuritySpec{Type: "tls", SNI: "hy.example.net"}, UDP: true}}},
		{"tuic", Node{Name: "TUIC", Spec: model.ProxySpec{
			Protocol: "tuic", Server: "tu.example.net", Port: 443, UUID: uuidB, Password: "tuic-Pass_2Ws",
			CongestionControl: "bbr", UDPRelayMode: "native", ZeroRTT: true,
			TLS: model.SecuritySpec{Type: "tls", SNI: "tu.example.net", ALPN: []string{"h3"}}, UDP: true}}},
		{"anytls", Node{Name: "AnyTLS", Spec: model.ProxySpec{
			Protocol: "anytls", Server: "at.example.net", Port: 443, Password: "any-Pass_6Hj",
			TLS: model.SecuritySpec{Type: "tls", SNI: "at.example.net", Fingerprint: "chrome"}, UDP: true}}},
		{"socks", Node{Name: "SOCKS", Spec: model.ProxySpec{
			Protocol: "socks", Server: "198.51.100.30", Port: 1080, Username: "alice", Password: "socks-Pass_1Zx", UDP: true}}},
		{"http", Node{Name: "HTTP", Spec: model.ProxySpec{
			Protocol: "http", Server: "198.51.100.31", Port: 3128, Username: "bob", Password: "http-Pass_4Cv"}}},
		{"wireguard", Node{Name: "WireGuard", Spec: model.ProxySpec{
			Protocol: "wireguard", Server: "198.51.100.40", Port: 51820,
			WireGuard: &model.WireGuardSpec{PrivateKey: wgPriv, PeerPublicKey: wgPub,
				Address: []string{"10.66.0.2/32", "fd00:66::2/128"}, MTU: 1420},
			UDP: true}}},
	}
}

func variantByKey(t *testing.T, key string) Node {
	t.Helper()
	for _, v := range variants() {
		if v.key == key {
			return v.node
		}
	}
	t.Fatalf("unknown variant %s", key)
	return Node{}
}

// keyFields are the attributes every format must preserve.
type keyFields struct {
	Proto, Server                          string
	Port                                   int
	UUID, Password, Method, Username, Flow string
	Transport, Path, Host, Service         string
	Security, SNI, PBK, SID                string
	Obfs, ObfsPassword, Ports              string
	CC, STLS                               string
}

func keysOf(s model.ProxySpec) keyFields {
	k := keyFields{
		Proto: normProto(s.Protocol), Server: s.Server, Port: s.Port, UUID: s.UUID, Password: s.Password,
		Method: s.Method, Username: s.Username, Flow: s.Flow,
		Transport: s.Transport.TransportType(), Path: s.Transport.Path, Host: s.Transport.Host, Service: s.Transport.ServiceName,
		Security: securityOf(s), SNI: sniOf(s), Obfs: s.Obfs, ObfsPassword: s.ObfsPassword, Ports: s.Ports,
		CC: s.CongestionControl,
	}
	if s.TLS.Reality != nil {
		k.PBK, k.SID = s.TLS.Reality.PublicKey, shortIDOf(s)
	}
	if s.ShadowTLS != nil {
		k.STLS = s.ShadowTLS.Password + "@" + stlsSNI(s)
	}
	return k
}

// dig walks decoded YAML / JSON by a dotted path (list indexes allowed).
func dig(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	return v
}

// expectFields compares dotted paths with fmt.Sprint normalisation (YAML
// ints and JSON float64 compare equal).
func expectFields(t *testing.T, ctx string, obj any, want map[string]any) {
	t.Helper()
	for path, w := range want {
		got := dig(obj, path)
		if w == nil {
			if got != nil {
				t.Errorf("%s: %s = %v, want absent", ctx, path, got)
			}
			continue
		}
		if fmt.Sprint(got) != fmt.Sprint(w) {
			t.Errorf("%s: %s = %v, want %v", ctx, path, got, w)
		}
	}
}

func decodeYAML(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, body)
	}
	return doc
}

func decodeJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, body)
	}
	return doc
}

// findNamed returns the element of list whose key field equals name.
func findNamed(list any, key, name string) map[string]any {
	items, _ := list.([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m[key] == name {
			return m
		}
	}
	return nil
}

// noEmptyStrings fails when a decoded document holds "" anywhere.
func noEmptyStrings(t *testing.T, ctx, path string, v any) {
	t.Helper()
	switch x := v.(type) {
	case string:
		if x == "" {
			t.Errorf("%s: empty string at %s", ctx, path)
		}
	case map[string]any:
		for k, e := range x {
			noEmptyStrings(t, ctx, path+"."+k, e)
		}
	case []any:
		for i, e := range x {
			noEmptyStrings(t, ctx, fmt.Sprintf("%s[%d]", path, i), e)
		}
	}
}

func mustGenerate(t *testing.T, client string, nodes []Node, opt Options) *Output {
	t.Helper()
	out, err := Generate(client, nodes, opt)
	if err != nil {
		t.Fatalf("Generate(%s): %v", client, err)
	}
	return out
}
