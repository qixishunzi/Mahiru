package routingapi

import (
	"errors"
	"strings"

	"gorm.io/gorm"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/outbound"
	"mahiru/pkg/id"
)

// A routing rule may send traffic to a node: like "从节点创建出站", the
// panel makes the outbound that reaches it, so picking the node is all an
// administrator does. Another managed server's node gets a landing outbound
// (an internal link credential on that node's inbound); an external node an
// outbound with its stored client settings.

// entryServer is the server whose traffic a policy routes, "" when the
// policy can apply on several servers (its outbound is then usable on all).
func entryServer(db *gorm.DB, p *model.RoutingPolicy) string {
	switch p.Scope {
	case model.ScopeServer:
		return model.Deref(p.ScopeID)
	case model.ScopeCore:
		var ci model.CoreInstance
		if db.Select("server_id").Where("id = ?", model.Deref(p.ScopeID)).Take(&ci).Error == nil {
			return ci.ServerID
		}
	}
	return ""
}

// checkNodeTarget tells whether traffic of policy p can be sent to node nodeID.
func checkNodeTarget(db *gorm.DB, p *model.RoutingPolicy, nodeID string) error {
	var n model.Node
	if err := db.Where("id = ?", nodeID).Take(&n).Error; err != nil {
		return httpx.InvalidField("action", "node not found")
	}
	switch {
	case model.Deref(n.ExternalNodeID) != "":
		return nil
	case model.Deref(n.InboundID) != "" && model.Deref(n.ServerID) != "":
		if s := entryServer(db, p); s != "" && s == model.Deref(n.ServerID) {
			return httpx.InvalidField("action", "「"+n.Name+"」就在这台服务器上，请选其他服务器的节点")
		}
		return nil
	}
	return httpx.InvalidField("action", "「"+n.Name+"」不能作为出口，请选服务器上的节点或外部节点")
}

// ensureNodeTarget makes the outbound through which policy p reaches nodeID.
func ensureNodeTarget(tx *gorm.DB, p *model.RoutingPolicy, nodeID string) error {
	var n model.Node
	if err := tx.Where("id = ?", nodeID).Take(&n).Error; err != nil {
		return httpx.InvalidField("action", "node not found")
	}
	entry := entryServer(tx, p)
	scoped := func(q *gorm.DB) *gorm.DB {
		if entry == "" {
			return q.Where("server_id IS NULL")
		}
		return q.Where("server_id = ?", entry)
	}
	if en := model.Deref(n.ExternalNodeID); en != "" {
		var o model.Outbound
		err := scoped(tx.Where("kind = ? AND external_node_id = ? AND enabled = ?", model.OutboundExternal, en, true)).Take(&o).Error
		if err == nil {
			if model.Deref(o.NodeID) == "" {
				return tx.Model(&o).Update("node_id", n.ID).Error
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		o = model.Outbound{Name: "出口 → " + n.Name, Tag: "o-" + strings.ToLower(id.Token(5)), Kind: model.OutboundExternal,
			Enabled: true, ExternalNodeID: &en, NodeID: &n.ID}
		if entry != "" {
			o.ServerID = &entry
		}
		return tx.Create(&o).Error
	}
	ib := model.Deref(n.InboundID)
	var o model.Outbound
	err := scoped(tx.Where("kind = ? AND landing_inbound_id = ? AND enabled = ?", model.OutboundLanding, ib, true)).Take(&o).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	_, err = outbound.CreateLanding(tx, outbound.LandingInput{Name: "落地 → " + n.Name, EntryServerID: entry,
		LandingServerID: model.Deref(n.ServerID), InboundID: ib})
	return err
}
