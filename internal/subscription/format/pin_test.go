package format

import (
	"strings"
	"testing"

	"mahiru/internal/model"
)

const testPin = "6f2c9a01b5d4e3f2a1908f7e6d5c4b3a29180f7e6d5c4b3a2918076f5e4d3c2b"

func pinnedHy2() Node {
	return Node{Name: "HY2 self-signed", Spec: model.ProxySpec{Protocol: "hysteria2", Server: "203.0.113.7", Port: 30443, Password: "pw", UDP: true,
		TLS: model.SecuritySpec{Type: "tls", ALPN: []string{"h3"}, AllowInsecure: true, PinnedCertSHA256: testPin}}}
}

// A self-signed node is pinned where the client format can express it and
// only skips verification where it cannot.
func TestSelfSignedPin(t *testing.T) {
	uri, err := ToURI(pinnedHy2())
	if err != nil || !strings.Contains(uri, "insecure=1") || !strings.Contains(uri, "pinSHA256="+testPin) {
		t.Fatalf("hysteria2 link = %q (%v)", uri, err)
	}
	back, err := ParseURI(uri)
	if err != nil || back.Spec.TLS.PinnedCertSHA256 != testPin || !back.Spec.TLS.AllowInsecure {
		t.Fatalf("parsed back: %+v %v", back.Spec.TLS, err)
	}
	if n, err := ParseURI("hysteria2://pw@h.example:443/?insecure=1&pinSHA256=AB:CD:EF"); err != nil || n.Spec.TLS.PinnedCertSHA256 != "abcdef" {
		t.Fatalf("colon pin not normalised: %+v %v", n.Spec.TLS, err)
	}

	g := &gen{c: Client{Generator: genMihomo}}
	p := newMap()
	g.clashPin(p, pinnedHy2().Spec)
	if v, _ := p.get("fingerprint"); v != testPin {
		t.Fatalf("mihomo fingerprint = %v", v)
	}
	g.c.Generator = genClash
	p = newMap()
	g.clashPin(p, pinnedHy2().Spec)
	if _, ok := p.get("fingerprint"); ok {
		t.Fatal("classic Clash has no certificate pin")
	}
}

// VLESS / Trojan links pin a self-signed certificate with "pcs"
// (pinnedPeerCertSha256): current Xray no longer skips verification.
func TestSelfSignedPinStandardLink(t *testing.T) {
	n := Node{Name: "Trojan self-signed", Spec: model.ProxySpec{Protocol: "trojan", Server: "203.0.113.7", Port: 40601, Password: "pw",
		Transport: model.TransportSpec{Type: "raw"}, TLS: model.SecuritySpec{Type: "tls", AllowInsecure: true, PinnedCertSHA256: testPin}}}
	uri, err := ToURI(n)
	if err != nil || !strings.Contains(uri, "pcs="+testPin) || !strings.Contains(uri, "allowInsecure=1") {
		t.Fatalf("trojan link = %q (%v)", uri, err)
	}
	back, err := ParseURI(uri)
	if err != nil || back.Spec.TLS.PinnedCertSHA256 != testPin {
		t.Fatalf("parsed back: %+v %v", back.Spec.TLS, err)
	}
}
