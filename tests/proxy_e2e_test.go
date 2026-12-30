package tests

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agent"
	"github.com/qixishunzi/Mahiru-Agent/agent/xrayrt"
	"mahiru/internal/model"
	"mahiru/internal/node"
	"mahiru/internal/server"
	"mahiru/pkg/secret"
)

// selfSigned returns a certificate for name plus the hex SHA-256 of its DER
// (Xray's pinnedPeerCertSha256).
func selfSigned(t *testing.T, name string) (certPEM, keyPEM, pin string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	sum := sha256.Sum256(der)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})), hex.EncodeToString(sum[:])
}

func startAgent(t *testing.T, base, dir string, srvID string, tok string) context.CancelFunc {
	t.Helper()
	reg, err := agent.Register(context.Background(), base, tok, "test", agent.HostInfo(), nil)
	if err != nil {
		t.Fatal(err)
	}
	acfg := &agent.Config{PanelURL: base, ServerID: reg.ServerID, Credential: reg.Credential, WSURL: reg.WSURL, PollURL: reg.PollURL,
		Mode: "ws", DataDir: filepath.Join(dir, "agent")}
	if err := acfg.Save(filepath.Join(dir, "agent.json")); err != nil {
		t.Fatal(err)
	}
	acfg, _ = agent.LoadConfig(filepath.Join(dir, "agent.json"))
	ag, err := agent.New(acfg, agent.NewLogBuffer())
	if err != nil {
		t.Fatal(err)
	}
	return runAgent(t, ag)
}

// fetchVia downloads n bytes from origin through an HTTP proxy port.
func fetchVia(proxyPort int, origin string, n int) (int64, time.Duration, error) {
	pu, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(proxyPort))
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 20 * time.Second}
	start := time.Now()
	resp, err := c.Get(origin + "/?n=" + strconv.Itoa(n))
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	got, err := io.Copy(io.Discard, resp.Body)
	return got, time.Since(start), err
}

// lab is a panel with one agent (embedded Xray) and a VLESS + TLS node on
// loopback, a user with a plan on that node and a VLESS client in this test
// process (HTTP proxy on clientPort). origin serves /?n=<bytes>.
type lab struct {
	p          *runningPanel
	srv        model.Server
	node       model.Node
	user       model.User
	ent        model.UserEntitlement
	origin     *httptest.Server
	clientPort int
	nodePort   int
	uuid, pin  string
	base       string // panel URL
}

