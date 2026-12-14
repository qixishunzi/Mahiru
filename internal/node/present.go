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
