// Package topology validates forward-chain graphs and compiles them into
// per-server forward rules. It is pure logic over an in-memory environment so
// it can be tested exhaustively; persistence and deployment live in the
// forward module.
package topology

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"mahiru/internal/model"
	"mahiru/internal/portalloc"
	"mahiru/internal/protocol"
)

// Issue is a validation finding.
type Issue struct {
	Level   string `json:"level"` // error | warning
	Code    string `json:"code"`
	Message string `json:"message"`
	NodeID  string `json:"node_id,omitempty"`
	EdgeID  string `json:"edge_id,omitempty"`
}

// Env is the environment a graph is validated and compiled against.
type Env struct {
	Servers       map[string]*model.Server
	ServerGroups  map[string][]string // group id -> server ids
	Nodes         map[string]*model.Node
	Inbounds      map[string]*model.Inbound
	ExternalNodes map[string]*model.ExternalNode
	Usage         map[string]portalloc.Usage // server id -> ports used by others (this chain excluded)
	PrevPorts     map[string]int             // edge key -> previously allocated entry port (stability)
	Writable      func(serverID string) bool // permission check
	ChainID       string
	// Tunnels: {from, to} server -> to's address on a WireGuard private link
	// between them. A hop to a server it has a tunnel to forwards to that
	// address, so the target can sit behind NAT with no public address (the
	// target dials out to keep the tunnel up: a reverse tunnel).
	Tunnels map[[2]string]string
	// LBPolicies: the reusable load balancing policies an edge may name
	// (its strategy, parameters and health check replace the edge's own)
	LBPolicies map[string]*model.LBPolicy
}

// hasTunnelTo reports whether some server reaches serverID through a tunnel.
func (e *Env) hasTunnelTo(serverID string) bool {
	for k := range e.Tunnels {
		if k[1] == serverID {
			return true
		}
	}
	return false
}

