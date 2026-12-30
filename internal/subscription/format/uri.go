package format

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"mahiru/internal/model"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// splitHostPortLoose splits "host", "host:port", "[v6]:port" and bare IPv6
// addresses; port may be empty (or a hopping expression for Hysteria 2).
func splitHostPortLoose(s string) (host, port string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", errors.New("empty address")
	}
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return "", "", errors.New("unterminated IPv6 literal")
		}
		host, rest := s[1:end], s[end+1:]
		switch {
		case rest == "":
			return host, "", nil
		case strings.HasPrefix(rest, ":"):
			return host, rest[1:], nil
		}
		return "", "", errors.New("invalid address")
	}
	if strings.Count(s, ":") > 1 { // bare IPv6 without port
		return s, "", nil
	}
	if h, p, ok := strings.Cut(s, ":"); ok {
		return h, p, nil
	}
	return s, "", nil
}

func hostPort(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

// qs builds a deterministic, %20-encoded query string.
type qs struct{ kvs [][2]string }

func (q *qs) add(k, v string) {
	if v != "" {
		q.kvs = append(q.kvs, [2]string{k, v})
	}
}

func (q *qs) encode() string {
	parts := make([]string, 0, len(q.kvs))
	for _, kv := range q.kvs {
		parts = append(parts, pctEncode(kv[0])+"="+pctEncode(kv[1]))
	}
	return strings.Join(parts, "&")
}

// suffix renders "<sep><query>", or "" when the query is empty.
func (q *qs) suffix(sep string) string {
	if len(q.kvs) == 0 {
		return ""
	}
	return sep + q.encode()
}

// query is a tolerant parsed query string ('+' is kept literally because
// passwords and keys frequently contain it unescaped).
type query map[string]string

func parseQuery(raw string) query {
	q := query{}
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, v = unesc(k), unesc(v)
		if _, dup := q[k]; !dup {
			q[k] = v
		}
	}
	return q
}

// get returns the first non-empty value among keys.
func (q query) get(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(q[k]); v != "" {
			return v
		}
	}
	return ""
}

