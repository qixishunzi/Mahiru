package forward

import (
	"errors"
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/portalloc"
	"mahiru/internal/topology"
	"mahiru/pkg/secret"
)

func relayDB(t *testing.T) *gorm.DB {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func badField(err error, field string) bool {
	var he *httpx.Error
	if !errors.As(err, &he) {
		return false
	}
	for _, d := range he.Details {
		if d.Field == field {
			return true
		}
	}
	return false
}

// The relay form becomes a forward chain entry → relays → landing node that
// the topology compiler turns into one forward rule per relay server.
func TestQuickRelayGraph(t *testing.T) {
	db := relayDB(t)
	srv := func(name, ip string) model.Server {
		s := model.Server{Name: name, PublicIPv4: ip, PortRangeStart: 20000, PortRangeEnd: 20100, Status: "online"}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	gz, sh, hk := srv("广州", "198.51.100.1"), srv("上海", "198.51.100.2"), srv("香港", "192.0.2.10")
	mk := func(proto, transport string, port int) model.Node {
		ib := model.Inbound{ServerID: hk.ID, Name: proto, Tag: "in-" + proto, Protocol: proto, Port: port, Enabled: true,
			Transport: model.J(model.TransportSpec{Type: transport})}
		if err := db.Create(&ib).Error; err != nil {
			t.Fatal(err)
		}
		n := model.Node{Name: "香港 " + proto, Type: model.NodeDirect, ServerID: &hk.ID, InboundID: &ib.ID, Enabled: true}
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	vless, hy2 := mk("vless", "raw", 443), mk("hysteria2", "raw", 8443)
	m := &module{d: &deps.Deps{DB: db}}

	g, name, err := m.quickRelayGraph(quickRelayInput{TargetNodeID: vless.ID, ServerIDs: []string{gz.ID, sh.ID}, ListenPort: 20050})
	if err != nil {
		t.Fatal(err)
	}
	if name != "广州 → 香港 vless" || len(g.Nodes) != 3 || len(g.Edges) != 2 || !g.Options.CreateNodes {
		t.Fatalf("graph: %q %+v", name, g)
	}
	if g.Nodes[0].Kind != "entry" || g.Nodes[0].ListenPort != 20050 || g.Nodes[1].Kind != "relay" || g.Nodes[2].Exit.NodeID != vless.ID {
		t.Fatalf("hops: %+v", g.Nodes)
	}
	if g.Edges[0].Protocol != "tcp" {
		t.Fatalf("VLESS relays TCP, got %q", g.Edges[0].Protocol)
	}

	// the graph is valid and compiles to a rule on each relay server
	var ib model.Inbound
	db.Where("id = ?", model.Deref(vless.InboundID)).Take(&ib)
	env := &topology.Env{ChainID: "chn_t", Servers: map[string]*model.Server{gz.ID: &gz, sh.ID: &sh, hk.ID: &hk},
		Nodes: map[string]*model.Node{vless.ID: &vless}, Inbounds: map[string]*model.Inbound{ib.ID: &ib},
		Usage: map[string]portalloc.Usage{}, PrevPorts: map[string]int{}}
	for _, is := range topology.Validate(g, env) {
		if is.Level == "error" {
			t.Fatalf("topology issue: %+v", is)
		}
	}
	next := 20000
	plan, err := topology.Compile(g, env, func(string, string, map[int]bool) (int, error) { next++; return next, nil })
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]topology.RulePlan{}
	for _, r := range plan.Rules {
		rules[r.ServerID] = r
	}
	if len(plan.Rules) != 2 || rules[gz.ID].ListenPort != 20050 || plan.ExitNodeID != vless.ID {
		t.Fatalf("plan: %+v", plan)
	}
	last := rules[sh.ID].Targets
	if len(last) != 1 || last[0].Port != 443 {
		t.Fatalf("last hop must forward to the landing inbound: %+v", last)
	}

	// Hysteria 2 is UDP: the relay forwards UDP
	g, _, err = m.quickRelayGraph(quickRelayInput{TargetNodeID: hy2.ID, ServerIDs: []string{gz.ID}, Name: "广州 HY2"})
	if err != nil || g.Edges[0].Protocol != "udp" || g.Options.NodeNamePrefix != "广州 HY2" {
		t.Fatalf("hy2 relay: %v %+v", err, g.Edges)
	}

	// a typed address: forwarding only (no node), the chosen protocol, any server may relay
	g, name, err = m.quickRelayGraph(quickRelayInput{TargetAddress: "203.0.113.7", TargetPort: 8443, Protocol: "both", ServerIDs: []string{gz.ID, hk.ID}})
	if err != nil || g.Options.CreateNodes || name != "广州 → 203.0.113.7:8443" || g.Edges[1].Protocol != "both" {
		t.Fatalf("address relay: %v %q %+v", err, name, g)
	}
	if x := g.Nodes[2].Exit; x == nil || x.Type != "address" || x.Address != "203.0.113.7" || x.Port != 8443 {
		t.Fatalf("address exit: %+v", g.Nodes[2])
	}
	plan, err = topology.Compile(g, env, func(string, string, map[int]bool) (int, error) { next++; return next, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Rules {
		if r.ServerID == hk.ID && (len(r.Targets) != 1 || r.Targets[0].Address != "203.0.113.7" || r.Targets[0].Port != 8443) {
			t.Fatalf("last hop must forward to the typed address: %+v", r.Targets)
		}
	}
	if g, _, err := m.quickRelayGraph(quickRelayInput{TargetAddress: "[2001:db8::1]", TargetPort: 443, ServerIDs: []string{gz.ID}}); err != nil || g.Nodes[1].Exit.Address != "2001:db8::1" || g.Edges[0].Protocol != "tcp" {
		t.Fatalf("IPv6 address: %v %+v", err, g)
	}
	for _, bad := range []quickRelayInput{
		{TargetAddress: "https://x.example", TargetPort: 443, ServerIDs: []string{gz.ID}},
		{TargetAddress: "x.example:443", TargetPort: 443, ServerIDs: []string{gz.ID}},
	} {
		if _, _, err := m.quickRelayGraph(bad); !badField(err, "target_address") {
			t.Fatalf("%q accepted: %v", bad.TargetAddress, err)
		}
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetAddress: "x.example", ServerIDs: []string{gz.ID}}); !badField(err, "target_port") {
		t.Fatalf("missing port: %v", err)
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetAddress: "x.example", TargetPort: 1, Protocol: "sctp", ServerIDs: []string{gz.ID}}); !badField(err, "protocol") {
		t.Fatalf("bad protocol: %v", err)
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{ServerIDs: []string{gz.ID}}); !badField(err, "target_node_id") {
		t.Fatalf("no target: %v", err)
	}

	// refusals
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetNodeID: vless.ID, ServerIDs: []string{hk.ID}}); !badField(err, "server_ids") {
		t.Fatalf("landing server as relay: %v", err)
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetNodeID: vless.ID, ServerIDs: []string{gz.ID, gz.ID}}); !badField(err, "server_ids") {
		t.Fatalf("duplicate relay: %v", err)
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetNodeID: vless.ID}); !badField(err, "server_ids") {
		t.Fatalf("no relay: %v", err)
	}
	if _, _, err := m.quickRelayGraph(quickRelayInput{TargetNodeID: "nod_missing", ServerIDs: []string{gz.ID}}); !badField(err, "target_node_id") {
		t.Fatalf("unknown landing: %v", err)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1": true, "127.5.5.5": true, "::1": true, "[::1]": true, "localhost": true,
		"LOCALHOST": true, "1.1.1.1": false, "example.com": false, "10.0.0.1": false} {
		if got := isLoopback(addr); got != want {
			t.Errorf("isLoopback(%q) = %v", addr, got)
		}
	}
}

