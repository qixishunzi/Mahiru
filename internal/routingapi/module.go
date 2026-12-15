// Package routingapi exposes routing policies, rules, user exits and
// load-balancing policies over HTTP, with analysis, simulation and preview.
package routingapi

import (
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/balancer"
	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/core"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/geomatch"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/routing"
)

type module struct{ d *deps.Deps }

var scopes = []string{model.ScopeGlobal, model.ScopeServer, model.ScopeCore, model.ScopeInbound, model.ScopeNode, model.ScopePlan, model.ScopeUser, model.ScopeSubAccount}
var actionTypes = []string{"direct", "block", "outbound", "node", "chain", "egress_ip", "interface", "balance", "failover"}

// Register mounts routing endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	// the simulator answers GeoSite / GeoIP with the databases kept for agents
	routing.GeoLookup = geomatch.New(filepath.Join(d.Cfg.DataDir, "geodata"))
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.RoutingPolicy]{
		Name: "routing-policies", Perm: "routing", DefaultSort: "priority asc",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "scope", Type: crud.TEnum, Enum: scopes, Required: true, List: true, Filter: true},
			{Name: "scope_id", Type: crud.TString, List: true, Filter: true},
			{Name: "priority", Type: crud.TInt, List: true, Sort: true},
			{Name: "inherit", Type: crud.TBool, List: true},
			{Name: "default_action", Type: crud.TJSON},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "version", Type: crud.TInt, ReadOnly: true, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, p *model.RoutingPolicy) {
			p.Enabled, p.Inherit, p.Scope = true, true, model.ScopeGlobal
		},
		Validate: func(c *crud.Ctx, p *model.RoutingPolicy, old *model.RoutingPolicy) error {
			if p.Scope != model.ScopeGlobal && model.Deref(p.ScopeID) == "" {
				return httpx.InvalidField("scope_id", "non-global policies need a scope target")
			}
			if p.Scope == model.ScopeGlobal {
				p.ScopeID = nil
			}
			if err := checkScopeTarget(c.DB, p.Scope, model.Deref(p.ScopeID)); err != nil {
				return err
			}
			if a := p.DefaultAction.V; a.Type != "" {
				if err := checkAction(c.DB, a); err != nil {
					return httpx.InvalidField("default_action", err.Error())
				}
			}
			p.Version++
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, p *model.RoutingPolicy, old *model.RoutingPolicy) error {
			return snapshotPolicy(tx, p.ID, c.P)
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, p *model.RoutingPolicy) error {
			return tx.Where("policy_id = ?", p.ID).Delete(&model.RoutingRule{}).Error
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var nodes []model.Node
			if err := db.Where("routing_policy_id = ?", id).Limit(20).Find(&nodes).Error; err != nil {
				return nil, err
			}
			var out []httpx.Reference
			for _, n := range nodes {
				out = append(out, httpx.Reference{Type: "nodes", ID: n.ID, Name: n.Name})
			}
			return out, nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.RoutingRule]{
		Name: "routing-rules", Perm: "routing", DefaultSort: "priority asc",
		Fields: []crud.Field{
			{Name: "policy_id", Type: crud.TRef, Ref: "routing-policies", Required: true, List: true, Filter: true},
			{Name: "name", Type: crud.TString, List: true, Search: true},
			{Name: "group_name", Type: crud.TString, List: true, Filter: true},
			{Name: "priority", Type: crud.TInt, List: true, Sort: true},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "match", Type: crud.TJSON, Required: true},
			{Name: "action", Type: crud.TJSON, Required: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, r *model.RoutingRule) { r.Enabled = true },
		Validate: func(c *crud.Ctx, r *model.RoutingRule, old *model.RoutingRule) error {
			var pol model.RoutingPolicy
			if err := c.DB.Where("id = ?", r.PolicyID).Take(&pol).Error; err != nil {
				return httpx.InvalidField("policy_id", "policy not found")
			}
			if err := checkMatch(c.DB, r.Match.V); err != nil {
				return httpx.InvalidField("match", err.Error())
			}
			if err := checkAction(c.DB, r.Action.V); err != nil {
				return httpx.InvalidField("action", err.Error())
			}
			if r.Action.V.Type == "node" {
				if err := checkNodeTarget(c.DB, &pol, r.Action.V.NodeID); err != nil {
					return err
				}
			}
			if old == nil && r.Priority == 0 {
				var maxP int
				c.DB.Model(&model.RoutingRule{}).Where("policy_id = ?", r.PolicyID).Select("COALESCE(MAX(priority), 0)").Scan(&maxP)
				r.Priority = maxP + 10
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, r *model.RoutingRule, old *model.RoutingRule) error {
			if r.Action.V.Type == "node" {
				var pol model.RoutingPolicy
				if err := tx.Where("id = ?", r.PolicyID).Take(&pol).Error; err != nil {
					return err
				}
				if err := ensureNodeTarget(tx, &pol, r.Action.V.NodeID); err != nil {
					return err
				}
			}
			tx.Model(&model.RoutingPolicy{}).Where("id = ?", r.PolicyID).Update("version", gorm.Expr("version + 1"))
			return snapshotPolicy(tx, r.PolicyID, c.P)
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.UserExitBinding]{
		Name: "user-exits", Perm: "user_exits",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "subject_kind", Type: crud.TEnum, Enum: []string{"user", "plan"}, Required: true, List: true, Filter: true},
			{Name: "subject_id", Type: crud.TString, Required: true, List: true, Filter: true},
			{Name: "exit_kind", Type: crud.TEnum, Enum: []string{"outbound", "node", "egress_ip", "interface"}, Required: true, List: true},
			{Name: "exit_ref_id", Type: crud.TString, List: true},
			{Name: "egress_ip", Type: crud.TString},
			{Name: "interface", Type: crud.TString},
			{Name: "scope", Type: crud.TEnum, Enum: []string{"all", "match", "nodes"}, List: true},
			{Name: "match", Type: crud.TJSON},
			{Name: "node_ids", Type: crud.TRefs, Ref: "nodes"},
			{Name: "fallback_outbound_id", Type: crud.TRef, Ref: "outbounds"},
			{Name: "priority", Type: crud.TInt, List: true, Sort: true},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "created_by_user", Type: crud.TBool, ReadOnly: true, List: true},
		},
		Defaults: func(c *crud.Ctx, e *model.UserExitBinding) { e.Enabled, e.Scope = true, "all" },
		Validate: func(c *crud.Ctx, e *model.UserExitBinding, old *model.UserExitBinding) error {
			return ValidateExit(c.DB, e)
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.LBPolicy]{
		Name: "lb-policies", Perm: "lb_policies",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "strategy", Type: crud.TEnum, Enum: balancer.Strategies, Required: true, List: true, Filter: true},
			{Name: "params", Type: crud.TJSON},
			{Name: "health_check", Type: crud.TJSON},
			{Name: "remark", Type: crud.TText},
		},
		// forward chains name policies on their edges
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var out []httpx.Reference
			var chains []model.ForwardChain
			if err := db.Select("id", "name", "graph").Find(&chains).Error; err != nil {
				return nil, err
			}
			for _, ch := range chains {
				for _, e := range ch.Graph.V.Edges {
					if e.LBPolicyID == id {
						out = append(out, httpx.Reference{Type: "forward-chains", ID: ch.ID, Name: ch.Name})
						break
					}
				}
			}
			return out, nil
		},
		Validate: func(c *crud.Ctx, p *model.LBPolicy, old *model.LBPolicy) error {
			hc := p.HealthCheck.V
			if hc.Enabled {
				switch hc.Kind {
				case "tcp", "udp", "http", "https", "proxy":
				default:
					return httpx.InvalidField("health_check.kind", "tcp, udp, http, https or proxy")
				}
				if hc.IntervalSec != 0 && hc.IntervalSec < 2 {
					return httpx.InvalidField("health_check.interval_sec", "minimum 2 seconds")
				}
			}
			return nil
		},
	})
	a := d.Admin
	a.POST("/routing-policies/:id/reorder", auth.Perm("routing:write"), httpx.Handler(m.reorder))
	a.GET("/routing-policies/:id/analysis", auth.Perm("routing:read"), httpx.Handler(m.analysis))
	a.POST("/routing/simulate", auth.Perm("routing:read"), httpx.Handler(m.simulate))
	a.GET("/routing/preview", auth.Perm("routing:read"), httpx.Handler(m.preview))
}