func (q query) flag(keys ...string) bool {
	switch strings.ToLower(q.get(keys...)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func unesc(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		return v
	}
	return s
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// decodeB64 accepts standard / URL-safe alphabets, padded or not.
func decodeB64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(s, "=")
	if strings.ContainsAny(s, "-_") {
		return base64.RawURLEncoding.DecodeString(s)
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// uriParts is a tolerant split of scheme://userinfo@host:port/path?query#fragment.
type uriParts struct {
	user, host, port, path, name string
	q                            query
}

func splitURI(rest string) uriParts {
	var p uriParts
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		p.name = strings.TrimSpace(unesc(rest[i+1:]))
		rest = rest[:i]
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		p.q = parseQuery(rest[i+1:])
		rest = rest[:i]
	} else {
		p.q = query{}
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		p.user, rest = rest[:i], rest[i+1:]
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		p.path, rest = rest[i:], rest[:i]
	}
	p.host, p.port, _ = splitHostPortLoose(rest)
	return p
}

func (p uriParts) portNum(def int) (int, error) {
	if p.port == "" {
		if def > 0 {
			return def, nil
		}
		return 0, errors.New("missing port")
	}
	n, err := strconv.Atoi(p.port)
	if err != nil || !validPort(n) {
		return 0, fmt.Errorf("invalid port %q", p.port)
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// ToURI
// ---------------------------------------------------------------------------

// ToURI renders a node as a share link.
func ToURI(n Node) (string, error) {
	s := n.Spec
	p := normProto(s.Protocol)
	if s.Server == "" || !validPort(s.Port) {
		return "", errors.New("invalid server address or port")
	}
	if r := credentialProblem(p, s); r != "" {
		return "", errors.New(r)
	}
	frag := ""
	if n.Name != "" {
		frag = "#" + pctEncode(n.Name)
	}
	hp := hostPort(s.Server, s.Port)
	if s.ShadowTLS != nil {
		return "", errors.New("ShadowTLS has no standard share link")
	}
	switch p {
	case "vless", "trojan":
		var q qs
		if p == "vless" {
			q.add("encryption", "none")
			q.add("flow", s.Flow)
		}
		if err := stdTransportQuery(&q, s); err != nil {
			return "", err
		}
		user := s.UUID
		if p == "trojan" {
			user = s.Password
		}
		return p + "://" + pctEncode(user) + "@" + hp + "?" + q.encode() + frag, nil
	case "vmess":
		return vmessURI(n)
	case "shadowsocks":
		if s.Transport.TransportType() != "raw" {
			return "", errors.New("shadowsocks transports have no share link")
		}
		method := strings.ToLower(s.Method)
		var user string
		if is2022(method) { // SIP002: AEAD-2022 userinfo is percent-encoded, not base64
			user = pctEncode(method) + ":" + pctEncode(s.Password)
		} else {
			user = base64.RawURLEncoding.EncodeToString([]byte(method + ":" + s.Password))
		}
		return "ss://" + user + "@" + hp + frag, nil
	case "hysteria2":
		var q qs
		q.add("sni", sniOf(s))
		if s.TLS.AllowInsecure {
			q.add("insecure", "1")
		}
		q.add("pinSHA256", s.TLS.PinnedCertSHA256)
		q.add("alpn", strings.Join(s.TLS.ALPN, ","))
		if s.Obfs != "" {
			q.add("obfs", strings.ToLower(s.Obfs))
			q.add("obfs-password", s.ObfsPassword)
		}
		q.add("mport", s.Ports)
		return "hysteria2://" + pctEncode(s.Password) + "@" + hp + "/" + q.suffix("?") + frag, nil
	case "tuic":
		var q qs
		q.add("sni", sniOf(s))
		q.add("alpn", strings.Join(s.TLS.ALPN, ","))
		q.add("congestion_control", s.CongestionControl)
		q.add("udp_relay_mode", s.UDPRelayMode)
		if s.ZeroRTT {
			q.add("reduce_rtt", "1")
		}
		if s.TLS.AllowInsecure {
			q.add("allow_insecure", "1")
		}
		return "tuic://" + pctEncode(s.UUID) + ":" + pctEncode(s.Password) + "@" + hp + q.suffix("?") + frag, nil
	case "anytls":
		var q qs
		q.add("sni", sniOf(s))
		q.add("fp", s.TLS.Fingerprint)
		q.add("alpn", strings.Join(s.TLS.ALPN, ","))
		if s.TLS.AllowInsecure {
			q.add("insecure", "1")
		}
		return "anytls://" + pctEncode(s.Password) + "@" + hp + "/" + q.suffix("?") + frag, nil
	case "socks", "http":
		if securityOf(s) != "none" {
			return "", fmt.Errorf("%s over TLS has no standard share link", p)
		}
		auth := ""
		if p == "socks" {
			// Generic SOCKS5 proxy parsers expect separate user and password fields.
			if s.Username != "" {
				auth = pctEncode(s.Username) + ":" + pctEncode(s.Password) + "@"
			}
			return "socks5://" + auth + hp + frag, nil
		}
		if s.Username != "" {
			auth = base64.StdEncoding.EncodeToString([]byte(s.Username+":"+s.Password)) + "@"
		}
		return p + "://" + auth + hp + frag, nil
	}
	return "", fmt.Errorf("protocol %s has no supported share link", p)
}

// stdTransportQuery writes the Xray share-link transport / security parameters.
// xhttpExtra is the share link's "extra" parameter (Xray's xhttpSettings
// extra JSON): padding, the packet-up cap, headers, the gRPC switch,
// connection reuse and the download of an up/down split. "" when unused.
func xhttpExtra(s model.ProxySpec) string {
	t := s.Transport
	ex := map[string]any{}
	if t.XPaddingBytes != "" {
		ex["xPaddingBytes"] = t.XPaddingBytes
	}
	if t.ScMaxEachPostBytes != "" {
		ex["scMaxEachPostBytes"] = t.ScMaxEachPostBytes
	}
	if h := t.XHTTPHeaders(); len(h) > 0 {
		ex["headers"] = h
	}
	if t.NoGRPCHeader {
		ex["noGRPCHeader"] = true
	}
	if m := t.XMux(); m != nil {
		ex["xmux"] = m
	}
	if t.SplitDownload() {
		port := t.DownloadPort
		if port == 0 {
			port = s.Port
		}
		dl := map[string]any{"address": t.DownloadAddress, "port": port, "network": "xhttp",
			"xhttpSettings": map[string]any{"path": orDefaultStr(t.Path, "/"), "host": t.Host}}
		switch securityOf(s) {
		case "tls":
			tls := map[string]any{"serverName": sniOf(s)}
			if s.TLS.Fingerprint != "" {
				tls["fingerprint"] = s.TLS.Fingerprint
			}
			if len(s.TLS.ALPN) > 0 {
				tls["alpn"] = s.TLS.ALPN
			}
			dl["security"], dl["tlsSettings"] = "tls", tls
		case "reality":
			rs := map[string]any{"serverName": sniOf(s), "fingerprint": orDefaultStr(s.TLS.Fingerprint, "chrome")}
			if r := s.TLS.Reality; r != nil {
				rs["publicKey"], rs["shortId"] = r.PublicKey, shortIDOf(s)
			}
			dl["security"], dl["realitySettings"] = "reality", rs
		default:
			dl["security"] = "none"
		}
		ex["downloadSettings"] = dl
	}
	if len(ex) == 0 {
		return ""
	}
	b, _ := json.Marshal(ex)
	return string(b)
}

// parseXHTTPExtra reads the share link's "extra" JSON back into the
// transport (unknown keys and malformed JSON are ignored).
func parseXHTTPExtra(t *model.TransportSpec, raw string) {
	if raw == "" {
		return
	}
	var ex struct {
		XPaddingBytes      any               `json:"xPaddingBytes"`
		ScMaxEachPostBytes any               `json:"scMaxEachPostBytes"`
		NoGRPCHeader       bool              `json:"noGRPCHeader"`
		Headers            map[string]string `json:"headers"`
		Xmux               map[string]any    `json:"xmux"`
		Download           *struct {
			Address string `json:"address"`
			Port    int    `json:"port"`
		} `json:"downloadSettings"`
	}
	if json.Unmarshal([]byte(raw), &ex) != nil {
		return
	}
	str := func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case float64:
			return strconv.FormatInt(int64(x), 10)
		}
		return ""
	}
	t.XPaddingBytes, t.ScMaxEachPostBytes, t.NoGRPCHeader = str(ex.XPaddingBytes), str(ex.ScMaxEachPostBytes), ex.NoGRPCHeader
	keys := make([]string, 0, len(ex.Headers))
	for k := range ex.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.ExtraHeaders = append(t.ExtraHeaders, k+": "+ex.Headers[k])
	}
	t.XmuxMaxConcurrency, t.XmuxMaxConnections = str(ex.Xmux["maxConcurrency"]), str(ex.Xmux["maxConnections"])
	t.XmuxMaxRequests, t.XmuxMaxReuseSecs = str(ex.Xmux["hMaxRequestTimes"]), str(ex.Xmux["hMaxReusableSecs"])
	if ex.Download != nil {
		t.DownloadAddress, t.DownloadPort = ex.Download.Address, ex.Download.Port
	}
}

func orDefaultStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func stdTransportQuery(q *qs, s model.ProxySpec) error {
	sec := securityOf(s)
	q.add("security", sec)
	switch sec {
	case "tls":
		q.add("sni", sniOf(s))
		q.add("fp", s.TLS.Fingerprint)
		q.add("alpn", strings.Join(s.TLS.ALPN, ","))
		if s.TLS.AllowInsecure {
			q.add("allowInsecure", "1")
		}
		// a self-signed certificate: current Xray clients verify it by its
		// SHA-256 (pinnedPeerCertSha256, "pcs" in share links); older ones
		// fall back to allowInsecure
		q.add("pcs", s.TLS.PinnedCertSHA256)
	case "reality":
		r := s.TLS.Reality
		if r == nil || r.PublicKey == "" {
			return errors.New("REALITY public key is missing")
		}
		q.add("sni", sniOf(s))
		q.add("fp", s.TLS.Fingerprint)
		q.add("pbk", r.PublicKey)
		q.add("sid", shortIDOf(s))
		q.add("spx", r.SpiderX)
	}
	t := s.Transport
	switch t.TransportType() {
	case "raw":
		q.add("type", "tcp")
	case "http":
		q.add("type", "tcp")
		q.add("headerType", "http")
		q.add("host", t.Host)
		q.add("path", t.Path)
	case "ws":
		q.add("type", "ws")
		q.add("host", t.Host)
		q.add("path", wsPathWithEarlyData(t))
	case "httpupgrade", "xhttp", "h2":
		typ := t.TransportType()
		if typ == "h2" {
			typ = "http" // the share-link standard names HTTP/2 "http"
		}
		q.add("type", typ)
		q.add("host", t.Host)
		q.add("path", t.Path)
		if typ == "xhttp" {
			q.add("mode", t.Mode)
			q.add("extra", xhttpExtra(s))
		}
	case "grpc":
		q.add("type", "grpc")
		q.add("serviceName", t.ServiceName)
	case "quic":
		q.add("type", "quic")
	default:
		return fmt.Errorf("transport %s has no share link", t.Type)
	}
	return nil
}

// wsPathWithEarlyData encodes Xray style early data ("?ed=N", carried in the
// Sec-WebSocket-Protocol header) into the path. Other early-data modes cannot
// be expressed in a link and are left out; early data is optional.
func wsPathWithEarlyData(t model.TransportSpec) string {
	path := t.Path
	if t.MaxEarlyData > 0 && t.EarlyDataHeader == "Sec-WebSocket-Protocol" {
		if path == "" {
			path = "/"
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "ed=" + strconv.Itoa(t.MaxEarlyData)
	}
	return path
}

// vmessShare is the v2rayN "v2" JSON share format (field order preserved).
type vmessShare struct {
	V    string `json:"v"`
	PS   string `json:"ps"`
	Add  string `json:"add"`
	Port string `json:"port"`
	ID   string `json:"id"`
	Aid  string `json:"aid"`
	Scy  string `json:"scy"`
	Net  string `json:"net"`
	Type string `json:"type"`
	Host string `json:"host"`
	Path string `json:"path"`
	TLS  string `json:"tls"`
	SNI  string `json:"sni"`
	ALPN string `json:"alpn"`
	FP   string `json:"fp"`
}

func vmessURI(n Node) (string, error) {
	s := n.Spec
	sec := securityOf(s)
	if sec == "reality" {
		return "", errors.New("VMess with REALITY has no share link")
	}
	scy := strings.ToLower(s.Security)
	if scy == "" {
		scy = "auto"
	}
	v := vmessShare{V: "2", PS: n.Name, Add: s.Server, Port: strconv.Itoa(s.Port), ID: s.UUID, Aid: "0", Scy: scy, Type: "none"}
	t := s.Transport
	switch t.TransportType() {
	case "raw":
		v.Net = "tcp"
	case "http":
		v.Net, v.Type, v.Host, v.Path = "tcp", "http", t.Host, t.Path
	case "ws":
		v.Net, v.Host, v.Path = "ws", t.Host, wsPathWithEarlyData(t)
	case "h2", "httpupgrade", "xhttp":
		v.Net, v.Host, v.Path = t.TransportType(), t.Host, t.Path
	case "grpc":
		v.Net, v.Type, v.Path = "grpc", "gun", t.ServiceName
	case "quic":
		v.Net = "quic"
	default:
		return "", fmt.Errorf("transport %s has no share link", t.Type)
	}
	if sec == "tls" {
		v.TLS, v.SNI, v.ALPN, v.FP = "tls", sniOf(s), strings.Join(s.TLS.ALPN, ","), s.TLS.Fingerprint
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// ---------------------------------------------------------------------------
// ParseURI
// ---------------------------------------------------------------------------

// ParseURI parses a share link. Error messages never echo credentials.
func ParseURI(s string) (Node, error) {
	s = strings.TrimSpace(s)
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return Node{}, errors.New("not a URI")
	}
	scheme = strings.ToLower(scheme)
	var (
		n   Node
		err error
	)
	switch scheme {
	case "vless", "trojan":
		n, err = parseStdURI(scheme, rest)
	case "vmess":
		n, err = parseVMess(rest)
	case "ss":
		n, err = parseSS(rest)
	case "hysteria2", "hy2":
		n, err = parseHy2(rest)
	case "tuic":
		n, err = parseTUIC(rest)
	case "anytls":
		n, err = parseAnyTLS(rest)
	case "socks", "socks5", "socks5h", "http", "https":
		n, err = parseSocksHTTP(scheme, rest)
	case "wireguard", "wg":
		n, err = parseWireGuardURI(rest)
	case "naive+https":
		n, err = parseNaive(rest)
	default:
		return Node{}, fmt.Errorf("unsupported scheme %q", scheme)
	}
	if err != nil {
		return Node{}, fmt.Errorf("%s: %w", scheme, err)
	}
	return n, nil
}

func parseStdURI(scheme, rest string) (Node, error) {
	p := splitURI(rest)
	port, err := p.portNum(0)
	if err != nil {
		return Node{}, err
	}
	if p.host == "" || p.user == "" {
		return Node{}, errors.New("missing server or credentials")
	}
	s := model.ProxySpec{Protocol: scheme, Server: p.host, Port: port, UDP: true}
	if scheme == "vless" {
		s.UUID = unesc(p.user)
		if enc := p.q.get("encryption"); enc != "" && enc != "none" {
			return Node{}, errors.New("VLESS encryption is not supported")
		}
		s.Flow = p.q.get("flow")
	} else {
		s.Password = unesc(p.user)
	}
	if err := applyStdQuery(&s, p.q, scheme == "trojan"); err != nil {
		return Node{}, err
	}
	return Node{Name: p.name, Spec: s}, nil
}

// applyStdQuery decodes the Xray share-link transport / security parameters.
func applyStdQuery(s *model.ProxySpec, q query, defaultTLS bool) error {
	sec := strings.ToLower(q.get("security"))
	if sec == "" {
		if defaultTLS {
			sec = "tls"
		} else {
			sec = "none"
		}
	}
	switch sec {
	case "none", "tls", "reality":
	default:
		return fmt.Errorf("security %q is not supported", sec)
	}
	s.TLS.Type = sec
	if sec != "none" {
		s.TLS.SNI = q.get("sni", "peer", "servername")
		s.TLS.Fingerprint = q.get("fp", "fingerprint")
		s.TLS.ALPN = splitList(q.get("alpn"))
		s.TLS.AllowInsecure = q.flag("allowInsecure", "insecure", "allow_insecure", "skip-cert-verify")
		s.TLS.PinnedCertSHA256 = strings.ToLower(strings.ReplaceAll(q.get("pcs", "pinnedPeerCertSha256"), ":", ""))
	}
	if sec == "reality" {
		s.TLS.Reality = &model.RealitySpec{PublicKey: q.get("pbk", "publicKey", "public-key"), ShortID: q.get("sid", "shortId", "short-id"), SpiderX: q.get("spx", "spiderX")}
		s.TLS.ALPN, s.TLS.AllowInsecure = nil, false
		if s.TLS.Reality.PublicKey == "" {
			return errors.New("REALITY public key (pbk) is missing")
		}
	}
	t := &s.Transport
	typ := strings.ToLower(q.get("type", "net", "network"))
	switch typ {
	case "", "tcp", "raw":
		if strings.EqualFold(q.get("headerType"), "http") {
			t.Type, t.Host, t.Path = "http", q.get("host"), q.get("path")
		}
	case "ws", "websocket":
		t.Type, t.Host = "ws", q.get("host")
		t.Path, t.MaxEarlyData, t.EarlyDataHeader = splitEarlyData(q.get("path"))
		if ed, err := strconv.Atoi(q.get("ed")); err == nil && ed > 0 && t.MaxEarlyData == 0 {
			t.MaxEarlyData, t.EarlyDataHeader = ed, "Sec-WebSocket-Protocol"
		}
	case "grpc", "gun":
		t.Type, t.ServiceName = "grpc", q.get("serviceName", "service_name", "path")
	case "http", "h2":
		t.Type, t.Host, t.Path = "h2", q.get("host"), q.get("path")
	case "httpupgrade":
		t.Type, t.Host, t.Path = "httpupgrade", q.get("host"), q.get("path")
	case "xhttp", "splithttp":
		t.Type, t.Host, t.Path, t.Mode = "xhttp", q.get("host"), q.get("path"), q.get("mode")
		parseXHTTPExtra(t, q.get("extra"))
	case "quic":
		t.Type = "quic"
	default:
		return fmt.Errorf("transport %q is not supported", typ)
	}
	return nil
}

// splitEarlyData extracts Xray style "?ed=N" from a WebSocket path.
func splitEarlyData(path string) (string, int, string) {
	base, rawQuery, ok := strings.Cut(path, "?")
	if !ok {
		return path, 0, ""
	}
	q := parseQuery(rawQuery)
	ed, err := strconv.Atoi(q["ed"])
	if err != nil || ed <= 0 {
		return path, 0, ""
	}
	delete(q, "ed")
	if len(q) > 0 { // keep unrelated parameters in the path
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+"="+q[k])
		}
		base += "?" + strings.Join(parts, "&")
	}
	return base, ed, "Sec-WebSocket-Protocol"
}

func parseVMess(rest string) (Node, error) {
	body, frag, _ := strings.Cut(rest, "#")
	b64, rawQuery, _ := strings.Cut(body, "?")
	if raw, err := decodeB64(b64); err == nil && utf8.Valid(raw) {
		text := strings.TrimSpace(string(raw))
		if strings.HasPrefix(text, "{") {
			return parseVMessJSON([]byte(text))
		}
		if strings.Contains(text, "@") { // Shadowrocket: base64(cipher:uuid@host:port)?params
			return parseVMessLegacy(text, parseQuery(rawQuery), unesc(frag))
		}
	}
	if strings.Contains(body, "@") { // VMessAEAD share-link standard
		p := splitURI(rest)
		port, err := p.portNum(0)
		if err != nil {
			return Node{}, err
		}
		s := model.ProxySpec{Protocol: "vmess", Server: p.host, Port: port, UUID: unesc(p.user), Security: p.q.get("encryption"), UDP: true}
		if err := applyStdQuery(&s, p.q, false); err != nil {
			return Node{}, err
		}
		return Node{Name: p.name, Spec: s}, nil
	}
	return Node{}, errors.New("unrecognised VMess link")
}

func jsonString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
	}
	return ""
}

