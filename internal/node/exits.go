package node

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/outbound"
)

// exitsInput sets where a node's traffic leaves (落地 / 路由出站):
//
//   - scope "node": every user of the node leaves through one target (or,
//     with clear, through the server's default route again);
//   - scope "sub": routed sub-nodes on the node's inbound, one per target;
//     users who get a sub-node (through their plan) leave through its target,
//     the others keep the node's route.
//
// A target is a managed or imported landing node (an outbound from this
// server is created or reused), an outbound of this server (a WARP or proxy
// outbound, a load-balancing group…) or, for sub-nodes, a routing policy.
type exitsInput struct {
	Scope           string   `json:"scope"`
	LandingNodeIDs  []string `json:"landing_node_ids"`
	OutboundID      string   `json:"outbound_id"`
	RoutingPolicyID string   `json:"routing_policy_id"`
	Clear           bool     `json:"clear"`
	Name            string   `json:"name"` // sub-node name (one target); otherwise "<node> → <target>"
	RatioNum        uint64   `json:"ratio_num"`
	RatioDen        uint64   `json:"ratio_den"`
	SpeedLimitBps   int64    `json:"speed_limit_bps"`
	Tags            []string `json:"tags"`
}

type exitTarget struct {
	outboundID, policyID, label string
}

// The picker only needs labels, never the proxy credentials or subscription URL.
type landingOption struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	CountryCode  string `json:"country_code"`
	Protocol     string `json:"protocol,omitempty"`
	Subscription string `json:"subscription,omitempty"`
	External     bool   `json:"external"`
}

func externalLandings(db *gorm.DB) *gorm.DB {
	return db.Model(&model.ExternalNode{}).
		Where("external_nodes.owner_user_id IS NULL AND external_nodes.enabled = ? AND external_nodes.missing = ?", true, false)
}

func (m *module) landingOptions(c *gin.Context) error {
	db := m.d.DB.WithContext(c.Request.Context())
	var parent model.Node
	if err := db.Select("server_id").Where("id = ?", c.Param("id")).Take(&parent).Error; err != nil {
		return err
	}
	options := []landingOption{}
	if err := db.Model(&model.Node{}).Select("nodes.id, nodes.name, nodes.country_code, i.protocol").
		Joins("JOIN inbounds i ON i.id = nodes.inbound_id AND i.server_id = nodes.server_id").
		Where("nodes.server_id <> ? AND nodes.server_id <> '' AND nodes.parent_node_id IS NULL", model.Deref(parent.ServerID)).
		Order("nodes.sort, nodes.name, nodes.id").Scan(&options).Error; err != nil {
		return err
	}
	if auth.FromGin(c).Has("external:read") {
		var imported []landingOption
		if err := externalLandings(db).
			Select("external_nodes.id, external_nodes.name, external_nodes.country_code, external_nodes.protocol, s.name AS subscription, TRUE AS external").
			Joins("LEFT JOIN external_subscriptions s ON s.id = external_nodes.subscription_id").
			Order("s.name, external_nodes.name, external_nodes.id").Scan(&imported).Error; err != nil {
			return err
		}
		options = append(options, imported...)
	}
	httpx.OK(c, options)
	return nil
}

