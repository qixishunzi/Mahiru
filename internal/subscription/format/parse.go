package format

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
)

var reClashProxies = regexp.MustCompile(`(?m)^proxies\s*:`)

// utf8BOM is the UTF-8 byte order mark some providers prepend.
const utf8BOM = "\xef\xbb\xbf"

// ParseSubscription auto-detects and parses a third-party subscription:
// base64 (std / url, padded or not) URI lists, plain URI lists, Clash /
// Mihomo YAML (proxies:) and sing-box JSON (outbounds / endpoints). Entries
// that cannot be represented are reported in the error slice.
func ParseSubscription(body []byte) ([]Node, []error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(body), utf8BOM))
	// Up to two base64 layers are unwrapped (some providers double-encode).
	for depth := 0; depth < 3 && text != ""; depth++ {
		switch {
		case strings.HasPrefix(text, "{"):
			return parseSingBoxJSON([]byte(text))
		case reClashProxies.MatchString(text):
			return parseClashYAML([]byte(text))
		case strings.Contains(text, "://"):
			return parseURIList(text)
		}
		raw, err := decodeB64(text)
		if err != nil || !utf8.Valid(raw) {
			break
		}
		text = strings.TrimSpace(strings.TrimPrefix(string(raw), utf8BOM))
	}
	if text == "" {
		return nil, []error{errors.New("empty subscription")}
	}
	return nil, []error{errors.New("unrecognised subscription format")}
}

func parseURIList(text string) ([]Node, []error) {
	var (
		nodes []Node
		errs  []error
	)
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, "://") {
			continue // blank lines and STATUS= / REMARKS= style annotations
		}
		n, err := ParseURI(line)
		if err != nil {
			errs = append(errs, fmt.Errorf("line %d: %w", i+1, err))
			continue
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("no proxies found"))
	}
	return nodes, errs
}

// ---------------------------------------------------------------------------
// Generic accessors for decoded YAML / JSON maps
// ---------------------------------------------------------------------------

func gstr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case int:
			return strconv.Itoa(v)
		case int64:
			return strconv.FormatInt(v, 10)
		case uint64:
			return strconv.FormatUint(v, 10)
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
	}
	return ""
}

func gint(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case int:
			return v
		case int64:
			return int(v)
		case uint64:
			return int(v)
		case float64:
			if v == math.Trunc(v) {
				return int(v)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return 0
}

func gbool(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		switch v := m[k].(type) {
		case bool:
			return v
		case string:
			return v == "true" || v == "1"
		case int:
			return v != 0
		case float64:
			return v != 0
		}
	}
	return false
}

func gmap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case map[string]any:
		return v
	case map[any]any:
		out := map[string]any{}
		for k, val := range v {
			out[fmt.Sprint(k)] = val
		}
		return out
	}
	return nil
}

