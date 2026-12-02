// Package portalloc tracks listening ports per server across inbounds,
// forward rules, port hopping ranges and core API ports, and allocates free
// ports inside the server's configured range.
package portalloc

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"mahiru/internal/model"
	"mahiru/internal/protocol"
)

// Owner identifies who uses a port.
type Owner struct {
	Kind string // inbound forward_rule core_api port_hop
	ID   string
	Name string
}

// Usage maps "tcp/443" -> owner.
type Usage map[string]Owner

func key(network string, port int) string { return network + "/" + strconv.Itoa(port) }

// Load computes current port usage on a server. Objects with (kind,id) equal
// to exclude are skipped (for updates).
func Load(db *gorm.DB, serverID, excludeKind, excludeID string) (Usage, error) {
	u := Usage{}
	var ibs []model.Inbound
	if err := db.Where("server_id = ?", serverID).Find(&ibs).Error; err != nil {
		return nil, err
	}
	for _, ib := range ibs {
		if excludeKind == "inbound" && ib.ID == excludeID {
			continue
		}
		net := protocol.ListenNetwork(ib.Protocol, ib.Transport.V.Type)
		for _, n := range []string{"tcp", "udp"} {
			if (n == "tcp" && protocol.UsesTCP(net)) || (n == "udp" && protocol.UsesUDP(net)) {
				u[key(n, ib.Port)] = Owner{"inbound", ib.ID, ib.Name}
			}
		}
		if ph, _ := ib.Settings.V["port_hopping"].(string); ph != "" && ib.Protocol == "hysteria2" {
			if lo, hi, err := protocol.ParsePortRange(ph); err == nil {
				for p := lo; p <= hi; p++ {
					u[key("udp", p)] = Owner{"port_hop", ib.ID, ib.Name}
				}
			}
		}
	}
	var fr []model.ForwardRule
	if err := db.Where("server_id = ?", serverID).Find(&fr).Error; err != nil {
		return nil, err
	}
	for _, r := range fr {
		if excludeKind == "forward_rule" && r.ID == excludeID {
			continue
		}
		n := r.PortCount
		if n <= 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			for _, proto := range protos(r.Protocol) {
				u[key(proto, r.ListenPort+i)] = Owner{"forward_rule", r.ID, r.Name}
			}
		}
	}
	var cores []model.CoreInstance
	db.Where("server_id = ?", serverID).Find(&cores)
	for _, c := range cores {
		if c.APIPort > 0 && !(excludeKind == "core_api" && c.ID == excludeID) {
			u[key("tcp", c.APIPort)] = Owner{"core_api", c.ID, c.Name}
		}
	}
	return u, nil
}

func protos(p string) []string {
	switch p {
	case "udp":
		return []string{"udp"}
	case "both":
		return []string{"tcp", "udp"}
	}
	return []string{"tcp"}
}

// Conflicts returns owners clashing with the requested ports.
func (u Usage) Conflicts(network string, port, count int) []Owner {
	if count <= 0 {
		count = 1
	}
	var out []Owner
	seen := map[string]bool{}
	for i := 0; i < count; i++ {
		for _, n := range []string{"tcp", "udp"} {
			if (n == "tcp" && !protocol.UsesTCP(network)) || (n == "udp" && !protocol.UsesUDP(network)) {
				continue
			}
			if o, ok := u[key(n, port+i)]; ok && !seen[o.Kind+o.ID] {
				seen[o.Kind+o.ID] = true
				out = append(out, o)
			}
		}
	}
	return out
}

// Describe formats conflicts for an error message.
func Describe(os []Owner) string {
	var parts []string
	for _, o := range os {
		parts = append(parts, fmt.Sprintf("%s %q", strings.ReplaceAll(o.Kind, "_", " "), o.Name))
	}
	return strings.Join(parts, ", ")
}

// Allocate picks a free port (count consecutive) in the server range.
func Allocate(db *gorm.DB, srv *model.Server, network string, count int) (int, error) {
	u, err := Load(db, srv.ID, "", "")
	if err != nil {
		return 0, err
	}
	lo, hi := srv.PortRangeStart, srv.PortRangeEnd
	if lo <= 0 || hi <= 0 || hi < lo {
		lo, hi = 20000, 40000
	}
	if count <= 0 {
		count = 1
	}
	span := hi - lo + 1 - (count - 1)
	if span <= 0 {
		return 0, fmt.Errorf("port range %d-%d is too small", lo, hi)
	}
	start := rand.IntN(span)
	for i := 0; i < span; i++ {
		p := lo + (start+i)%span
		if len(u.Conflicts(network, p, count)) == 0 {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port left in range %d-%d", lo, hi)
}