// Nodes on one inbound (a parent and its routed sub-nodes) can follow a
// relay together: only those are accepted, with their addresses kept to be
// restored when the relay goes away.
func TestRelatedNodes(t *testing.T) {
	db := relayDB(t)
	mk := func(n model.Node) model.Node {
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	parent := mk(model.Node{Name: "socks", InboundID: model.Ptr("inb_1"), Enabled: true})
	east := mk(model.Node{Name: "us-east", InboundID: model.Ptr("inb_1"), ParentNodeID: &parent.ID, Enabled: true})
	west := mk(model.Node{Name: "us-west", InboundID: model.Ptr("inb_1"), ParentNodeID: &parent.ID, Host: "node.example.com", Enabled: true})
	other := mk(model.Node{Name: "elsewhere", InboundID: model.Ptr("inb_2"), Enabled: true})
	relayed := mk(model.Node{Name: "relay of socks", TargetNodeID: &parent.ID, Enabled: true})
	_ = relayed

	got := map[string]bool{}
	for _, r := range RelatedNodes(db, &east) {
		got[r.Name] = true
	}
	if len(got) != 2 || !got["socks"] || !got["us-west"] {
		t.Fatalf("related of us-east: %v", got)
	}
	m := &module{d: &deps.Deps{DB: db}}
	rel, err := m.relatedFor(quickRelayInput{TargetNodeID: east.ID, RelatedNodeIDs: []string{parent.ID, west.ID}})
	if err != nil || len(rel) != 2 || rel[1].Host != "node.example.com" {
		t.Fatalf("related %+v %v", rel, err)
	}
	if _, err := m.relatedFor(quickRelayInput{TargetNodeID: east.ID, RelatedNodeIDs: []string{other.ID}}); !badField(err, "related_node_ids") {
		t.Fatalf("a node on another inbound must be refused: %v", err)
	}
	// moved onto an entry, then restored
	db.Model(&model.Node{}).Where("id IN ?", []string{parent.ID, west.ID}).Updates(map[string]any{"host": "203.0.113.7", "port": 30001})
	RestoreRelated(db, &model.ForwardChain{RelatedNodes: model.J(rel)})
	var w model.Node
	db.Where("id = ?", west.ID).Take(&w)
	if w.Host != "node.example.com" || w.Port != 0 {
		t.Fatalf("not restored: %s:%d", w.Host, w.Port)
	}
}
