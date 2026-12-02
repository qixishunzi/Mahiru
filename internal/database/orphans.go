package database

import (
	"strings"

	"gorm.io/gorm"

	"mahiru/internal/cascade"
	"mahiru/internal/model"
)

// removeOrphans clears what earlier versions left behind when a node or a
// server was deleted: inbounds nothing uses (a node's inbound stayed when the
// node was deleted), nodes and outbounds of servers that are gone, and
// plans still naming deleted nodes.
func removeOrphans(tx *gorm.DB) error {
	servers := map[string]bool{}
	var sids []string
	tx.Model(&model.Server{}).Pluck("id", &sids)
	for _, id := range sids {
		servers[id] = true
	}
	var outs []model.Outbound
	tx.Where("server_id IS NOT NULL AND server_id <> ''").Find(&outs)
	for i := range outs {
		if !servers[model.Deref(outs[i].ServerID)] {
			if err := cascade.DeleteOutbound(tx, &outs[i]); err != nil {
				return err
			}
		}
	}
	var nodes []model.Node
	tx.Find(&nodes)
	inbounds := map[string]bool{}
	var ibIDs []string
	tx.Model(&model.Inbound{}).Pluck("id", &ibIDs)
	for _, id := range ibIDs {
		inbounds[id] = true
	}
	alive := map[string]bool{}
	for i := range nodes {
		n := &nodes[i]
		gone := (n.ServerID != nil && *n.ServerID != "" && !servers[*n.ServerID]) ||
			(n.Type == model.NodeDirect && model.Deref(n.InboundID) != "" && !inbounds[model.Deref(n.InboundID)])
		if !gone {
			alive[n.ID] = true
			continue
		}
		if _, err := cascade.DeleteNode(tx, n); err != nil {
			return err
		}
	}
	var ibs []model.Inbound
	tx.Find(&ibs)
	for i := range ibs {
		ib := &ibs[i]
		var used, landings int64
		tx.Model(&model.Node{}).Where("inbound_id = ?", ib.ID).Count(&used)
		tx.Model(&model.Outbound{}).Where("landing_inbound_id = ?", ib.ID).Count(&landings)
		if (used == 0 && landings == 0) || !servers[ib.ServerID] {
			if err := cascade.DeleteInbound(tx, ib); err != nil {
				return err
			}
		}
	}
	// deleted nodes still named in plans (node ids only: groups may list outbounds)
	named := map[string]bool{}
	var plans []model.Plan
	tx.Select("id", "node_ids", "node_limits").Find(&plans)
	for _, p := range plans {
		for _, id := range p.NodeIDs.V {
			named[id] = true
		}
		for id := range p.NodeLimits.V {
			named[id] = true
		}
	}
	for id := range named {
		if strings.HasPrefix(id, "nod_") && !alive[id] {
			if err := cascade.UnlinkNode(tx, id); err != nil {
				return err
			}
		}
	}
	return nil
}