func glist(m map[string]any, key string) []string {
	switch v := m[key].(type) {
	case string:
		return splitList(v)
	case []any:
		var out []string
		for _, e := range v {
			if s := gstr(map[string]any{"v": e}, "v"); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func first(list []string) string {
	if len(list) > 0 {
		return list[0]
	}
	return ""
}

// gReserved accepts [1,2,3] or a base64 string.
func gReserved(m map[string]any, key string) ([]int, error) {
	switch v := m[key].(type) {
	case nil:
		return nil, nil
	case string:
		if v == "" {
			return nil, nil
		}
		if strings.Contains(v, ",") {
			var out []int
			for _, p := range splitList(v) {
				n, err := strconv.Atoi(p)
				if err != nil || n < 0 || n > 255 {
					return nil, errors.New("invalid reserved bytes")
				}
				out = append(out, n)
			}
			return out, nil
		}
		raw, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, errors.New("invalid reserved bytes")
		}
		out := make([]int, len(raw))
		for i, b := range raw {
			out[i] = int(b)
		}
		return out, nil
	case []any:
		var out []int
		for _, e := range v {
			n := gint(map[string]any{"v": e}, "v")
			if n < 0 || n > 255 {
				return nil, errors.New("invalid reserved bytes")
			}
			out = append(out, n)
		}
		return out, nil
	}
	return nil, errors.New("invalid reserved bytes")
}

func gHeaders(h map[string]any) (host string, other map[string]string) {
	for k, v := range h {
		val := gstr(map[string]any{"v": v}, "v")
		if list := glist(map[string]any{"v": v}, "v"); len(list) > 0 {
			val = list[0]
		}
		if strings.EqualFold(k, "host") {
			host = val
			continue
		}
		if val != "" {
			if other == nil {
				other = map[string]string{}
			}
			other[k] = val
		}
	}
	return host, other
}

// ---------------------------------------------------------------------------
// Clash / Mihomo YAML
// ---------------------------------------------------------------------------

func parseClashYAML(data []byte) ([]Node, []error) {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, []error{fmt.Errorf("invalid Clash YAML: %w", err)}
	}
	var (
		nodes []Node
		errs  []error
	)
	for i, p := range doc.Proxies {
		n, err := clashToNode(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("proxy %d (%s): %w", i+1, gstr(p, "name"), err))
			continue
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("no proxies found"))
	}
	return nodes, errs
}

func clashTLSIn(s *model.ProxySpec, m map[string]any, enabled bool) {
	switch ro := gmap(m, "reality-opts"); {
	case ro != nil:
		s.TLS.Type = "reality"
		s.TLS.Reality = &model.RealitySpec{PublicKey: gstr(ro, "public-key"), ShortID: gstr(ro, "short-id")}
	case enabled:
		s.TLS.Type = "tls"
	default:
		s.TLS.Type = "none"
		return
	}
	s.TLS.SNI = gstr(m, "servername", "sni")
	s.TLS.ALPN = glist(m, "alpn")
	s.TLS.AllowInsecure = gbool(m, "skip-cert-verify")
	s.TLS.Fingerprint = gstr(m, "client-fingerprint")
	s.TLS.ECH = gbool(gmap(m, "ech-opts"), "enable")
}

func clashNetIn(s *model.ProxySpec, m map[string]any) error {
	t := &s.Transport
	switch nw := strings.ToLower(gstr(m, "network")); nw {
	case "", "tcp":
	case "ws":
		o := gmap(m, "ws-opts")
		t.Type, t.Path = "ws", gstr(o, "path")
		if t.Path == "" {
			t.Path = gstr(m, "ws-path") // legacy Clash
		}
		t.Host, t.Headers = gHeaders(gmap(o, "headers"))
		if t.Host == "" {
			t.Host, _ = gHeaders(gmap(m, "ws-headers"))
		}
		t.MaxEarlyData, t.EarlyDataHeader = gint(o, "max-early-data"), gstr(o, "early-data-header-name")
		if gbool(o, "v2ray-http-upgrade") {
			t.Type, t.MaxEarlyData, t.EarlyDataHeader = "httpupgrade", 0, ""
		}
	case "grpc":
		t.Type, t.ServiceName = "grpc", gstr(gmap(m, "grpc-opts"), "grpc-service-name")
	case "h2":
		o := gmap(m, "h2-opts")
		t.Type, t.Host, t.Path = "h2", first(glist(o, "host")), gstr(o, "path")
	case "http":
		o := gmap(m, "http-opts")
		t.Type, t.Path = "http", first(glist(o, "path"))
		t.Host = first(glist(gmap(o, "headers"), "Host"))
	case "xhttp":
		o := gmap(m, "xhttp-opts")
		t.Type, t.Path, t.Host, t.Mode = "xhttp", gstr(o, "path"), gstr(o, "host"), gstr(o, "mode")
	default:
		return fmt.Errorf("network %q is not supported", nw)
	}
	return nil
}