// Endpoint is a resolved hop member.
type Endpoint struct {
	ServerID string `json:"server_id,omitempty"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Weight   int    `json:"weight,omitempty"`
	Backup   bool   `json:"backup,omitempty"`
}

// RulePlan is a compiled forward rule.
type RulePlan struct {
	ServerID      string                `json:"server_id"`
	GraphNodeID   string                `json:"graph_node_id"`
	EdgeKey       string                `json:"edge_key"`
	Name          string                `json:"name"`
	Protocol      string                `json:"protocol"`
	ListenPort    int                   `json:"listen_port"`
	Targets       []model.ForwardTarget `json:"targets"`
	Strategy      string                `json:"strategy"`
	Engine        string                `json:"engine"`
	SpeedLimitBps int64                 `json:"speed_limit_bps"`
	ConnLimit     int                   `json:"conn_limit"`
	QuotaBytes    int64                 `json:"quota_bytes"`
	HealthCheck   model.HealthCheckSpec `json:"health_check"`
	LB            model.LBParams        `json:"lb_params"`
	IdleTimeout   int                   `json:"idle_timeout_sec"`
	ProxyProtocol int                   `json:"proxy_protocol"`
	ConnectMs     int                   `json:"connect_timeout_ms"`
	Entry         bool                  `json:"entry"`
}

// Plan is the compiled chain.
type Plan struct {
	Rules      []RulePlan `json:"rules"`
	Entries    []Endpoint `json:"entries"`                // public entry endpoints (for node creation)
	Exit       *Endpoint  `json:"exit,omitempty"`         // single exit (when exactly one)
	ExitNodeID string     `json:"exit_node_id,omitempty"` // landing node when the exit is a node
}

func errI(code, msg string, nodeID, edgeID string) Issue {
	return Issue{Level: "error", Code: code, Message: msg, NodeID: nodeID, EdgeID: edgeID}
}

// Validate checks the graph; it returns all issues found.
func Validate(g model.ChainGraph, env *Env) []Issue {
	var issues []Issue
	nodes := map[string]*model.ChainNode{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.ID == "" {
			issues = append(issues, errI("invalid_node", "node without id", "", ""))
			continue
		}
		if _, dup := nodes[n.ID]; dup {
			issues = append(issues, errI("duplicate_node", "duplicate node id "+n.ID, n.ID, ""))
		}
		nodes[n.ID] = n
		switch n.Kind {
		case "entry", "relay":
			if len(n.Members) == 0 {
				issues = append(issues, errI("empty_layer", fmt.Sprintf("%s layer %q has no servers", n.Kind, label(n)), n.ID, ""))
			}
			if n.Engine != "" && n.Engine != "userspace" && n.Engine != "nftables" {
				issues = append(issues, errI("invalid_engine", "unknown forward engine "+n.Engine, n.ID, ""))
			}
			if n.Engine == "nftables" && (n.SpeedLimitBps > 0 || n.ConnLimit > 0 || n.QuotaBytes > 0) {
				issues = append(issues, errI("engine_capability", "the nftables engine cannot enforce speed, connection or quota limits; use the userspace engine", n.ID, ""))
			}
			if n.ListenPort < 0 || n.ListenPort > 65535 {
				issues = append(issues, errI("invalid_port", "invalid listen port", n.ID, ""))
			}
		case "exit":
			if n.Exit == nil {
				issues = append(issues, errI("missing_exit", fmt.Sprintf("exit %q has no target", label(n)), n.ID, ""))
			}
		default:
			issues = append(issues, errI("invalid_kind", "node kind must be entry, relay or exit", n.ID, ""))
		}
	}
	out := map[string][]model.ChainEdge{}
	in := map[string][]model.ChainEdge{}
	edgeIDs := map[string]bool{}
	for _, e := range g.Edges {
		if edgeIDs[e.ID] {
			issues = append(issues, errI("duplicate_edge", "duplicate edge id "+e.ID, "", e.ID))
		}
		edgeIDs[e.ID] = true
		f, okf := nodes[e.From]
		t, okt := nodes[e.To]
		if !okf || !okt {
			issues = append(issues, errI("dangling_edge", "edge references a missing node", "", e.ID))
			continue
		}
		if f.Kind == "exit" {
			issues = append(issues, errI("invalid_edge", "edges cannot start at an exit", "", e.ID))
		}
		if t.Kind == "entry" {
			issues = append(issues, errI("invalid_edge", "edges cannot end at an entry", "", e.ID))
		}
		if e.From == e.To {
			issues = append(issues, errI("self_loop", "edge connects a node to itself", e.From, e.ID))
		}
		switch e.Protocol {
		case "", "tcp", "udp", "both":
		default:
			issues = append(issues, errI("invalid_protocol", "edge protocol must be tcp, udp or both", "", e.ID))
		}
		out[e.From] = append(out[e.From], e)
		in[e.To] = append(in[e.To], e)
	}
	// cycles (DFS three-colour)
	color := map[string]int{}
	var cyc bool
	var visit func(id string)
	visit = func(id string) {
		color[id] = 1
		for _, e := range out[id] {
			switch color[e.To] {
			case 0:
				visit(e.To)
			case 1:
				if !cyc {
					issues = append(issues, errI("cycle", "the graph contains a forwarding loop", e.To, e.ID))
				}
				cyc = true
			}
		}
		color[id] = 2
	}
	for id := range nodes {
		if color[id] == 0 {
			visit(id)
		}
	}
	// reachability
	var entries, exits int
	reach := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if reach[id] {
			return
		}
		reach[id] = true
		for _, e := range out[id] {
			walk(e.To)
		}
	}
	for id, n := range nodes {
		if n.Kind == "entry" {
			entries++
			walk(id)
		}
		if n.Kind == "exit" {
			exits++
		}
	}
	if entries == 0 {
		issues = append(issues, errI("no_entry", "the chain needs at least one entry", "", ""))
	}
	if exits == 0 {
		issues = append(issues, errI("no_exit", "the chain needs at least one exit", "", ""))
	}
	for id, n := range nodes {
		if !reach[id] && n.Kind != "entry" {
			issues = append(issues, errI("unreachable", fmt.Sprintf("%q is not reachable from any entry", label(n)), id, ""))
		}
		if n.Kind != "exit" && len(out[id]) == 0 {
			issues = append(issues, errI("dead_end", fmt.Sprintf("%q has no outgoing connection", label(n)), id, ""))
		}
	}
	if !cyc {
		// every entry must reach an exit
		for id, n := range nodes {
			if n.Kind == "entry" && !reachesExit(id, nodes, out, map[string]bool{}) {
				issues = append(issues, errI("no_path", fmt.Sprintf("entry %q cannot reach an exit", label(n)), id, ""))
			}
		}
	}
	if env == nil {
		return issues
	}
	// resources, permissions, addresses, protocol compatibility
	for id, n := range nodes {
		if n.Kind == "exit" && n.Exit != nil {
			issues = append(issues, validateExit(n, env, in[id])...)
			continue
		}
		for _, mem := range n.Members {
			for _, sid := range expand(mem, env) {
				srv, ok := env.Servers[sid]
				if !ok {
					issues = append(issues, errI("missing_server", "server "+sid+" not found", id, ""))
					continue
				}
				if env.Writable != nil && !env.Writable(sid) {
					issues = append(issues, errI("forbidden", "no permission to modify server "+srv.Name, id, ""))
				}
				if srv.Maintenance {
					issues = append(issues, Issue{Level: "warning", Code: "maintenance", Message: "server " + srv.Name + " is in maintenance", NodeID: id})
				}
				if mem.Address == "" && srv.CommAddress == "" && srv.PublicIPv4 == "" && srv.PublicIPv6 == "" && len(in[id]) > 0 {
					issues = append(issues, errI("no_address", "server "+srv.Name+" has no reachable address for the previous hop", id, ""))
				}
				if n.Engine == "nftables" && !srv.Capabilities.V.Nftables {
					issues = append(issues, errI("engine_unavailable", "nftables is not available on "+srv.Name, id, ""))
				}
				if n.ListenPort > 0 {
					if u := env.Usage[sid]; u != nil {
						if cf := u.Conflicts(layerProto(out[id]), n.ListenPort, 1); len(cf) > 0 {
							issues = append(issues, errI("port_conflict", fmt.Sprintf("port %d on %s conflicts with %s", n.ListenPort, srv.Name, portalloc.Describe(cf)), id, ""))
						}
					}
				}
			}
		}
		if mem := n.Members; len(mem) > 0 && len(expandAll(mem, env)) == 0 {
			issues = append(issues, errI("empty_layer", fmt.Sprintf("server group(s) of %q are empty", label(n)), id, ""))
		}
	}
	return issues
}

func reachesExit(id string, nodes map[string]*model.ChainNode, out map[string][]model.ChainEdge, seen map[string]bool) bool {
	if seen[id] {
		return false
	}
	seen[id] = true
	if nodes[id] != nil && nodes[id].Kind == "exit" {
		return true
	}
	for _, e := range out[id] {
		if reachesExit(e.To, nodes, out, seen) {
			return true
		}
	}
	return false
}

func label(n *model.ChainNode) string {
	if n.Label != "" {
		return n.Label
	}
	return n.ID
}

func layerProto(edges []model.ChainEdge) string {
	tcp, udp := false, false
	for _, e := range edges {
		switch e.Protocol {
		case "", "tcp":
			tcp = true
		case "udp":
			udp = true
		case "both":
			tcp, udp = true, true
		}
	}
	switch {
	case tcp && udp:
		return "both"
	case udp:
		return "udp"
	}
	return "tcp"
}

func validateExit(n *model.ChainNode, env *Env, incoming []model.ChainEdge) []Issue {
	var issues []Issue
	x := n.Exit
	needUDP, needTCP := false, false
	for _, e := range incoming {
		switch e.Protocol {
		case "udp":
			needUDP = true
		case "both":
			needUDP, needTCP = true, true
		default:
			needTCP = true
		}
	}
	checkProto := func(proto, transport string) {
		netw := protocol.ListenNetwork(proto, transport)
		if needUDP && !protocol.UsesUDP(netw) {
			issues = append(issues, errI("protocol_mismatch", fmt.Sprintf("exit protocol %s does not use UDP but the chain forwards UDP", proto), n.ID, ""))
		}
		if needTCP && !protocol.UsesTCP(netw) {
			issues = append(issues, errI("protocol_mismatch", fmt.Sprintf("exit protocol %s is UDP-only (QUIC); set the chain edges to udp", proto), n.ID, ""))
		}
	}
	switch x.Type {
	case "node":
		nd, ok := env.Nodes[x.NodeID]
		if !ok {
			return append(issues, errI("missing_node", "exit node not found", n.ID, ""))
		}
		ibID := model.Deref(nd.InboundID)
		ib, ok := env.Inbounds[ibID]
		if !ok {
			return append(issues, errI("missing_inbound", "exit node has no inbound (relay nodes cannot be exits)", n.ID, ""))
		}
		checkProto(ib.Protocol, ib.Transport.V.Type)
		if !ib.Enabled {
			issues = append(issues, Issue{Level: "warning", Code: "disabled", Message: "exit inbound is disabled", NodeID: n.ID})
		}
	case "inbound":
		ib, ok := env.Inbounds[x.InboundID]
		if !ok {
			return append(issues, errI("missing_inbound", "exit inbound not found", n.ID, ""))
		}
		checkProto(ib.Protocol, ib.Transport.V.Type)
	case "address":
		if x.Address == "" || x.Port <= 0 || x.Port > 65535 {
			issues = append(issues, errI("invalid_exit", "exit address and port are required", n.ID, ""))
		}
	case "external_node":
		en, ok := env.ExternalNodes[x.ExternalNodeID]
		if !ok {
			return append(issues, errI("missing_external", "external node not found", n.ID, ""))
		}
		checkProto(en.Protocol, en.Spec.V.Transport.Type)
	default:
		issues = append(issues, errI("invalid_exit", "unknown exit type "+x.Type, n.ID, ""))
	}
	return issues
}

func expand(m model.ChainMember, env *Env) []string {
	if m.ServerID != "" {
		return []string{m.ServerID}
	}
	if m.ServerGroupID != "" && env != nil {
		return env.ServerGroups[m.ServerGroupID]
	}
	return nil
}

func expandAll(ms []model.ChainMember, env *Env) []string {
	var out []string
	for _, m := range ms {
		out = append(out, expand(m, env)...)
	}
	return out
}

func serverAddr(s *model.Server) string {
	switch {
	case s.CommAddress != "":
		return s.CommAddress
	case s.PublicIPv4 != "":
		return s.PublicIPv4
	}
	return s.PublicIPv6
}

// EdgeKey identifies a rule slot for port stability.
func EdgeKey(chainID, graphNodeID, serverID string) string {
	return chainID + ":" + graphNodeID + ":" + serverID
}

// Compile turns a valid graph into rule plans. alloc picks a port on a server
// avoiding the given usage (and ports already taken by this plan).
func Compile(g model.ChainGraph, env *Env, alloc func(serverID string, network string, taken map[int]bool) (int, error)) (*Plan, error) {
	if is := Validate(g, env); hasErrors(is) {
		return nil, fmt.Errorf("graph has %d error(s): %s", countErrors(is), firstError(is))
	}
	nodes := map[string]*model.ChainNode{}
	for i := range g.Nodes {
		nodes[g.Nodes[i].ID] = &g.Nodes[i]
	}
	out := map[string][]model.ChainEdge{}
	for _, e := range g.Edges {
		out[e.From] = append(out[e.From], e)
	}
	plan := &Plan{}
	taken := map[string]map[int]bool{}
	// endpoints of each non-exit layer: allocate listen ports first (topological order not required)
	listen := map[string][]Endpoint{} // graph node -> endpoints
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := nodes[id]
		if n.Kind == "exit" {
			ep, err := exitEndpoint(n.Exit, env)
			if err != nil {
				return nil, err
			}
			listen[id] = []Endpoint{ep}
			if n.Exit.Type == "node" {
				plan.ExitNodeID = n.Exit.NodeID
			}
			continue
		}
		netw := layerProto(out[id])
		for _, mem := range n.Members {
			for _, sid := range expand(mem, env) {
				srv := env.Servers[sid]
				if taken[sid] == nil {
					taken[sid] = map[int]bool{}
				}
				port := n.ListenPort
				if port == 0 && n.Kind == "entry" {
					if p, ok := env.PrevPorts[EdgeKey(env.ChainID, id, sid)]; ok && !taken[sid][p] {
						if u := env.Usage[sid]; u == nil || len(u.Conflicts(netw, p, 1)) == 0 {
							port = p
						}
					}
				}
				if port == 0 {
					p, err := alloc(sid, netw, taken[sid])
					if err != nil {
						return nil, fmt.Errorf("allocate port on %s: %w", srv.Name, err)
					}
					port = p
				}
				taken[sid][port] = true
				addr := mem.Address
				if addr == "" {
					addr = serverAddr(srv)
				}
				w := mem.Weight
				if w <= 0 {
					w = 1
				}
				listen[id] = append(listen[id], Endpoint{ServerID: sid, Address: addr, Port: port, Weight: w, Backup: mem.Backup})
			}
		}
	}
	hc := g.Options.HealthCheck
	for _, id := range ids {
		n := nodes[id]
		if n.Kind == "exit" {
			continue
		}
		var targets []model.ForwardTarget
		var targetServers []string // server behind each target ("" for plain addresses)
		strategy := ""
		var policy *model.LBPolicy
		connectMs := 0
		for _, e := range out[id] {
			for _, ep := range listen[e.To] {
				port := ep.Port
				if e.TargetPort > 0 && nodes[e.To].Kind == "exit" {
					port = e.TargetPort
				}
				targets = append(targets, model.ForwardTarget{Kind: "address", Address: ep.Address, Port: port, Weight: ep.Weight,
					Backup: ep.Backup || e.Backup, EdgeID: e.ID})
				targetServers = append(targetServers, ep.ServerID)
			}
			if strategy == "" && !e.Backup {
				strategy = e.Strategy
				if p := env.LBPolicies[e.LBPolicyID]; p != nil && policy == nil {
					policy, strategy = p, p.Strategy
				}
			}
			if e.ConnectTimeoutMs > connectMs {
				connectMs = e.ConnectTimeoutMs
			}
		}
		if strategy == "" {
			strategy = "failover"
			if len(targets) > 1 {
				strategy = "weighted_round_robin"
			}
		}
		engine := n.Engine
		if engine == "" {
			engine = "userspace"
		}
		for _, ep := range listen[id] {
			ts, err := targetsFrom(env, ep.ServerID, targets, targetServers)
			if err != nil {
				return nil, err
			}
			rp := RulePlan{ServerID: ep.ServerID, GraphNodeID: id, EdgeKey: EdgeKey(env.ChainID, id, ep.ServerID),
				Name: fmt.Sprintf("%s@%s", label(n), env.Servers[ep.ServerID].Name), Protocol: layerProto(out[id]), ListenPort: ep.Port,
				Targets: ts, Strategy: strategy, Engine: engine, SpeedLimitBps: n.SpeedLimitBps, ConnLimit: n.ConnLimit,
				QuotaBytes: n.QuotaBytes, HealthCheck: hc, IdleTimeout: g.Options.IdleTimeoutSec, ProxyProtocol: g.Options.ProxyProtocol,
				ConnectMs: connectMs, Entry: n.Kind == "entry"}
			if policy != nil {
				rp.LB = policy.Params.V
				if policy.HealthCheck.V.Enabled {
					rp.HealthCheck = policy.HealthCheck.V
				}
			}
			if len(targets) > 1 && !rp.HealthCheck.Enabled {
				// multi-target layers always get health checks so failover works
				rp.HealthCheck = model.HealthCheckSpec{Enabled: true, Kind: "tcp", IntervalSec: 10, TimeoutMs: 2000, Rise: 2, Fall: 3, CooldownSec: 30}
			}
			plan.Rules = append(plan.Rules, rp)
			if n.Kind == "entry" {
				plan.Entries = append(plan.Entries, ep)
			}
		}
	}
	return plan, nil
}

// targetsFrom is a layer's targets as seen from one server: a target server
// it has a tunnel to is reached at its tunnel address.
func targetsFrom(env *Env, from string, targets []model.ForwardTarget, servers []string) ([]model.ForwardTarget, error) {
	out := append([]model.ForwardTarget(nil), targets...)
	for i, to := range servers {
		if to == "" {
			continue
		}
		if a, ok := env.Tunnels[[2]string{from, to}]; ok {
			out[i].Address = a
		}
		if out[i].Address == "" {
			return nil, fmt.Errorf("%s has no address and %s has no tunnel to it", env.Servers[to].Name, env.Servers[from].Name)
		}
	}
	return out, nil
}

func exitEndpoint(x *model.ChainExit, env *Env) (Endpoint, error) {
	switch x.Type {
	case "node":
		nd := env.Nodes[x.NodeID]
		ib := env.Inbounds[model.Deref(nd.InboundID)]
		srv := env.Servers[ib.ServerID]
		if srv == nil {
			return Endpoint{}, fmt.Errorf("server of exit node not found")
		}
		addr := serverAddr(srv)
		if addr == "" && !env.hasTunnelTo(srv.ID) {
			return Endpoint{}, fmt.Errorf("exit server %s has no address (and no tunnel reaches it)", srv.Name)
		}
		return Endpoint{ServerID: srv.ID, Address: addr, Port: ib.Port, Weight: 1}, nil
	case "inbound":
		ib := env.Inbounds[x.InboundID]
		srv := env.Servers[ib.ServerID]
		if srv == nil {
			return Endpoint{}, fmt.Errorf("server of exit inbound not found")
		}
		return Endpoint{ServerID: srv.ID, Address: serverAddr(srv), Port: ib.Port, Weight: 1}, nil
	case "address":
		return Endpoint{Address: strings.Trim(x.Address, "[]"), Port: x.Port, Weight: 1}, nil
	case "external_node":
		en := env.ExternalNodes[x.ExternalNodeID]
		return Endpoint{Address: en.Server, Port: en.Port, Weight: 1}, nil
	}
	return Endpoint{}, fmt.Errorf("unknown exit type")
}

func hasErrors(is []Issue) bool { return countErrors(is) > 0 }

func countErrors(is []Issue) int {
	n := 0
	for _, i := range is {
		if i.Level == "error" {
			n++
		}
	}
	return n
}

func firstError(is []Issue) string {
	for _, i := range is {
		if i.Level == "error" {
			return i.Message
		}
	}
	return ""
}

// HostPort formats an endpoint.
func (e Endpoint) HostPort() string { return net.JoinHostPort(e.Address, strconv.Itoa(e.Port)) }
