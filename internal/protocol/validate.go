package protocol

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"mahiru/internal/model"
)

// Problem is a validation failure on a field path.
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// InboundCheck is the input of ValidateInbound.
type InboundCheck struct {
	Core           string
	CoreVersion    string // installed version reported by the agent ("" = unknown)
	Protocol       string
	Transport      model.TransportSpec
	Security       model.SecuritySpec
	Settings       map[string]any
	AllowAnonymous bool
	SourceACL      model.ForwardACL
	HasRealityKey  bool
	Internal       bool // server-side link inbound (not offered to users)
	// Loopback: listens only on 127.0.0.1 / ::1, behind a local TLS-terminating
	// front (nginx, Caddy, Lucky, cloudflared) — plain inside the machine
	Loopback bool
}

var reShortID = regexp.MustCompile(`^[0-9a-fA-F]{0,16}$`)

// ValidateInbound rejects unsupported or unsafe protocol combinations.
func ValidateInbound(in InboundCheck) []Problem {
	var ps []Problem
	add := func(f, m string, a ...any) { ps = append(ps, Problem{Field: f, Message: fmt.Sprintf(m, a...)}) }
	p, ok := Lookup(in.Protocol)
	if !ok {
		add("protocol", "unsupported protocol %q", in.Protocol)
		return ps
	}
	cs, ok := p.Cores[in.Core]
	if !ok || !cs.Inbound {
		add("protocol", "%s is not supported as an inbound by %s (supported by: %s)", p.Name, in.Core, strings.Join(CoresFor(p.ID), ", "))
		return ps
	}
	if cs.MinVersion != "" && in.CoreVersion != "" && CompareVersions(in.CoreVersion, cs.MinVersion) < 0 {
		add("core_instance_id", "%s requires %s >= %s (installed %s)", p.Name, in.Core, cs.MinVersion, in.CoreVersion)
	}
	tr := in.Transport.TransportType()
	if !contains(cs.Transports, tr) {
		add("transport.type", "transport %q is not supported for %s on %s", tr, p.Name, in.Core)
	}
	sec := in.Security.Type
	if sec == "" {
		sec = "none"
	}
	if !contains(cs.Securities, sec) {
		add("security.type", "security %q is not supported for %s on %s", sec, p.Name, in.Core)
	}
	if p.RequiresTLS && sec != "tls" && sec != "reality" {
		add("security.type", "%s requires TLS", p.Name)
	}
	// transport fields
	switch tr {
	case "grpc":
		if strings.TrimSpace(in.Transport.ServiceName) == "" {
			add("transport.service_name", "is required for gRPC")
		}
	case "ws", "httpupgrade", "xhttp", "h2":
		if in.Transport.Path != "" && !strings.HasPrefix(in.Transport.Path, "/") {
			add("transport.path", "must start with /")
		}
	}
	if tr == "xhttp" && in.Transport.Mode != "" && !contains([]string{"auto", "packet-up", "stream-up", "stream-one"}, in.Transport.Mode) {
		add("transport.mode", "invalid XHTTP mode")
	}
	if tr == "xhttp" {
		for _, p := range ValidateXHTTP(in.Transport) {
			add(p.Field, "%s", p.Message)
		}
	}
	// security fields
	switch sec {
	case "tls":
		if in.Security.CertificateID == "" {
			add("security.certificate_id", "a certificate is required for TLS")
		}
		if v := in.Security.MinVersion; v != "" && v != "1.2" && v != "1.3" {
			add("security.min_version", "must be 1.2 or 1.3")
		}
	case "reality":
		r := in.Security.Reality
		if r == nil || r.Dest == "" {
			add("security.reality.dest", "is required")
		} else if _, _, err := splitHostPort(r.Dest); err != nil {
			add("security.reality.dest", "must be host:port")
		}
		if r == nil || len(r.ServerNames) == 0 {
			add("security.reality.server_names", "at least one server name is required")
		}
		if r != nil {
			for _, sid := range r.ShortIDs {
				if !reShortID.MatchString(sid) || len(sid)%2 != 0 {
					add("security.reality.short_ids", "short id %q must be an even-length hex string of at most 16 characters", sid)
				}
			}
		}
		if !in.HasRealityKey {
			add("reality_private_key", "REALITY key pair missing (it is generated automatically when left empty)")
		}
		if in.Core == CoreXray && tr != "raw" && tr != "grpc" && tr != "xhttp" {
			add("transport.type", "REALITY on Xray requires RAW, gRPC or XHTTP transport")
		}
	}
	// protocol specific settings
	str := func(k string) string {
		if v, ok := in.Settings[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
		return ""
	}
	switch p.ID {
	case "vless":
		if sec == "none" && !in.Internal && !in.Loopback {
			add("security.type", "VLESS needs TLS or REALITY: current Xray clients refuse unencrypted VLESS to public addresses (plain VLESS is only allowed for internal links)")
		}
		if flow := str("flow"); flow != "" {
			if flow != "xtls-rprx-vision" {
				add("settings.flow", "only xtls-rprx-vision is supported (legacy XTLS flows are not)")
			} else if tr != "raw" || (sec != "tls" && sec != "reality") {
				add("settings.flow", "XTLS Vision requires RAW transport with TLS or REALITY")
			}
		}
	case "shadowsocks":
		m := str("method")
		if !contains(SSMethods, m) {
			add("settings.method", "unsupported or obsolete cipher %q", m)
		} else if strings.HasPrefix(m, "2022-") && !SS2022MultiUser[m] {
			add("settings.method", "%s does not support multiple users; use 2022-blake3-aes-128-gcm or 2022-blake3-aes-256-gcm", m)
		}
	case "hysteria2":
		if o := str("obfs"); o != "" && o != "salamander" {
			add("settings.obfs", "only salamander obfuscation is supported")
		}
		if str("obfs") == "salamander" && str("obfs_password") == "" {
			add("settings.obfs_password", "is required with salamander")
		}
		if ph := str("port_hopping"); ph != "" {
			if _, _, err := ParsePortRange(ph); err != nil {
				add("settings.port_hopping", "%v", err)
			}
		}
	case "tuic":
		if cc := str("congestion_control"); cc != "" && !contains([]string{"cubic", "new_reno", "bbr"}, cc) {
			add("settings.congestion_control", "invalid congestion control")
		}
	case "socks", "http":
		if in.AllowAnonymous && len(in.SourceACL.Allow) == 0 {
			add("allow_anonymous", "anonymous %s requires a source allow list; open unauthenticated proxies are not permitted", p.Name)
		}
	}
	if in.AllowAnonymous && p.ID != "socks" && p.ID != "http" {
		add("allow_anonymous", "only SOCKS5/HTTP inbounds may be anonymous")
	}
	for _, c := range append(append([]string{}, in.SourceACL.Allow...), in.SourceACL.Deny...) {
		if _, err := netip.ParsePrefix(c); err != nil {
			if _, err2 := netip.ParseAddr(c); err2 != nil {
				add("source_acl", "invalid CIDR %q", c)
			}
		}
	}
	return ps
}

// ParsePortRange parses "20000-30000" or "443".
func ParsePortRange(s string) (int, int, error) {
	s = strings.TrimSpace(s)
	a, b, found := strings.Cut(s, "-")
	lo, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil || lo < 1 || lo > 65535 {
		return 0, 0, fmt.Errorf("invalid port range %q", s)
	}
	hi := lo
	if found {
		hi, err = strconv.Atoi(strings.TrimSpace(b))
		if err != nil || hi < lo || hi > 65535 {
			return 0, 0, fmt.Errorf("invalid port range %q", s)
		}
	}
	return lo, hi, nil
}

func splitHostPort(s string) (string, int, error) {
	i := strings.LastIndexByte(s, ':')
	if i <= 0 {
		return "", 0, fmt.Errorf("missing port")
	}
	port, err := strconv.Atoi(s[i+1:])
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("invalid port")
	}
	return strings.Trim(s[:i], "[]"), port, nil
}

