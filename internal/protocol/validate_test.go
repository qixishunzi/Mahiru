package protocol

import (
	"testing"

	"mahiru/internal/model"
)

func vlessWS(loopback bool) InboundCheck {
	return InboundCheck{Core: "xray", Protocol: "vless", Transport: model.TransportSpec{Type: "ws", Path: "/ws"},
		Security: model.SecuritySpec{Type: "none"}, Settings: map[string]any{}, Loopback: loopback}
}

func hasField(ps []Problem, f string) bool {
	for _, p := range ps {
		if p.Field == f {
			return true
		}
	}
	return false
}

func TestPlainVLESSOnlyBehindLoopbackFront(t *testing.T) {
	if !hasField(ValidateInbound(vlessWS(false)), "security.type") {
		t.Fatal("plain VLESS on a public listen must be rejected")
	}
	if ps := ValidateInbound(vlessWS(true)); hasField(ps, "security.type") {
		t.Fatalf("plain VLESS on 127.0.0.1 behind a TLS front must pass: %v", ps)
	}
}

func TestValidateXHTTP(t *testing.T) {
	ok := model.TransportSpec{Type: "xhttp", Mode: "auto", XPaddingBytes: "100-1000", ScMaxEachPostBytes: "1000000",
		ExtraHeaders: []string{"X-Token: a b c"}, XmuxMaxRequests: "600-900", DownloadAddress: "203.0.113.5", DownloadPort: 443}
	if ps := ValidateXHTTP(ok); len(ps) != 0 {
		t.Fatalf("valid options rejected: %v", ps)
	}
	bad := map[string]model.TransportSpec{
		"transport.x_padding_bytes":   {XPaddingBytes: "1000-100"},
		"transport.xmux_max_requests": {XmuxMaxRequests: "lots"},
		"transport.extra_headers":     {ExtraHeaders: []string{"Host: x.example"}},
		"transport.download_port":     {DownloadPort: 70000},
		"transport.download_address":  {Mode: "stream-one", DownloadAddress: "203.0.113.5"},
	}
	for field, tr := range bad {
		tr.Type = "xhttp"
		if !hasField(ValidateXHTTP(tr), field) {
			t.Errorf("%s: not rejected", field)
		}
	}
}
