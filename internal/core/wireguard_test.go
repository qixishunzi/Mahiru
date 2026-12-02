package core

import (
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"

	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

// A WARP-style WireGuard outbound (reserved bytes, IPv4 + IPv6 addresses, a
// domain strategy) compiles to a config the embedded Xray accepts.
func TestXrayWireGuardOutbound(t *testing.T) {
	priv, _, err := protocol.WireGuardKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	_, peer, _ := protocol.WireGuardKeyPair()
	obs := append([]OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}}, OutboundInput{Tag: "warp", Kind: model.OutboundProxy, DomainStrategy: "prefer_ipv4",
		Proxy: &model.ProxySpec{Protocol: "wireguard", Server: "162.159.192.1", Port: 2408, UDP: true,
			WireGuard: &model.WireGuardSpec{PrivateKey: priv, PeerPublicKey: peer, Address: []string{"172.16.0.2/32", "2606:4700::2/128"},
				AllowedIPs: []string{"0.0.0.0/0", "::/0"}, MTU: 1280, Reserved: []int{1, 2, 3}}}})
	in := &CompileInput{Outbounds: obs, Rules: []Rule{{Name: "google", Match: model.RouteMatch{DomainSuffix: []string{"google.com"}}, OutboundTag: "warp"}}, FinalTag: "direct"}
	a, _ := Get("xray")
	out, err := a.Compile(in)
	if err != nil {
		t.Fatal(err)
	}
	m := compile(t, "xray", in)
	var wg map[string]any
	for _, o := range get(m, "outbounds").([]any) {
		if ob := o.(map[string]any); ob["tag"] == "warp" {
			wg = ob
		}
	}
	if get(wg, "settings", "domainStrategy") != "ForceIPv4v6" || get(wg, "settings", "reserved", 2) != float64(3) ||
		get(wg, "settings", "peers", 0, "endpoint") != "162.159.192.1:2408" || get(wg, "settings", "mtu") != float64(1280) {
		t.Fatalf("wireguard outbound %v", wg)
	}
	if err := xrayrt.Validate(out.Config); err != nil {
		t.Fatalf("xray rejects the WireGuard outbound: %v", err)
	}
}
