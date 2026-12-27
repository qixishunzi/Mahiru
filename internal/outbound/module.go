// Package outbound manages egress resources: direct/block/dns, explicit
// proxies, landing links to other managed servers (with isolated internal
// link credentials), groups, WireGuard and custom outbounds.
package outbound

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/portalloc"
	"mahiru/internal/protocol"
	"mahiru/internal/routing"
	"mahiru/internal/server"
	"mahiru/pkg/id"
	"mahiru/pkg/secret"
)

type module struct{ d *deps.Deps }

var kinds = []string{model.OutboundDirect, model.OutboundBlock, model.OutboundDNS, model.OutboundProxy, model.OutboundLanding,
	model.OutboundNode, model.OutboundExternal, model.OutboundWG, model.OutboundGroup, model.OutboundCustom}

// Register mounts outbound endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Outbound]{
		Name: "outbounds", Perm: "outbounds",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "tag", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "kind", Type: crud.TEnum, Enum: kinds, Required: true, List: true, Filter: true},
			{Name: "server_id", Type: crud.TRef, Ref: "servers", List: true, Filter: true},
			{Name: "proxy", Type: crud.TJSON},
			{Name: "source_ip", Type: crud.TString},
			{Name: "interface", Type: crud.TString},
			{Name: "via_outbound_id", Type: crud.TRef, Ref: "outbounds"},
			{Name: "members", Type: crud.TRefs, Ref: "outbounds"},
			{Name: "strategy", Type: crud.TEnum, Enum: []string{"random", "round_robin", "least_ping", "least_load", "failover", "url_test"}},
			{Name: "fallback_id", Type: crud.TRef, Ref: "outbounds"},
			{Name: "node_id", Type: crud.TRef, Ref: "nodes", List: true},
			{Name: "external_node_id", Type: crud.TRef, Ref: "external-nodes"},
			{Name: "landing_server_id", Type: crud.TRef, Ref: "servers", ReadOnly: true},
			{Name: "landing_inbound_id", Type: crud.TRef, Ref: "inbounds", ReadOnly: true},
			{Name: "custom", Type: crud.TJSON},
			{Name: "domain_strategy", Type: crud.TEnum, Enum: []string{"", "ipv4", "ipv6", "prefer_ipv4", "prefer_ipv6"}},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "health", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "egress_ip", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "latency_ms", Type: crud.TInt, List: true, ReadOnly: true},
			{Name: "checked_at", Type: crud.TTime, ReadOnly: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults:   func(c *crud.Ctx, o *model.Outbound) { o.Enabled = true },
		Validate:   m.validate,
		References: References,
		BeforeSave: func(c *crud.Ctx, tx *gorm.DB, o *model.Outbound, old *model.Outbound) error {
			if old != nil {
				RestoreMaskedProxySpec(&o.Proxy.V, old.Proxy.V)
			}
			return nil
		},
		Present: func(c *crud.Ctx, o *model.Outbound) any {
			cp := *o
			cp.Proxy = secret.JSON[model.ProxySpec]{V: MaskProxySpec(cp.Proxy.V)}
			return &cp
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, o *model.Outbound) error {
			// a WARP outbound removed here takes its account record with it
			if err := tx.Where("outbound_id = ?", o.ID).Delete(&model.WarpAccount{}).Error; err != nil {
				return err
			}
			if lid := model.Deref(o.LinkCredentialID); lid != "" {
				return tx.Where("id = ?", lid).Delete(&model.LinkCredential{}).Error
			}
			return nil
		},
	})
	d.Admin.POST("/outbounds/landing", auth.Perm("outbounds:write"), httpx.Handler(m.landing))
	d.Admin.POST("/outbounds/:id/test", auth.Perm("outbounds:write"), httpx.Handler(m.test))
	d.Admin.POST("/outbounds/:id/rotate-link", auth.Perm("outbounds:write"), httpx.Handler(m.rotateLink))
}

func maskIf(s string) string {
	if s == "" {
		return ""
	}
	return secret.Masked
}

func isMasked(s string) bool {
	return s == secret.Masked || s == "********"
}

// MaskProxySpec returns a copy of spec with all credential fields masked.
func MaskProxySpec(spec model.ProxySpec) model.ProxySpec {
	spec.Password = maskIf(spec.Password)
	spec.UUID = maskIf(spec.UUID)
	spec.ObfsPassword = maskIf(spec.ObfsPassword)
	if spec.WireGuard != nil {
		w := *spec.WireGuard
		w.PrivateKey = maskIf(w.PrivateKey)
		w.PresharedKey = maskIf(w.PresharedKey)
		spec.WireGuard = &w
	}
	if spec.ShadowTLS != nil {
		st := *spec.ShadowTLS
		st.Password = maskIf(st.Password)
		spec.ShadowTLS = &st
	}
	return spec
}