func clashToNode(m map[string]any) (Node, error) {
	n := Node{Name: gstr(m, "name"), Dialer: gstr(m, "dialer-proxy")}
	s := model.ProxySpec{Server: gstr(m, "server"), Port: gint(m, "port"), UDP: gbool(m, "udp")}
	if s.Server == "" || !validPort(s.Port) {
		return Node{}, errors.New("invalid server address or port")
	}
	switch typ := strings.ToLower(gstr(m, "type")); typ {
	case "vless", "vmess", "trojan":
		s.Protocol = typ
		switch typ {
		case "vless":
			s.UUID, s.Flow = gstr(m, "uuid"), gstr(m, "flow")
			if enc := gstr(m, "encryption"); enc != "" && enc != "none" {
				return Node{}, errors.New("VLESS encryption is not supported")
			}
		case "vmess":
			if gint(m, "alterId", "alter-id") > 0 {
				return Node{}, errors.New("VMess alterId > 0 (non-AEAD) is not supported")
			}
			s.UUID, s.Security = gstr(m, "uuid"), strings.ToLower(gstr(m, "cipher"))
		case "trojan":
			s.Password = gstr(m, "password")
		}
		clashTLSIn(&s, m, typ == "trojan" || gbool(m, "tls"))
		if err := clashNetIn(&s, m); err != nil {
			return Node{}, err
		}
	case "ss":
		s.Protocol, s.Method, s.Password = "shadowsocks", strings.ToLower(gstr(m, "cipher")), gstr(m, "password")
		switch plugin := gstr(m, "plugin"); plugin {
		case "":
		case "shadow-tls":
			o := gmap(m, "plugin-opts")
			if v := gint(o, "version"); v != 0 && v != 3 {
				return Node{}, errors.New("only ShadowTLS v3 is supported")
			}
			s.ShadowTLS = &model.ShadowTLSSpec{Password: gstr(o, "password"), Handshake: gstr(o, "host")}
			s.TLS.Fingerprint = gstr(m, "client-fingerprint")
		default:
			return Node{}, fmt.Errorf("shadowsocks plugin %q is not supported", plugin)
		}
	case "hysteria2":
		s.Protocol, s.Password, s.UDP = "hysteria2", gstr(m, "password", "auth"), true
		s.Ports, s.HopIntervalSec = gstr(m, "ports"), gint(m, "hop-interval")
		if obfs := gstr(m, "obfs"); obfs != "" {
			s.Obfs, s.ObfsPassword = strings.ToLower(obfs), gstr(m, "obfs-password")
		}
		s.UpMbps, s.DownMbps = leadingInt(gstr(m, "up", "up-speed")), leadingInt(gstr(m, "down", "down-speed"))
		s.TLS = model.SecuritySpec{Type: "tls", SNI: gstr(m, "sni"), ALPN: glist(m, "alpn"), AllowInsecure: gbool(m, "skip-cert-verify")}
	case "tuic":
		if gstr(m, "token") != "" {
			return Node{}, errors.New("TUIC v4 is not supported")
		}
		s.Protocol, s.UUID, s.Password, s.UDP = "tuic", gstr(m, "uuid"), gstr(m, "password"), true
		s.CongestionControl, s.UDPRelayMode = gstr(m, "congestion-controller"), gstr(m, "udp-relay-mode")
		s.ZeroRTT = gbool(m, "reduce-rtt")
		s.TLS = model.SecuritySpec{Type: "tls", SNI: gstr(m, "sni"), ALPN: glist(m, "alpn"), AllowInsecure: gbool(m, "skip-cert-verify")}
	case "anytls":
		s.Protocol, s.Password = "anytls", gstr(m, "password")
		clashTLSIn(&s, m, true)
	case "wireguard":
		w, server, port, err := clashWireGuard(m)
		if err != nil {
			return Node{}, err
		}
		s.Protocol, s.WireGuard, s.UDP = "wireguard", w, true
		if server != "" {
			s.Server, s.Port = server, port
		}
	case "socks5", "http":
		s.Protocol = normProto(typ)
		s.Username, s.Password = gstr(m, "username"), gstr(m, "password")
		if gbool(m, "tls") {
			s.TLS = model.SecuritySpec{Type: "tls", SNI: gstr(m, "sni"), AllowInsecure: gbool(m, "skip-cert-verify")}
		}
	default:
		return Node{}, fmt.Errorf("proxy type %q is not supported", typ)
	}
	if mux := gmap(m, "smux"); gbool(mux, "enabled") {
		s.Mux = &model.MuxSpec{Enabled: true, Protocol: gstr(mux, "protocol"), MaxConnections: gint(mux, "max-connections"),
			MaxStreams: gint(mux, "max-streams"), Padding: gbool(mux, "padding")}
	}
	n.Spec = s
	return n, nil
}

