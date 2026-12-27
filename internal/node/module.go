// Package node manages logical nodes (the services offered to users and
// subscriptions) and node groups.
package node

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/cascade"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/nodespec"
	"mahiru/internal/protocol"
	"mahiru/pkg/secret"
)

type module struct{ d *deps.Deps }

var nodeTypes = []string{model.NodeDirect, model.NodeExternal, model.NodeRelay, model.NodePortForward, model.NodeMultiHop,
	model.NodeServerChain, model.NodeClientChain, model.NodeRouteSub, model.NodeSplit, model.NodeDedicated, model.NodeBalance,
	model.NodeHA, model.NodeLeased}

// ShareURI renders a ProxySpec as a share link (installed by the subscription module).
var ShareURI func(name string, spec model.ProxySpec) (string, error)

// Register mounts node endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Node]{
		Name: "nodes", Perm: "nodes", DefaultSort: "sort asc",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Group: "basic"},
			{Name: "type", Type: crud.TEnum, Enum: nodeTypes, Required: true, List: true, Filter: true, Group: "basic"},
			{Name: "server_id", Type: crud.TRef, Ref: "servers", List: true, Filter: true, Group: "basic"},
			{Name: "inbound_id", Type: crud.TRef, Ref: "inbounds", List: true, Filter: true, Group: "basic"},
			{Name: "target_node_id", Type: crud.TRef, Ref: "nodes", Group: "basic"},
			{Name: "parent_node_id", Type: crud.TRef, Ref: "nodes", Filter: true, ReadOnly: true},
			{Name: "outbound_id", Type: crud.TRef, Ref: "outbounds", Filter: true, Group: "routing"},
			{Name: "chain_id", Type: crud.TRef, Ref: "forward-chains", Filter: true, Group: "routing"},
			{Name: "forward_rule_id", Type: crud.TRef, Ref: "forward-rules", Group: "routing"},
			{Name: "routing_policy_id", Type: crud.TRef, Ref: "routing-policies", Group: "routing"},
			{Name: "external_node_id", Type: crud.TRef, Ref: "external-nodes", Group: "basic"},
			{Name: "client_chain", Type: crud.TRefs, Ref: "nodes", Group: "routing"},
			{Name: "host", Type: crud.TString, List: true, Search: true, Group: "address"},
			{Name: "port", Type: crud.TInt, Min: crud.I64(0), Max: crud.I64(65535), List: true, Group: "address"},
			{Name: "region", Type: crud.TString, List: true, Filter: true, Search: true, Group: "basic"},
			{Name: "country_code", Type: crud.TString, Filter: true, Group: "basic"},
			{Name: "tags", Type: crud.TTags, List: true, Filter: true, Group: "basic"},
			{Name: "group_ids", Type: crud.TRefs, Ref: "node-groups", Filter: true, Group: "basic"},
			{Name: "ratio_up_num", Type: crud.TInt, Min: crud.I64(0), Group: "billing"},
			{Name: "ratio_up_den", Type: crud.TInt, Min: crud.I64(1), Group: "billing"},
			{Name: "ratio_down_num", Type: crud.TInt, Min: crud.I64(0), Group: "billing"},
			{Name: "ratio_down_den", Type: crud.TInt, Min: crud.I64(1), Group: "billing"},
			{Name: "billing_point", Type: crud.TBool, Group: "billing"},
			{Name: "speed_limit_bps", Type: crud.TBps, Min: crud.I64(0), Group: "billing"},
			{Name: "sort", Type: crud.TInt, List: true, Sort: true, Group: "basic"},
			{Name: "visible", Type: crud.TBool, List: true, Filter: true, Group: "basic"},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true, Group: "basic"},
			{Name: "maintenance", Type: crud.TBool, List: true, Filter: true, Group: "basic"},
			{Name: "health", Type: crud.TString, List: true, ReadOnly: true, Filter: true},
			{Name: "latency_ms", Type: crud.TInt, List: true, ReadOnly: true, Sort: true},
			{Name: "egress_ip", Type: crud.TString, ReadOnly: true},
			{Name: "share_overrides", Type: crud.TJSON, Group: "address"},
			{Name: "owner_user_id", Type: crud.TRef, Ref: "users", Filter: true, ReadOnly: true},
			{Name: "remark", Type: crud.TText, Group: "basic"},
		},
		Defaults: func(c *crud.Ctx, n *model.Node) {
			n.Enabled, n.Visible, n.BillingPoint, n.Health = true, true, true, "unknown"
			n.RatioUpNum, n.RatioUpDen, n.RatioDownNum, n.RatioDownDen = 1, 1, 1, 1
		},
		Validate:     m.validate,
		References:   References,
		BeforeDelete: m.beforeDelete,
		Scope:        scope,
		Present:      present,
		PresentMany:  presentMany,
		Batch: map[string]func(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error){
			"rename": m.batchRename,
			"migrate": func(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error) {
				var in struct {
					InboundID string `json:"inbound_id"`
				}
				if json.Unmarshal(payload, &in) != nil || in.InboundID == "" {
					return nil, httpx.InvalidField("inbound_id", "target inbound is required")
				}
				var ib model.Inbound
				if err := c.DB.Where("id = ?", in.InboundID).Take(&ib).Error; err != nil {
					return nil, httpx.InvalidField("inbound_id", "inbound not found")
				}
				// node ids and user credentials are kept; only the terminating inbound changes
				res := c.DB.Model(&model.Node{}).Where("id IN ? AND inbound_id IS NOT NULL", ids).
					Updates(map[string]any{"inbound_id": ib.ID, "server_id": ib.ServerID})
				audit.Record(c.Context(), c.DB, audit.Entry{Action: "nodes.migrate", ResourceType: "nodes", Summary: fmt.Sprintf("%d 个节点 → %s", len(ids), ib.Name)})
				d.Desired.InvalidateAll()
				return gin.H{"updated": res.RowsAffected}, res.Error
			},
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.NodeGroup]{
		Name: "node-groups", Perm: "node_groups",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "kind", Type: crud.TEnum, Enum: []string{"static", "dynamic"}, List: true, Filter: true},
			{Name: "purpose", Type: crud.TEnum, Enum: []string{"node", "relay", "exit", "outbound"}, List: true, Filter: true},
			{Name: "members", Type: crud.TRefs, Ref: "nodes"},
			{Name: "filter", Type: crud.TJSON},
			{Name: "description", Type: crud.TString, List: true},
			{Name: "sort", Type: crud.TInt, List: true, Sort: true},
		},
		Defaults: func(c *crud.Ctx, g *model.NodeGroup) { g.Kind, g.Purpose = "static", "node" },
		Validate: func(c *crud.Ctx, g *model.NodeGroup, old *model.NodeGroup) error {
			if g.Kind == "dynamic" && g.Filter.V.NameRegex != "" {
				if _, err := regexp.Compile(g.Filter.V.NameRegex); err != nil {
					return httpx.InvalidField("filter.name_regex", "invalid regular expression")
				}
			}
			return nil
		},
		References: func(db *gorm.DB, gid string) ([]httpx.Reference, error) {
			var out []httpx.Reference
			var plans []model.Plan
			if err := db.Where("CAST(node_group_ids AS TEXT) LIKE ?", "%\""+gid+"\"%").Limit(20).Find(&plans).Error; err != nil {
				return nil, err
			}
			for _, p := range plans {
				out = append(out, httpx.Reference{Type: "plans", ID: p.ID, Name: p.Name})
			}
			return out, nil
		},
	})
	a := d.Admin
	a.GET("/node-protocols", auth.Perm("nodes:read"), httpx.Handler(m.protocols))
	a.GET("/nodes/:id/share", auth.Perm("users:credentials"), httpx.Handler(m.share))
	a.POST("/nodes/:id/sub-nodes", auth.Perm("nodes:write"), httpx.Handler(m.subNode))
	a.GET("/nodes/:id/landing-options", auth.Perm("nodes:write"), auth.Perm("outbounds:write"), httpx.Handler(m.landingOptions))
	a.POST("/nodes/:id/exits", auth.Perm("nodes:write"), httpx.Handler(m.exits))
	a.GET("/nodes/:id/relations", auth.Perm("nodes:read"), httpx.Handler(m.relations))
	a.GET("/node-groups/:id/members", auth.Perm("node_groups:read"), httpx.Handler(m.groupMembers))
}