func newLab(t *testing.T, quota int64) *lab {
	t.Helper()
	dir := t.TempDir()
	port := freePort(t)
	p := startPanel(t, filepath.Join(dir, "panel"), port)
	t.Cleanup(p.stop)
	db := p.app.DB
	base := "http://127.0.0.1:" + strconv.Itoa(port)

	srv := model.Server{Name: "lab-x", Status: model.ServerPending, PortRangeStart: 20000, PortRangeEnd: 40000, PublicIPv4: "127.0.0.1"}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	tok, _, err := p.app.Hub.CreateRegistrationToken(srv.ID, "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	stopAgent := startAgent(t, base, dir, srv.ID, tok)
	t.Cleanup(stopAgent)
	waitFor(t, "agent online", 10*time.Second, func() bool {
		var s model.Server
		db.Where("id = ?", srv.ID).Take(&s)
		return s.Status == model.ServerOnline && s.AppliedRevision > 0
	})

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		chunk := make([]byte, 32<<10)
		for n > 0 {
			k := min(n, len(chunk))
			if _, err := w.Write(chunk[:k]); err != nil {
				return
			}
			n -= k
		}
	}))
	t.Cleanup(origin.Close)

	certPEM, keyPEM, pin := selfSigned(t, "lab.example.com")
	cert := model.Certificate{Name: "lab", Domains: model.J([]string{"lab.example.com"}), Source: "import", CertPEM: certPEM,
		KeyPEM: secret.String(keyPEM), Status: "valid", Version: 1}
	if err := db.Create(&cert).Error; err != nil {
		t.Fatal(err)
	}
	xi, err := server.EnsureXray(db, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	ip := freePort(t)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: xi.ID, Name: "lab-vless", Tag: "in-lab", Protocol: "vless", Listen: "127.0.0.1",
		Port: ip, Enabled: true, Transport: model.J(model.TransportSpec{Type: "raw"}),
		Security: model.J(model.SecuritySpec{Type: "tls", CertificateID: cert.ID, ServerNames: []string{"lab.example.com"}}),
		Settings: model.J(map[string]any{})}
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	node := model.Node{Name: "lab", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true,
		BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1, Host: "127.0.0.1", Port: ip}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	// Xray blocks private targets for proxied users by default; the lab origin
	// is on loopback, so the global default route uses a freedom outbound that
	// allows exactly that address.
	ob := model.Outbound{ServerID: &srv.ID, Name: "lab-direct", Tag: "lab-direct", Kind: model.OutboundCustom, Enabled: true,
		Custom: model.J(map[string]any{"protocol": "freedom", "settings": map[string]any{
			"firewall": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.1/32"}}}}})}
	if err := db.Create(&ob).Error; err != nil {
		t.Fatal(err)
	}
	pol := model.RoutingPolicy{Name: "global", Scope: model.ScopeGlobal, Inherit: true, Enabled: true,
		DefaultAction: model.J(model.RouteAction{Type: "outbound", OutboundID: ob.ID})}
	if err := db.Create(&pol).Error; err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "lab-user", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	exp := time.Now().UTC().Add(24 * time.Hour)
	ent := model.UserEntitlement{UserID: u.ID, PlanID: "pln_lab", TrafficLimit: quota, StartsAt: time.Now().UTC().Add(-time.Hour),
		ExpiresAt: &exp, Status: model.EntActive, Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{node.ID}, RatioNum: 1, RatioDen: 1})}
	if err := db.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}
	p.app.Desired.Invalidate(srv.ID)

	var cred model.UserCredential
	waitFor(t, "user credential", 10*time.Second, func() bool {
		return db.Where("user_id = ? AND node_id = ?", u.ID, node.ID).Take(&cred).Error == nil
	})
	waitFor(t, "node listening on the agent's embedded Xray", 20*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(ip), 300*time.Millisecond)
		if err == nil {
			c.Close()
		}
		return err == nil
	})

	// a VLESS + TLS client (Xray in this test process) that pins the
	// self-signed certificate
	cp := freePort(t)
	clientCfg, _ := json.Marshal(map[string]any{
		"log":      map[string]any{"loglevel": "warning", "access": "none"},
		"inbounds": []any{map[string]any{"tag": "http", "listen": "127.0.0.1", "port": cp, "protocol": "http"}},
		"outbounds": []any{map[string]any{"tag": "proxy", "protocol": "vless",
			"settings": map[string]any{"address": "127.0.0.1", "port": ip, "id": cred.UUID.Plain(), "encryption": "none"},
			"streamSettings": map[string]any{"network": "raw", "security": "tls",
				"tlsSettings": map[string]any{"serverName": "lab.example.com", "pinnedPeerCertSha256": pin}}}},
	})
	client := xrayrt.New()
	t.Cleanup(func() { client.Stop() })
	if _, err := client.Apply(clientCfg, false); err != nil {
		t.Fatal(err)
	}
	return &lab{p: p, srv: srv, node: node, user: u, ent: ent, origin: origin, clientPort: cp, nodePort: ip, uuid: cred.UUID.Plain(), pin: pin, base: base}
}

// client starts another client of the same user whose connections to the
// node come from sendThrough (another loopback address = another device);
// it returns its HTTP proxy port.
func (l *lab) client(t *testing.T, sendThrough string) int {
	t.Helper()
	cp := freePort(t)
	cfg, _ := json.Marshal(map[string]any{
		"log":      map[string]any{"loglevel": "warning", "access": "none"},
		"inbounds": []any{map[string]any{"tag": "http", "listen": "127.0.0.1", "port": cp, "protocol": "http"}},
		"outbounds": []any{map[string]any{"tag": "proxy", "protocol": "vless", "sendThrough": sendThrough,
			"settings": map[string]any{"address": "127.0.0.1", "port": l.nodePort, "id": l.uuid, "encryption": "none"},
			"streamSettings": map[string]any{"network": "raw", "security": "tls",
				"tlsSettings": map[string]any{"serverName": "lab.example.com", "pinnedPeerCertSha256": l.pin}}}},
	})
	c := xrayrt.New()
	t.Cleanup(func() { c.Stop() })
	if _, err := c.Apply(cfg, false); err != nil {
		t.Fatal(err)
	}
	return cp
}

