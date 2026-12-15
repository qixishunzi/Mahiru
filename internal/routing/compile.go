// Package routing compiles scoped routing policies into an ordered,
// deterministic rule list for one core instance, and provides analysis
// (shadowed / conflicting / invalid rules) and hit simulation.
//
// Semantics (see docs/NETWORK.md):
//   - Scopes from most to least specific: user_subaccount, user, plan, node,
//     inbound, core_instance, server, global.
//   - Within a scope: policy priority asc, policy id; within a policy: rule
//     priority asc, rule id.
//   - Destination conditions (domain*, ip_cidr, geoip, geosite, rule sets) are
//     OR-ed; all other condition categories are AND-ed.
//   - Non-global policies are implicitly restricted to their scope (identities
//     or inbound tags). inherit=false appends a scoped catch-all so traffic of
//     that scope never falls through to more general scopes.
package routing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"mahiru/internal/core"
	"mahiru/internal/model"
)

// ScopeOrder ranks scopes (lower = more specific).
var ScopeOrder = map[string]int{
	model.ScopeSubAccount: 0, model.ScopeUser: 1, model.ScopePlan: 2, model.ScopeNode: 3,
	model.ScopeInbound: 4, model.ScopeCore: 5, model.ScopeServer: 6, model.ScopeGlobal: 7,
}

// IdentityRef describes one user credential present on the core.
type IdentityRef struct {
	Identity  string
	UserID    string
	ParentID  string // set when the user is a sub-account
	GroupID   string
	NodeID    string
	InboundID string
	PlanIDs   []string
}

// InboundRef describes an inbound on the core.
type InboundRef struct {
	ID     string
	Tags   []string
	Shared bool // true when non-node traffic (e.g. landing links) also enters this inbound
}

// Policy bundles a policy with its rules.
type Policy struct {
	Policy model.RoutingPolicy
	Rules  []model.RoutingRule
}

// Env is the compile environment of one core instance.
type Env struct {
	ServerID   string
	CoreID     string
	Inbounds   []InboundRef
	Identities []IdentityRef
	Policies   []Policy
	Nodes      map[string]*model.Node
	AllNodes   map[string]*model.Node // every node, for "node" actions that leave this server
	Exits      []model.UserExitBinding
	Outbounds  map[string]*model.Outbound // by id
	RuleSets   map[string]*model.RuleSet  // by id
}

// Issue is a compile / analysis finding.
type Issue struct {
	PolicyID    string `json:"policy_id,omitempty"`
	RuleID      string `json:"rule_id,omitempty"`
	Kind        string `json:"kind"` // invalid shadowed conflict loop
	Message     string `json:"message"`
	OtherRuleID string `json:"other_rule_id,omitempty"`
}

// Result is the compiled routing for a core.
type Result struct {
	Rules         []core.Rule
	Origins       []Origin // parallel to Rules
	UsedOutbounds []string // outbound ids referenced
	Synthetic     []core.OutboundInput
	FinalTag      string
	FinalBlock    bool
	Issues        []Issue
}

// Origin links a compiled rule back to its source.
type Origin struct {
	PolicyID string `json:"policy_id,omitempty"`
	RuleID   string `json:"rule_id,omitempty"`
	Name     string `json:"name"`
	Scope    string `json:"scope"`
}

// OutboundTag returns the core tag of an outbound.
func OutboundTag(o *model.Outbound) string {
	if o.Tag != "" {
		return o.Tag
	}
	return "o-" + strings.ToLower(strings.TrimPrefix(o.ID, "out_"))
}

type compiler struct {
	env          *Env
	res          *Result
	used         map[string]bool
	synthTags    map[string]bool
	inTags       map[string][]string        // inbound id -> tags
	inShared     map[string]bool            // inbound id -> shared with non-node traffic
	inboundNodes map[string]map[string]bool // inbound id -> terminating node ids
}

