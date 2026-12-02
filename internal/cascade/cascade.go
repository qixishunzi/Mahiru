// Package cascade deletes what exists only for a node or a server together
// with it, and takes a deleted node out of the lists that merely name it, so
// deleting does not first require unticking the node everywhere (plans,
// groups, routing) or deleting a server's nodes one by one.
//
// What other things are built on (a relay node on another server, a forward
// chain, a landing outbound) still blocks the delete: Blockers lists it.
package cascade

import (
	"slices"
	"strings"

	"gorm.io/gorm"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

// QuickRelayMarker marks the forward chain the relay node form creates for
// one node (forward.QuickRelayMarker).
const QuickRelayMarker = "quick-relay"

func like(id string) string { return "%\"" + id + "\"%" }

func without(list []string, id string) ([]string, bool) {
	if !slices.Contains(list, id) {
		return list, false
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		if x != id {
			out = append(out, x)
		}
	}
	return out, true
}

// UnlinkNode takes a node out of everything that only lists it: plans
// (nodes and per-node limits), users' per-node limits, node groups, user
// exits and routing that sends traffic through it or applies to it, and
// its users' credentials.
func UnlinkNode(tx *gorm.DB, nid string) error {
	if err := tx.Where("node_id = ?", nid).Delete(&model.UserCredential{}).Error; err != nil {
		return err
	}
	var plans []model.Plan
	tx.Where("node_ids LIKE ? OR node_limits LIKE ?", like(nid), like(nid)).Find(&plans)
	for _, p := range plans {
		ids, _ := without(p.NodeIDs.V, nid)
		limits := p.NodeLimits.V
		delete(limits, nid)
		if err := tx.Model(&model.Plan{}).Where("id = ?", p.ID).
			Updates(map[string]any{"node_ids": model.J(ids), "node_limits": model.J(limits)}).Error; err != nil {
			return err
		}
	}
	var users []model.User
	tx.Where("node_limits LIKE ?", like(nid)).Find(&users)
	for _, u := range users {
		limits := u.NodeLimits.V
		if _, ok := limits[nid]; !ok {
			continue
		}
		delete(limits, nid)
		if err := tx.Model(&model.User{}).Where("id = ?", u.ID).Update("node_limits", model.J(limits)).Error; err != nil {
			return err
		}
	}
	var groups []model.NodeGroup
	tx.Where("members LIKE ?", like(nid)).Find(&groups)
	for _, g := range groups {
		if keep, ok := without(g.Members.V, nid); ok {
			if err := tx.Model(&model.NodeGroup{}).Where("id = ?", g.ID).Update("members", model.J(keep)).Error; err != nil {
				return err
			}
		}
	}
	// user exits: through the node, gone; limited to it, without it
	var exits []model.UserExitBinding
	tx.Where("(exit_kind = ? AND exit_ref_id = ?) OR node_ids LIKE ?", "node", nid, like(nid)).Find(&exits)
	for _, e := range exits {
		keep, _ := without(e.NodeIDs.V, nid)
		if (e.ExitKind == "node" && e.ExitRefID == nid) || (e.Scope == "nodes" && len(keep) == 0) {
			if err := tx.Delete(&model.UserExitBinding{}, "id = ?", e.ID).Error; err != nil {
				return err
			}
			continue
		}
		if err := tx.Model(&model.UserExitBinding{}).Where("id = ?", e.ID).Update("node_ids", model.J(keep)).Error; err != nil {
			return err
		}
	}
	// routing rules that send traffic through the node
	var rules []model.RoutingRule
	tx.Where("action LIKE ?", like(nid)).Find(&rules)
	for _, r := range rules {
		if r.Action.V.NodeID == nid {
			if err := tx.Delete(&model.RoutingRule{}, "id = ?", r.ID).Error; err != nil {
				return err
			}
		}
	}
	// routing that applies to the node only
	return deletePolicies(tx, model.ScopeNode, []string{nid})
}

// deletePolicies deletes the routing policies of a scope for these ids, with their rules.
func deletePolicies(tx *gorm.DB, scope string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var pols []string
	tx.Model(&model.RoutingPolicy{}).Where("scope = ? AND scope_id IN ?", scope, ids).Pluck("id", &pols)
	if len(pols) == 0 {
		return nil
	}
	if err := tx.Where("policy_id IN ?", pols).Delete(&model.RoutingRule{}).Error; err != nil {
		return err
	}
	return tx.Where("id IN ?", pols).Delete(&model.RoutingPolicy{}).Error
}

// DeleteNode deletes a node with what exists only for it: its links in other
// resources (UnlinkNode), the forward chain the relay form made for it, and
// the inbound the node wizard made for it when no other node or landing
// outbound uses that inbound. It returns the servers whose configuration
// changes beyond the node's own.
func DeleteNode(tx *gorm.DB, n *model.Node) ([]string, error) {
	var servers []string
	if err := UnlinkNode(tx, n.ID); err != nil {
		return nil, err
	}
	if cid := model.Deref(n.ChainID); cid != "" {
		var ch model.ForwardChain
		var others int64
		tx.Model(&model.Node{}).Where("chain_id = ? AND id <> ?", cid, n.ID).Count(&others)
		if tx.Where("id = ?", cid).Take(&ch).Error == nil && ch.Remark == QuickRelayMarker && others == 0 {
			if ch.Status == model.ChainDeploying || ch.Status == model.ChainRollingBack {
				return nil, httpx.Conflict("the relay is still being deployed; try again in a moment")
			}
			// nodes moved onto the relay's entry go back to their own addresses
			for _, r := range ch.RelatedNodes.V {
				tx.Model(&model.Node{}).Where("id = ?", r.NodeID).Updates(map[string]any{"host": r.Host, "port": r.Port})
			}
			var fs []string
			tx.Model(&model.ForwardRule{}).Where("chain_id = ?", cid).Distinct().Pluck("server_id", &fs)
			servers = append(servers, fs...)
			if err := tx.Where("chain_id = ?", cid).Delete(&model.ForwardRule{}).Error; err != nil {
				return nil, err
			}
			tx.Where("resource_type = ? AND resource_id = ?", "forward-chains", cid).Delete(&model.ResourceVersion{})
			if err := tx.Delete(&ch).Error; err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Delete(&model.Node{}, "id = ?", n.ID).Error; err != nil {
		return nil, err
	}
	// the node's own inbound (a direct node and its inbound are created together)
	if ibID := model.Deref(n.InboundID); ibID != "" && n.Type == model.NodeDirect {
		var users, landings int64
		tx.Model(&model.Node{}).Where("inbound_id = ?", ibID).Count(&users)
		tx.Model(&model.Outbound{}).Where("landing_inbound_id = ?", ibID).Count(&landings)
		if users == 0 && landings == 0 {
			var ib model.Inbound
			if tx.Where("id = ?", ibID).Take(&ib).Error == nil {
				if err := DeleteInbound(tx, &ib); err != nil {
					return nil, err
				}
				servers = append(servers, ib.ServerID)
			}
		}
	}
	return servers, nil
}

// DeleteInbound deletes an inbound row with the routing that applies to it
// only (its nodes are the caller's).
func DeleteInbound(tx *gorm.DB, ib *model.Inbound) error {
	if err := deletePolicies(tx, model.ScopeInbound, []string{ib.ID}); err != nil {
		return err
	}
	return tx.Delete(&model.Inbound{}, "id = ?", ib.ID).Error
}

// DeleteOutbound deletes an outbound with what exists only for it (as the
// outbound module does) and the routing that sends traffic through it.
func DeleteOutbound(tx *gorm.DB, o *model.Outbound) error {
	if err := tx.Where("outbound_id = ?", o.ID).Delete(&model.WarpAccount{}).Error; err != nil {
		return err
	}
	if lid := model.Deref(o.LinkCredentialID); lid != "" {
		if err := tx.Where("id = ?", lid).Delete(&model.LinkCredential{}).Error; err != nil {
			return err
		}
	}
	var rules []model.RoutingRule
	tx.Where("action LIKE ?", like(o.ID)).Find(&rules)
	for _, r := range rules {
		if a := r.Action.V; a.OutboundID == o.ID || slices.Contains(a.Members, o.ID) {
			if err := tx.Delete(&model.RoutingRule{}, "id = ?", r.ID).Error; err != nil {
				return err
			}
		}
	}
	if err := tx.Where("exit_kind = ? AND exit_ref_id = ?", "outbound", o.ID).Delete(&model.UserExitBinding{}).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.UserExitBinding{}).Where("fallback_outbound_id = ?", o.ID).Update("fallback_outbound_id", nil).Error; err != nil {
		return err
	}
	return tx.Delete(&model.Outbound{}, "id = ?", o.ID).Error
}

// NodeBlockers lists what is built on the node and so keeps it from being
// deleted: nodes relaying to it or derived from it, node outbounds, forward
// rules and chains through it. Nodes in skip (deleted together) do not count.
func NodeBlockers(db *gorm.DB, nid string, skip map[string]bool) []httpx.Reference {
	var out []httpx.Reference
	var nodes []model.Node
	db.Where("target_node_id = ? OR parent_node_id = ? OR client_chain LIKE ?", nid, nid, like(nid)).Limit(50).Find(&nodes)
	for _, n := range nodes {
		if n.ID != nid && !skip[n.ID] {
			out = append(out, httpx.Reference{Type: "nodes", ID: n.ID, Name: n.Name})
		}
	}
	var outs []model.Outbound
	db.Where("node_id = ? AND kind = ?", nid, model.OutboundNode).Limit(20).Find(&outs)
	for _, o := range outs {
		out = append(out, httpx.Reference{Type: "outbounds", ID: o.ID, Name: o.Name})
	}
	// forward rules and chains, except a relay's own (it goes with the relay node)
	own := map[string]bool{}
	for id := range skip {
		var n model.Node
		if db.Select("id", "chain_id").Where("id = ?", id).Take(&n).Error == nil && model.Deref(n.ChainID) != "" {
			own[model.Deref(n.ChainID)] = true
		}
	}
	var fr []model.ForwardRule
	db.Where("targets LIKE ?", like(nid)).Limit(20).Find(&fr)
	for _, r := range fr {
		if !own[model.Deref(r.ChainID)] {
			out = append(out, httpx.Reference{Type: "forward-rules", ID: r.ID, Name: r.Name})
		}
	}
	var chains []model.ForwardChain
	db.Where("graph LIKE ?", like(nid)).Limit(20).Find(&chains)
	for _, ch := range chains {
		if !own[ch.ID] {
			out = append(out, httpx.Reference{Type: "forward-chains", ID: ch.ID, Name: ch.Name})
		}
	}
	return out
}

// serverNodes are the nodes deleted with a server: those on it and those
// served by its inbounds.
func serverNodes(db *gorm.DB, sid string) []model.Node {
	var nodes []model.Node
	db.Where("server_id = ? OR inbound_id IN (?)", sid, db.Model(&model.Inbound{}).Select("id").Where("server_id = ?", sid)).Find(&nodes)
	return nodes
}

// ServerBlockers lists what keeps a server from being deleted: things on
// other servers built on its nodes (relay nodes, forward rules and chains,
// node and landing outbounds). Its own nodes, inbounds, outbounds and
// standalone forward rules are deleted with it.
func ServerBlockers(db *gorm.DB, sid string) []httpx.Reference {
	nodes := serverNodes(db, sid)
	skip := map[string]bool{}
	for _, n := range nodes {
		skip[n.ID] = true
	}
	var out []httpx.Reference
	seen := map[string]bool{}
	add := func(refs ...httpx.Reference) {
		for _, r := range refs {
			if !seen[r.Type+r.ID] {
				seen[r.Type+r.ID] = true
				out = append(out, r)
			}
		}
	}
	for _, n := range nodes {
		add(NodeBlockers(db, n.ID, skip)...)
	}
	// landing links from other servers (its own outbounds go with it)
	var outs []model.Outbound
	db.Where("(landing_inbound_id IN (?) OR landing_server_id = ?) AND (server_id IS NULL OR server_id <> ?)",
		db.Model(&model.Inbound{}).Select("id").Where("server_id = ?", sid), sid, sid).Limit(20).Find(&outs)
	for _, o := range outs {
		add(httpx.Reference{Type: "outbounds", ID: o.ID, Name: o.Name})
	}
	// forward chains through the server, except the relays deleted with its nodes
	own := map[string]bool{}
	for _, n := range nodes {
		if cid := model.Deref(n.ChainID); cid != "" {
			own[cid] = true
		}
	}
	var chains []model.ForwardChain
	db.Where("graph LIKE ?", like(sid)).Limit(20).Find(&chains)
	for _, ch := range chains {
		if !own[ch.ID] {
			add(httpx.Reference{Type: "forward-chains", ID: ch.ID, Name: ch.Name})
		}
	}
	return out
}

// DeleteServerContents deletes a server's nodes (relays and derived nodes
// first), inbounds, standalone forward rules, the outbounds that run on it
// and the routing that applies to the server, its inbounds or cores. It returns the other servers whose
// configuration changes.
func DeleteServerContents(tx *gorm.DB, sid string) ([]string, error) {
	nodes := serverNodes(tx, sid)
	// nodes built on another node go first
	slices.SortStableFunc(nodes, func(a, b model.Node) int {
		da := a.TargetNodeID != nil || a.ParentNodeID != nil
		db := b.TargetNodeID != nil || b.ParentNodeID != nil
		switch {
		case da && !db:
			return -1
		case db && !da:
			return 1
		}
		return 0
	})
	var servers []string
	for i := range nodes {
		s, err := DeleteNode(tx, &nodes[i])
		if err != nil {
			return nil, err
		}
		servers = append(servers, s...)
	}
	var ibs []model.Inbound
	tx.Where("server_id = ?", sid).Find(&ibs)
	for i := range ibs {
		if err := DeleteInbound(tx, &ibs[i]); err != nil {
			return nil, err
		}
	}
	if err := tx.Where("server_id = ? AND (chain_id IS NULL OR chain_id = '')", sid).Delete(&model.ForwardRule{}).Error; err != nil {
		return nil, err
	}
	// outbounds that run on the server (landing links, WARP, its own exits)
	var outs []model.Outbound
	tx.Where("server_id = ?", sid).Find(&outs)
	for i := range outs {
		o := &outs[i]
		if ls := model.Deref(o.LandingServerID); ls != "" {
			servers = append(servers, ls) // its link credential on the landing server goes
		}
		if err := DeleteOutbound(tx, o); err != nil {
			return nil, err
		}
	}
	var cores []string
	tx.Model(&model.CoreInstance{}).Where("server_id = ?", sid).Pluck("id", &cores)
	if err := deletePolicies(tx, model.ScopeCore, cores); err != nil {
		return nil, err
	}
	if err := deletePolicies(tx, model.ScopeServer, []string{sid}); err != nil {
		return nil, err
	}
	out := servers[:0]
	for _, s := range servers {
		if s != sid && !slices.Contains(out, s) && strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out, nil
}