func (m *module) validate(c *crud.Ctx, n *model.Node, old *model.Node) error {
	if n.RatioUpDen == 0 || n.RatioDownDen == 0 {
		return httpx.InvalidField("ratio_up_den", "denominator must be > 0")
	}
	n.Host = strings.TrimSpace(n.Host)
	if n.Host != "" && !ValidHost(n.Host) {
		return httpx.InvalidField("host", "enter an IP address or a domain name (no scheme, port or path)")
	}
	switch n.Type {
	case model.NodeDirect, model.NodeRouteSub, model.NodeDedicated, model.NodeSplit, model.NodeServerChain:
		ib := model.Deref(n.InboundID)
		if ib == "" {
			return httpx.InvalidField("inbound_id", "this node type needs an inbound")
		}
		var inb model.Inbound
		if err := c.DB.Where("id = ?", ib).Take(&inb).Error; err != nil {
			return httpx.InvalidField("inbound_id", "inbound not found")
		}
		if inb.AllowAnonymous {
			return httpx.InvalidField("inbound_id", "anonymous inbounds cannot be offered as user nodes")
		}
		n.ServerID = &inb.ServerID
		if n.Type == model.NodeRouteSub || n.Type == model.NodeSplit || n.Type == model.NodeDedicated {
			if err := checkUserRouting(c.DB, &inb); err != nil {
				return err
			}
		}
	case model.NodeRelay, model.NodePortForward, model.NodeMultiHop, model.NodeLeased:
		if model.Deref(n.TargetNodeID) == "" {
			return httpx.InvalidField("target_node_id", "relay nodes need a target node whose inbound authenticates users")
		}
		if n.Host == "" || n.Port == 0 {
			if model.Deref(n.ChainID) == "" && model.Deref(n.ForwardRuleID) == "" {
				return httpx.InvalidField("host", "relay nodes need an entry address and port (or a chain / forward rule)")
			}
		}
	case model.NodeExternal:
		if model.Deref(n.ExternalNodeID) == "" {
			return httpx.InvalidField("external_node_id", "is required")
		}
		n.BillingPoint = false // unmanaged: traffic cannot be metered
	case model.NodeClientChain:
		if len(n.ClientChain.V) == 0 {
			return httpx.InvalidField("client_chain", "list the front proxy nodes")
		}
		if model.Deref(n.TargetNodeID) == "" {
			return httpx.InvalidField("target_node_id", "choose the landing node")
		}
	case model.NodeBalance, model.NodeHA:
		if model.Deref(n.ChainID) == "" && model.Deref(n.TargetNodeID) == "" {
			return httpx.InvalidField("chain_id", "load-balanced / HA nodes are backed by a forward chain")
		}
	}
	// target loops
	seen := map[string]bool{}
	cur := model.Deref(n.TargetNodeID)
	for i := 0; cur != "" && i < 10; i++ {
		if cur == n.ID || seen[cur] {
			return httpx.InvalidField("target_node_id", "target chain forms a loop")
		}
		seen[cur] = true
		var t model.Node
		if c.DB.Where("id = ?", cur).Take(&t).Error != nil {
			return httpx.InvalidField("target_node_id", "target node not found")
		}
		cur = model.Deref(t.TargetNodeID)
	}
	if strings.ContainsAny(n.Name, "\n\r") {
		return httpx.InvalidField("name", "must be a single line")
	}
	return nil
}