// Compile produces the ordered rules for env.
func Compile(env *Env) *Result {
	c := &compiler{
		env:          env,
		res:          &Result{FinalTag: "direct"},
		used:         map[string]bool{},
		synthTags:    map[string]bool{},
		inTags:       map[string][]string{},
		inShared:     map[string]bool{},
		inboundNodes: map[string]map[string]bool{},
	}
	for _, ib := range env.Inbounds {
		c.inTags[ib.ID] = ib.Tags
		if ib.Shared {
			c.inShared[ib.ID] = true
		}
	}
	addInboundNode := func(nid, ibID string) {
		if nid == "" || ibID == "" {
			return
		}
		if c.inboundNodes[ibID] == nil {
			c.inboundNodes[ibID] = map[string]bool{}
		}
		c.inboundNodes[ibID][nid] = true
	}
	for nid, n := range env.Nodes {
		addInboundNode(nid, c.resolveInbound(n))
	}
	for nid, n := range env.AllNodes {
		if n == nil || !n.Enabled || n.Type == model.NodeExternal {
			continue
		}
		if ibID := c.resolveInbound(n); len(c.inTags[ibID]) > 0 {
			addInboundNode(nid, ibID)
		}
	}
	for _, r := range env.Identities {
		if r.InboundID != "" {
			addInboundNode(r.NodeID, r.InboundID)
		}
	}
	type scoped struct {
		order      int
		policy     Policy
		identities []string
		inbound    []string
		applies    bool
	}
	var list []scoped
	for _, p := range env.Policies {
		if !p.Policy.Enabled {
			continue
		}
		s := scoped{order: ScopeOrder[p.Policy.Scope], policy: p}
		sid := model.Deref(p.Policy.ScopeID)
		switch p.Policy.Scope {
		case model.ScopeGlobal:
			s.applies = true
		case model.ScopeServer:
			s.applies = sid == env.ServerID
		case model.ScopeCore:
			s.applies = sid == env.CoreID
		case model.ScopeInbound:
			s.inbound = c.inTags[sid]
			s.applies = len(s.inbound) > 0
		case model.ScopeNode:
			if tags := c.dedicatedNodeInbound(sid); len(tags) > 0 {
				s.inbound = tags
				s.applies = c.nodeHere(sid)
			} else {
				s.identities = c.identitiesWhere(func(r IdentityRef) bool { return r.NodeID == sid })
				s.applies = c.nodeHere(sid) && len(s.identities) > 0
			}
		case model.ScopePlan:
			s.identities = c.identitiesWhere(func(r IdentityRef) bool { return contains(r.PlanIDs, sid) })
			s.applies = len(s.identities) > 0
		case model.ScopeUser:
			s.identities = c.identitiesWhere(func(r IdentityRef) bool { return r.UserID == sid || r.ParentID == sid })
			s.applies = len(s.identities) > 0
		case model.ScopeSubAccount:
			s.identities = c.identitiesWhere(func(r IdentityRef) bool { return r.UserID == sid && r.ParentID != "" })
			s.applies = len(s.identities) > 0
		default:
			c.issue(p.Policy.ID, "", "invalid", "unknown scope %q", p.Policy.Scope)
		}
		if s.applies {
			list = append(list, s)
		}
	}
	// node policies referenced directly from nodes (node.routing_policy_id)
	var nodeIDs []string
	for id := range env.Nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	for _, nid := range nodeIDs {
		n := env.Nodes[nid]
		_, pid := c.exitOf(n)
		if pid == "" {
			continue
		}
		for _, p := range env.Policies {
			if p.Policy.ID == pid && p.Policy.Enabled && p.Policy.Scope != model.ScopeNode {
				if tags := c.dedicatedNodeInbound(n.ID); len(tags) > 0 {
					list = append(list, scoped{order: ScopeOrder[model.ScopeNode], policy: p, inbound: tags, applies: true})
				} else if ids := c.identitiesWhere(func(r IdentityRef) bool { return r.NodeID == n.ID }); len(ids) > 0 {
					list = append(list, scoped{order: ScopeOrder[model.ScopeNode], policy: p, identities: ids, applies: true})
				}
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].order != list[j].order {
			return list[i].order < list[j].order
		}
		if list[i].policy.Policy.Priority != list[j].policy.Policy.Priority {
			return list[i].policy.Policy.Priority < list[j].policy.Policy.Priority
		}
		return list[i].policy.Policy.ID < list[j].policy.Policy.ID
	})

	// Placement: user/sub-account policies, then user exits (user > group >
	// plan), then plan and node policies, then sub-node outbound catch-alls,
	// then inbound/core/server/global policies.
	exitRules := c.exitRules()
	exitsDone, nodesDone := false, false
	flush := func(order int) {
		if !exitsDone && order > ScopeOrder[model.ScopeUser] {
			c.res.Rules = append(c.res.Rules, exitRules.rules...)
			c.res.Origins = append(c.res.Origins, exitRules.origins...)
			exitsDone = true
		}
		if !nodesDone && order > ScopeOrder[model.ScopeNode] {
			c.emitNodeOutbounds()
			nodesDone = true
		}
	}
	for _, s := range list {
		flush(s.order)
		c.emitPolicy(s.policy, s.identities, s.inbound)
	}
	flush(1 << 30)
	for id := range c.used {
		c.res.UsedOutbounds = append(c.res.UsedOutbounds, id)
	}
	sort.Strings(c.res.UsedOutbounds)
	return c.res
}