func (m *module) exits(c *gin.Context) error {
	var parent model.Node
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&parent).Error; err != nil {
		return err
	}
	var in exitsInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	serverID := model.Deref(parent.ServerID)
	ibID := model.Deref(parent.InboundID)
	if serverID == "" || ibID == "" {
		return httpx.BadRequest("only nodes on a managed server's inbound can have an exit")
	}
	if len(in.LandingNodeIDs) > 0 && !auth.FromGin(c).Has("outbounds:write") {
		return httpx.Forbidden("creating landing links needs permission to manage outbounds")
	}
	if in.Scope != "node" && in.Scope != "sub" {
		return httpx.InvalidField("scope", "node or sub")
	}
	if in.Scope == "sub" {
		var ib model.Inbound
		if err := m.d.DB.Where("id = ?", ibID).Take(&ib).Error; err != nil {
			return err
		}
		if err := checkUserRouting(m.d.DB, &ib); err != nil {
			return err
		}
	}
	targets := 0
	if in.OutboundID != "" {
		targets++
	}
	if in.RoutingPolicyID != "" {
		targets++
	}
	targets += len(in.LandingNodeIDs)
	switch {
	case in.Scope == "node" && in.Clear:
	case targets == 0:
		return httpx.InvalidField("landing_node_ids", "choose a landing node, an outbound or a load balancer")
	case in.Scope == "node" && (targets > 1 || in.RoutingPolicyID != ""):
		return httpx.InvalidField("landing_node_ids", "the whole node has one exit: choose one landing node or outbound")
	case len(in.LandingNodeIDs) > 20:
		return httpx.InvalidField("landing_node_ids", "at most 20 at a time")
	}
	if in.RatioDen == 0 {
		in.RatioNum, in.RatioDen = 1, 1
	}
	var created []model.Node
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		var ts []exitTarget
		seen := make(map[string]bool)
		for _, lid := range in.LandingNodeIDs {
			if seen[lid] {
				return httpx.InvalidField("landing_node_ids", "duplicate landing node")
			}
			seen[lid] = true
			if strings.HasPrefix(lid, (model.ExternalNode{}).IDPrefix()+"_") {
				if !auth.FromGin(c).Has("external:read") {
					return httpx.Forbidden("selecting an external landing node requires external:read")
				}
				var en model.ExternalNode
				if err := externalLandings(tx).Where("id = ?", lid).Take(&en).Error; err != nil {
					if model.IsNotFound(err) {
						return httpx.InvalidField("landing_node_ids", "external node unavailable")
					}
					return err
				}
				o, err := outbound.EnsureExternal(tx, serverID, &en)
				if err != nil {
					return err
				}
				ts = append(ts, exitTarget{outboundID: o.ID, label: en.Name})
				continue
			}
			var land model.Node
			if err := tx.Where("id = ?", lid).Take(&land).Error; err != nil {
				return httpx.InvalidField("landing_node_ids", "landing node not found")
			}
			if model.Deref(land.InboundID) == "" || model.Deref(land.ServerID) == "" {
				return httpx.InvalidField("landing_node_ids", land.Name+" is not a node on a managed server")
			}
			if model.Deref(land.ServerID) == serverID {
				return httpx.InvalidField("landing_node_ids", land.Name+" is on the same server")
			}
			o, err := outbound.EnsureLanding(tx, serverID, model.Deref(land.InboundID), "落地 → "+land.Name)
			if err != nil {
				return err
			}
			ts = append(ts, exitTarget{outboundID: o.ID, label: land.Name})
		}
		if in.OutboundID != "" {
			var o model.Outbound
			if err := tx.Where("id = ?", in.OutboundID).Take(&o).Error; err != nil {
				return httpx.InvalidField("outbound_id", "outbound not found")
			}
			if s := model.Deref(o.ServerID); s != "" && s != serverID {
				return httpx.InvalidField("outbound_id", "that outbound belongs to another server")
			}
			ts = append(ts, exitTarget{outboundID: o.ID, label: o.Name})
		}
		if in.RoutingPolicyID != "" {
			var p model.RoutingPolicy
			if err := tx.Where("id = ?", in.RoutingPolicyID).Take(&p).Error; err != nil {
				return httpx.InvalidField("routing_policy_id", "routing policy not found")
			}
			ts = append(ts, exitTarget{policyID: p.ID, label: p.Name})
		}
		if in.Scope == "node" {
			var v any // nil: back to the server's default route
			if len(ts) == 1 {
				v = ts[0].outboundID
			}
			if err := tx.Model(&parent).Update("outbound_id", v).Error; err != nil {
				return err
			}
			return tx.Where("id = ?", parent.ID).Take(&parent).Error
		}
		for _, t := range ts {
			name := strings.TrimSpace(in.Name)
			if name == "" || len(ts) > 1 {
				name = parent.Name + " → " + t.label
			}
			n := model.Node{Name: name, Type: model.NodeRouteSub, ServerID: parent.ServerID, InboundID: parent.InboundID, ParentNodeID: &parent.ID,
				Host: parent.Host, Port: parent.Port, Region: parent.Region, CountryCode: parent.CountryCode, Tags: model.J(in.Tags),
				RatioUpNum: in.RatioNum, RatioUpDen: in.RatioDen, RatioDownNum: in.RatioNum, RatioDownDen: in.RatioDen,
				SpeedLimitBps: in.SpeedLimitBps, Enabled: true, Visible: true, BillingPoint: true, Health: parent.Health, Sort: parent.Sort + 1}
			if t.outboundID != "" {
				id := t.outboundID
				n.OutboundID = &id
			}
			if t.policyID != "" {
				id := t.policyID
				n.RoutingPolicyID = &id
			}
			if err := tx.Create(&n).Error; err != nil {
				return err
			}
			created = append(created, n)
		}
		return nil
	})
	summary := fmt.Sprintf("%s：设置出口", parent.Name)
	if in.Scope == "sub" {
		summary = fmt.Sprintf("在 %s 下创建 %d 个路由出站子节点", parent.Name, len(created))
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "nodes.exits", ResourceType: "nodes", ResourceID: parent.ID, Summary: summary, Err: err})
	if err != nil {
		return err
	}
	// a new landing link changes the landing server too
	m.d.Desired.InvalidateAll()
	if in.Scope == "node" {
		httpx.OK(c, gin.H{"node": parent})
		return nil
	}
	httpx.Created(c, gin.H{"nodes": created})
	return nil
}
