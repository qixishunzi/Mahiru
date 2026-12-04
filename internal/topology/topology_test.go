package topology

import (
	"fmt"
	"testing"

	"mahiru/internal/model"
	"mahiru/internal/portalloc"
)

func env() *Env {
	srv := func(id, ip string) *model.Server {
		return &model.Server{Base: model.Base{ID: id}, Name: id, PublicIPv4: ip, PortRangeStart: 20000, PortRangeEnd: 20100}
	}
	return &Env{
		ChainID: "chn_1",
		Servers: map[string]*model.Server{
			"entryA": srv("entryA", "198.51.100.1"), "entryB": srv("entryB", "198.51.100.2"),
			"relay1": srv("relay1", "203.0.113.1"), "relay2": srv("relay2", "203.0.113.2"),
			"land": srv("land", "192.0.2.10"),
		},
		ServerGroups: map[string][]string{"relays": {"relay1", "relay2"}},
		Nodes:        map[string]*model.Node{"nod_land": {Base: model.Base{ID: "nod_land"}, InboundID: model.Ptr("inb_land")}},
		Inbounds: map[string]*model.Inbound{"inb_land": {Base: model.Base{ID: "inb_land"}, ServerID: "land", Protocol: "vless", Port: 443, Enabled: true,
			Transport: model.J(model.TransportSpec{Type: "raw"})}},
		Usage:     map[string]portalloc.Usage{},
		PrevPorts: map[string]int{},
	}
}

func alloc() func(string, string, map[int]bool) (int, error) {
	next := map[string]int{}
	return func(sid, _ string, taken map[int]bool) (int, error) {
		p := 20000 + next[sid]
		for taken[p] {
			p++
		}
		next[sid] = p - 20000 + 1
		return p, nil
	}
}

func threeLayer() model.ChainGraph {
	return model.ChainGraph{
		Nodes: []model.ChainNode{
			{ID: "e", Kind: "entry", Label: "entry", Members: []model.ChainMember{{ServerID: "entryA"}, {ServerID: "entryB"}}, ListenPort: 8443},
			{ID: "r", Kind: "relay", Label: "relays", Members: []model.ChainMember{{ServerGroupID: "relays"}}},
			{ID: "x", Kind: "exit", Exit: &model.ChainExit{Type: "node", NodeID: "nod_land"}},
		},
		Edges: []model.ChainEdge{{ID: "e1", From: "e", To: "r", Protocol: "tcp"}, {ID: "e2", From: "r", To: "x", Protocol: "tcp"}},
	}
}

func TestValidateAndCompileMultiHop(t *testing.T) {
	g := threeLayer()
	if is := Validate(g, env()); hasErrors(is) {
		t.Fatalf("unexpected issues %+v", is)
	}
	p, err := Compile(g, env(), alloc())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rules) != 4 { // 2 entries + 2 relays
		t.Fatalf("expected 4 rules, got %d: %+v", len(p.Rules), p.Rules)
	}
	byServer := map[string]RulePlan{}
	for _, r := range p.Rules {
		byServer[r.ServerID] = r
	}
	ea := byServer["entryA"]
	if ea.ListenPort != 8443 || len(ea.Targets) != 2 || ea.Strategy != "weighted_round_robin" || !ea.HealthCheck.Enabled {
		t.Fatalf("entry rule wrong: %+v", ea)
	}
	r1 := byServer["relay1"]
	if len(r1.Targets) != 1 || r1.Targets[0].Address != "192.0.2.10" || r1.Targets[0].Port != 443 {
		t.Fatalf("relay must forward to the landing inbound: %+v", r1)
	}
	if ea.Targets[0].Port != r1.ListenPort && ea.Targets[1].Port != r1.ListenPort {
		t.Fatalf("entry targets must point at relay listen ports")
	}
	if len(p.Entries) != 2 || p.ExitNodeID != "nod_land" {
		t.Fatalf("entries/exit wrong: %+v", p)
	}
}

func TestCycleAndReachability(t *testing.T) {
	g := threeLayer()
	g.Nodes = append(g.Nodes, model.ChainNode{ID: "r2", Kind: "relay", Members: []model.ChainMember{{ServerID: "relay1"}}})
	g.Edges = append(g.Edges, model.ChainEdge{ID: "c1", From: "r", To: "r2"}, model.ChainEdge{ID: "c2", From: "r2", To: "r"})
	codes := map[string]bool{}
	for _, is := range Validate(g, env()) {
		codes[is.Code] = true
	}
	if !codes["cycle"] {
		t.Fatalf("cycle not detected: %v", codes)
	}
	g2 := threeLayer()
	g2.Nodes = append(g2.Nodes, model.ChainNode{ID: "orphan", Kind: "relay", Members: []model.ChainMember{{ServerID: "relay2"}}})
	g2.Edges = append(g2.Edges, model.ChainEdge{ID: "o1", From: "orphan", To: "x"})
	codes = map[string]bool{}
	for _, is := range Validate(g2, env()) {
		codes[is.Code] = true
	}
	if !codes["unreachable"] {
		t.Fatalf("unreachable layer not detected: %v", codes)
	}
}