// checkUserRouting refuses sub-nodes on inbounds whose core cannot route by user.
func checkUserRouting(db *gorm.DB, ib *model.Inbound) error {
	var ci model.CoreInstance
	if err := db.Where("id = ?", ib.CoreInstanceID).Take(&ci).Error; err != nil {
		return httpx.InvalidField("inbound_id", "core instance missing")
	}
	p, ok := protocol.Lookup(ib.Protocol)
	if !ok || !p.Cores[ci.Kind].UserRouting {
		return httpx.InvalidField("inbound_id", fmt.Sprintf("%s on %s cannot route per user; create a dedicated inbound for this node instead", ib.Protocol, ci.Kind))
	}
	return nil
}

// References lists users of a node.
func References(db *gorm.DB, nid string) ([]httpx.Reference, error) {
	// plans, groups, per-node limits and routing through the node are
	// unlinked when it is deleted; only what is built on it blocks
	return cascade.NodeBlockersErr(db, nid, nil)
}

// beforeDelete deletes what exists only for the node (its inbound, its relay
// chain, its users' credentials) and takes it out of plans, groups and routing.
func (m *module) beforeDelete(c *crud.Ctx, tx *gorm.DB, n *model.Node) error {
	servers, err := cascade.DeleteNode(tx, n)
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(servers...)
	return nil
}