// RestoreMaskedProxySpec restores masked secret placeholders in cur from old.
func RestoreMaskedProxySpec(cur *model.ProxySpec, old model.ProxySpec) {
	if isMasked(cur.Password) {
		cur.Password = old.Password
	}
	if isMasked(cur.UUID) {
		cur.UUID = old.UUID
	}
	if isMasked(cur.ObfsPassword) {
		cur.ObfsPassword = old.ObfsPassword
	}
	if cur.WireGuard != nil && old.WireGuard != nil {
		if isMasked(cur.WireGuard.PrivateKey) {
			cur.WireGuard.PrivateKey = old.WireGuard.PrivateKey
		}
		if isMasked(cur.WireGuard.PresharedKey) {
			cur.WireGuard.PresharedKey = old.WireGuard.PresharedKey
		}
	}
	if cur.ShadowTLS != nil && old.ShadowTLS != nil {
		if isMasked(cur.ShadowTLS.Password) {
			cur.ShadowTLS.Password = old.ShadowTLS.Password
		}
	}
}

// ValidateProxySpec checks that p is a valid outbound proxy or WireGuard spec.
func ValidateProxySpec(p model.ProxySpec) error {
	if p.Server == "" || p.Port <= 0 || p.Port > 65535 {
		return httpx.InvalidField("proxy", "server and port are required")
	}
	proto, ok := protocol.Lookup(p.Protocol)
	if p.Protocol == "wireguard" {
		if p.WireGuard == nil || p.WireGuard.PrivateKey == "" || p.WireGuard.PeerPublicKey == "" || len(p.WireGuard.Address) == 0 {
			return httpx.InvalidField("proxy.wireguard", "private key, peer public key and address are required")
		}
		return nil
	}
	if !ok {
		return httpx.InvalidField("proxy.protocol", "unsupported protocol")
	}
	usable := false
	for _, cs := range proto.Cores {
		if cs.Outbound {
			usable = true
		}
	}
	if !usable {
		return httpx.InvalidField("proxy.protocol", "no supported core can use this protocol as an outbound")
	}
	if p.Protocol == "shadowsocks" && !contains(protocol.SSMethods, p.Method) {
		return httpx.InvalidField("proxy.method", "unsupported or obsolete cipher")
	}
	if p.Flow != "" && p.Flow != "xtls-rprx-vision" {
		return httpx.InvalidField("proxy.flow", "only xtls-rprx-vision is supported")
	}
	return nil
}

