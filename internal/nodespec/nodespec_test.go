package nodespec

import (
	"testing"

	"mahiru/internal/model"
)

func wsInbound() *model.Inbound {
	return &model.Inbound{Protocol: "vless", Port: 23456, Listen: "127.0.0.1",
		Transport: model.J(model.TransportSpec{Type: "ws", Path: "/ws/abcd"}),
		Security:  model.J(model.SecuritySpec{Type: "none"})}
}

// TLS terminated in front of a plain WS inbound: the client link speaks TLS
// to the front, with the front's domain as SNI and Host, on the front's port.
func TestExternalTLS(t *testing.T) {
	n := &model.Node{Host: "ws.example.com", Port: 443, ShareOverrides: model.J(map[string]any{"tls": "external"})}
	p, err := Build(Input{Node: n, Inbound: wsInbound(), Server: &model.Server{PublicIPv4: "203.0.113.5"}, Cred: Cred{UUID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Server != "ws.example.com" || p.Port != 443 {
		t.Fatalf("endpoint = %s:%d", p.Server, p.Port)
	}
	if p.TLS.Type != "tls" || p.TLS.SNI != "ws.example.com" || p.Transport.Host != "ws.example.com" || p.Transport.Path != "/ws/abcd" {
		t.Fatalf("tls = %+v transport = %+v", p.TLS, p.Transport)
	}
}

// A preferred CDN IP as the connect address keeps the domain as SNI and Host.
func TestExternalTLSWithPreferredIP(t *testing.T) {
	n := &model.Node{Host: "104.16.1.1", Port: 2053, ShareOverrides: model.J(map[string]any{"tls": "external", "sni": "ws.example.com"})}
	p, err := Build(Input{Node: n, Inbound: wsInbound(), Server: &model.Server{}, Cred: Cred{UUID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Server != "104.16.1.1" || p.Port != 2053 || p.TLS.SNI != "ws.example.com" || p.Transport.Host != "ws.example.com" {
		t.Fatalf("got %s:%d sni=%s host=%s", p.Server, p.Port, p.TLS.SNI, p.Transport.Host)
	}
}

// Without the override a plain inbound stays plain.
func TestPlainStaysPlain(t *testing.T) {
	n := &model.Node{Host: "ws.example.com"}
	p, err := Build(Input{Node: n, Inbound: wsInbound(), Server: &model.Server{}, Cred: Cred{UUID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.TLS.Type != "" {
		t.Fatalf("tls = %+v", p.TLS)
	}
}

func TestXHTTPAndWSHeadersPreserved(t *testing.T) {
	wsIb := wsInbound()
	wsIb.Transport.V.Headers = map[string]string{"X-Custom": "ws-val", "User-Agent": "CustomUA"}
	pWS, err := Build(Input{Node: &model.Node{Host: "ws.example.com"}, Inbound: wsIb, Cred: Cred{UUID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	if pWS.Transport.Headers["X-Custom"] != "ws-val" || pWS.Transport.Headers["User-Agent"] != "CustomUA" {
		t.Fatalf("WS headers dropped: %+v", pWS.Transport.Headers)
	}

	xhttpIb := &model.Inbound{
		Protocol: "vless",
		Port:     443,
		Transport: model.J(model.TransportSpec{
			Type:               "xhttp",
			Path:               "/xhttp",
			Host:               "cdn.example.com",
			Mode:               "packet-up",
			Headers:            map[string]string{"X-Token": "abc"},
			ExtraHeaders:       []string{"X-Extra: 123"},
			XPaddingBytes:      "200-800",
			ScMaxEachPostBytes: "500000",
			NoGRPCHeader:       true,
			XmuxMaxConcurrency: "16-32",
			XmuxMaxConnections: "4",
			XmuxMaxRequests:    "100-200",
			XmuxMaxReuseSecs:   "600-900",
			DownloadAddress:    "dl.example.com",
			DownloadPort:       8443,
		}),
		Security: model.J(model.SecuritySpec{Type: "tls", ServerNames: []string{"cdn.example.com"}}),
	}
	pXH, err := Build(Input{Node: &model.Node{Host: "up.example.com"}, Inbound: xhttpIb, Cred: Cred{UUID: "u"}})
	if err != nil {
		t.Fatal(err)
	}
	tr := pXH.Transport
	if tr.XPaddingBytes != "200-800" || tr.ScMaxEachPostBytes != "500000" || !tr.NoGRPCHeader ||
		len(tr.ExtraHeaders) != 1 || tr.ExtraHeaders[0] != "X-Extra: 123" || tr.Headers["X-Token"] != "abc" ||
		tr.XmuxMaxConcurrency != "16-32" || tr.XmuxMaxConnections != "4" || tr.XmuxMaxRequests != "100-200" ||
		tr.XmuxMaxReuseSecs != "600-900" || tr.DownloadAddress != "dl.example.com" || tr.DownloadPort != 8443 {
		t.Fatalf("XHTTP advanced fields not preserved: %+v", tr)
	}
}