func (m *module) batchRename(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error) {
	var in struct {
		Template string `json:"template"` // e.g. "{flag} {region} {name}"
	}
	if json.Unmarshal(payload, &in) != nil || in.Template == "" {
		return nil, httpx.InvalidField("template", "is required")
	}
	var nodes []model.Node
	c.DB.Where("id IN ?", ids).Find(&nodes)
	for i, n := range nodes {
		name := strings.NewReplacer("{name}", n.Name, "{region}", n.Region, "{country}", strings.ToUpper(n.CountryCode),
			"{flag}", flag(n.CountryCode), "{index}", fmt.Sprint(i+1), "{type}", n.Type).Replace(in.Template)
		c.DB.Model(&model.Node{}).Where("id = ?", n.ID).Update("name", strings.TrimSpace(name))
	}
	audit.Record(c.Context(), c.DB, audit.Entry{Action: "nodes.rename", ResourceType: "nodes", Summary: fmt.Sprintf("按模板 %q 重命名 %d 个节点", in.Template, len(nodes))})
	return gin.H{"updated": len(nodes)}, nil
}

func flag(cc string) string {
	cc = strings.ToUpper(cc)
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return ""
	}
	return string(rune(0x1F1E6+int(cc[0]-'A'))) + string(rune(0x1F1E6+int(cc[1]-'A')))
}

// share returns a share link for a user's credential on the node.
func (m *module) share(c *gin.Context) error {
	uid := c.Query("user_id")
	if uid == "" {
		return httpx.InvalidField("user_id", "choose a user")
	}
	// a link is issued either way, but the node only accepts it while one of
	// the user's active entitlements covers the node
	snap, err := access.LoadForUser(m.d.DB, uid, nowUTC())
	if err != nil {
		return err
	}
	spec, name, err := BuildForUserWithSnapshot(m.d.DB, snap, uid, c.Param("id"))
	if err != nil {
		return err
	}
	uri := ""
	if ShareURI != nil {
		if uri, err = ShareURI(name, spec); err != nil {
			return httpx.BadRequest(err.Error())
		}
	}
	granted := snap.UserNodes(uid)[c.Param("id")] != nil
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "nodes.share", ResourceType: "nodes", ResourceID: c.Param("id"), Summary: "为用户 " + usernameOf(m.d.DB, uid) + " 生成分享链接"})
	httpx.OK(c, gin.H{"uri": uri, "qr_text": uri, "granted": granted})
	return nil
}

// UserBuildCache holds preloaded rows shared across BuildForUserWithSnapshot
// calls for a single user so listing a user's nodes avoids N+1 queries.
type UserBuildCache struct {
	Inbounds map[string]*model.Inbound
	Servers  map[string]*model.Server
	Creds    map[string]*model.UserCredential // keyed by node_id
}