func (c *compiler) issue(pid, rid, kind, f string, a ...any) {
	c.res.Issues = append(c.res.Issues, Issue{PolicyID: pid, RuleID: rid, Kind: kind, Message: fmt.Sprintf(f, a...)})
}

func (c *compiler) identitiesWhere(f func(IdentityRef) bool) []string {
	var out []string
	for _, r := range c.env.Identities {
		if f(r) {
			out = append(out, r.Identity)
		}
	}
	sort.Strings(out)
	return out
}

func (c *compiler) nodeHere(id string) bool {
	_, ok := c.env.Nodes[id]
	return ok
}

func (c *compiler) resolveInbound(n *model.Node) string {
	cur := n
	for i := 0; i < 8 && cur != nil; i++ {
		if id := model.Deref(cur.InboundID); id != "" {
			return id
		}
		next := model.Deref(cur.TargetNodeID)
		if next == "" {
			return ""
		}
		if nxt := c.env.Nodes[next]; nxt != nil {
			cur = nxt
		} else if c.env.AllNodes != nil {
			cur = c.env.AllNodes[next]
		} else {
			return ""
		}
	}
	return ""
}

// dedicatedNodeInbound returns the inbound tags for nodeID when that inbound
// is strictly dedicated to nodeID (no other node or landing link shares it).
func (c *compiler) dedicatedNodeInbound(nodeID string) []string {
	n := c.env.Nodes[nodeID]
	if n == nil {
		return nil
	}
	ibID := c.resolveInbound(n)
	if ibID == "" || c.inShared[ibID] {
		return nil
	}
	tags := c.inTags[ibID]
	if len(tags) == 0 {
		return nil
	}
	nodes := c.inboundNodes[ibID]
	if len(nodes) != 1 || !nodes[nodeID] {
		return nil
	}
	return tags
}

// exitOf is where a node's users leave: its own outbound or routing policy,
// or else those of the node it relays to (target_node_id), so users who
// reach a routed sub-node through a relay or forward chain still leave
// through the sub-node's exit.
func (c *compiler) exitOf(n *model.Node) (outboundID, policyID string) {
	cur := n
	for i := 0; i < 8 && cur != nil; i++ {
		outboundID, policyID = model.Deref(cur.OutboundID), model.Deref(cur.RoutingPolicyID)
		if outboundID != "" || policyID != "" {
			return outboundID, policyID
		}
		next := model.Deref(cur.TargetNodeID)
		if next == "" {
			return "", ""
		}
		cur = c.env.Nodes[next]
	}
	return "", ""
}

func (c *compiler) emitNodeOutbounds() {
	var ids []string
	for id := range c.env.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		n := c.env.Nodes[id]
		oid, _ := c.exitOf(n)
		if oid == "" {
			continue
		}
		inTags := c.dedicatedNodeInbound(n.ID)
		var idents []string
		if len(inTags) == 0 {
			idents = c.identitiesWhere(func(r IdentityRef) bool { return r.NodeID == n.ID })
			if len(idents) == 0 {
				continue
			}
		}
		act := model.RouteAction{Type: "outbound", OutboundID: oid}
		r, ok := c.action(act, "", "")
		if !ok {
			continue
		}
		r.Name = "node:" + n.Name
		if len(inTags) > 0 {
			r.Match.InboundTags = inTags
		} else {
			r.Identities = idents
		}
		c.res.Rules = append(c.res.Rules, r)
		c.res.Origins = append(c.res.Origins, Origin{Name: r.Name, Scope: model.ScopeNode})
	}
}

type exitBlock struct {
	rules   []core.Rule
	origins []Origin
}