func parseVMessJSON(data []byte) (Node, error) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return Node{}, errors.New("invalid VMess JSON")
	}
	port, err := strconv.Atoi(jsonString(m, "port"))
	if err != nil || !validPort(port) {
		return Node{}, errors.New("invalid port")
	}
	if aid := jsonString(m, "aid", "alterId"); aid != "" && aid != "0" {
		return Node{}, errors.New("VMess alterId > 0 (non-AEAD) is not supported")
	}
	s := model.ProxySpec{Protocol: "vmess", Server: jsonString(m, "add", "address"), Port: port, UUID: jsonString(m, "id"), UDP: true}
	s.Security = strings.ToLower(jsonString(m, "scy", "security"))
	if s.Server == "" || s.UUID == "" {
		return Node{}, errors.New("missing server or UUID")
	}
	q := query{
		"type": jsonString(m, "net"), "headerType": jsonString(m, "type"), "host": jsonString(m, "host"),
		"path": jsonString(m, "path"), "sni": jsonString(m, "sni"), "alpn": jsonString(m, "alpn"),
		"fp": jsonString(m, "fp"), "allowInsecure": jsonString(m, "allowInsecure", "skip-cert-verify"),
	}
	switch strings.ToLower(jsonString(m, "tls")) {
	case "tls", "1", "true":
		q["security"] = "tls"
	}
	if q["type"] == "grpc" {
		q["serviceName"] = q["path"]
	}
	if err := applyStdQuery(&s, q, false); err != nil {
		return Node{}, err
	}
	return Node{Name: jsonString(m, "ps", "remarks"), Spec: s}, nil
}