// PreloadUserBuildCache batch-loads full inbounds, servers and existing
// credentials for a user's granted nodes.
func PreloadUserBuildCache(db *gorm.DB, snap *access.Snapshot, userID string, nodeIDs []string) *UserBuildCache {
	cache := &UserBuildCache{
		Inbounds: map[string]*model.Inbound{},
		Servers:  map[string]*model.Server{},
		Creds:    map[string]*model.UserCredential{},
	}
	if len(nodeIDs) == 0 {
		return cache
	}
	ibSet := map[string]struct{}{}
	srvSet := map[string]struct{}{}
	for _, nid := range nodeIDs {
		var n *model.Node
		if snap != nil {
			n = snap.Nodes[nid]
		}
		if n == nil {
			continue
		}
		if ibID := resolveInbound(db, snap, n); ibID != "" {
			ibSet[ibID] = struct{}{}
		}
		if sid := model.Deref(n.ServerID); sid != "" {
			srvSet[sid] = struct{}{}
		}
	}
	if len(ibSet) > 0 {
		var ibs []model.Inbound
		db.Where("id IN ?", strKeys(ibSet)).Find(&ibs)
		for i := range ibs {
			ib := &ibs[i]
			cache.Inbounds[ib.ID] = ib
			if ib.ServerID != "" {
				srvSet[ib.ServerID] = struct{}{}
			}
		}
	}
	if len(srvSet) > 0 {
		var srvs []model.Server
		db.Where("id IN ?", strKeys(srvSet)).Find(&srvs)
		for i := range srvs {
			cache.Servers[srvs[i].ID] = &srvs[i]
		}
	}
	var creds []model.UserCredential
	db.Where("user_id = ? AND node_id IN ?", userID, nodeIDs).Find(&creds)
	for i := range creds {
		cache.Creds[creds[i].NodeID] = &creds[i]
	}
	return cache
}

// BuildForUser builds the client spec of node for a user (credential created if missing).
func BuildForUser(db *gorm.DB, nodeID, userID string) (model.ProxySpec, string, error) {
	return BuildForUserWithSnapshot(db, nil, userID, nodeID)
}

// BuildForUserWithSnapshot builds the client spec of nodeID for userID reusing
// an already-loaded access snapshot and optional preloaded caches.
func BuildForUserWithSnapshot(db *gorm.DB, snap *access.Snapshot, userID, nodeID string, caches ...*UserBuildCache) (model.ProxySpec, string, error) {
	var cache *UserBuildCache
	if len(caches) > 0 {
		cache = caches[0]
	}
	var n *model.Node
	if snap != nil {
		n = snap.Nodes[nodeID]
	}
	if n == nil {
		var row model.Node
		if err := db.Where("id = ?", nodeID).Take(&row).Error; err != nil {
			return model.ProxySpec{}, "", err
		}
		n = &row
	}
	ibID := resolveInbound(db, snap, n)
	if ibID == "" {
		return model.ProxySpec{}, "", httpx.BadRequest("node has no terminating inbound")
	}
	var ib *model.Inbound
	if cache != nil {
		ib = cache.Inbounds[ibID]
	}
	if ib == nil {
		var row model.Inbound
		if err := db.Where("id = ?", ibID).Take(&row).Error; err != nil {
			return model.ProxySpec{}, "", err
		}
		ib = &row
		if cache != nil && cache.Inbounds != nil {
			cache.Inbounds[ibID] = ib
		}
	}
	var srv *model.Server
	srvID := model.Deref(n.ServerID)
	if srvID == "" {
		srvID = ib.ServerID
	}
	if cache != nil {
		srv = cache.Servers[srvID]
	}
	if srv == nil && srvID != "" {
		var row model.Server
		if db.Where("id = ?", srvID).Take(&row).Error == nil {
			srv = &row
			if cache != nil && cache.Servers != nil {
				cache.Servers[srvID] = srv
			}
		}
	}
	if srv == nil {
		srv = &model.Server{}
	}
	var cred *model.UserCredential
	if cache != nil {
		cred = cache.Creds[nodeID]
	}
	if cred == nil {
		var err error
		cred, err = EnsureCredential(db, userID, nodeID)
		if err != nil {
			return model.ProxySpec{}, "", err
		}
		if cache != nil && cache.Creds != nil {
			cache.Creds[nodeID] = cred
		}
	}
	spec, err := nodespec.Build(nodespec.Input{Node: n, Inbound: ib, Server: srv,
		Cred: nodespec.Cred{Identity: cred.Identity, UUID: cred.UUID.Plain(), Secret: cred.Secret.Plain()}})
	if err != nil {
		return model.ProxySpec{}, "", httpx.BadRequest(err.Error())
	}
	return spec, n.Name, nil
}