func (c *compiler) exitRules() exitBlock {
	var b exitBlock
	exits := append([]model.UserExitBinding(nil), c.env.Exits...)
	order := map[string]int{"user": 0, "group": 1, "plan": 2}
	sort.SliceStable(exits, func(i, j int) bool {
		if order[exits[i].SubjectKind] != order[exits[j].SubjectKind] {
			return order[exits[i].SubjectKind] < order[exits[j].SubjectKind]
		}
		if exits[i].Priority != exits[j].Priority {
			return exits[i].Priority < exits[j].Priority
		}
		return exits[i].ID < exits[j].ID
	})
	for _, e := range exits {
		if !e.Enabled {
			continue
		}
		idents := c.identitiesWhere(func(r IdentityRef) bool {
			switch e.SubjectKind {
			case "user":
				if r.UserID != e.SubjectID && r.ParentID != e.SubjectID {
					return false
				}
			case "group":
				if r.GroupID != e.SubjectID {
					return false
				}
			case "plan":
				if !contains(r.PlanIDs, e.SubjectID) {
					return false
				}
			default:
				return false
			}
			if e.Scope == "nodes" && len(e.NodeIDs.V) > 0 && !contains(e.NodeIDs.V, r.NodeID) {
				return false
			}
			return true
		})
		if len(idents) == 0 {
			continue
		}
		act := model.RouteAction{}
		switch e.ExitKind {
		case "outbound":
			act = model.RouteAction{Type: "outbound", OutboundID: e.ExitRefID}
		case "node":
			act = model.RouteAction{Type: "node", NodeID: e.ExitRefID}
		case "egress_ip":
			act = model.RouteAction{Type: "egress_ip", EgressIP: e.EgressIP}
		case "interface":
			act = model.RouteAction{Type: "interface", Interface: e.Interface}
		default:
			c.issue("", e.ID, "invalid", "user exit %s: unsupported exit kind %q", e.Name, e.ExitKind)
			continue
		}
		if fb := model.Deref(e.FallbackOutboundID); fb != "" {
			primary, ok := c.action(act, "", e.ID)
			if !ok {
				continue
			}
			grpTag := "exit-" + shortHash(e.ID)
			if !c.synthTags[grpTag] {
				fbOut, ok := c.env.Outbounds[fb]
				if !ok {
					c.issue("", e.ID, "invalid", "fallback outbound %s not found", fb)
					continue
				}
				c.used[fb] = true
				c.synthTags[grpTag] = true
				c.res.Synthetic = append(c.res.Synthetic, core.OutboundInput{Tag: grpTag, Kind: model.OutboundGroup,
					Members: []string{primary.OutboundTag, OutboundTag(fbOut)}, Strategy: "failover"})
			}
			act = model.RouteAction{Type: "__tag", OutboundID: grpTag}
		}
		r, ok := c.action(act, "", e.ID)
		if !ok {
			continue
		}
		r.Name = "exit:" + e.Name
		r.Identities = idents
		if e.Scope == "match" {
			r.Match = e.Match.V
			r.Match.Users, r.Match.UserGroups = nil, nil
		}
		b.rules = append(b.rules, r)
		b.origins = append(b.origins, Origin{RuleID: e.ID, Name: r.Name, Scope: e.SubjectKind})
	}
	return b
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:4])
}