func clashWireGuard(m map[string]any) (*model.WireGuardSpec, string, int, error) {
	w := &model.WireGuardSpec{PrivateKey: gstr(m, "private-key"), PeerPublicKey: gstr(m, "public-key"),
		PresharedKey: gstr(m, "pre-shared-key", "preshared-key"), MTU: gint(m, "mtu"), AllowedIPs: glist(m, "allowed-ips")}
	for _, k := range []string{"ip", "ipv6"} {
		if a := gstr(m, k); a != "" {
			w.Address = append(w.Address, a)
		}
	}
	var err error
	if w.Reserved, err = gReserved(m, "reserved"); err != nil {
		return nil, "", 0, err
	}
	server, port := "", 0
	if peers, ok := m["peers"].([]any); ok && len(peers) > 0 {
		if p, ok := peers[0].(map[string]any); ok {
			server, port = gstr(p, "server"), gint(p, "port")
			if v := gstr(p, "public-key"); v != "" {
				w.PeerPublicKey = v
			}
			if v := gstr(p, "pre-shared-key"); v != "" {
				w.PresharedKey = v
			}
			if v := glist(p, "allowed-ips"); len(v) > 0 {
				w.AllowedIPs = v
			}
			if r, err := gReserved(p, "reserved"); err == nil && len(r) > 0 {
				w.Reserved = r
			}
		}
	}
	if w.PrivateKey == "" || w.PeerPublicKey == "" || len(w.Address) == 0 {
		return nil, "", 0, errors.New("incomplete WireGuard configuration")
	}
	return w, server, port, nil
}

// ---------------------------------------------------------------------------
// sing-box JSON
// ---------------------------------------------------------------------------

func parseSingBoxJSON(data []byte) ([]Node, []error) {
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, []error{fmt.Errorf("invalid sing-box JSON: %w", err)}
	}
	stls := map[string]map[string]any{}
	for _, o := range doc.Outbounds {
		if gstr(o, "type") == "shadowtls" {
			stls[gstr(o, "tag")] = o
		}
	}
	var (
		nodes []Node
		errs  []error
	)
	all := append(append([]map[string]any{}, doc.Outbounds...), doc.Endpoints...)
	for i, o := range all {
		switch gstr(o, "type") {
		case "selector", "urltest", "direct", "block", "dns", "shadowtls":
			continue
		}
		n, err := singBoxToNode(o, stls)
		if err != nil {
			errs = append(errs, fmt.Errorf("outbound %d (%s): %w", i+1, gstr(o, "tag"), err))
			continue
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("no proxies found"))
	}
	return nodes, errs
}