func resolveInbound(db *gorm.DB, snap *access.Snapshot, n *model.Node) string {
	if snap != nil {
		if id := snap.ResolveInbound(n); id != "" {
			return id
		}
	}
	cur := n
	for i := 0; i < 8 && cur != nil; i++ {
		if id := model.Deref(cur.InboundID); id != "" {
			return id
		}
		next := model.Deref(cur.TargetNodeID)
		if next == "" {
			return ""
		}
		if snap != nil && snap.Nodes[next] != nil {
			cur = snap.Nodes[next]
			continue
		}
		var t model.Node
		if db.Select("id", "inbound_id", "target_node_id").Where("id = ?", next).Take(&t).Error != nil {
			return ""
		}
		cur = &t
	}
	return ""
}

// EnsureCredential returns (creating if needed) the credential of user on node.
func EnsureCredential(db *gorm.DB, userID, nodeID string) (*model.UserCredential, error) {
	var uc model.UserCredential
	err := db.Where("user_id = ? AND node_id = ?", userID, nodeID).Take(&uc).Error
	if err == nil {
		return &uc, nil
	}
	if !model.IsNotFound(err) {
		return nil, err
	}
	uc = model.UserCredential{UserID: userID, NodeID: nodeID, Identity: access.Identity(userID, nodeID),
		UUID: secret.String(protocol.NewUUID()), Secret: secret.String(protocol.NewSecret())}
	if err := db.Create(&uc).Error; err != nil {
		// concurrent creation: read back
		if e2 := db.Where("user_id = ? AND node_id = ?", userID, nodeID).Take(&uc).Error; e2 == nil {
			return &uc, nil
		}
		return nil, err
	}
	return &uc, nil
}

type subNodeInput struct {
	Name            string   `json:"name"`
	OutboundID      string   `json:"outbound_id"`
	RoutingPolicyID string   `json:"routing_policy_id"`
	Type            string   `json:"type"`
	RatioNum        uint64   `json:"ratio_num"`
	RatioDen        uint64   `json:"ratio_den"`
	Tags            []string `json:"tags"`
	SpeedLimitBps   int64    `json:"speed_limit_bps"`
}

// subNode creates a logical routing sub-node on the parent's inbound.
func (m *module) subNode(c *gin.Context) error {
	var parent model.Node
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&parent).Error; err != nil {
		return err
	}
	ibID := model.Deref(parent.InboundID)
	if ibID == "" {
		return httpx.BadRequest("sub-nodes require a parent with a real inbound")
	}
	var ib model.Inbound
	if err := m.d.DB.Where("id = ?", ibID).Take(&ib).Error; err != nil {
		return err
	}
	if err := checkUserRouting(m.d.DB, &ib); err != nil {
		return err
	}
	var in subNodeInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.Name == "" {
		return httpx.InvalidField("name", "is required")
	}
	if in.OutboundID == "" && in.RoutingPolicyID == "" {
		return httpx.InvalidField("outbound_id", "choose an outbound or a routing policy")
	}
	if in.OutboundID != "" {
		var n int64
		m.d.DB.Model(&model.Outbound{}).Where("id = ?", in.OutboundID).Count(&n)
		if n == 0 {
			return httpx.InvalidField("outbound_id", "outbound not found")
		}
	}
	if in.RatioDen == 0 {
		in.RatioNum, in.RatioDen = 1, 1
	}
	typ := in.Type
	if typ == "" {
		typ = model.NodeRouteSub
	}
	n := model.Node{Name: in.Name, Type: typ, ServerID: parent.ServerID, InboundID: &ib.ID, ParentNodeID: &parent.ID,
		Host: parent.Host, Port: parent.Port, Region: parent.Region, CountryCode: parent.CountryCode, Tags: model.J(in.Tags),
		RatioUpNum: in.RatioNum, RatioUpDen: in.RatioDen, RatioDownNum: in.RatioNum, RatioDownDen: in.RatioDen,
		SpeedLimitBps: in.SpeedLimitBps, Enabled: true, Visible: true, BillingPoint: true, Health: parent.Health, Sort: parent.Sort + 1}
	if in.OutboundID != "" {
		n.OutboundID = &in.OutboundID
	}
	if in.RoutingPolicyID != "" {
		n.RoutingPolicyID = &in.RoutingPolicyID
	}
	err := m.d.DB.Create(&n).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "nodes.sub_node", ResourceType: "nodes", ResourceID: n.ID, Summary: "在 " + parent.Name + " 下创建 " + n.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(ib.ServerID)
	httpx.Created(c, n)
	return nil
}