func snapshotPolicy(tx *gorm.DB, policyID string, p *auth.Principal) error {
	var pol model.RoutingPolicy
	if err := tx.Where("id = ?", policyID).Take(&pol).Error; err != nil {
		return nil
	}
	var rules []model.RoutingRule
	tx.Where("policy_id = ?", policyID).Order("priority, id").Find(&rules)
	raw, _ := json.Marshal(map[string]any{"policy": pol, "rules": rules})
	var data map[string]any
	json.Unmarshal(raw, &data)
	by := ""
	if p != nil {
		by = p.ID
	}
	return tx.Create(&model.ResourceVersion{ResourceType: "routing-policies", ResourceID: policyID, Version: pol.Version, Data: model.J(data), CreatedBy: by}).Error
}

func checkScopeTarget(db *gorm.DB, scope, id string) error {
	var mdl any
	switch scope {
	case model.ScopeGlobal:
		return nil
	case model.ScopeServer:
		mdl = &model.Server{}
	case model.ScopeCore:
		mdl = &model.CoreInstance{}
	case model.ScopeInbound:
		mdl = &model.Inbound{}
	case model.ScopeNode:
		mdl = &model.Node{}
	case model.ScopePlan:
		mdl = &model.Plan{}
	case model.ScopeUser, model.ScopeSubAccount:
		mdl = &model.User{}
	default:
		return httpx.InvalidField("scope", "unknown scope")
	}
	var n int64
	db.Model(mdl).Where("id = ?", id).Count(&n)
	if n == 0 {
		return httpx.InvalidField("scope_id", scope+" "+id+" not found")
	}
	return nil
}

