package node

import (
	"net"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/crud"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/nodespec"
)

// terminatingInbound is the SQL for the inbound that authenticates a node's
// users: its own, or (relays) the target node's.
const terminatingInbound = `COALESCE(nodes.inbound_id, (SELECT t.inbound_id FROM nodes t WHERE t.id = nodes.target_node_id))`

// Shadowsocks 2022 (2022-blake3-* ciphers) is listed apart from classic
// Shadowsocks: same protocol, different keys, clients and guarantees.
const (
	ss2022     = "shadowsocks2022"
	ss2022Like = `%"method":"2022-%`
	// listProtocol is the protocol key of an inbound row in the node list
	listProtocol = `CASE WHEN inbounds.protocol = 'shadowsocks' AND CAST(inbounds.settings AS TEXT) LIKE '` + ss2022Like + `' THEN '` + ss2022 + `' ELSE inbounds.protocol END`
)

// scope narrows node lists by ?protocol= (the protocol of the terminating
// inbound), which the node page offers as filter chips.
func scope(c *crud.Ctx, q *gorm.DB) *gorm.DB {
	if p := c.Gin.Query("protocol"); p != "" && c.Gin.Request.Method == "GET" {
		q = q.Where(terminatingInbound+" IN (SELECT id FROM inbounds WHERE "+listProtocol+" = ?)", p)
	}
	return q
}

// PlanRef names a plan that offers a node.
type PlanRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// listed is a node as the node list shows it: what clients connect with and
// which plans offer it.
type listed struct {
	*model.Node
	Protocol  string    `json:"protocol"`  // of the terminating inbound ("" for external / client-side nodes); Shadowsocks 2022 is "shadowsocks2022"
	Transport string    `json:"transport"` // raw ws grpc …
	Security  string    `json:"security"`  // none tls reality
	Connect   string    `json:"connect"`   // host:port clients dial ("" when not known yet)
	Plans     []PlanRef `json:"plans"`
	// ExitName is where the node's users leave: its outbound (or, for a
	// routed sub-node, its routing policy); "" = the server's default route.
	ExitName string `json:"exit_name,omitempty"`
}

func present(c *crud.Ctx, n *model.Node) any {
	out := listed{Node: n, Plans: []PlanRef{}}
	ibID := model.Deref(n.InboundID)
	if ibID == "" && model.Deref(n.TargetNodeID) != "" {
		var t model.Node
		if c.DB.Select("inbound_id").Where("id = ?", *n.TargetNodeID).Take(&t).Error == nil {
			ibID = model.Deref(t.InboundID)
		}
	}
	var ib model.Inbound
	if ibID != "" && c.DB.Where("id = ?", ibID).Take(&ib).Error == nil {
		out.Protocol, out.Transport, out.Security = ib.Protocol, ib.Transport.V.Type, ib.Security.V.Type
		if m, _ := ib.Settings.V["method"].(string); ib.Protocol == "shadowsocks" && strings.HasPrefix(m, "2022-") {
			out.Protocol = ss2022
		}
	}
	host, port := n.Host, n.Port
	// a direct node without its own address is reached at its server
	if host == "" && model.Deref(n.InboundID) != "" {
		var s model.Server
		if c.DB.Where("id = ?", ib.ServerID).Take(&s).Error == nil {
			host = nodespec.ServerAddress(&s)
		}
	}
	if port == 0 && model.Deref(n.InboundID) != "" {
		port = ib.Port
	}
	if host != "" && port > 0 {
		out.Connect = net.JoinHostPort(host, strconv.Itoa(port))
	}
	c.DB.Model(&model.Plan{}).Select("id", "name").Where("CAST(node_ids AS TEXT) LIKE ?", `%"`+n.ID+`"%`).Order("sort asc, name asc").Find(&out.Plans)
	if oid := model.Deref(n.OutboundID); oid != "" {
		var o model.Outbound
		if c.DB.Select("id", "name", "node_id").Where("id = ?", oid).Take(&o).Error == nil {
			out.ExitName = o.Name
			// a landing link is named after the node it reaches
			if nid := model.Deref(o.NodeID); nid != "" {
				var ln model.Node
				if c.DB.Select("name").Where("id = ?", nid).Take(&ln).Error == nil {
					out.ExitName = ln.Name
				}
			}
		}
	} else if pid := model.Deref(n.RoutingPolicyID); pid != "" {
		var p model.RoutingPolicy
		if c.DB.Select("name").Where("id = ?", pid).Take(&p).Error == nil {
			out.ExitName = p.Name
		}
	}
	return out
}