func sbTLSIn(s *model.ProxySpec, o map[string]any) {
	t := gmap(o, "tls")
	if !gbool(t, "enabled") {
		s.TLS.Type = "none"
		return
	}
	s.TLS = model.SecuritySpec{Type: "tls", SNI: gstr(t, "server_name"), ALPN: glist(t, "alpn"), AllowInsecure: gbool(t, "insecure")}
	if u := gmap(t, "utls"); gbool(u, "enabled") {
		s.TLS.Fingerprint = gstr(u, "fingerprint")
	}
	if r := gmap(t, "reality"); gbool(r, "enabled") {
		s.TLS.Type = "reality"
		s.TLS.Reality = &model.RealitySpec{PublicKey: gstr(r, "public_key"), ShortID: gstr(r, "short_id")}
	}
	s.TLS.ECH = gbool(gmap(t, "ech"), "enabled")
}

func sbTransportIn(s *model.ProxySpec, o map[string]any) error {
	t := gmap(o, "transport")
	tr := &s.Transport
	switch typ := gstr(t, "type"); typ {
	case "":
	case "ws":
		tr.Type, tr.Path = "ws", gstr(t, "path")
		tr.Host, tr.Headers = gHeaders(gmap(t, "headers"))
		tr.MaxEarlyData, tr.EarlyDataHeader = gint(t, "max_early_data"), gstr(t, "early_data_header_name")
	case "httpupgrade":
		tr.Type, tr.Host, tr.Path = "httpupgrade", gstr(t, "host"), gstr(t, "path")
		_, tr.Headers = gHeaders(gmap(t, "headers"))
	case "grpc":
		tr.Type, tr.ServiceName = "grpc", gstr(t, "service_name")
	case "http":
		tr.Type, tr.Host, tr.Path = "h2", first(glist(t, "host")), gstr(t, "path")
	case "quic":
		tr.Type = "quic"
	default:
		return fmt.Errorf("transport %q is not supported", typ)
	}
	return nil
}