var reDomain = regexp.MustCompile(`^[A-Za-z0-9*._-]+$`)

func checkMatch(db *gorm.DB, m model.RouteMatch) error {
	for _, d := range append(append(append([]string{}, m.Domain...), m.DomainSuffix...), m.DomainKeyword...) {
		if !reDomain.MatchString(d) {
			return fmt.Errorf("invalid domain %q", d)
		}
	}
	for _, r := range m.DomainRegex {
		if _, err := regexp.Compile(r); err != nil {
			return fmt.Errorf("invalid regex %q", r)
		}
	}
	for _, c := range append(append([]string{}, m.IPCIDR...), m.SourceIP...) {
		if _, _, err := net.ParseCIDR(c); err != nil && net.ParseIP(c) == nil {
			return fmt.Errorf("invalid CIDR %q", c)
		}
	}
	if m.Network != "" && m.Network != "tcp" && m.Network != "udp" {
		return fmt.Errorf("network must be tcp or udp")
	}
	for _, p := range m.Protocol {
		switch p {
		case "http", "tls", "quic", "bittorrent", "dns", "stun":
		default:
			return fmt.Errorf("unsupported sniffed protocol %q", p)
		}
	}
	if len(m.RuleSets) > 0 {
		var n int64
		db.Model(&model.RuleSet{}).Where("id IN ?", m.RuleSets).Count(&n)
		if int(n) != len(m.RuleSets) {
			return fmt.Errorf("unknown rule set")
		}
	}
	for _, asn := range m.ASN {
		var n int64
		db.Model(&model.RuleSet{}).Where("kind = ? AND name = ?", "asn", fmt.Sprintf("AS%d", asn)).Count(&n)
		if n == 0 {
			return fmt.Errorf("ASN %d needs a rule set named AS%d (kind asn) containing its prefixes", asn, asn)
		}
	}
	return nil
}