func presentMany(c *crud.Ctx, items []model.Node) []any {
	if len(items) == 0 {
		return []any{}
	}
	// Seed target node -> inbound_id from the page itself, then batch-load missing targets.
	targetInbound := map[string]string{}
	nodeNames := map[string]string{}
	for i := range items {
		n := &items[i]
		nodeNames[n.ID] = n.Name
		if ibID := model.Deref(n.InboundID); ibID != "" {
			targetInbound[n.ID] = ibID
		}
	}
	missingTargets := map[string]struct{}{}
	for i := range items {
		n := &items[i]
		if model.Deref(n.InboundID) == "" {
			if tid := model.Deref(n.TargetNodeID); tid != "" {
				if _, ok := targetInbound[tid]; !ok {
					missingTargets[tid] = struct{}{}
				}
			}
		}
	}
	if len(missingTargets) > 0 {
		var ts []model.Node
		c.DB.Select("id", "inbound_id", "name").Where("id IN ?", strKeys(missingTargets)).Find(&ts)
		for i := range ts {
			if ibID := model.Deref(ts[i].InboundID); ibID != "" {
				targetInbound[ts[i].ID] = ibID
			}
			nodeNames[ts[i].ID] = ts[i].Name
		}
	}

	// Collect and batch-load referenced inbounds.
	ibSet := map[string]struct{}{}
	resolvedIB := make([]string, len(items))
	for i := range items {
		n := &items[i]
		ibID := model.Deref(n.InboundID)
		if ibID == "" {
			if tid := model.Deref(n.TargetNodeID); tid != "" {
				ibID = targetInbound[tid]
			}
		}
		resolvedIB[i] = ibID
		if ibID != "" {
			ibSet[ibID] = struct{}{}
		}
	}
	inbounds := map[string]model.Inbound{}
	if len(ibSet) > 0 {
		var ibs []model.Inbound
		c.DB.Select("id", "server_id", "protocol", "port", "transport", "security", "settings").
			Where("id IN ?", strKeys(ibSet)).Find(&ibs)
		for i := range ibs {
			inbounds[ibs[i].ID] = ibs[i]
		}
	}

	// Collect and batch-load servers needed for direct nodes without explicit host.
	srvSet := map[string]struct{}{}
	for i := range items {
		n := &items[i]
		if n.Host == "" && model.Deref(n.InboundID) != "" {
			if ib, ok := inbounds[resolvedIB[i]]; ok && ib.ServerID != "" {
				srvSet[ib.ServerID] = struct{}{}
			}
		}
	}
	servers := map[string]model.Server{}
	if len(srvSet) > 0 {
		var srvs []model.Server
		c.DB.Select("id", "comm_address", "public_ipv4", "public_ipv6").
			Where("id IN ?", strKeys(srvSet)).Find(&srvs)
		for i := range srvs {
			servers[srvs[i].ID] = srvs[i]
		}
	}

	// Collect and batch-load outbounds, landing nodes, and routing policies.
	outSet := map[string]struct{}{}
	polSet := map[string]struct{}{}
	for i := range items {
		n := &items[i]
		if oid := model.Deref(n.OutboundID); oid != "" {
			outSet[oid] = struct{}{}
		} else if pid := model.Deref(n.RoutingPolicyID); pid != "" {
			polSet[pid] = struct{}{}
		}
	}
	outbounds := map[string]model.Outbound{}
	if len(outSet) > 0 {
		var outs []model.Outbound
		c.DB.Select("id", "name", "node_id").Where("id IN ?", strKeys(outSet)).Find(&outs)
		landingSet := map[string]struct{}{}
		for i := range outs {
			outbounds[outs[i].ID] = outs[i]
			if nid := model.Deref(outs[i].NodeID); nid != "" {
				if _, ok := nodeNames[nid]; !ok {
					landingSet[nid] = struct{}{}
				}
			}
		}
		if len(landingSet) > 0 {
			var lns []model.Node
			c.DB.Select("id", "name").Where("id IN ?", strKeys(landingSet)).Find(&lns)
			for i := range lns {
				nodeNames[lns[i].ID] = lns[i].Name
			}
		}
	}
	policies := map[string]string{}
	if len(polSet) > 0 {
		var pols []model.RoutingPolicy
		c.DB.Select("id", "name").Where("id IN ?", strKeys(polSet)).Find(&pols)
		for i := range pols {
			policies[pols[i].ID] = pols[i].Name
		}
	}

	// Load plans once in memory and index by node_id (preserving sort asc, name asc).
	var plans []model.Plan
	c.DB.Select("id", "name", "node_ids").Order("sort asc, name asc").Find(&plans)
	plansByNode := map[string][]PlanRef{}
	for i := range plans {
		p := &plans[i]
		if len(p.NodeIDs.V) == 0 {
			continue
		}
		seen := map[string]bool{}
		ref := PlanRef{ID: p.ID, Name: p.Name}
		for _, nid := range p.NodeIDs.V {
			if nid == "" || seen[nid] {
				continue
			}
			seen[nid] = true
			plansByNode[nid] = append(plansByNode[nid], ref)
		}
	}

	out := make([]any, len(items))
	for i := range items {
		n := &items[i]
		row := listed{Node: n, Plans: plansByNode[n.ID]}
		if row.Plans == nil {
			row.Plans = []PlanRef{}
		}
		ib, hasIB := inbounds[resolvedIB[i]]
		if hasIB {
			row.Protocol, row.Transport, row.Security = ib.Protocol, ib.Transport.V.Type, ib.Security.V.Type
			if m, _ := ib.Settings.V["method"].(string); ib.Protocol == "shadowsocks" && strings.HasPrefix(m, "2022-") {
				row.Protocol = ss2022
			}
		}
		host, port := n.Host, n.Port
		if host == "" && model.Deref(n.InboundID) != "" && hasIB {
			if s, ok := servers[ib.ServerID]; ok {
				host = nodespec.ServerAddress(&s)
			}
		}
		if port == 0 && model.Deref(n.InboundID) != "" && hasIB {
			port = ib.Port
		}
		if host != "" && port > 0 {
			row.Connect = net.JoinHostPort(host, strconv.Itoa(port))
		}
		if oid := model.Deref(n.OutboundID); oid != "" {
			if o, ok := outbounds[oid]; ok {
				row.ExitName = o.Name
				if nid := model.Deref(o.NodeID); nid != "" {
					if ln, ok := nodeNames[nid]; ok {
						row.ExitName = ln
					}
				}
			}
		} else if pid := model.Deref(n.RoutingPolicyID); pid != "" {
			row.ExitName = policies[pid]
		}
		out[i] = row
	}
	return out
}

func strKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ProtocolCount is one filter chip of the node page.
type ProtocolCount struct {
	Protocol string `json:"protocol"`
	Count    int64  `json:"count"`
}

// protocolCounts counts nodes per protocol of their terminating inbound.
func protocolCounts(db *gorm.DB) ([]ProtocolCount, error) {
	rows := []ProtocolCount{}
	err := db.Table("nodes").
		Select(listProtocol + " AS protocol, COUNT(*) AS count").
		Joins("JOIN inbounds ON inbounds.id = " + terminatingInbound).
		Group(listProtocol).Order("count DESC, protocol ASC").Scan(&rows).Error
	return rows, err
}

// protocols serves the node page's protocol filter chips.
func (m *module) protocols(c *gin.Context) error {
	rows, err := protocolCounts(m.d.DB.WithContext(c.Request.Context()))
	if err != nil {
		return err
	}
	httpx.OK(c, rows)
	return nil
}
