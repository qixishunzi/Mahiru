package core

import (
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"

	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

// XHTTP with the advanced options: the server takes padding, the packet-up
// cap and the SSE switch; the client also gets headers, the gRPC switch,
// connection reuse and an up/down split. The embedded Xray accepts both.
func TestXrayXHTTPAdvanced(t *testing.T) {
	certPath, keyPath := testCert(t)
	priv, pub, err := protocol.RealityKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tr := model.TransportSpec{Type: "xhttp", Path: "/x1", Host: "cdn.example.com", Mode: "auto",
		XPaddingBytes: "200-800", ScMaxEachPostBytes: "500000", NoSSEHeader: true,
		NoGRPCHeader: true, ExtraHeaders: []string{"X-Secret: abc", "Host: ignored.example"},
		XmuxMaxConnections: "3", XmuxMaxRequests: "600-900", XmuxMaxReuseSecs: "1800-3000",
		DownloadAddress: "203.0.113.20", DownloadPort: 8443}
	for _, sec := range []string{"tls", "reality"} {
		inb := inbound("vless", "xhttp", sec, map[string]any{})
		inb.Port = 24443
		inb.Transport = model.J(tr)
		if sec == "tls" {
			sp := inb.Security.V
			sp.CertificateID = "crt_test"
			inb.Security = model.J(sp)
		}
		id := "u.usr0.nod1"
		c := protocol.DeriveCredential("vless", "", id, protocol.NewUUID(), protocol.NewSecret())
		ii := InboundInput{Inbound: inb, CertPath: certPath, KeyPath: keyPath, RealityPrivateKey: priv,
			Users: []UserCred{{Identity: id, UUID: c.UUID}}}
		ps := &model.ProxySpec{Protocol: "vless", Server: "203.0.113.10", Port: inb.Port, UUID: c.UUID, Transport: tr,
			TLS: model.SecuritySpec{Type: sec, SNI: "example.com", Fingerprint: "chrome"}}
		if sec == "reality" {
			ps.TLS.Reality = &model.RealitySpec{PublicKey: pub, ShortID: "abcd"}
		}
		in := &CompileInput{Inbounds: []InboundInput{ii}, FinalTag: "direct", Outbounds: []OutboundInput{
			{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}, {Tag: "client", Kind: model.OutboundProxy, Proxy: ps}}}
		a, _ := Get(protocol.CoreXray)
		out, err := a.Compile(in)
		if err != nil {
			t.Fatalf("%s: %v", sec, err)
		}
		if err := xrayrt.Validate(out.Config); err != nil {
			t.Fatalf("%s: rejected by Xray: %v", sec, err)
		}
		m := compile(t, "xray", in)
		srv := get(m, "inbounds", 0, "streamSettings", "xhttpSettings")
		if get(srv, "xPaddingBytes") != "200-800" || get(srv, "noSSEHeader") != true || get(srv, "xmux") != nil || get(srv, "headers") != nil {
			t.Fatalf("%s server xhttp %v", sec, srv)
		}
		var cl any
		for _, o := range get(m, "outbounds").([]any) {
			if o.(map[string]any)["tag"] == "client" {
				cl = get(o, "streamSettings", "xhttpSettings")
			}
		}
		if get(cl, "headers", "X-Secret") != "abc" || get(cl, "headers", "Host") != nil || get(cl, "noGRPCHeader") != true ||
			get(cl, "xmux", "maxConnections") != "3" || get(cl, "noSSEHeader") != nil {
			t.Fatalf("%s client xhttp %v", sec, cl)
		}
		dl := get(cl, "downloadSettings")
		if get(dl, "address") != "203.0.113.20" || get(dl, "port") != float64(8443) || get(dl, "security") != sec {
			t.Fatalf("%s download %v", sec, dl)
		}
	}
	// stream-one has one request: nothing to split
	one := tr
	one.Mode = "stream-one"
	if one.SplitDownload() {
		t.Fatal("stream-one cannot split")
	}
}
