package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"
	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

func testCert(t *testing.T) (string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "example.com"}, DNSNames: []string{"example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	dir := t.TempDir()
	cp, kp := filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
	os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return cp, kp
}

// Every protocol / transport / security combination the registry allows is
// compiled, together with the matching client outbound, and must be accepted
// by the Xray that is built into the agent.
func TestCompiledConfigsAcceptedByXray(t *testing.T) {
	certPath, keyPath := testCert(t)
	priv, pub, err := protocol.RealityKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, p := range protocol.Get().Protocols {
		cs := p.Cores[protocol.CoreXray]
		if !cs.Inbound {
			continue
		}
		for _, tr := range cs.Transports {
			for _, sec := range cs.Securities {
				variants := []map[string]any{{}}
				switch p.ID {
				case "vless":
					variants = append(variants, map[string]any{"flow": "xtls-rprx-vision"})
				case "shadowsocks":
					variants = nil
					for _, m := range protocol.SSMethods {
						variants = append(variants, map[string]any{"method": m})
					}
				case "hysteria2":
					variants = append(variants, map[string]any{"obfs": "salamander", "obfs_password": "secret-obfs"})
				}
				for _, settings := range variants {
					inb := inbound(p.ID, tr, sec, settings)
					inb.Port = 20000 + checked
					tspec := inb.Transport.V
					tspec.Host, tspec.Mode = "example.com", "auto"
					inb.Transport = model.J(tspec)
					if sec == "tls" {
						sp := inb.Security.V
						sp.CertificateID = "crt_test"
						inb.Security = model.J(sp)
					}
					// plain VLESS only exists as an internal link on private addresses
					internal := p.ID == "vless" && sec == "none"
					problems := protocol.ValidateInbound(protocol.InboundCheck{Core: protocol.CoreXray, Protocol: p.ID, Transport: tspec,
						Security: inb.Security.V, Settings: settings, HasRealityKey: true, Internal: internal})
					if len(problems) > 0 && testing.Verbose() {
						t.Logf("skip %s/%s/%s: %v", p.ID, tr, sec, problems)
					}
					name := fmt.Sprintf("%s/%s/%s/%v", p.ID, tr, sec, settings)
					_ = name
					if len(problems) > 0 {
						continue // rejected by the validator before it can reach a core
					}
					ii := InboundInput{Inbound: inb, CertPath: certPath, KeyPath: keyPath, RealityPrivateKey: priv}
					method, _ := settings["method"].(string)
					if protocol.SS2022KeyLen(method) > 0 {
						ii.SSServerKey, _ = protocol.NewSS2022ServerKey(method)
					}
					for i := 0; i < 2; i++ {
						id := fmt.Sprintf("u.usr%d.nod1", i)
						c := protocol.DeriveCredential(p.ID, method, id, protocol.NewUUID(), protocol.NewSecret())
						ii.Users = append(ii.Users, UserCred{Identity: id, UUID: c.UUID, Password: c.Password, Username: c.Username})
					}
					// client side of the same combination
					server := "203.0.113.10"
					if internal {
						server = "10.0.0.5"
					}
					ps := &model.ProxySpec{Protocol: p.ID, Server: server, Port: inb.Port, UUID: ii.Users[0].UUID,
						Password: ii.Users[0].Password, Method: method, Transport: tspec,
						TLS: model.SecuritySpec{Type: sec, SNI: "example.com", Fingerprint: "chrome"}}
					if flow, _ := settings["flow"].(string); flow != "" {
						ps.Flow = flow
					}
					if sec == "reality" {
						ps.TLS.Reality = &model.RealitySpec{PublicKey: pub, ShortID: "abcd"}
					}
					if p.ID == "hysteria2" {
						ps.Obfs, _ = settings["obfs"].(string)
						ps.ObfsPassword, _ = settings["obfs_password"].(string)
					}
					if method != "" && protocol.SS2022KeyLen(method) > 0 {
						ps.Password = protocol.SSClientPassword(method, ii.SSServerKey, ii.Users[0].Password)
					}
					if p.ID == "socks" || p.ID == "http" {
						ps.Username = ii.Users[0].Username
					}
					outs := []OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock},
						{Tag: "client", Kind: model.OutboundProxy, Proxy: ps}}
					a, _ := Get(protocol.CoreXray)
					out, err := a.Compile(&CompileInput{Inbounds: []InboundInput{ii}, Outbounds: outs, FinalTag: "direct"})
					if err != nil {
						t.Errorf("%s: compile: %v", name, err)
						continue
					}
					if err := xrayrt.Validate(out.Config); err != nil {
						t.Errorf("%s: rejected by Xray %s: %v", name, xrayrt.Version(), err)
					}
					checked++
				}
			}
		}
	}
	if checked < 38 {
		t.Fatalf("only %d combinations checked", checked)
	}
	t.Logf("%d combinations accepted by Xray %s", checked, xrayrt.Version())
}