var (
	reRange      = regexp.MustCompile(`^(\d{1,9})(?:-(\d{1,9}))?$`)
	reHeaderName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]+$`)
)

// validRange accepts "n" or "from-to" with from <= to.
func validRange(s string) bool {
	m := reRange.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	if m[2] == "" {
		return true
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	return a <= b
}

// ValidateXHTTP checks the advanced XHTTP options.
func ValidateXHTTP(t model.TransportSpec) []Problem {
	var ps []Problem
	add := func(f, m string) { ps = append(ps, Problem{Field: f, Message: m}) }
	for f, v := range map[string]string{"x_padding_bytes": t.XPaddingBytes, "sc_max_each_post_bytes": t.ScMaxEachPostBytes,
		"xmux_max_concurrency": t.XmuxMaxConcurrency, "xmux_max_connections": t.XmuxMaxConnections,
		"xmux_max_requests": t.XmuxMaxRequests, "xmux_max_reuse_secs": t.XmuxMaxReuseSecs} {
		if v != "" && !validRange(v) {
			add("transport."+f, "enter a number or a range such as 100-1000")
		}
	}
	for _, h := range t.ExtraHeaders {
		k, _, ok := strings.Cut(h, ":")
		k = strings.TrimSpace(k)
		if !ok || !reHeaderName.MatchString(k) {
			add("transport.extra_headers", "each header is Name: value")
			break
		}
		if strings.EqualFold(k, "host") {
			add("transport.extra_headers", "set Host in its own field")
			break
		}
	}
	if t.DownloadPort < 0 || t.DownloadPort > 65535 {
		add("transport.download_port", "must be 1-65535 (0 = the main connection's port)")
	}
	if a := t.DownloadAddress; a != "" && (strings.ContainsAny(a, " /:@") && !isIPv6(a)) {
		add("transport.download_address", "enter an IP address or a domain")
	}
	if t.DownloadAddress != "" && t.Mode == "stream-one" {
		add("transport.download_address", "stream-one sends both directions in one request and cannot be split; use auto, packet-up or stream-up")
	}
	return ps
}

func isIPv6(s string) bool {
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	return err == nil && a.Is6()
}
