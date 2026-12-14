// Package nodespec builds the client-facing ProxySpec of a managed node for a
// given credential. It is shared by subscriptions, share links and landing
// outbounds (server-to-server chains), so every consumer sees the same view.
package nodespec

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

// Cred is the credential to embed.
type Cred struct {
	Identity string
	UUID     string
	Secret   string
}

// Input groups the resources a node spec depends on.
type Input struct {
	Node    *model.Node
	Inbound *model.Inbound
	Server  *model.Server // server of the node's public endpoint (relay server for relays)
	Cred    Cred
}

// ServerAddress returns the public connect address of a server.
func ServerAddress(s *model.Server) string {
	switch {
	case s == nil:
		return ""
	case s.CommAddress != "":
		return s.CommAddress
	case s.PublicIPv4 != "":
		return s.PublicIPv4
	default:
		return s.PublicIPv6
	}
}

func str(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(t)
		}
	}
	return ""
}

func num(m map[string]any, k string) int {
	n, _ := strconv.Atoi(str(m, k))
	return n
}

// Build returns the client ProxySpec.
func Build(in Input) (model.ProxySpec, error) {
	n, ib := in.Node, in.Inbound
	if n == nil || ib == nil {
		return model.ProxySpec{}, errors.New("node or inbound missing")
	}
	ov := n.ShareOverrides.V
	if ov == nil {
		ov = map[string]any{}
	}
	host := n.Host
	if host == "" {
		host = ServerAddress(in.Server)
	}
	if host == "" {
		return model.ProxySpec{}, fmt.Errorf("node %s has no public address (set node host or server communication address)", n.Name)
	}
	port := n.Port
	if port == 0 {
		port = ib.Port
	}
	method := str(ib.Settings.V, "method")
	cred := protocol.DeriveCredential(ib.Protocol, method, in.Cred.Identity, in.Cred.UUID, in.Cred.Secret)
	p := model.ProxySpec{Protocol: ib.Protocol, Server: host, Port: port, UDP: true}
	sec := ib.Security.V
	tr := ib.Transport.V
	var headers map[string]string
	if len(tr.Headers) > 0 {
		headers = make(map[string]string, len(tr.Headers))
		for k, v := range tr.Headers {
			headers[k] = v
		}
	}
	var extraHeaders []string
	if len(tr.ExtraHeaders) > 0 {
		extraHeaders = append([]string(nil), tr.ExtraHeaders...)
	}
	p.Transport = model.TransportSpec{
		Type:               tr.TransportType(),
		Path:               tr.Path,
		Host:               tr.Host,
		Headers:            headers,
		ServiceName:        tr.ServiceName,
		Mode:               tr.Mode,
		MaxEarlyData:       tr.MaxEarlyData,
		EarlyDataHeader:    tr.EarlyDataHeader,
		XPaddingBytes:      tr.XPaddingBytes,
		ScMaxEachPostBytes: tr.ScMaxEachPostBytes,
		NoSSEHeader:        tr.NoSSEHeader,
		NoGRPCHeader:       tr.NoGRPCHeader,
		ExtraHeaders:       extraHeaders,
		XmuxMaxConcurrency: tr.XmuxMaxConcurrency,
		XmuxMaxConnections: tr.XmuxMaxConnections,
		XmuxMaxRequests:    tr.XmuxMaxRequests,
		XmuxMaxReuseSecs:   tr.XmuxMaxReuseSecs,
		DownloadAddress:    tr.DownloadAddress,
		DownloadPort:       tr.DownloadPort,
	}
	if v := str(ov, "host"); v != "" {
		p.Transport.Host = v
	}
	if v := str(ov, "path"); v != "" {
		p.Transport.Path = v
	}
	switch sec.Type {
	case "tls":
		p.TLS = model.SecuritySpec{Type: "tls", ALPN: sec.ALPN, Fingerprint: orDefault(sec.Fingerprint, "chrome")}
		if len(sec.ServerNames) > 0 {
			p.TLS.SNI = sec.ServerNames[0]
		}
		if p.TLS.SNI == "" && !isIP(host) {
			p.TLS.SNI = host
		}
		// self-signed certificate: clients skip CA verification and pin it
		if sec.PinnedCertSHA256 != "" {
			p.TLS.PinnedCertSHA256, p.TLS.AllowInsecure = sec.PinnedCertSHA256, true
		}
	case "reality":
		r := sec.Reality
		if r == nil {
			return p, fmt.Errorf("inbound %s: REALITY settings missing", ib.Name)
		}
		pub := r.PublicKey
		if pub == "" && ib.RealityPrivateKey.IsSet() {
			k, err := protocol.RealityPublicKey(ib.RealityPrivateKey.Plain())
			if err != nil {
				return p, fmt.Errorf("inbound %s: invalid REALITY key", ib.Name)
			}
			pub = k
		}
		sid := ""
		if len(r.ShortIDs) > 0 {
			sid = r.ShortIDs[0]
		}
		sni := ""
		if len(r.ServerNames) > 0 {
			sni = r.ServerNames[0]
		}
		p.TLS = model.SecuritySpec{Type: "reality", SNI: sni, Fingerprint: orDefault(sec.Fingerprint, "chrome"),
			Reality: &model.RealitySpec{PublicKey: pub, ShortID: sid}}
	case "shadowtls":
		p.ShadowTLS = &model.ShadowTLSSpec{Password: cred.Password, Handshake: sec.SNI}
	case "", "none":
		// TLS provided in front of the inbound (Cloudflare Tunnel / CDN, Lucky,
		// the user's own nginx or Caddy): Xray takes plain traffic on the
		// server, clients still speak TLS to the front — with the front's
		// domain as SNI and Host.
		if ExternalTLS(ov) && TLSFrontable(tr.TransportType()) {
			sni := str(ov, "sni")
			if sni == "" && !isIP(host) {
				sni = host
			}
			p.TLS = model.SecuritySpec{Type: "tls", SNI: sni, Fingerprint: "chrome"}
			if tr.TransportType() == "ws" || tr.TransportType() == "httpupgrade" {
				p.TLS.ALPN = []string{"http/1.1"}
			}
			if p.Transport.Host == "" {
				p.Transport.Host = sni
			}
		}
	}
	if v := str(ov, "sni"); v != "" && p.TLS.Type != "" {
		p.TLS.SNI = v
	}
	if str(ov, "allow_insecure") == "true" {
		p.TLS.AllowInsecure = true
	}
	switch ib.Protocol {
	case "vless":
		p.UUID = cred.UUID
		p.Flow = str(ib.Settings.V, "flow")
	case "vmess":
		p.UUID = cred.UUID
		p.Security = "auto"
	case "trojan", "anytls":
		p.Password = cred.Password
	case "shadowsocks":
		p.Method = method
		p.Password = protocol.SSClientPassword(method, ib.SSServerKey.Plain(), cred.Password)
		p.Transport = model.TransportSpec{Type: "raw"}
	case "hysteria2":
		p.Password = cred.Password
		p.Obfs = str(ib.Settings.V, "obfs")
		p.ObfsPassword = str(ib.Settings.V, "obfs_password")
		if ph := str(ib.Settings.V, "port_hopping"); ph != "" {
			p.Ports = ph
			p.HopIntervalSec = 30
		}
		p.UpMbps = num(ov, "up_mbps")
		p.DownMbps = num(ov, "down_mbps")
		p.Transport = model.TransportSpec{Type: "raw"}
		if len(p.TLS.ALPN) == 0 {
			p.TLS.ALPN = []string{"h3"}
		}
	case "tuic":
		p.UUID = cred.UUID
		p.Password = cred.Password
		p.CongestionControl = orDefault(str(ib.Settings.V, "congestion_control"), "bbr")
		p.UDPRelayMode = orDefault(str(ib.Settings.V, "udp_relay_mode"), "native")
		p.Transport = model.TransportSpec{Type: "raw"}
		if len(p.TLS.ALPN) == 0 {
			p.TLS.ALPN = []string{"h3"}
		}
	case "naive", "socks", "http":
		p.Username = cred.Username
		p.Password = cred.Password
		p.Transport = model.TransportSpec{Type: "raw"}
	default:
		return p, fmt.Errorf("protocol %s cannot be shared", ib.Protocol)
	}
	if str(ib.Settings.V, "multiplex") == "true" && (ib.Protocol == "vless" || ib.Protocol == "vmess" || ib.Protocol == "trojan" || ib.Protocol == "shadowsocks") {
		if p.Flow == "" {
			p.Mux = &model.MuxSpec{Enabled: true, Protocol: "h2mux"}
		}
	}
	return p, nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func isIP(h string) bool {
	return strings.Trim(h, "0123456789.") == "" || strings.Contains(h, ":")
}

// ExternalTLS reports whether a node's share overrides say that TLS is
// terminated in front of the inbound (share_overrides.tls = "external").
func ExternalTLS(ov map[string]any) bool { return str(ov, "tls") == "external" }

// TLSFrontable reports whether a transport can sit behind a TLS-terminating
// HTTP front (reverse proxy, CDN or tunnel).
func TLSFrontable(transport string) bool {
	switch transport {
	case "ws", "httpupgrade", "xhttp", "grpc":
		return true
	}
	return false
}