func (m *module) relations(c *gin.Context) error {
	var n model.Node
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&n).Error; err != nil {
		return err
	}
	out := gin.H{"node": n}
	if id := model.Deref(n.ServerID); id != "" {
		var s model.Server
		if m.d.DB.Select("id", "name", "status").Where("id = ?", id).Take(&s).Error == nil {
			out["server"] = gin.H{"id": s.ID, "name": s.Name, "status": s.Status}
		}
	}
	if id := model.Deref(n.InboundID); id != "" {
		var ib model.Inbound
		if m.d.DB.Select("id", "name", "protocol", "port").Where("id = ?", id).Take(&ib).Error == nil {
			out["inbound"] = gin.H{"id": ib.ID, "name": ib.Name, "protocol": ib.Protocol, "port": ib.Port}
		}
	}
	if id := model.Deref(n.OutboundID); id != "" {
		var o model.Outbound
		if m.d.DB.Select("id", "name", "kind").Where("id = ?", id).Take(&o).Error == nil {
			out["outbound"] = gin.H{"id": o.ID, "name": o.Name, "kind": o.Kind}
		}
	}
	var children []model.Node
	m.d.DB.Select("id", "name", "type").Where("parent_node_id = ? OR target_node_id = ?", n.ID, n.ID).Find(&children)
	out["children"] = children
	var plans []model.Plan
	m.d.DB.Select("id", "name").Where("CAST(node_ids AS TEXT) LIKE ?", "%\""+n.ID+"\"%").Find(&plans)
	out["plans"] = plans
	var groups []model.NodeGroup
	m.d.DB.Select("id", "name").Where("CAST(members AS TEXT) LIKE ?", "%\""+n.ID+"\"%").Find(&groups)
	out["groups"] = groups
	var users int64
	m.d.DB.Model(&model.UserCredential{}).Where("node_id = ?", n.ID).Count(&users)
	out["users_count"] = users
	httpx.OK(c, out)
	return nil
}

func (m *module) groupMembers(c *gin.Context) error {
	snap, err := access.Load(m.d.DB, nowUTC())
	if err != nil {
		return err
	}
	ids := snap.GroupMembers(c.Param("id"))
	var list []string
	for id := range ids {
		list = append(list, id)
	}
	var nodes []model.Node
	if len(list) > 0 {
		m.d.DB.Where("id IN ?", list).Order("sort").Find(&nodes)
	}
	httpx.OK(c, nodes)
	return nil
}

// ValidHost reports whether h is something a client can dial: an IP address
// (IPv6 without brackets) or a DNS name such as a DDNS domain.
func ValidHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if len(h) > 253 || strings.HasSuffix(h, ".") {
		return false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, r := range l {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	// a name whose last label is all digits would be a malformed IPv4 address
	last := labels[len(labels)-1]
	return strings.Trim(last, "0123456789") != ""
}

// usernameOf names a user for audit summaries (which are read by people, so carry no ids).
func usernameOf(db *gorm.DB, id string) string {
	var u model.User
	if db.Select("username").Where("id = ?", id).Take(&u).Error == nil && u.Username != "" {
		return u.Username
	}
	return "（已删除）"
}