// action resolves a RouteAction into a core.Rule skeleton.
func (c *compiler) action(a model.RouteAction, pid, rid string) (core.Rule, bool) {
	var r core.Rule
	switch a.Type {
	case "direct", "":
		r.OutboundTag = "direct"
	case "block":
		r.Block = true
	case "__tag":
		r.OutboundTag = a.OutboundID
	case "outbound":
		o, ok := c.env.Outbounds[a.OutboundID]
		if !ok {
			c.issue(pid, rid, "invalid", "outbound %s not found", a.OutboundID)
			return r, false
		}
		if !o.Enabled {
			c.issue(pid, rid, "invalid", "outbound %s is disabled", o.Name)
			return r, false
		}
		c.used[o.ID] = true
		r.OutboundTag = OutboundTag(o)
	case "node":
		// the outbound that reaches the node: made with the rule (or 一键落地);
		// one for this server wins over one usable on every server
		n := c.env.AllNodes[a.NodeID]
		reaches := func(o *model.Outbound) bool {
			switch {
			case !o.Enabled:
				return false
			case model.Deref(o.NodeID) == a.NodeID && (o.Kind == model.OutboundLanding || o.Kind == model.OutboundNode || o.Kind == model.OutboundExternal):
				return true
			case n == nil:
				return false
			case o.Kind == model.OutboundLanding:
				return model.Deref(n.InboundID) != "" && model.Deref(o.LandingInboundID) == model.Deref(n.InboundID)
			case o.Kind == model.OutboundExternal:
				return model.Deref(n.ExternalNodeID) != "" && model.Deref(o.ExternalNodeID) == model.Deref(n.ExternalNodeID)
			}
			return false
		}
		better := func(o, f *model.Outbound) bool {
			if (o.ServerID != nil) != (f.ServerID != nil) {
				return o.ServerID != nil
			}
			return o.ID < f.ID
		}
		var found *model.Outbound
		for _, o := range c.env.Outbounds {
			if reaches(o) && (found == nil || better(o, found)) {
				found = o
			}
		}
		if found == nil {
			c.issue(pid, rid, "invalid", "no outbound reaches node %s; save the rule again to create it", a.NodeID)
			return r, false
		}
		c.used[found.ID] = true
		r.OutboundTag = OutboundTag(found)
	case "egress_ip":
		if a.EgressIP == "" {
			c.issue(pid, rid, "invalid", "egress IP is empty")
			return r, false
		}
		tag := "egress-" + shortHash(a.EgressIP)
		if !c.synthTags[tag] {
			c.synthTags[tag] = true
			c.res.Synthetic = append(c.res.Synthetic, core.OutboundInput{Tag: tag, Kind: model.OutboundDirect, SourceIP: a.EgressIP})
		}
		r.OutboundTag = tag
	case "interface":
		if a.Interface == "" {
			c.issue(pid, rid, "invalid", "interface is empty")
			return r, false
		}
		tag := "iface-" + shortHash(a.Interface)
		if !c.synthTags[tag] {
			c.synthTags[tag] = true
			c.res.Synthetic = append(c.res.Synthetic, core.OutboundInput{Tag: tag, Kind: model.OutboundDirect, Interface: a.Interface})
		}
		r.OutboundTag = tag
	case "balance", "failover":
		if len(a.Members) < 1 {
			c.issue(pid, rid, "invalid", "%s requires members", a.Type)
			return r, false
		}
		var tags []string
		for _, m := range a.Members {
			o, ok := c.env.Outbounds[m]
			if !ok {
				c.issue(pid, rid, "invalid", "member outbound %s not found", m)
				return r, false
			}
			c.used[o.ID] = true
			tags = append(tags, OutboundTag(o))
		}
		strategy := a.Strategy
		if a.Type == "failover" {
			strategy = "failover"
		} else if strategy == "" {
			strategy = "least_ping"
		}
		tag := "grp-" + shortHash(strings.Join(tags, ",")+strategy)
		if !c.synthTags[tag] {
			c.synthTags[tag] = true
			c.res.Synthetic = append(c.res.Synthetic, core.OutboundInput{Tag: tag, Kind: model.OutboundGroup, Members: tags, Strategy: strategy})
		}
		r.OutboundTag = tag
	case "chain":
		var found *model.Outbound
		for _, o := range c.env.Outbounds {
			if o.Enabled && o.Kind == model.OutboundLanding && strings.Contains(o.Remark, "chain:"+a.ChainID) {
				found = o
				break
			}
		}
		if found == nil {
			c.issue(pid, rid, "invalid", "chain %s has no deployed entry outbound", a.ChainID)
			return r, false
		}
		c.used[found.ID] = true
		r.OutboundTag = OutboundTag(found)
	case "dns":
		c.issue(pid, rid, "invalid", "dns actions belong to DNS policies, not routing rules")
		return r, false
	default:
		c.issue(pid, rid, "invalid", "unknown action %q", a.Type)
		return r, false
	}
	return r, true
}