func parseVMessLegacy(text string, q query, frag string) (Node, error) {
	cred, addr, _ := strings.Cut(text, "@")
	cipher, uuid, ok := strings.Cut(cred, ":")
	if !ok {
		return Node{}, errors.New("invalid legacy VMess link")
	}
	host, portStr, err := splitHostPortLoose(addr)
	port, perr := strconv.Atoi(portStr)
	if err != nil || perr != nil || !validPort(port) {
		return Node{}, errors.New("invalid server address")
	}
	if aid := q.get("alterId", "aid"); aid != "" && aid != "0" {
		return Node{}, errors.New("VMess alterId > 0 (non-AEAD) is not supported")
	}
	s := model.ProxySpec{Protocol: "vmess", Server: host, Port: port, UUID: uuid, Security: strings.ToLower(cipher), UDP: true}
	std := query{"sni": q.get("peer", "sni"), "alpn": q.get("alpn"), "allowInsecure": q.get("allowInsecure", "insecure")}
	if q.flag("tls") {
		std["security"] = "tls"
	}
	switch strings.ToLower(q.get("obfs")) {
	case "websocket", "ws":
		std["type"], std["host"], std["path"] = "ws", q.get("obfsParam", "host"), q.get("path")
	case "http":
		std["headerType"], std["host"], std["path"] = "http", q.get("obfsParam", "host"), q.get("path")
	case "grpc":
		std["type"], std["serviceName"] = "grpc", q.get("path", "serviceName")
	}
	if err := applyStdQuery(&s, std, false); err != nil {
		return Node{}, err
	}
	name := frag
	if name == "" {
		name = q.get("remarks", "remark")
	}
	return Node{Name: name, Spec: s}, nil
}