// Quick node creation sends a preset with nothing else filled in: the panel
// generates the port, keys and short id. Each preset must pass the validator
// as a public inbound and, with the matching client, be accepted by Xray.
func TestPresetsAcceptedByXray(t *testing.T) {
	reg := protocol.Get()
	if len(reg.Presets) == 0 || len(reg.RealityTargets) == 0 {
		t.Fatal("registry has no presets or REALITY targets")
	}
	priv, pub, err := protocol.RealityKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := testCert(t)
	pemBytes, _ := os.ReadFile(certPath)
	blk, _ := pem.Decode(pemBytes)
	pin := fmt.Sprintf("%x", sha256.Sum256(blk.Bytes))
	recommended := 0
	for i, pr := range reg.Presets {
		if pr.Recommended {
			recommended++
		}
		p, ok := protocol.Lookup(pr.Protocol)
		if !ok {
			t.Fatalf("%s: unknown protocol %s", pr.ID, pr.Protocol)
		}
		cs := p.Cores[protocol.CoreXray]
		if !cs.Inbound || !contains(cs.Transports, pr.Transport) || !contains(cs.Securities, pr.Security) {
			t.Fatalf("%s: %s/%s/%s is not an allowed combination", pr.ID, pr.Protocol, pr.Transport, pr.Security)
		}
		for k := range pr.Settings {
			if !hasField(p.Settings, k) {
				t.Fatalf("%s: setting %q is not a %s field", pr.ID, k, p.ID)
			}
		}
		target := reg.RealityTargets[i%len(reg.RealityTargets)]
		tspec := model.TransportSpec{Type: pr.Transport}
		if len(pr.TransportSettings) > 0 {
			raw, _ := json.Marshal(pr.TransportSettings)
			if err := json.Unmarshal(raw, &tspec); err != nil {
				t.Fatalf("%s: transport settings: %v", pr.ID, err)
			}
		}
		sec := model.SecuritySpec{Type: pr.Security, Fingerprint: "chrome"}
		if pr.Security == "reality" {
			sec.Reality = &model.RealitySpec{Dest: target + ":443", ServerNames: []string{target}, ShortIDs: []string{protocol.NewShortID()}}
			if i%2 == 1 {
				off := false
				sec.Reality.Guard = &off
			}
		}
		if pr.Certificate != (pr.Security == "tls") {
			t.Fatalf("%s: TLS presets and only those take an automatic certificate", pr.ID)
		}
		if pr.Certificate {
			sec.CertificateID = "crt_auto"
		}
		problems := protocol.ValidateInbound(protocol.InboundCheck{Core: protocol.CoreXray, Protocol: pr.Protocol, Transport: tspec,
			Security: sec, Settings: pr.Settings, HasRealityKey: true})
		if len(problems) > 0 {
			t.Fatalf("%s: rejected by the validator: %v", pr.ID, problems)
		}
		inb := model.Inbound{Name: pr.ID, Tag: "in-" + pr.ID, Protocol: pr.Protocol, Port: 21000 + i, Sniffing: true,
			Transport: model.J(tspec), Security: model.J(sec), Settings: model.J(pr.Settings)}
		ii := InboundInput{Inbound: inb, RealityPrivateKey: priv, CertPath: certPath, KeyPath: keyPath}
		method, _ := pr.Settings["method"].(string)
		if protocol.SS2022KeyLen(method) > 0 {
			ii.SSServerKey, _ = protocol.NewSS2022ServerKey(method)
		}
		c := protocol.DeriveCredential(pr.Protocol, method, "u.usr1.nod1", protocol.NewUUID(), protocol.NewSecret())
		ii.Users = []UserCred{{Identity: "u.usr1.nod1", UUID: c.UUID, Password: c.Password, Username: c.Username}}
		ps := &model.ProxySpec{Protocol: pr.Protocol, Server: "203.0.113.10", Port: inb.Port, UUID: c.UUID, Password: c.Password,
			Method: method, Transport: tspec, TLS: model.SecuritySpec{Type: pr.Security, SNI: target, Fingerprint: "chrome"}}
		ps.Flow, _ = pr.Settings["flow"].(string)
		ps.Username = c.Username
		if pr.Certificate {
			// a self-signed automatic certificate is pinned by clients
			ps.TLS.SNI, ps.TLS.AllowInsecure, ps.TLS.PinnedCertSHA256 = "", true, pin
		}
		if pr.Security == "reality" {
			ps.TLS.Reality = &model.RealitySpec{PublicKey: pub, ShortID: sec.Reality.ShortIDs[0]}
		}
		if protocol.SS2022KeyLen(method) > 0 {
			ps.Password = protocol.SSClientPassword(method, ii.SSServerKey, c.Password)
		}
		a, _ := Get(protocol.CoreXray)
		out, err := a.Compile(&CompileInput{Inbounds: []InboundInput{ii}, FinalTag: "direct", Outbounds: []OutboundInput{
			{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "client", Kind: model.OutboundProxy, Proxy: ps}}})
		if err != nil {
			t.Fatalf("%s: compile: %v", pr.ID, err)
		}
		if err := xrayrt.Validate(out.Config); err != nil {
			t.Fatalf("%s: rejected by Xray %s: %v", pr.ID, xrayrt.Version(), err)
		}
	}
	if recommended != 1 || !reg.Presets[0].Recommended {
		t.Fatalf("want exactly one recommended preset, listed first (got %d)", recommended)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func hasField(fields []protocol.FieldSpec, name string) bool {
	for _, f := range fields {
		if f.Name == name {
			return true
		}
	}
	return false
}

// Xray warns that some REALITY targets make blocking more likely; the quick
// node targets avoid them (same rule as Xray's infra/conf check).
func TestRealityTargetsAvoidXrayWarnings(t *testing.T) {
	for _, sn := range protocol.RealityTargets {
		if strings.HasSuffix(sn, ".ru") || strings.HasSuffix(sn, ".ir") || strings.HasSuffix(sn, ".cn") ||
			strings.Contains(sn, "apple") || strings.Contains(sn, "icloud") || strings.Contains(sn, "microsoft") {
			t.Errorf("%s draws Xray's REALITY target warning", sn)
		}
	}
}