func (l *lab) fetch(n int) (int64, time.Duration, error) {
	return fetchVia(l.clientPort, l.origin.URL, n)
}

// apply rebuilds the server's state after a change made in the database.
func (l *lab) apply() { l.p.app.Desired.Invalidate(l.srv.ID) }

// Use the shared address verbatim as an HTTP client's proxy. This catches
// links that only change the scheme but leave the credentials Base64-encoded.
func TestSOCKS5ShareConnection(t *testing.T) {
	l := newLab(t, 10<<20)
	db := l.p.app.DB
	var entry model.Inbound
	if err := db.Take(&entry, "id = ?", *l.node.InboundID).Error; err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{ServerID: l.srv.ID, CoreInstanceID: entry.CoreInstanceID, Name: "SOCKS5", Tag: "in-socks", Protocol: "socks",
		Listen: "127.0.0.1", Port: freePort(t), Enabled: true, Transport: model.J(model.TransportSpec{Type: "raw"}),
		Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{"udp": true})}
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	n := model.Node{Name: "SOCKS5", Type: model.NodeDirect, ServerID: &l.srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true,
		BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1, Host: ib.Listen, Port: ib.Port}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	l.ent.Snapshot.V.NodeIDs = append(l.ent.Snapshot.V.NodeIDs, n.ID)
	if err := db.Model(&l.ent).Update("snapshot", l.ent.Snapshot).Error; err != nil {
		t.Fatal(err)
	}
	spec, name, err := node.BuildForUser(db, n.ID, l.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	link, err := node.ShareURI(name, spec)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "socks5" || u.User == nil || u.Fragment != "" || u.Host != net.JoinHostPort(ib.Listen, strconv.Itoa(ib.Port)) {
		t.Fatal("invalid SOCKS5 proxy URL")
	}
	l.apply()
	waitFor(t, "SOCKS5 inbound", 20*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", u.Host, 300*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
		return true
	})
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	resp, err := client.Get(l.origin.URL + "/?n=1024")
	if err != nil {
		t.Fatal("SOCKS5 proxy request failed")
	}
	defer resp.Body.Close()
	if size, err := io.Copy(io.Discard, resp.Body); err != nil || size != 1024 {
		t.Fatal("incomplete response through shared SOCKS5 proxy")
	}
}

// TestPanelAgentProxyBillingAndLimits drives the whole product path with the
// Xray built into the agent: a VLESS + TLS node created in the panel, a user
// with a plan, a real VLESS client, billing of the user's traffic, a speed
// limit applied live, and revocation when the quota is exhausted.
func TestPanelAgentProxyBillingAndLimits(t *testing.T) {
	l := newLab(t, 50<<20)
	db := l.p.app.DB

	// 1. traffic flows through the node and is billed to the user
	if got, _, err := l.fetch(1_000_000); err != nil || got != 1_000_000 {
		t.Fatalf("download through the node: %d %v", got, err)
	}
	usedDown := func() int64 {
		var e model.UserEntitlement
		db.Where("id = ?", l.ent.ID).Take(&e)
		return e.UsedDown
	}
	waitFor(t, "user traffic billed", 60*time.Second, func() bool { return usedDown() >= 1_000_000 })
	t.Logf("billed down: %d bytes", usedDown())

	// 2. a user speed limit (4 Mbit/s = 500 KB/s) reaches the agent without a
	// redeploy and slows the download down
	if err := db.Model(&model.User{}).Where("id = ?", l.user.ID).Update("speed_down_bps", 4_000_000).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	var limited time.Duration
	waitFor(t, "speed limit enforced", 30*time.Second, func() bool {
		got, el, err := l.fetch(1_500_000)
		limited = el
		return err == nil && got == 1_500_000 && el > 2*time.Second
	})
	t.Logf("1.5 MB at 4 Mbit/s took %v", limited)

	// 3. quota exhausted: access is revoked on the server
	if err := db.Model(&model.UserEntitlement{}).Where("id = ?", l.ent.ID).
		Updates(map[string]any{"used_down": int64(50 << 20), "status": model.EntExhausted}).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	waitFor(t, "access revoked", 30*time.Second, func() bool {
		got, _, err := l.fetch(10_000)
		return err != nil || got != 10_000
	})
}
