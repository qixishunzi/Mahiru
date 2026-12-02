package forward

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/network"
	"mahiru/internal/protocol"
)

// QuickRelayMarker is the remark of chains created by the "relay node" form:
// such a chain exists only for its node, so deleting the node removes it.
const QuickRelayMarker = "quick-relay"

// maxRelayHops bounds the servers of one quick relay (entry + relays).
const maxRelayHops = 5

type quickRelayInput struct {
	// last hop: a landing node (its inbound authenticates users, a relay node
	// is created) or a typed address (forwarding only: no node is created,
	// clients use the target's own settings with the entry address)
	TargetNodeID  string   `json:"target_node_id"`
	TargetAddress string   `json:"target_address"`
	TargetPort    int      `json:"target_port"`
	Protocol      string   `json:"protocol"`   // address target: tcp | udp | both (default tcp)
	ServerIDs     []string `json:"server_ids"` // relay servers in order: the first is the entry
	ListenPort    int      `json:"listen_port"`
	Name          string   `json:"name"`
	// RelatedNodeIDs: other nodes on the target's inbound (its parent, its
	// routed sub-nodes) that should connect through the same entry; they are
	// moved onto the entry address in place and keep their credentials
	RelatedNodeIDs []string `json:"related_node_ids"`
	// ViaTunnel: the landing server dials a WireGuard tunnel to the last
	// relay server (a reverse tunnel: no public address or open port needed
	// on the landing side), and the relay forwards through it
	ViaTunnel bool `json:"via_tunnel"`
}

// quickRelay forwards from an ordered list of relay servers to a landing node
// or a typed address: it builds a forward chain (entry → relays → target) and
// deploys it. For a landing node the deployment then creates the relay node,
// whose address is the entry server and port and whose users authenticate on
// the landing inbound.
func (m *module) quickRelay(c *gin.Context) error {
	var in quickRelayInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	graph, name, err := m.quickRelayGraph(in)
	if err != nil {
		return err
	}
	related, err := m.relatedFor(in)
	if err != nil {
		return err
	}
	var tunnel *model.PrivateLink
	if in.ViaTunnel {
		if tunnel, err = m.ensureRelayTunnel(in); err != nil {
			return err
		}
	}
	p := auth.FromGin(c)
	ch := model.ForwardChain{Name: name, Mode: "port_forward", Status: model.ChainDraft, Graph: model.J(graph), Version: 1, Remark: QuickRelayMarker,
		RelatedNodes: model.J(related)}
	if !m.mu.TryLock() {
		return httpx.Conflict("another deployment is running")
	}
	defer m.mu.Unlock()
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&ch).Error; err != nil {
			return err
		}
		raw, _ := json.Marshal(graph)
		var data map[string]any
		_ = json.Unmarshal(raw, &data) // graph was just marshalled from a struct
		return tx.Create(&model.ResourceVersion{ResourceType: "forward-chains", ResourceID: ch.ID, Version: 1, Data: model.J(data), CreatedBy: p.ID}).Error
	})
	if err != nil {
		return err
	}
	dep, err := m.deployChain(c.Request.Context(), &ch, p)
	if err != nil {
		// nothing was deployed: the chain goes away with the failed request
		m.d.DB.Where("resource_type = ? AND resource_id = ?", "forward-chains", ch.ID).Delete(&model.ResourceVersion{})
		m.d.DB.Delete(&ch)
		return err
	}
	var node *model.Node
	var n model.Node
	if m.d.DB.Where("chain_id = ?", ch.ID).Take(&n).Error == nil {
		node = &n
	}
	out := gin.H{"chain_id": ch.ID, "deployment": dep, "node": node, "entry": m.chainEntry(&ch, in.ServerIDs[0])}
	if tunnel != nil {
		var wi model.WireGuardInterface
		m.d.DB.Select("listen_port").Where("id = ?", model.Deref(tunnel.WireGuardIfaceID)).Take(&wi)
		out["tunnel"] = gin.H{"id": tunnel.ID, "name": tunnel.Name, "udp_port": wi.ListenPort, "target_address": tunnel.AddressB}
	}
	httpx.Created(c, out)
	return nil
}

