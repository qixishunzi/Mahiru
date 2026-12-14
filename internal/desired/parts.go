package desired

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/access"
	"mahiru/internal/clock"
	"mahiru/internal/core"
	"mahiru/internal/model"
	"mahiru/internal/nodespec"
	"mahiru/internal/protocol"
	"mahiru/internal/routing"
	"mahiru/pkg/secret"
)

func jsonMarshal(v any) ([]byte, error)   { return json.Marshal(v) }
func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
func secretString(s string) secret.String { return secret.String(s) }

// ensureCredentials returns credentials keyed "user|node", creating missing
// ones. Credentials persist so users keep their credentials across rebuilds,
// inbound edits and migrations.
func (bc *buildCtx) ensureCredentials(byInbound map[string][]grantRef) (map[string]*model.UserCredential, error) {
	want := map[string]grantRef{}
	var nodeIDs []string
	seenNode := map[string]bool{}
	for _, list := range byInbound {
		for _, gr := range list {
			want[gr.u.ID+"|"+gr.n.ID] = gr
			if !seenNode[gr.n.ID] {
				seenNode[gr.n.ID] = true
				nodeIDs = append(nodeIDs, gr.n.ID)
			}
		}
	}
	out := map[string]*model.UserCredential{}
	if len(want) == 0 {
		return out, nil
	}
	var existing []*model.UserCredential
	if err := bc.db.Where("node_id IN ?", nodeIDs).Find(&existing).Error; err != nil {
		return nil, err
	}
	for _, c := range existing {
		out[c.UserID+"|"+c.NodeID] = c
	}
	var keys []string
	for k := range want {
		if _, ok := out[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		gr := want[k]
		c := &model.UserCredential{UserID: gr.u.ID, NodeID: gr.n.ID, Identity: access.Identity(gr.u.ID, gr.n.ID)}
		c.UUID = secretString(protocol.NewUUID())
		c.Secret = secretString(protocol.NewSecret())
		if err := bc.db.Create(c).Error; err != nil {
			return nil, fmt.Errorf("create credential: %w", err)
		}
		out[k] = c
	}
	return out, nil
}

// outboundInput converts a stored outbound into compiler input.
func (bc *buildCtx) outboundInput(o *model.Outbound) (core.OutboundInput, error) {
	oi := core.OutboundInput{Tag: routing.OutboundTag(o), Kind: o.Kind, SourceIP: o.SourceIP, Interface: o.Interface,
		Strategy: o.Strategy, Custom: o.Custom.V, DomainStrategy: o.DomainStrategy}
	if v := model.Deref(o.ViaOutboundID); v != "" {
		if via, ok := bc.outbounds[v]; ok {
			oi.Via = routing.OutboundTag(via)
		}
	}
	for _, m := range o.Members.V {
		if mo, ok := bc.outbounds[m]; ok {
			oi.Members = append(oi.Members, routing.OutboundTag(mo))
		}
	}
	if fo, ok := bc.outbounds[model.Deref(o.FallbackID)]; ok {
		oi.Fallback = routing.OutboundTag(fo)
	}
	switch o.Kind {
	case model.OutboundDirect, model.OutboundBlock, model.OutboundDNS, model.OutboundGroup, model.OutboundCustom:
		return oi, nil
	case model.OutboundProxy, model.OutboundWG:
		spec := o.Proxy.V
		oi.Proxy = &spec
		if o.Kind == model.OutboundWG {
			oi.Kind = model.OutboundProxy
		}
		return oi, nil
	case model.OutboundExternal:
		var en model.ExternalNode
		if err := bc.db.Where("id = ?", model.Deref(o.ExternalNodeID)).Take(&en).Error; err != nil {
			return oi, fmt.Errorf("outbound %s: external node missing", o.Name)
		}
		spec := en.Spec.V
		oi.Proxy = &spec
		oi.Kind = model.OutboundProxy
		return oi, nil
	case model.OutboundLanding, model.OutboundNode:
		spec, err := bc.landingSpec(o)
		if err != nil {
			return oi, err
		}
		oi.Proxy = &spec
		oi.Kind = model.OutboundProxy
		return oi, nil
	}
	return oi, fmt.Errorf("outbound %s: unknown kind %s", o.Name, o.Kind)
}

// landingSpec builds the ProxySpec used by a server to reach a landing inbound
// with an internal link credential (never a user credential).
func (bc *buildCtx) landingSpec(o *model.Outbound) (model.ProxySpec, error) {
	ibID := model.Deref(o.LandingInboundID)
	var node *model.Node
	if ibID == "" {
		if nid := model.Deref(o.NodeID); nid != "" {
			node = bc.snap.Nodes[nid]
			if node != nil {
				ibID = bc.snap.ResolveInbound(node)
			}
		}
	}
	if ibID == "" {
		return model.ProxySpec{}, fmt.Errorf("outbound %s: landing inbound not set", o.Name)
	}
	var ib model.Inbound
	if err := bc.db.Where("id = ?", ibID).Take(&ib).Error; err != nil {
		return model.ProxySpec{}, fmt.Errorf("outbound %s: landing inbound missing", o.Name)
	}
	var lc model.LinkCredential
	if err := bc.db.Where("id = ?", model.Deref(o.LinkCredentialID)).Take(&lc).Error; err != nil {
		return model.ProxySpec{}, fmt.Errorf("outbound %s: link credential missing", o.Name)
	}
	var srv model.Server
	srvID := model.Deref(o.LandingServerID)
	if srvID == "" {
		srvID = ib.ServerID
	}
	if err := bc.db.Where("id = ?", srvID).Take(&srv).Error; err != nil {
		return model.ProxySpec{}, fmt.Errorf("outbound %s: landing server missing", o.Name)
	}
	n := &model.Node{Name: o.Name, Port: ib.Port}
	if node != nil {
		cp := *node
		n = &cp
	}
	// internal links connect to the server address (private link address when configured on the outbound)
	if o.Proxy.V.Server != "" {
		n.Host = o.Proxy.V.Server
	}
	if o.Proxy.V.Port != 0 {
		n.Port = o.Proxy.V.Port
	}
	return nodespec.Build(nodespec.Input{Node: n, Inbound: &ib, Server: &srv,
		Cred: nodespec.Cred{Identity: lc.Identity, UUID: lc.UUID.Plain(), Secret: lc.Secret.Plain()}})
}

// forwardRules compiles the server's forward rules.
func (bc *buildCtx) forwardRules() ([]agentproto.ForwardRule, error) {
	var rules []model.ForwardRule
	if err := bc.db.Where("server_id = ? AND enabled = ?", bc.server.ID, true).Order("listen_port").Find(&rules).Error; err != nil {
		return nil, err
	}
	var out []agentproto.ForwardRule
	for _, r := range rules {
		if r.QuotaBytes > 0 && r.UsedBytes >= r.QuotaBytes {
			continue // quota exhausted: rule withdrawn until reset
		}
		fr := agentproto.ForwardRule{ID: r.ID, Protocol: r.Protocol, Listen: net.JoinHostPort(r.ListenAddr, strconv.Itoa(r.ListenPort)),
			PortCount: r.PortCount, Strategy: r.Strategy, LB: r.LBParams.V, Engine: r.Engine, SpeedLimitBps: r.SpeedLimitBps,
			ConnLimit: r.ConnLimit, IdleTimeoutSec: r.IdleTimeoutSec, ConnectTimeoutMs: r.ConnectTimeoutMs, ACL: r.ACL.V,
			ProxyProtocol: r.ProxyProtocol, HealthCheck: r.HealthCheck.V}
		if r.ListenAddr == "" {
			fr.Listen = ":" + strconv.Itoa(r.ListenPort)
		}
		if r.QuotaBytes > 0 {
			fr.QuotaBytes = r.QuotaBytes - r.UsedBytes
		}
		for _, t := range r.Targets.V {
			addr, err := bc.resolveTarget(t)
			if err != nil {
				bc.warnings = append(bc.warnings, fmt.Sprintf("forward %s: %v", r.Name, err))
				continue
			}
			w := t.Weight
			if dyn := bc.dynamicWeight(r.Strategy, t, addr); dyn > 0 {
				w = dyn
			}
			fr.Targets = append(fr.Targets, agentproto.ForwardTarget{Address: addr, Weight: w, Backup: t.Backup})
		}
		if len(fr.Targets) == 0 {
			bc.warnings = append(bc.warnings, fmt.Sprintf("forward %s has no resolvable targets; skipped", r.Name))
			continue
		}
		out = append(out, fr)
	}
	return out, nil
}

func (bc *buildCtx) resolveTarget(t model.ForwardTarget) (string, error) {
	switch t.Kind {
	case "", "address":
		if t.Address == "" || t.Port == 0 {
			return "", fmt.Errorf("target address incomplete")
		}
		return net.JoinHostPort(t.Address, strconv.Itoa(t.Port)), nil
	case "node":
		n := bc.snap.Nodes[t.NodeID]
		if n == nil {
			return "", fmt.Errorf("target node %s not found", t.NodeID)
		}
		ibID := bc.snap.ResolveInbound(n)
		ib := bc.snap.Inbounds[ibID]
		if ib == nil {
			return "", fmt.Errorf("target node %s has no inbound", n.Name)
		}
		host := n.Host
		port := n.Port
		if port == 0 {
			port = ib.Port
		}
		if host == "" || t.ServerID != "" {
			var s model.Server
			sid := t.ServerID
			if sid == "" {
				sid = ib.ServerID
			}
			if err := bc.db.Where("id = ?", sid).Take(&s).Error; err != nil {
				return "", fmt.Errorf("server of node %s not found", n.Name)
			}
			host = nodespec.ServerAddress(&s)
		}
		if t.Port != 0 {
			port = t.Port
		}
		return net.JoinHostPort(host, strconv.Itoa(port)), nil
	case "server":
		var s model.Server
		if err := bc.db.Where("id = ?", t.ServerID).Take(&s).Error; err != nil {
			return "", fmt.Errorf("target server %s not found", t.ServerID)
		}
		host := t.Address
		if host == "" {
			host = nodespec.ServerAddress(&s)
		}
		if host == "" || t.Port == 0 {
			return "", fmt.Errorf("target server %s has no address/port", s.Name)
		}
		return net.JoinHostPort(host, strconv.Itoa(t.Port)), nil
	}
	return "", fmt.Errorf("unknown target kind %q", t.Kind)
}

func (bc *buildCtx) wireguard() ([]agentproto.WGInterface, error) {
	var ifs []model.WireGuardInterface
	if err := bc.db.Where("server_id = ? AND enabled = ?", bc.server.ID, true).Order("name").Find(&ifs).Error; err != nil {
		return nil, err
	}
	var out []agentproto.WGInterface
	for _, i := range ifs {
		w := agentproto.WGInterface{Name: i.Name, PrivateKey: i.PrivateKey.Plain(), Addresses: i.Addresses.V, ListenPort: i.ListenPort, MTU: i.MTU, Table: i.Table}
		var peers []model.WireGuardPeer
		bc.db.Where("interface_id = ? AND enabled = ?", i.ID, true).Order("name").Find(&peers)
		for _, p := range peers {
			w.Peers = append(w.Peers, agentproto.WGPeer{PublicKey: p.PublicKey, PresharedKey: p.PresharedKey.Plain(),
				AllowedIPs: p.AllowedIPs.V, Endpoint: p.Endpoint, KeepaliveSec: p.KeepaliveSec})
		}
		out = append(out, w)
	}
	return out, nil
}

func (bc *buildCtx) dnsInput(ci model.CoreInstance) (*core.DNSInput, []string) {
	var pols []model.DNSPolicy
	bc.db.Where("enabled = ?", true).Find(&pols)
	var best *model.DNSPolicy
	rank := func(p *model.DNSPolicy) int {
		switch {
		case p.Scope == "core_instance" && model.Deref(p.ScopeID) == ci.ID:
			return 3
		case p.Scope == "server" && model.Deref(p.ScopeID) == bc.server.ID:
			return 2
		case p.Scope == "global":
			return 1
		}
		return 0
	}
	for i := range pols {
		if r := rank(&pols[i]); r > 0 && (best == nil || r > rank(best)) {
			best = &pols[i]
		}
	}
	if best == nil {
		return nil, nil
	}
	d := &core.DNSInput{Servers: best.Servers.V, Rules: best.Rules.V, Hosts: best.Hosts.V, Strategy: best.Strategy,
		DisableCache: best.DisableCache, Final: best.Final, ServeStale: best.ServeStale, ParallelQuery: best.ParallelQuery,
		DisableFallback: best.DisableFallback, DisableFallbackIfMatch: best.DisableFallbackIfMatch, UseSystemHosts: best.UseSystemHosts,
		ClientIP: best.ClientIP}
	// outbound references in DNS detours are ids; map to tags
	var detours []string
	d.Servers = append([]model.DNSServerSpec(nil), d.Servers...)
	for i, s := range d.Servers {
		if s.DetourID != "" {
			detours = append(detours, s.DetourID)
			if o, ok := bc.outbounds[s.DetourID]; ok {
				d.Servers[i].DetourID = routing.OutboundTag(o)
			}
		}
	}
	if len(d.Rules) > 0 {
		var sets []model.RuleSet
		bc.db.Where("enabled = ?", true).Find(&sets)
		byID := map[string]*model.RuleSet{}
		for i := range sets {
			byID[sets[i].ID] = &sets[i]
		}
		rules := make([]model.DNSRuleSpec, len(d.Rules))
		copy(rules, d.Rules)
		for i := range rules {
			if len(rules[i].Match.RuleSets) > 0 {
				var tags []string
				for _, id := range rules[i].Match.RuleSets {
					if rs, ok := byID[id]; ok {
						tags = append(tags, routing.RuleSetTag(rs))
					} else {
						tags = append(tags, id)
					}
				}
				rules[i].Match.RuleSets = tags
			}
		}
		d.Rules = rules
	}
	return d, detours
}

// dynamicWeight turns server state into a weight for the resource-aware
// strategies (the agent then picks with weighted random). Returns 0 when the
// target's server is unknown, so the configured weight is kept.
//   - most_remaining_traffic: remaining monthly quota (unlimited servers get the maximum)
//   - most_remaining_bandwidth: configured bandwidth minus the current transmit rate
//   - reset_cycle: remaining quota per day left until the quota resets
func (bc *buildCtx) dynamicWeight(strategy string, t model.ForwardTarget, addr string) int {
	switch strategy {
	case "most_remaining_traffic", "most_remaining_bandwidth", "reset_cycle":
	default:
		return 0
	}
	srv := bc.targetServer(t, addr)
	if srv == nil {
		return 0
	}
	// weights are quantised to 10 steps so that ordinary usage changes do not
	// create a new revision (and a listener restart) on every rebuild
	clamp := func(v float64) int {
		switch {
		case v < 100:
			return 100
		case v > 1000:
			return 1000
		}
		return int(v/100) * 100
	}
	switch strategy {
	case "most_remaining_traffic":
		if srv.MonthlyQuotaBytes <= 0 {
			return 1000
		}
		left := srv.MonthlyQuotaBytes - srv.QuotaUsedBytes
		return clamp(float64(left) / float64(srv.MonthlyQuotaBytes) * 1000)
	case "most_remaining_bandwidth":
		if srv.BandwidthMbps <= 0 {
			return 500
		}
		capB := float64(srv.BandwidthMbps) * 1e6 / 8
		tx, _ := srv.LastMetrics.V["net_tx_rate"].(float64)
		return clamp((capB - tx) / capB * 1000)
	case "reset_cycle":
		if srv.MonthlyQuotaBytes <= 0 {
			return 1000
		}
		now := bc.now
		day := srv.QuotaResetDay
		if day < 1 || day > 28 {
			day = 1
		}
		l := clock.Local(now)
		next := clock.Date(l.Year(), l.Month(), day)
		if !next.After(now) {
			next = clock.Date(l.Year(), l.Month()+1, day)
		}
		days := next.Sub(now).Hours() / 24
		if days < 1 {
			days = 1
		}
		left := float64(srv.MonthlyQuotaBytes - srv.QuotaUsedBytes)
		return clamp(left / days / float64(srv.MonthlyQuotaBytes) * 30 * 1000 / 30)
	}
	return 0
}

func (bc *buildCtx) targetServer(t model.ForwardTarget, addr string) *model.Server {
	var sid string
	switch t.Kind {
	case "server":
		sid = t.ServerID
	case "node":
		if n := bc.snap.Nodes[t.NodeID]; n != nil {
			sid = model.Deref(n.ServerID)
			if ib := bc.snap.Inbounds[bc.snap.ResolveInbound(n)]; sid == "" && ib != nil {
				sid = ib.ServerID
			}
		}
	default:
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil
		}
		var s model.Server
		if bc.db.Where("comm_address = ? OR public_ipv4 = ? OR public_ipv6 = ?", host, host, host).Take(&s).Error == nil {
			return &s
		}
		return nil
	}
	if sid == "" {
		return nil
	}
	var s model.Server
	if bc.db.Where("id = ?", sid).Take(&s).Error != nil {
		return nil
	}
	return &s
}