func (m *module) validate(c *crud.Ctx, o *model.Outbound, old *model.Outbound) error {
	if o.Tag == "" {
		o.Tag = "o-" + strings.ToLower(id.Token(5))
	}
	switch o.Tag {
	case "direct", "block", "api", "dns-out":
		return httpx.InvalidField("tag", "reserved tag")
	}
	if old != nil {
		// a secret field masked in output must not overwrite the stored value
		RestoreMaskedProxySpec(&o.Proxy.V, old.Proxy.V)
	}
	switch o.Kind {
	case model.OutboundProxy, model.OutboundWG:
		if err := ValidateProxySpec(o.Proxy.V); err != nil {
			return err
		}
	case model.OutboundGroup:
		if len(o.Members.V) == 0 {
			return httpx.InvalidField("members", "a group needs members")
		}
	case model.OutboundNode:
		if model.Deref(o.NodeID) == "" {
			return httpx.InvalidField("node_id", "is required")
		}
	case model.OutboundExternal:
		if model.Deref(o.ExternalNodeID) == "" {
			return httpx.InvalidField("external_node_id", "is required")
		}
	case model.OutboundLanding:
		if old == nil {
			return httpx.BadRequest("landing outbounds are created with POST /outbounds/landing")
		}
	case model.OutboundCustom:
		if len(o.Custom.V) == 0 {
			return httpx.InvalidField("custom", "custom configuration is empty")
		}
	}
	// loop detection over all outbounds including this change
	all := map[string]*model.Outbound{}
	var list []*model.Outbound
	c.DB.Find(&list)
	for _, x := range list {
		all[x.ID] = x
	}
	cp := *o
	key := cp.ID
	if key == "" {
		key = "__new__"
		cp.ID = key
	}
	all[key] = &cp
	if is := routing.DetectOutboundLoops(all); len(is) > 0 {
		return httpx.InvalidField("via_outbound_id", is[0].Message)
	}
	for _, mid := range o.Members.V {
		mo, ok := all[mid]
		if !ok {
			return httpx.InvalidField("members", "outbound "+mid+" not found")
		}
		// an Xray balancer picks among outbounds, never other balancers
		if mo.Kind == model.OutboundGroup {
			return httpx.InvalidField("members", "a group cannot contain another group")
		}
	}
	if fid := model.Deref(o.FallbackID); fid != "" {
		fo, ok := all[fid]
		if !ok {
			return httpx.InvalidField("fallback_id", "outbound "+fid+" not found")
		}
		if fo.Kind == model.OutboundGroup {
			return httpx.InvalidField("fallback_id", "a group cannot be the fallback")
		}
	}
	if o.Kind == model.OutboundGroup && o.Strategy == "failover" && len(o.Members.V) != 2 {
		return httpx.InvalidField("members", "failover takes two outbounds: primary and backup") // Xray has one fallback
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// References lists users of an outbound.
func References(db *gorm.DB, oid string) ([]httpx.Reference, error) {
	var out []httpx.Reference
	var nodes []model.Node
	if err := db.Where("outbound_id = ?", oid).Limit(20).Find(&nodes).Error; err != nil {
		return nil, err
	}
	for _, n := range nodes {
		out = append(out, httpx.Reference{Type: "nodes", ID: n.ID, Name: n.Name})
	}
	var outs []model.Outbound
	if err := db.Where("via_outbound_id = ? OR fallback_id = ? OR CAST(members AS TEXT) LIKE ?", oid, oid, "%\""+oid+"\"%").Limit(20).Find(&outs).Error; err != nil {
		return nil, err
	}
	for _, o := range outs {
		out = append(out, httpx.Reference{Type: "outbounds", ID: o.ID, Name: o.Name})
	}
	var rules []model.RoutingRule
	if err := db.Where("CAST(action AS TEXT) LIKE ?", "%\""+oid+"\"%").Limit(20).Find(&rules).Error; err != nil {
		return nil, err
	}
	for _, r := range rules {
		out = append(out, httpx.Reference{Type: "routing-rules", ID: r.ID, Name: r.Name})
	}
	var pols []model.RoutingPolicy
	if err := db.Where("CAST(default_action AS TEXT) LIKE ?", "%\""+oid+"\"%").Limit(20).Find(&pols).Error; err != nil {
		return nil, err
	}
	for _, p := range pols {
		out = append(out, httpx.Reference{Type: "routing-policies", ID: p.ID, Name: p.Name})
	}
	var exits []model.UserExitBinding
	if err := db.Where("exit_ref_id = ? OR fallback_outbound_id = ?", oid, oid).Limit(20).Find(&exits).Error; err != nil {
		return nil, err
	}
	for _, e := range exits {
		out = append(out, httpx.Reference{Type: "user-exits", ID: e.ID, Name: e.Name})
	}
	var dns []model.DNSPolicy
	if err := db.Where("CAST(servers AS TEXT) LIKE ?", "%\""+oid+"\"%").Limit(20).Find(&dns).Error; err != nil {
		return nil, err
	}
	for _, p := range dns {
		out = append(out, httpx.Reference{Type: "dns-policies", ID: p.ID, Name: p.Name})
	}
	return out, nil
}

type landingInput struct {
	Name            string `json:"name"`
	EntryServerID   string `json:"entry_server_id"` // empty = usable on every server
	LandingServerID string `json:"landing_server_id"`
	InboundID       string `json:"inbound_id"` // reuse an existing inbound; otherwise an internal one is created
	Protocol        string `json:"protocol"`   // for new internal inbounds: shadowsocks (default) | vless | trojan
	Address         string `json:"address"`    // connect address override (e.g. private link IP)
}

// landing creates (or reuses) an inbound on the landing server, an isolated
// link credential and an outbound pointing to it.
// LandingInput describes a landing link: an outbound on the entry server to
// an inbound on the landing server, with its own link credential.
type LandingInput = landingInput

// CreateLanding creates (or reuses) an inbound on the landing server, an
// isolated link credential and an outbound pointing to it, inside tx.
func CreateLanding(tx *gorm.DB, in LandingInput) (*model.Outbound, error) {
	var land model.Server
	if err := tx.Where("id = ?", in.LandingServerID).Take(&land).Error; err != nil {
		return nil, httpx.InvalidField("landing_server_id", "server not found")
	}
	if in.EntryServerID != "" {
		if in.EntryServerID == in.LandingServerID {
			return nil, httpx.InvalidField("entry_server_id", "entry and landing must differ")
		}
		var n int64
		tx.Model(&model.Server{}).Where("id = ?", in.EntryServerID).Count(&n)
		if n == 0 {
			return nil, httpx.InvalidField("entry_server_id", "server not found")
		}
	}
	var out model.Outbound
	err := func() error {
		var ib model.Inbound
		if in.InboundID != "" {
			if err := tx.Where("id = ? AND server_id = ?", in.InboundID, land.ID).Take(&ib).Error; err != nil {
				return httpx.InvalidField("inbound_id", "inbound not found on landing server")
			}
			if ib.AllowAnonymous {
				return httpx.InvalidField("inbound_id", "anonymous inbounds cannot carry link credentials")
			}
		} else {
			var ci model.CoreInstance
			if err := tx.Where("server_id = ? AND enabled = ?", land.ID, true).Order("created_at").Take(&ci).Error; err != nil {
				return httpx.BadRequest("the landing server has no enabled core instance; create one first")
			}
			proto := in.Protocol
			if proto == "" {
				proto = "shadowsocks"
			}
			ib = model.Inbound{ServerID: land.ID, CoreInstanceID: ci.ID, Name: "link-" + land.Name, Tag: "in-" + strings.ToLower(id.Token(5)),
				Protocol: proto, Internal: true, Enabled: true, Sniffing: true, Transport: model.J(model.TransportSpec{Type: "raw"}),
				Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
			switch proto {
			case "shadowsocks":
				ib.Settings.V["method"] = "2022-blake3-aes-128-gcm"
				k, _ := protocol.NewSS2022ServerKey("2022-blake3-aes-128-gcm")
				ib.SSServerKey = secret.String(k)
			case "vless":
				priv, _, _ := protocol.RealityKeyPair()
				ib.RealityPrivateKey = secret.String(priv)
				ib.Security = model.J(model.SecuritySpec{Type: "reality", Fingerprint: "chrome", Reality: &model.RealitySpec{
					Dest: "www.microsoft.com:443", ServerNames: []string{"www.microsoft.com"}, ShortIDs: []string{protocol.NewShortID()}}})
				ib.Settings.V["flow"] = "xtls-rprx-vision"
			default:
				return httpx.InvalidField("protocol", "internal links support shadowsocks or vless (REALITY)")
			}
			p, err := portalloc.Allocate(tx, &land, protocol.ListenNetwork(proto, "raw"), 1)
			if err != nil {
				return httpx.BadRequest(err.Error())
			}
			ib.Port = p
			if probs := protocol.ValidateInbound(protocol.InboundCheck{Core: ci.Kind, Protocol: proto, Transport: ib.Transport.V,
				Security: ib.Security.V, Settings: ib.Settings.V, HasRealityKey: ib.RealityPrivateKey.IsSet(), Internal: true}); len(probs) > 0 {
				return httpx.BadRequest(probs[0].Field + ": " + probs[0].Message)
			}
			if err := tx.Create(&ib).Error; err != nil {
				return err
			}
		}
		lc := model.LinkCredential{OwnerKind: "outbound"}
		lc.UUID = secret.String(protocol.NewUUID())
		lc.Secret = secret.String(protocol.NewSecret())
		lc.Identity = "pending"
		if err := tx.Create(&lc).Error; err != nil {
			return err
		}
		lc.Identity = access.LinkIdentity(lc.ID)
		name := in.Name
		if name == "" {
			name = "landing → " + land.Name
		}
		out = model.Outbound{Name: name, Tag: "o-" + strings.ToLower(id.Token(5)), Kind: model.OutboundLanding, Enabled: true,
			LandingServerID: &land.ID, LandingInboundID: &ib.ID, LinkCredentialID: &lc.ID}
		if in.EntryServerID != "" {
			out.ServerID = &in.EntryServerID
		}
		if in.Address != "" {
			out.Proxy = secret.JSON[model.ProxySpec]{V: model.ProxySpec{Server: in.Address}}
		}
		// attach to the landing node (if the inbound has one) so routing "node" actions resolve
		var node model.Node
		if tx.Where("inbound_id = ?", ib.ID).Order("created_at").Take(&node).Error == nil {
			out.NodeID = &node.ID
		}
		if err := tx.Create(&out).Error; err != nil {
			return err
		}
		lc.OwnerID = out.ID
		return tx.Model(&lc).Updates(map[string]any{"identity": lc.Identity, "owner_id": out.ID}).Error
	}()
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// EnsureExternal links the entry to the imported record so later subscription
// updates take effect without copying credentials or creating a public node.
func EnsureExternal(tx *gorm.DB, entryServerID string, en *model.ExternalNode) (*model.Outbound, error) {
	if err := ValidateProxySpec(en.Spec.V); err != nil {
		return nil, err
	}
	var o model.Outbound
	err := tx.Where("kind = ? AND server_id = ? AND external_node_id = ? AND enabled = ? AND via_outbound_id IS NULL",
		model.OutboundExternal, entryServerID, en.ID, true).Order("created_at, id").Take(&o).Error
	if err == nil {
		return &o, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	o = model.Outbound{Name: "出口 → " + en.Name, Tag: "o-" + id.Token(5), Kind: model.OutboundExternal,
		ServerID: &entryServerID, ExternalNodeID: &en.ID, Enabled: true}
	if err := tx.Create(&o).Error; err != nil {
		return nil, err
	}
	return &o, nil
}

// EnsureLanding returns the landing outbound on entryServerID that reaches
// inboundID, creating it when there is none.
func EnsureLanding(tx *gorm.DB, entryServerID, inboundID, name string) (*model.Outbound, error) {
	var o model.Outbound
	err := tx.Where("kind = ? AND server_id = ? AND landing_inbound_id = ?", model.OutboundLanding, entryServerID, inboundID).
		Order("created_at").Take(&o).Error
	if err == nil {
		return &o, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var ib model.Inbound
	if err := tx.Select("id", "server_id").Where("id = ?", inboundID).Take(&ib).Error; err != nil {
		return nil, httpx.InvalidField("landing_node_ids", "the landing node has no inbound")
	}
	return CreateLanding(tx, LandingInput{Name: name, EntryServerID: entryServerID, LandingServerID: ib.ServerID, InboundID: ib.ID})
}

func (m *module) landing(c *gin.Context) error {
	var in landingInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var out *model.Outbound
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		o, err := CreateLanding(tx, in)
		out = o
		return err
	})
	if out == nil {
		out = &model.Outbound{}
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "outbounds.landing", ResourceType: "outbounds", ResourceID: out.ID, Summary: out.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.InvalidateAll()
	httpx.Created(c, out)
	return nil
}

// rotateLink replaces the internal link credential of a landing outbound.
func (m *module) rotateLink(c *gin.Context) error {
	var o model.Outbound
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&o).Error; err != nil {
		return err
	}
	lid := model.Deref(o.LinkCredentialID)
	if lid == "" {
		return httpx.BadRequest("outbound has no link credential")
	}
	err := m.d.DB.Model(&model.LinkCredential{}).Where("id = ?", lid).Updates(map[string]any{
		"uuid": secret.String(protocol.NewUUID()), "secret": secret.String(protocol.NewSecret()), "rotated_at": gorm.Expr("CURRENT_TIMESTAMP")}).Error
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "outbounds.rotate_link", ResourceType: "outbounds", ResourceID: o.ID, Summary: o.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.InvalidateAll()
	httpx.NoContent(c)
	return nil
}

// test runs a real connection through the outbound on a server.
func (m *module) test(c *gin.Context) error {
	var in struct {
		ServerID string `json:"server_id"`
		ProbeURL string `json:"probe_url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var o model.Outbound
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&o).Error; err != nil {
		return err
	}
	srvID := in.ServerID
	if srvID == "" {
		srvID = model.Deref(o.ServerID)
	}
	if srvID == "" {
		return httpx.InvalidField("server_id", "choose the server that runs the test")
	}
	kind, cfg, port, err := m.d.Desired.OutboundTestConfig(c.Request.Context(), srvID, o.ID)
	if err != nil {
		return httpx.Wrap(400, "compile_failed", err.Error(), nil)
	}
	t, err := server.CreateTask(c.Request.Context(), m.d, srvID, "outbound.test",
		map[string]any{"kind": kind, "config": cfg, "socks_port": port, "probe_url": in.ProbeURL, "outbound_id": o.ID}, 120, 1, nil, auth.FromGin(c).ID)
	if err != nil {
		return err
	}
	httpx.Created(c, t)
	return nil
}