// chainEntry is "host:port" of the chain's rule on the entry server ("" when
// not compiled).
func (m *module) chainEntry(ch *model.ForwardChain, serverID string) string {
	var r model.ForwardRule
	if m.d.DB.Where("chain_id = ? AND chain_version = ? AND server_id = ?", ch.ID, ch.Version, serverID).Take(&r).Error != nil {
		return ""
	}
	var s model.Server
	m.d.DB.Select("id", "comm_address", "public_ipv4", "public_ipv6").Where("id = ?", serverID).Take(&s)
	host := s.CommAddress
	if host == "" {
		host = s.PublicIPv4
	}
	if host == "" {
		host = s.PublicIPv6
	}
	if host == "" {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(r.ListenPort))
}

func (m *module) quickRelayGraph(in quickRelayInput) (model.ChainGraph, string, error) {
	var g model.ChainGraph
	var exit model.ChainNode
	var proto, targetName, landingServer string
	byNode := in.TargetNodeID != ""
	switch {
	case byNode:
		var target model.Node
		if err := m.d.DB.Where("id = ?", in.TargetNodeID).Take(&target).Error; err != nil {
			return g, "", httpx.InvalidField("target_node_id", "choose the landing node")
		}
		if model.Deref(target.InboundID) == "" {
			return g, "", httpx.InvalidField("target_node_id", "the landing node must be a node on one of your servers")
		}
		var ib model.Inbound
		if err := m.d.DB.Where("id = ?", model.Deref(target.InboundID)).Take(&ib).Error; err != nil {
			return g, "", httpx.InvalidField("target_node_id", "the landing node has no inbound")
		}
		// UDP based protocols (Hysteria 2) need UDP forwarding, SOCKS / SS both
		proto, targetName, landingServer = protocol.ListenNetwork(ib.Protocol, ib.Transport.V.Type), target.Name, ib.ServerID
		exit = model.ChainNode{ID: "x", Kind: "exit", Label: target.Name, Exit: &model.ChainExit{Type: "node", NodeID: target.ID}}
	case strings.TrimSpace(in.TargetAddress) != "":
		addr := strings.Trim(strings.TrimSpace(in.TargetAddress), "[]")
		if strings.ContainsAny(addr, "/ :") && net.ParseIP(addr) == nil {
			return g, "", httpx.InvalidField("target_address", "an IP address or host name, without scheme or port")
		}
		if in.TargetPort < 1 || in.TargetPort > 65535 {
			return g, "", httpx.InvalidField("target_port", "1 to 65535")
		}
		proto = in.Protocol
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" && proto != "both" {
			return g, "", httpx.InvalidField("protocol", "tcp, udp or both")
		}
		targetName = net.JoinHostPort(addr, strconv.Itoa(in.TargetPort))
		exit = model.ChainNode{ID: "x", Kind: "exit", Label: targetName, Exit: &model.ChainExit{Type: "address", Address: addr, Port: in.TargetPort}}
	default:
		return g, "", httpx.InvalidField("target_node_id", "choose the landing node or type the target address")
	}
	if len(in.ServerIDs) == 0 || len(in.ServerIDs) > maxRelayHops {
		return g, "", httpx.InvalidField("server_ids", fmt.Sprintf("choose 1 to %d relay servers", maxRelayHops))
	}
	if in.ListenPort < 0 || in.ListenPort > 65535 {
		return g, "", httpx.InvalidField("listen_port", "0 to 65535")
	}
	seen := map[string]bool{}
	var names []string
	for _, sid := range in.ServerIDs {
		if seen[sid] {
			return g, "", httpx.InvalidField("server_ids", "each server can appear once")
		}
		seen[sid] = true
		if sid == landingServer {
			return g, "", httpx.InvalidField("server_ids", "the landing node's own server cannot relay to itself")
		}
		var s model.Server
		if err := m.d.DB.Select("id", "name").Where("id = ?", sid).Take(&s).Error; err != nil {
			return g, "", httpx.InvalidField("server_ids", "server not found")
		}
		names = append(names, s.Name)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = names[0] + " → " + targetName
	}
	if len(name) > 128 || strings.ContainsAny(name, "\r\n") {
		return g, "", httpx.InvalidField("name", "one line, at most 128 characters")
	}
	for i, sid := range in.ServerIDs {
		n := model.ChainNode{ID: "h" + strconv.Itoa(i), Kind: "relay", Label: names[i], Members: []model.ChainMember{{ServerID: sid}},
			Position: model.Position{X: float64(i) * 240, Y: 0}}
		if i == 0 {
			n.Kind, n.ListenPort = "entry", in.ListenPort
		}
		g.Nodes = append(g.Nodes, n)
	}
	exit.Position = model.Position{X: float64(len(in.ServerIDs)) * 240, Y: 0}
	g.Nodes = append(g.Nodes, exit)
	for i := 1; i < len(g.Nodes); i++ {
		g.Edges = append(g.Edges, model.ChainEdge{ID: "e" + strconv.Itoa(i), From: g.Nodes[i-1].ID, To: g.Nodes[i].ID, Protocol: proto})
	}
	// only a landing node can authenticate users, so only it gets a node
	g.Options = model.ChainOptions{CreateNodes: byNode, NodeNamePrefix: name}
	return g, name, nil
}