func checkAction(db *gorm.DB, a model.RouteAction) error {
	switch a.Type {
	case "direct", "block":
		return nil
	case "outbound":
		var n int64
		db.Model(&model.Outbound{}).Where("id = ?", a.OutboundID).Count(&n)
		if n == 0 {
			return fmt.Errorf("outbound not found")
		}
	case "node":
		var n int64
		db.Model(&model.Node{}).Where("id = ?", a.NodeID).Count(&n)
		if n == 0 {
			return fmt.Errorf("node not found")
		}
	case "egress_ip":
		if net.ParseIP(a.EgressIP) == nil {
			return fmt.Errorf("invalid egress IP")
		}
	case "interface":
		if a.Interface == "" {
			return fmt.Errorf("interface is required")
		}
	case "balance", "failover":
		if len(a.Members) == 0 {
			return fmt.Errorf("members are required")
		}
		if a.Type == "failover" && len(a.Members) != 2 {
			return fmt.Errorf("failover takes two outbounds: primary and backup") // Xray has one fallback
		}
		var n int64
		db.Model(&model.Outbound{}).Where("id IN ?", a.Members).Count(&n)
		if int(n) != len(a.Members) {
			return fmt.Errorf("unknown member outbound")
		}
	case "chain":
		var n int64
		db.Model(&model.ForwardChain{}).Where("id = ?", a.ChainID).Count(&n)
		if n == 0 {
			return fmt.Errorf("chain not found")
		}
	default:
		return fmt.Errorf("action type must be one of %s", strings.Join(actionTypes, ", "))
	}
	return nil
}

// ValidateExit checks a user exit binding.
func ValidateExit(db *gorm.DB, e *model.UserExitBinding) error {
	switch e.SubjectKind {
	case "user":
		if checkScopeTarget(db, model.ScopeUser, e.SubjectID) != nil {
			return httpx.InvalidField("subject_id", "user not found")
		}
	case "plan":
		if checkScopeTarget(db, model.ScopePlan, e.SubjectID) != nil {
			return httpx.InvalidField("subject_id", "plan not found")
		}
	case "group":
		var n int64
		db.Model(&model.UserGroup{}).Where("id = ?", e.SubjectID).Count(&n)
		if n == 0 {
			return httpx.InvalidField("subject_id", "group not found")
		}
	}
	a := model.RouteAction{Type: e.ExitKind, OutboundID: e.ExitRefID, NodeID: e.ExitRefID, EgressIP: e.EgressIP, Interface: e.Interface}
	if err := checkAction(db, a); err != nil {
		return httpx.InvalidField("exit_ref_id", err.Error())
	}
	if e.Scope == "match" {
		if e.Match.V.IsEmpty() {
			return httpx.InvalidField("match", "scope match needs conditions")
		}
		if err := checkMatch(db, e.Match.V); err != nil {
			return httpx.InvalidField("match", err.Error())
		}
	}
	return nil
}