func parseSS(rest string) (Node, error) {
	p := splitURI(rest)
	if p.user == "" { // legacy: ss://base64(method:password@host:port)#name
		body := rest
		if i := strings.IndexAny(body, "?#"); i >= 0 {
			body = body[:i]
		}
		raw, err := decodeB64(strings.TrimSuffix(body, "/"))
		if err != nil || !utf8.Valid(raw) {
			return Node{}, errors.New("invalid Shadowsocks link")
		}
		legacy := splitURI(string(raw))
		legacy.name, legacy.q = p.name, p.q
		if legacy.user == "" {
			return Node{}, errors.New("invalid Shadowsocks link")
		}
		p = legacy
		p.user = pctEncode(p.user) // decoded below like a percent-encoded userinfo
	}
	port, err := p.portNum(0)
	if err != nil {
		return Node{}, err
	}
	user := unesc(p.user)
	if !strings.Contains(user, ":") { // SIP002 base64url userinfo
		raw, err := decodeB64(user)
		if err != nil || !utf8.Valid(raw) {
			return Node{}, errors.New("invalid Shadowsocks userinfo")
		}
		user = string(raw)
	}
	method, password, ok := strings.Cut(user, ":")
	if !ok || method == "" || password == "" {
		return Node{}, errors.New("missing cipher or password")
	}
	s := model.ProxySpec{Protocol: "shadowsocks", Server: p.host, Port: port, Method: strings.ToLower(method), Password: password, UDP: true}
	if plugin := p.q.get("plugin"); plugin != "" {
		fields := strings.Split(plugin, ";")
		opts := map[string]string{}
		for _, f := range fields[1:] {
			k, v, _ := strings.Cut(f, "=")
			opts[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		switch strings.TrimSpace(fields[0]) {
		case "shadow-tls":
			if v := opts["version"]; v != "" && v != "3" {
				return Node{}, errors.New("only ShadowTLS v3 is supported")
			}
			if opts["password"] == "" || opts["host"] == "" {
				return Node{}, errors.New("incomplete shadow-tls plugin options")
			}
			s.ShadowTLS = &model.ShadowTLSSpec{Password: opts["password"], Handshake: opts["host"]}
		default:
			return Node{}, fmt.Errorf("shadowsocks plugin %q is not supported", fields[0])
		}
	}
	return Node{Name: p.name, Spec: s}, nil
}

// parseHy2Ports handles "443", "443,20000-30000" and "20000-30000".
func parseHy2Ports(spec string) (int, string, error) {
	segs := splitList(spec)
	if len(segs) == 0 {
		return 443, "", nil
	}
	if !validPortList(strings.Join(segs, ",")) {
		return 0, "", fmt.Errorf("invalid port %q", spec)
	}
	if !strings.Contains(segs[0], "-") {
		port, _ := strconv.Atoi(segs[0])
		return port, strings.Join(segs[1:], ","), nil
	}
	lo, _, _ := strings.Cut(segs[0], "-")
	port, _ := strconv.Atoi(lo)
	return port, strings.Join(segs, ","), nil
}

func parseHy2(rest string) (Node, error) {
	p := splitURI(rest)
	port, ports, err := parseHy2Ports(p.port)
	if err != nil {
		return Node{}, err
	}
	if mp := p.q.get("mport", "ports"); mp != "" {
		if !validPortList(mp) {
			return Node{}, fmt.Errorf("invalid port hopping range %q", mp)
		}
		ports = mp
	}
	password := unesc(p.user)
	if password == "" {
		password = p.q.get("auth", "password")
	}
	if p.host == "" || password == "" {
		return Node{}, errors.New("missing server or password")
	}
	s := model.ProxySpec{Protocol: "hysteria2", Server: p.host, Port: port, Ports: ports, Password: password, UDP: true}
	s.TLS = model.SecuritySpec{Type: "tls", SNI: p.q.get("sni", "peer"), ALPN: splitList(p.q.get("alpn")),
		AllowInsecure:    p.q.flag("insecure", "allowInsecure", "allow_insecure", "skip-cert-verify"),
		PinnedCertSHA256: strings.ToLower(strings.ReplaceAll(p.q.get("pinSHA256"), ":", ""))}
	if obfs := p.q.get("obfs"); obfs != "" && !strings.EqualFold(obfs, "none") {
		s.Obfs, s.ObfsPassword = strings.ToLower(obfs), p.q.get("obfs-password", "obfs_password", "obfsParam")
	}
	s.UpMbps, s.DownMbps = leadingInt(p.q.get("upmbps", "up")), leadingInt(p.q.get("downmbps", "down"))
	return Node{Name: p.name, Spec: s}, nil
}

// leadingInt parses "100", "100 Mbps" or "1 Gbps" into Mbps.
func leadingInt(s string) int {
	s = strings.TrimSpace(strings.ToLower(s))
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0
	}
	unit := strings.TrimSpace(s[i:])
	switch {
	case unit == "" || strings.HasPrefix(unit, "m"):
		return n
	case strings.HasPrefix(unit, "g"):
		return n * 1000
	}
	return 0
}

func parseTUIC(rest string) (Node, error) {
	p := splitURI(rest)
	port, err := p.portNum(0)
	if err != nil {
		return Node{}, err
	}
	uuid, password, ok := strings.Cut(p.user, ":")
	if !ok || uuid == "" || password == "" {
		return Node{}, errors.New("TUIC v5 requires uuid:password (v4 tokens are not supported)")
	}
	s := model.ProxySpec{Protocol: "tuic", Server: p.host, Port: port, UUID: unesc(uuid), Password: unesc(password), UDP: true}
	s.TLS = model.SecuritySpec{Type: "tls", SNI: p.q.get("sni", "peer"), ALPN: splitList(p.q.get("alpn")),
		AllowInsecure: p.q.flag("allow_insecure", "insecure", "allowInsecure", "skip-cert-verify")}
	s.CongestionControl = p.q.get("congestion_control", "congestion-control", "congestion-controller", "cc")
	s.UDPRelayMode = p.q.get("udp_relay_mode", "udp-relay-mode")
	s.ZeroRTT = p.q.flag("reduce_rtt", "reduce-rtt", "zero_rtt_handshake", "zero_rtt")
	return Node{Name: p.name, Spec: s}, nil
}

func parseAnyTLS(rest string) (Node, error) {
	p := splitURI(rest)
	port, err := p.portNum(443)
	if err != nil {
		return Node{}, err
	}
	if p.host == "" || p.user == "" {
		return Node{}, errors.New("missing server or password")
	}
	s := model.ProxySpec{Protocol: "anytls", Server: p.host, Port: port, Password: unesc(p.user), UDP: true}
	s.TLS = model.SecuritySpec{Type: "tls", SNI: p.q.get("sni", "peer"), Fingerprint: p.q.get("fp", "fingerprint"),
		ALPN: splitList(p.q.get("alpn")), AllowInsecure: p.q.flag("insecure", "allowInsecure", "allow_insecure")}
	return Node{Name: p.name, Spec: s}, nil
}

func parseSocksHTTP(scheme, rest string) (Node, error) {
	p := splitURI(rest)
	if p.user == "" && p.port == "" && p.path == "" && !strings.HasPrefix(scheme, "http") {
		// Shadowrocket: socks://base64(user:pass@host:port)
		if raw, err := decodeB64(p.host); err == nil && utf8.Valid(raw) {
			inner := splitURI(string(raw))
			inner.name, inner.q = p.name, p.q
			p = inner
		}
	}
	if strings.HasPrefix(scheme, "http") && p.path != "" && p.path != "/" {
		return Node{}, errors.New("looks like a web URL, not a proxy")
	}
	port, err := p.portNum(0)
	if err != nil {
		return Node{}, err
	}
	s := model.ProxySpec{Protocol: "socks", Server: p.host, Port: port, UDP: true}
	if strings.HasPrefix(scheme, "http") {
		s.Protocol, s.UDP = "http", false
		if scheme == "https" {
			s.TLS = model.SecuritySpec{Type: "tls", SNI: p.q.get("sni", "peer"), AllowInsecure: p.q.flag("insecure", "allowInsecure")}
		}
	}
	if user, pass, ok := strings.Cut(p.user, ":"); ok {
		// Split before decoding so a percent-encoded colon in the username
		// cannot be mistaken for the credential separator.
		s.Username, s.Password = unesc(user), unesc(pass)
	} else if user := unesc(p.user); user != "" {
		if !strings.Contains(user, ":") {
			if raw, err := decodeB64(user); err == nil && utf8.Valid(raw) && strings.Contains(string(raw), ":") {
				user = string(raw)
			}
		}
		s.Username, s.Password, _ = strings.Cut(user, ":")
	}
	if p.host == "" {
		return Node{}, errors.New("missing server")
	}
	return Node{Name: p.name, Spec: s}, nil
}

func parseWireGuardURI(rest string) (Node, error) {
	p := splitURI(rest)
	port, err := p.portNum(51820)
	if err != nil {
		return Node{}, err
	}
	w := &model.WireGuardSpec{
		PrivateKey:    unesc(p.user),
		PeerPublicKey: p.q.get("publickey", "public_key", "publicKey", "peer_public_key"),
		PresharedKey:  p.q.get("presharedkey", "pre_shared_key", "preSharedKey", "psk"),
		Address:       splitList(p.q.get("address", "ip", "local_address")),
		AllowedIPs:    splitList(p.q.get("allowedips", "allowed_ips")),
		MTU:           leadingInt(p.q.get("mtu")),
	}
	for _, r := range splitList(p.q.get("reserved")) {
		v, err := strconv.Atoi(r)
		if err != nil || v < 0 || v > 255 {
			return Node{}, errors.New("invalid reserved bytes")
		}
		w.Reserved = append(w.Reserved, v)
	}
	if w.PrivateKey == "" || w.PeerPublicKey == "" || len(w.Address) == 0 || p.host == "" {
		return Node{}, errors.New("incomplete WireGuard link")
	}
	return Node{Name: p.name, Spec: model.ProxySpec{Protocol: "wireguard", Server: p.host, Port: port, WireGuard: w, UDP: true}}, nil
}

func parseNaive(rest string) (Node, error) {
	p := splitURI(rest)
	port, err := p.portNum(443)
	if err != nil {
		return Node{}, err
	}
	user, pass, _ := strings.Cut(p.user, ":")
	s := model.ProxySpec{Protocol: "naive", Server: p.host, Port: port, Username: unesc(user), Password: unesc(pass)}
	s.TLS = model.SecuritySpec{Type: "tls", SNI: p.q.get("sni")}
	if p.host == "" || s.Username == "" {
		return Node{}, errors.New("missing server or credentials")
	}
	return Node{Name: p.name, Spec: s}, nil
}