func (c *compiler) emitPolicy(p Policy, identities, inboundTags []string) {
	rules := append([]model.RoutingRule(nil), p.Rules...)
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].Priority != rules[j].Priority {
			return rules[i].Priority < rules[j].Priority
		}
		return rules[i].ID < rules[j].ID
	})
	scope := p.Policy.Scope
	restrict := func(r *core.Rule) {
		if len(inboundTags) > 0 {
			r.Match.InboundTags = intersectOrSet(r.Match.InboundTags, inboundTags)
		}
		if len(identities) > 0 {
			r.Identities = intersectOrSet(r.Identities, identities)
		}
	}
	for _, rr := range rules {
		if !rr.Enabled {
			continue
		}
		m := rr.Match.V
		if bad := c.checkMatch(p.Policy.ID, rr.ID, m); bad {
			continue
		}
		r, ok := c.action(rr.Action.V, p.Policy.ID, rr.ID)
		if !ok {
			continue
		}
		r.Name = rr.Name
		if r.Name == "" {
			r.Name = rr.ID
		}
		r.Match = m
		// resolve explicit user / group conditions to identities on this core
		if len(m.Users) > 0 || len(m.UserGroups) > 0 {
			ids := c.identitiesWhere(func(x IdentityRef) bool {
				return contains(m.Users, x.UserID) || contains(m.Users, x.ParentID) || contains(m.UserGroups, x.GroupID)
			})
			if len(ids) == 0 {
				continue // users have no presence on this core
			}
			r.Identities = ids
		}
		r.Match.Users, r.Match.UserGroups = nil, nil
		// rule sets referenced by id -> tags
		var setTags []string
		for _, id := range m.RuleSets {
			if rs, ok := c.env.RuleSets[id]; ok {
				setTags = append(setTags, RuleSetTag(rs))
			}
		}
		r.Match.RuleSets = setTags
		if len(m.ASN) > 0 {
			var tags []string
			for _, asn := range m.ASN {
				tag := ""
				for _, rs := range c.env.RuleSets {
					if rs.Kind == "asn" && strings.EqualFold(rs.Name, fmt.Sprintf("AS%d", asn)) {
						tag = RuleSetTag(rs)
					}
				}
				if tag == "" {
					c.issue(p.Policy.ID, rr.ID, "invalid", "ASN %d requires a rule set named AS%d (kind asn) with its CIDR list", asn, asn)
					tags = nil
					break
				}
				tags = append(tags, tag)
			}
			if tags == nil {
				continue
			}
			r.Match.ASN = nil
			r.Match.RuleSets = append(r.Match.RuleSets, tags...)
		}
		restrict(&r)
		if len(inboundTags) > 0 && len(r.Match.InboundTags) == 0 {
			continue
		}
		if len(identities) > 0 && len(r.Identities) == 0 {
			continue
		}
		c.res.Rules = append(c.res.Rules, r)
		c.res.Origins = append(c.res.Origins, Origin{PolicyID: p.Policy.ID, RuleID: rr.ID, Name: r.Name, Scope: scope})
	}
	def := p.Policy.DefaultAction.V
	if scope == model.ScopeGlobal && len(identities) == 0 && len(inboundTags) == 0 {
		if def.Type != "" {
			if def.Type == "block" {
				c.res.FinalBlock = true
				c.res.FinalTag = "block"
			} else if r, ok := c.action(def, p.Policy.ID, ""); ok {
				c.res.FinalTag = r.OutboundTag
			}
		}
		return
	}
	if def.Type != "" || !p.Policy.Inherit {
		act := def
		if act.Type == "" {
			act = model.RouteAction{Type: "direct"}
		}
		r, ok := c.action(act, p.Policy.ID, "")
		if !ok {
			return
		}
		r.Name = "default:" + p.Policy.Name
		r.IsDefault = true
		restrict(&r)
		c.res.Rules = append(c.res.Rules, r)
		c.res.Origins = append(c.res.Origins, Origin{PolicyID: p.Policy.ID, Name: r.Name, Scope: scope})
	}
}

func intersectOrSet(cur, scope []string) []string {
	if len(cur) == 0 {
		return scope
	}
	set := map[string]bool{}
	for _, s := range scope {
		set[s] = true
	}
	var out []string
	for _, s := range cur {
		if set[s] {
			out = append(out, s)
		}
	}
	return out
}

func (c *compiler) checkMatch(pid, rid string, m model.RouteMatch) bool {
	bad := false
	for _, id := range m.RuleSets {
		if _, ok := c.env.RuleSets[id]; !ok {
			c.issue(pid, rid, "invalid", "rule set %s not found", id)
			bad = true
		}
	}
	for _, re := range m.DomainRegex {
		if _, err := compileRegex(re); err != nil {
			c.issue(pid, rid, "invalid", "invalid regex %q: %v", re, err)
			bad = true
		}
	}
	for _, cidr := range append(append([]string{}, m.IPCIDR...), m.SourceIP...) {
		if _, err := parseCIDR(cidr); err != nil {
			c.issue(pid, rid, "invalid", "invalid CIDR %q", cidr)
			bad = true
		}
	}
	for _, p := range append(append([]string{}, m.Port...), m.SourcePort...) {
		if _, _, err := parsePort(p); err != nil {
			c.issue(pid, rid, "invalid", "invalid port %q", p)
			bad = true
		}
	}
	if m.Network != "" && m.Network != "tcp" && m.Network != "udp" {
		c.issue(pid, rid, "invalid", "network must be tcp or udp")
		bad = true
	}
	return bad
}

// RuleSetTag is the core tag of a rule set.
func RuleSetTag(rs *model.RuleSet) string {
	return "rs-" + strings.ToLower(strings.TrimPrefix(rs.ID, "rls_"))
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}