func TestPortConflictAndProtocolMismatch(t *testing.T) {
	e := env()
	e.Usage["entryA"] = portalloc.Usage{"tcp/8443": {Kind: "inbound", ID: "inb_x", Name: "other"}}
	codes := map[string]bool{}
	for _, is := range Validate(threeLayer(), e) {
		codes[is.Code] = true
	}
	if !codes["port_conflict"] {
		t.Fatalf("port conflict not detected: %v", codes)
	}
	// hysteria2 exit is UDP only: a tcp chain must be rejected
	e2 := env()
	e2.Inbounds["inb_land"].Protocol = "hysteria2"
	codes = map[string]bool{}
	for _, is := range Validate(threeLayer(), e2) {
		codes[is.Code] = true
	}
	if !codes["protocol_mismatch"] {
		t.Fatalf("protocol mismatch not detected: %v", codes)
	}
}

func TestBranchWithBackupAndStablePorts(t *testing.T) {
	g := model.ChainGraph{
		Nodes: []model.ChainNode{
			{ID: "e", Kind: "entry", Members: []model.ChainMember{{ServerID: "entryA"}}},
			{ID: "x1", Kind: "exit", Exit: &model.ChainExit{Type: "node", NodeID: "nod_land"}},
			{ID: "x2", Kind: "exit", Exit: &model.ChainExit{Type: "address", Address: "192.0.2.99", Port: 443}},
		},
		Edges: []model.ChainEdge{{ID: "a", From: "e", To: "x1", Strategy: "failover"}, {ID: "b", From: "e", To: "x2", Backup: true}},
	}
	e := env()
	e.PrevPorts[EdgeKey("chn_1", "e", "entryA")] = 20050
	p, err := Compile(g, e, alloc())
	if err != nil {
		t.Fatal(err)
	}
	r := p.Rules[0]
	if r.ListenPort != 20050 {
		t.Fatalf("entry port must be reused for stability, got %d", r.ListenPort)
	}
	if len(r.Targets) != 2 || r.Targets[0].Backup || !r.Targets[1].Backup || r.Strategy != "failover" {
		t.Fatalf("branch targets wrong: %+v", r)
	}
}

func TestNftablesLimitsRejected(t *testing.T) {
	g := threeLayer()
	g.Nodes[0].Engine = "nftables"
	g.Nodes[0].SpeedLimitBps = 1000
	found := false
	for _, is := range Validate(g, nil) {
		if is.Code == "engine_capability" {
			found = true
		}
	}
	if !found {
		t.Fatal("nftables limits must be rejected")
	}
	_ = fmt.Sprint()
}

// A landing server behind NAT (no public address) is reached through a
// WireGuard tunnel it keeps up to the relay: only the relay with the tunnel
// forwards to the tunnel address; without any tunnel it cannot compile.
func TestReverseTunnelToNATLanding(t *testing.T) {
	g := threeLayer()
	e := env()
	e.Servers["land"].PublicIPv4 = ""
	e.Tunnels = map[[2]string]string{{"relay1", "land"}: "10.66.0.2", {"relay2", "land"}: "10.66.1.2"}
	p, err := Compile(g, e, alloc())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Rules {
		switch r.ServerID {
		case "relay1":
			if r.Targets[0].Address != "10.66.0.2" {
				t.Fatalf("relay1 must use its tunnel: %+v", r.Targets)
			}
		case "relay2":
			if r.Targets[0].Address != "10.66.1.2" {
				t.Fatalf("relay2 must use its tunnel: %+v", r.Targets)
			}
		case "entryA":
			if r.Targets[0].Address != "203.0.113.1" && r.Targets[0].Address != "203.0.113.2" {
				t.Fatalf("entries still reach the relays at their public addresses: %+v", r.Targets)
			}
		}
	}
	delete(e.Tunnels, [2]string{"relay2", "land"})
	if _, err := Compile(g, e, alloc()); err == nil {
		t.Fatal("a relay without a tunnel cannot reach a landing with no address")
	}
}

// An edge that names a load balancing policy takes its strategy, parameters
// and health check.
func TestEdgeLBPolicy(t *testing.T) {
	g := threeLayer()
	g.Edges[0].LBPolicyID = "lbp_1"
	e := env()
	e.LBPolicies = map[string]*model.LBPolicy{"lbp_1": {Base: model.Base{ID: "lbp_1"}, Strategy: "lowest_latency",
		Params:      model.J(model.LBParams{HysteresisPct: 20}),
		HealthCheck: model.J(model.HealthCheckSpec{Enabled: true, Kind: "http", IntervalSec: 5})}}
	p, err := Compile(g, e, alloc())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Rules {
		if r.GraphNodeID != "e" {
			if r.Strategy == "lowest_latency" {
				t.Fatalf("the policy belongs to the entry layer only: %+v", r)
			}
			continue
		}
		if r.Strategy != "lowest_latency" || r.LB.HysteresisPct != 20 || r.HealthCheck.Kind != "http" || r.HealthCheck.IntervalSec != 5 {
			t.Fatalf("entry rule did not take the policy: %+v", r)
		}
	}
}