func (m *module) reorder(c *gin.Context) error {
	var in struct {
		RuleIDs []string `json:"rule_ids"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	pid := c.Param("id")
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		for i, id := range in.RuleIDs {
			res := tx.Model(&model.RoutingRule{}).Where("id = ? AND policy_id = ?", id, pid).Update("priority", (i+1)*10)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return httpx.InvalidField("rule_ids", "rule "+id+" does not belong to this policy")
			}
		}
		tx.Model(&model.RoutingPolicy{}).Where("id = ?", pid).Update("version", gorm.Expr("version + 1"))
		return snapshotPolicy(tx, pid, auth.FromGin(c))
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "routing-policies.reorder", ResourceType: "routing-policies", ResourceID: pid, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.InvalidateAll()
	httpx.NoContent(c)
	return nil
}

func (m *module) analysis(c *gin.Context) error {
	pid := c.Param("id")
	var rules []model.RoutingRule
	if err := m.d.DB.Where("policy_id = ?", pid).Order("priority, id").Find(&rules).Error; err != nil {
		return err
	}
	issues := routing.Analyze(rules)
	for _, r := range rules {
		if err := checkMatch(m.d.DB, r.Match.V); err != nil {
			issues = append(issues, routing.Issue{PolicyID: pid, RuleID: r.ID, Kind: "invalid", Message: err.Error()})
		}
		if err := checkAction(m.d.DB, r.Action.V); err != nil {
			issues = append(issues, routing.Issue{PolicyID: pid, RuleID: r.ID, Kind: "invalid", Message: err.Error()})
		}
	}
	outs := map[string]*model.Outbound{}
	var list []*model.Outbound
	m.d.DB.Find(&list)
	for _, o := range list {
		outs[o.ID] = o
	}
	issues = append(issues, routing.DetectOutboundLoops(outs)...)
	if issues == nil {
		issues = []routing.Issue{}
	}
	httpx.OK(c, gin.H{"issues": issues})
	return nil
}

// compileFor compiles routing for one core instance (for simulate/preview).
func (m *module) compileFor(serverID, coreID string) (*routing.Result, map[string]core.RuleSetRef, error) {
	db := m.d.DB
	var ci model.CoreInstance
	q := db.Where("server_id = ?", serverID)
	if coreID != "" {
		q = q.Where("id = ?", coreID)
	}
	if err := q.Order("created_at").Take(&ci).Error; err != nil {
		return nil, nil, httpx.InvalidField("server_id", "server has no core instance")
	}
	snap, err := access.Load(db, time.Now().UTC())
	if err != nil {
		return nil, nil, err
	}
	var ibs []model.Inbound
	db.Where("core_instance_id = ? AND enabled = ?", ci.ID, true).Find(&ibs)
	env := &routing.Env{ServerID: serverID, CoreID: ci.ID, Nodes: map[string]*model.Node{}, AllNodes: snap.Nodes, Outbounds: map[string]*model.Outbound{}, RuleSets: map[string]*model.RuleSet{}}
	inIDs := map[string]bool{}
	var inIDList []string
	for _, ib := range ibs {
		inIDs[ib.ID] = true
		inIDList = append(inIDList, ib.ID)
	}
	landingLinkInbounds := map[string]bool{}
	if len(inIDList) > 0 {
		var links []model.Outbound
		db.Select("landing_inbound_id", "link_credential_id").Where("landing_inbound_id IN ? AND enabled = ?", inIDList, true).Find(&links)
		for _, l := range links {
			if model.Deref(l.LinkCredentialID) != "" {
				landingLinkInbounds[model.Deref(l.LandingInboundID)] = true
			}
		}
	}
	for _, ib := range ibs {
		tags := []string{ib.Tag}
		for i := range ib.ExtraListen.V {
			tags = append(tags, fmt.Sprintf("%s-%d", ib.Tag, i+1))
		}
		env.Inbounds = append(env.Inbounds, routing.InboundRef{ID: ib.ID, Tags: tags, Shared: landingLinkInbounds[ib.ID]})
	}
	for id, n := range snap.Nodes {
		if inIDs[snap.ResolveInbound(n)] {
			env.Nodes[id] = n
		}
	}
	for uid, u := range snap.Users {
		for nid, g := range snap.UserNodes(uid) {
			if _, ok := env.Nodes[nid]; !ok {
				continue
			}
			var plans []string
			for _, e := range g.Entitlements {
				plans = append(plans, e.PlanID)
			}
			env.Identities = append(env.Identities, routing.IdentityRef{Identity: access.Identity(uid, nid), UserID: uid, ParentID: model.Deref(u.ParentID),
				GroupID: model.Deref(u.GroupID), NodeID: nid, InboundID: snap.ResolveInbound(snap.Nodes[nid]), PlanIDs: plans})
		}
	}
	var outs []*model.Outbound
	db.Where("server_id IS NULL OR server_id = ?", serverID).Find(&outs)
	for _, o := range outs {
		env.Outbounds[o.ID] = o
	}
	var pols []model.RoutingPolicy
	db.Where("enabled = ?", true).Find(&pols)
	for _, p := range pols {
		var rules []model.RoutingRule
		db.Where("policy_id = ?", p.ID).Find(&rules)
		env.Policies = append(env.Policies, routing.Policy{Policy: p, Rules: rules})
	}
	db.Where("enabled = ?", true).Find(&env.Exits)
	sets := map[string]core.RuleSetRef{}
	var rs []*model.RuleSet
	db.Where("enabled = ?", true).Find(&rs)
	for _, r := range rs {
		env.RuleSets[r.ID] = r
		sets[routing.RuleSetTag(r)] = desired.RuleSetRef(r)
	}
	return routing.Compile(env), sets, nil
}

type simInput struct {
	ServerID   string `json:"server_id"`
	CoreID     string `json:"core_instance_id"`
	InboundID  string `json:"inbound_id"`
	NodeID     string `json:"node_id"`
	UserID     string `json:"user_id"`
	Domain     string `json:"domain"`
	IP         string `json:"ip"`
	Port       int    `json:"port"`
	Network    string `json:"network"`
	Protocol   string `json:"protocol"`
	SourceIP   string `json:"source_ip"`
	SourcePort int    `json:"source_port"`
}

func (m *module) simulate(c *gin.Context) error {
	var in simInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.ServerID == "" && in.NodeID != "" {
		var n model.Node
		if m.d.DB.Where("id = ?", in.NodeID).Take(&n).Error == nil {
			in.ServerID = model.Deref(n.ServerID)
		}
	}
	if in.ServerID == "" {
		return httpx.InvalidField("server_id", "choose a server or a node")
	}
	res, sets, err := m.compileFor(in.ServerID, in.CoreID)
	if err != nil {
		return err
	}
	tag := ""
	if in.InboundID != "" {
		var ib model.Inbound
		if m.d.DB.Where("id = ?", in.InboundID).Take(&ib).Error == nil {
			tag = ib.Tag
		}
	} else if in.NodeID != "" {
		curID := in.NodeID
		for hop := 0; hop < 8 && curID != ""; hop++ {
			var n model.Node
			if m.d.DB.Where("id = ?", curID).Take(&n).Error != nil {
				break
			}
			if ibID := model.Deref(n.InboundID); ibID != "" {
				var ib model.Inbound
				if m.d.DB.Where("id = ?", ibID).Take(&ib).Error == nil {
					tag = ib.Tag
				}
				break
			}
			curID = model.Deref(n.TargetNodeID)
		}
	}
	ident := ""
	if in.UserID != "" && in.NodeID != "" {
		ident = access.Identity(in.UserID, in.NodeID)
	}
	out := routing.Simulate(res, sets, routing.SimInput{Identity: ident, InboundTag: tag, Domain: in.Domain, IP: in.IP, Port: in.Port,
		Network: in.Network, Protocol: in.Protocol, SourceIP: in.SourceIP, SourcePort: in.SourcePort})
	// translate tags back to outbound names
	name := out.Action
	for _, o := range res.UsedOutbounds {
		var ob model.Outbound
		if m.d.DB.Where("id = ?", o).Take(&ob).Error == nil && routing.OutboundTag(&ob) == out.Action {
			name = ob.Name
		}
	}
	httpx.OK(c, gin.H{"action": out.Action, "action_name": name, "matched": out.Matched, "trace": out.Trace, "issues": res.Issues})
	return nil
}

func (m *module) preview(c *gin.Context) error {
	res, _, err := m.compileFor(c.Query("server_id"), c.Query("core_instance_id"))
	if err != nil {
		return err
	}
	type row struct {
		Index  int            `json:"index"`
		Origin routing.Origin `json:"origin"`
		Rule   core.Rule      `json:"rule"`
	}
	var rows []row
	for i, r := range res.Rules {
		o := routing.Origin{}
		if i < len(res.Origins) {
			o = res.Origins[i]
		}
		rows = append(rows, row{Index: i, Origin: o, Rule: r})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Index < rows[j].Index })
	httpx.OK(c, gin.H{"rules": rows, "final": res.FinalTag, "synthetic_outbounds": res.Synthetic, "issues": res.Issues})
	return nil
}