func singBoxToNode(o map[string]any, stls map[string]map[string]any) (Node, error) {
	typ := gstr(o, "type")
	n := Node{Name: gstr(o, "tag")}
	s := model.ProxySpec{Server: gstr(o, "server"), Port: gint(o, "server_port"), UDP: gstr(o, "network") != "tcp"}
	detour := gstr(o, "detour")
	switch typ {
	case "vless", "vmess", "trojan":
		s.Protocol = typ
		switch typ {
		case "vless":
			s.UUID, s.Flow = gstr(o, "uuid"), gstr(o, "flow")
		case "vmess":
			if gint(o, "alter_id") > 0 {
				return Node{}, errors.New("VMess alterId > 0 (non-AEAD) is not supported")
			}
			s.UUID, s.Security = gstr(o, "uuid"), gstr(o, "security")
		case "trojan":
			s.Password = gstr(o, "password")
		}
		sbTLSIn(&s, o)
		if err := sbTransportIn(&s, o); err != nil {
			return Node{}, err
		}
	case "shadowsocks":
		if gstr(o, "plugin") != "" {
			return Node{}, fmt.Errorf("shadowsocks plugin %q is not supported", gstr(o, "plugin"))
		}
		s.Protocol, s.Method, s.Password = "shadowsocks", strings.ToLower(gstr(o, "method")), gstr(o, "password")
		if st, ok := stls[detour]; ok {
			if v := gint(st, "version"); v != 3 {
				return Node{}, errors.New("only ShadowTLS v3 is supported")
			}
			t := gmap(st, "tls")
			s.ShadowTLS = &model.ShadowTLSSpec{Password: gstr(st, "password"), Handshake: gstr(t, "server_name")}
			s.TLS.Fingerprint = gstr(gmap(t, "utls"), "fingerprint")
			s.Server, s.Port = gstr(st, "server"), gint(st, "server_port")
			detour = gstr(st, "detour")
		}
	case "hysteria2":
		s.Protocol, s.Password, s.UDP = "hysteria2", gstr(o, "password"), true
		var ranges []string
		for _, r := range glist(o, "server_ports") {
			ranges = append(ranges, strings.Replace(r, ":", "-", 1))
		}
		sort.Strings(ranges)
		s.Ports = strings.Join(ranges, ",")
		if s.Port == 0 && len(ranges) > 0 {
			lo, _, _ := strings.Cut(ranges[0], "-")
			s.Port, _ = strconv.Atoi(lo)
		}
		if d, err := time.ParseDuration(gstr(o, "hop_interval")); err == nil {
			s.HopIntervalSec = int(d / time.Second)
		}
		s.UpMbps, s.DownMbps = gint(o, "up_mbps"), gint(o, "down_mbps")
		if ob := gmap(o, "obfs"); gstr(ob, "type") != "" {
			s.Obfs, s.ObfsPassword = gstr(ob, "type"), gstr(ob, "password")
		}
		sbTLSIn(&s, o)
	case "tuic":
		s.Protocol, s.UUID, s.Password, s.UDP = "tuic", gstr(o, "uuid"), gstr(o, "password"), true
		s.CongestionControl, s.UDPRelayMode = gstr(o, "congestion_control"), gstr(o, "udp_relay_mode")
		s.ZeroRTT = gbool(o, "zero_rtt_handshake")
		sbTLSIn(&s, o)
	case "anytls":
		s.Protocol, s.Password = "anytls", gstr(o, "password")
		sbTLSIn(&s, o)
	case "socks":
		if v := gstr(o, "version"); v != "" && v != "5" {
			return Node{}, fmt.Errorf("SOCKS version %s is not supported", v)
		}
		s.Protocol, s.Username, s.Password = "socks", gstr(o, "username"), gstr(o, "password")
	case "http":
		s.Protocol, s.Username, s.Password, s.UDP = "http", gstr(o, "username"), gstr(o, "password"), false
		sbTLSIn(&s, o)
		if s.TLS.Type == "none" {
			s.TLS.Type = ""
		}
	case "wireguard":
		s.Protocol, s.UDP = "wireguard", true
		w := &model.WireGuardSpec{PrivateKey: gstr(o, "private_key"), PeerPublicKey: gstr(o, "peer_public_key"),
			PresharedKey: gstr(o, "pre_shared_key"), MTU: gint(o, "mtu")}
		w.Address = glist(o, "address")
		if len(w.Address) == 0 {
			w.Address = glist(o, "local_address") // legacy outbound form
		}
		var err error
		if w.Reserved, err = gReserved(o, "reserved"); err != nil {
			return Node{}, err
		}
		if peers, ok := o["peers"].([]any); ok && len(peers) > 0 {
			if p, ok := peers[0].(map[string]any); ok {
				s.Server, s.Port = gstr(p, "address", "server"), gint(p, "port", "server_port")
				w.PeerPublicKey, w.PresharedKey = gstr(p, "public_key"), gstr(p, "pre_shared_key")
				w.AllowedIPs, w.Keepalive = glist(p, "allowed_ips"), gint(p, "persistent_keepalive_interval")
				if r, err := gReserved(p, "reserved"); err == nil && len(r) > 0 {
					w.Reserved = r
				}
			}
		}
		if w.PrivateKey == "" || w.PeerPublicKey == "" || len(w.Address) == 0 {
			return Node{}, errors.New("incomplete WireGuard configuration")
		}
		s.WireGuard = w
	default:
		return Node{}, fmt.Errorf("outbound type %q is not supported", typ)
	}
	if s.Server == "" || !validPort(s.Port) {
		return Node{}, errors.New("invalid server address or port")
	}
	if mux := gmap(o, "multiplex"); gbool(mux, "enabled") {
		s.Mux = &model.MuxSpec{Enabled: true, Protocol: gstr(mux, "protocol"), MaxConnections: gint(mux, "max_connections"),
			MaxStreams: gint(mux, "max_streams"), Padding: gbool(mux, "padding")}
	}
	n.Spec, n.Dialer = s, detour
	return n, nil
}