// RelatedNodes lists the nodes that share n's inbound (its parent and the
// routed sub-nodes): one forward entry serves them all, since it forwards to
// the inbound's IP and port and every node keeps its own credentials.
// Relay nodes, nodes already behind a chain and nodes with an address of
// their own on another port are left out.
func RelatedNodes(db *gorm.DB, n *model.Node) []model.Node {
	ib := model.Deref(n.InboundID)
	if ib == "" {
		return nil
	}
	var out []model.Node
	db.Where("inbound_id = ? AND id <> ? AND (chain_id IS NULL OR chain_id = '') AND (target_node_id IS NULL OR target_node_id = '')", ib, n.ID).
		Order("created_at").Find(&out)
	kept := out[:0]
	for _, r := range out {
		if r.Port == 0 || r.Port == n.Port {
			kept = append(kept, r)
		}
	}
	return kept
}

func (m *module) relatedFor(in quickRelayInput) ([]model.ChainRelatedNode, error) {
	if len(in.RelatedNodeIDs) == 0 {
		return []model.ChainRelatedNode{}, nil
	}
	if in.TargetNodeID == "" {
		return nil, httpx.InvalidField("related_node_ids", "related nodes need a target node")
	}
	var target model.Node
	if err := m.d.DB.Where("id = ?", in.TargetNodeID).Take(&target).Error; err != nil {
		return nil, httpx.InvalidField("target_node_id", "node not found")
	}
	allowed := map[string]model.Node{}
	for _, r := range RelatedNodes(m.d.DB, &target) {
		allowed[r.ID] = r
	}
	out := []model.ChainRelatedNode{}
	for _, id := range in.RelatedNodeIDs {
		r, ok := allowed[id]
		if !ok {
			return nil, httpx.InvalidField("related_node_ids", "a node does not share the target's inbound (or is behind a relay already)")
		}
		out = append(out, model.ChainRelatedNode{NodeID: r.ID, Host: r.Host, Port: r.Port})
	}
	return out, nil
}

// RestoreRelated puts a relay's related nodes back on their own addresses.
func RestoreRelated(tx *gorm.DB, ch *model.ForwardChain) {
	for _, r := range ch.RelatedNodes.V {
		tx.Model(&model.Node{}).Where("id = ?", r.NodeID).Updates(map[string]any{"host": r.Host, "port": r.Port})
	}
}

// ensureRelayTunnel makes sure the landing server keeps a WireGuard tunnel
// up to the last relay server, creating it on first use.
func (m *module) ensureRelayTunnel(in quickRelayInput) (*model.PrivateLink, error) {
	if in.TargetNodeID == "" || len(in.ServerIDs) == 0 {
		return nil, httpx.InvalidField("via_tunnel", "a reverse tunnel needs a landing node and a relay server")
	}
	var target model.Node
	if err := m.d.DB.Where("id = ?", in.TargetNodeID).Take(&target).Error; err != nil {
		return nil, httpx.InvalidField("target_node_id", "node not found")
	}
	var ib model.Inbound
	if err := m.d.DB.Select("id", "server_id").Where("id = ?", model.Deref(target.InboundID)).Take(&ib).Error; err != nil {
		return nil, httpx.InvalidField("target_node_id", "the landing node has no inbound")
	}
	last := in.ServerIDs[len(in.ServerIDs)-1]
	if last == ib.ServerID {
		return nil, httpx.InvalidField("server_ids", "the landing node's own server cannot relay to itself")
	}
	var l *model.PrivateLink
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		l, err = network.EnsureTunnel(tx, last, ib.ServerID)
		return err
	})
	if err != nil {
		return nil, err
	}
	m.d.Desired.Invalidate(last, ib.ServerID)
	return l, nil
}
