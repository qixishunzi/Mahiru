// Package network manages private links (dedicated lines / private networks),
// WireGuard interfaces and peers, and server-side DNS policies.
package network

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/portalloc"
	"mahiru/internal/protocol"
	"mahiru/pkg/secret"
)

type module struct{ d *deps.Deps }

var reIface = regexp.MustCompile(`^mh[a-z0-9-]{1,13}$`)

// Register mounts endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.PrivateLink]{
		Name: "private-links", Perm: "private_links",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: []string{"dedicated", "private_net", "wireguard"}, Required: true, List: true, Filter: true},
			{Name: "server_a_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true},
			{Name: "server_b_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true},
			{Name: "address_a", Type: crud.TString, List: true},
			{Name: "address_b", Type: crud.TString, List: true},
			{Name: "interface_a", Type: crud.TString},
			{Name: "interface_b", Type: crud.TString},
			{Name: "subnet", Type: crud.TString},
			{Name: "bandwidth_mbps", Type: crud.TInt, Min: crud.I64(0)},
			{Name: "monthly_quota_bytes", Type: crud.TBytes, Min: crud.I64(0)},
			{Name: "used_bytes", Type: crud.TBytes, ReadOnly: true, List: true},
			{Name: "health_check", Type: crud.TJSON},
			{Name: "fallback_link_id", Type: crud.TRef, Ref: "private-links"},
			{Name: "wireguard_interface_id", Type: crud.TRef, Ref: "wireguard-interfaces", ReadOnly: true},
			{Name: "status", Type: crud.TString, ReadOnly: true, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Validate: func(c *crud.Ctx, l *model.PrivateLink, old *model.PrivateLink) error {
			if l.ServerAID == l.ServerBID {
				return httpx.InvalidField("server_b_id", "a link connects two different servers")
			}
			for _, a := range []string{l.AddressA, l.AddressB} {
				if a != "" && net.ParseIP(strings.Split(a, "/")[0]) == nil {
					return httpx.InvalidField("address_a", "addresses must be IPs")
				}
			}
			if l.Subnet != "" {
				if _, err := netip.ParsePrefix(l.Subnet); err != nil {
					return httpx.InvalidField("subnet", "invalid CIDR")
				}
			}
			if fb := model.Deref(l.FallbackLinkID); fb != "" && fb == l.ID {
				return httpx.InvalidField("fallback_link_id", "a link cannot be its own fallback")
			}
			return nil
		},
		// a new WireGuard link builds its tunnel right away (keys, a free
		// /30 unless a subnet is given, a UDP port on server A)
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, l *model.PrivateLink, old *model.PrivateLink) error {
			if old != nil || l.Kind != "wireguard" || l.AddressA != "" || l.WireGuardIfaceID != nil {
				return nil
			}
			if _, err := ProvisionWireGuard(tx, l, l.Subnet, 0); err != nil {
				return err
			}
			m.d.Desired.Invalidate(l.ServerAID, l.ServerBID)
			return nil
		},
	})
	d.Admin.POST("/private-links/:id/provision-wireguard", auth.Perm("private_links:write"), httpx.Handler(m.provisionWG))

	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.WireGuardInterface]{
		Name: "wireguard-interfaces", Perm: "wireguard",
		Fields: []crud.Field{
			{Name: "server_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true, Immutable: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "private_key", Type: crud.TSecret},
			{Name: "public_key", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "addresses", Type: crud.TCIDRList, List: true},
			{Name: "listen_port", Type: crud.TInt, Min: crud.I64(0), Max: crud.I64(65535), List: true},
			{Name: "mtu", Type: crud.TInt, Min: crud.I64(1280), Max: crud.I64(9000)},
			{Name: "table", Type: crud.TString},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, w *model.WireGuardInterface) { w.Enabled, w.MTU = true, 1420 },
		Validate: func(c *crud.Ctx, w *model.WireGuardInterface, old *model.WireGuardInterface) error {
			if !reIface.MatchString(w.Name) {
				return httpx.InvalidField("name", "managed interfaces are named mh* (2-15 chars, lowercase)")
			}
			if !w.PrivateKey.IsSet() {
				priv, _, err := protocol.WireGuardKeyPair()
				if err != nil {
					return err
				}
				w.PrivateKey = secret.String(priv)
			}
			pub, err := protocol.WireGuardPublicKey(w.PrivateKey.Plain())
			if err != nil {
				return httpx.InvalidField("private_key", "invalid WireGuard key")
			}
			w.PublicKey = pub
			for _, a := range w.Addresses.V {
				if _, err := netip.ParsePrefix(a); err != nil {
					return httpx.InvalidField("addresses", "invalid address "+a)
				}
			}
			if w.ListenPort > 0 {
				exclude := ""
				if old != nil && old.ListenPort == w.ListenPort {
					return nil
				}
				u, err := portalloc.Load(c.DB, w.ServerID, "", exclude)
				if err != nil {
					return err
				}
				if cf := u.Conflicts("udp", w.ListenPort, 1); len(cf) > 0 {
					return httpx.InvalidField("listen_port", "conflicts with "+portalloc.Describe(cf))
				}
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, w *model.WireGuardInterface) error {
			return tx.Where("interface_id = ?", w.ID).Delete(&model.WireGuardPeer{}).Error
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.WireGuardPeer]{
		Name: "wireguard-peers", Perm: "wireguard",
		Fields: []crud.Field{
			{Name: "interface_id", Type: crud.TRef, Ref: "wireguard-interfaces", Required: true, List: true, Filter: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "public_key", Type: crud.TString, Required: true, List: true},
			{Name: "preshared_key", Type: crud.TSecret},
			{Name: "allowed_ips", Type: crud.TCIDRList, Required: true, List: true},
			{Name: "endpoint", Type: crud.TString, List: true},
			{Name: "keepalive_sec", Type: crud.TInt, Min: crud.I64(0), Max: crud.I64(600)},
			{Name: "peer_server_id", Type: crud.TRef, Ref: "servers"},
			{Name: "enabled", Type: crud.TBool, List: true},
		},
		Defaults: func(c *crud.Ctx, p *model.WireGuardPeer) { p.Enabled = true },
		Validate: func(c *crud.Ctx, p *model.WireGuardPeer, old *model.WireGuardPeer) error {
			if len(p.PublicKey) != 44 {
				return httpx.InvalidField("public_key", "WireGuard public keys are 44 base64 characters")
			}
			for _, a := range p.AllowedIPs.V {
				if _, err := netip.ParsePrefix(a); err != nil {
					return httpx.InvalidField("allowed_ips", "invalid prefix "+a)
				}
			}
			if p.Endpoint != "" {
				if _, _, err := net.SplitHostPort(p.Endpoint); err != nil {
					return httpx.InvalidField("endpoint", "host:port required")
				}
			}
			return nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.DNSPolicy]{
		Name: "dns-policies", Perm: "dns",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "scope", Type: crud.TEnum, Enum: []string{"global", "server", "core_instance"}, Required: true, List: true, Filter: true},
			{Name: "scope_id", Type: crud.TString, List: true, Filter: true},
			{Name: "servers", Type: crud.TJSON, Required: true},
			{Name: "rules", Type: crud.TJSON},
			{Name: "hosts", Type: crud.TJSON},
			{Name: "strategy", Type: crud.TEnum, Enum: []string{"", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"}},
			{Name: "disable_cache", Type: crud.TBool},
			{Name: "serve_stale", Type: crud.TBool},
			{Name: "parallel_query", Type: crud.TBool},
			{Name: "disable_fallback", Type: crud.TBool},
			{Name: "disable_fallback_if_match", Type: crud.TBool},
			{Name: "use_system_hosts", Type: crud.TBool},
			{Name: "client_ip", Type: crud.TString},
			{Name: "final", Type: crud.TString},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, p *model.DNSPolicy) { p.Enabled, p.Scope = true, "global" },
		Validate: func(c *crud.Ctx, p *model.DNSPolicy, old *model.DNSPolicy) error { return ValidateDNS(c.DB, p) },
	})
}

// ValidateDNS checks a DNS policy: server URLs, unique tags, rule targets,
// and resolver/detour loops (a DoH server reached through a proxy whose own
// address needs that same server would deadlock).
func ValidateDNS(db *gorm.DB, p *model.DNSPolicy) error {
	if p.Scope != "global" && model.Deref(p.ScopeID) == "" {
		return httpx.InvalidField("scope_id", "required for non-global scope")
	}
	tags := map[string]model.DNSServerSpec{}
	for i, s := range p.Servers.V {
		if s.Tag == "" || s.Tag == "local" || s.Tag == "hosts" {
			return httpx.InvalidField(fmt.Sprintf("servers[%d].tag", i), "tag is required and must not be local/hosts")
		}
		if _, dup := tags[s.Tag]; dup {
			return httpx.InvalidField(fmt.Sprintf("servers[%d].tag", i), "duplicate tag")
		}
		tags[s.Tag] = s
		if s.Address != "local" && s.Address != "system" && net.ParseIP(s.Address) == nil {
			u, err := url.Parse(s.Address)
			if err != nil || u.Host == "" {
				return httpx.InvalidField(fmt.Sprintf("servers[%d].address", i), "use udp://, tcp://, tls://, https://, quic:// or an IP")
			}
			switch u.Scheme {
			case "udp", "tcp", "https", "quic":
			case "tls":
				// Xray has no DNS over TLS client
				if !s.ClientSide {
					return httpx.InvalidField(fmt.Sprintf("servers[%d].address", i), "DNS over TLS is not supported on servers; use https:// or quic://")
				}
			default:
				return httpx.InvalidField(fmt.Sprintf("servers[%d].address", i), "unsupported scheme "+u.Scheme)
			}
			if net.ParseIP(u.Hostname()) == nil && s.Bootstrap == "" {
				// hostname servers need a bootstrap resolver; default "local" is used by the compiler
			}
		}
		if s.DetourID != "" {
			var o model.Outbound
			if err := db.Where("id = ?", s.DetourID).Take(&o).Error; err != nil {
				return httpx.InvalidField(fmt.Sprintf("servers[%d].detour_outbound_id", i), "outbound not found")
			}
			if o.Kind == model.OutboundProxy && net.ParseIP(o.Proxy.V.Server) == nil && s.Bootstrap == s.Tag {
				return httpx.InvalidField(fmt.Sprintf("servers[%d].bootstrap", i), "resolution loop: the detour proxy address would be resolved through this same server")
			}
		}
	}
	for _, s := range p.Servers.V {
		if s.Bootstrap != "" && s.Bootstrap != "local" {
			if _, ok := tags[s.Bootstrap]; !ok {
				return httpx.InvalidField("servers.bootstrap", "unknown bootstrap server "+s.Bootstrap)
			}
			if tags[s.Bootstrap].Bootstrap == s.Tag {
				return httpx.InvalidField("servers.bootstrap", "bootstrap servers reference each other")
			}
		}
	}
	for i, r := range p.Rules.V {
		if _, ok := tags[r.Server]; !ok && r.Server != "local" && r.Server != "hosts" {
			return httpx.InvalidField(fmt.Sprintf("rules[%d].server", i), "unknown server tag")
		}
	}
	if p.ClientIP != "" && net.ParseIP(p.ClientIP) == nil {
		return httpx.InvalidField("client_ip", "an IP address")
	}
	if p.Final != "" {
		if _, ok := tags[p.Final]; !ok && p.Final != "local" {
			return httpx.InvalidField("final", "unknown server tag")
		}
	}
	for host, ips := range p.Hosts.V {
		for _, ip := range ips {
			if net.ParseIP(ip) == nil {
				return httpx.InvalidField("hosts", "invalid IP for "+host)
			}
		}
	}
	return nil
}

// provisionWG creates a WireGuard point-to-point tunnel for a private link.
func (m *module) provisionWG(c *gin.Context) error {
	var l model.PrivateLink
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&l).Error; err != nil {
		return err
	}
	var in struct {
		Subnet string `json:"subnet"` // e.g. 10.66.12.0/30
		PortA  int    `json:"port_a"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	var res *Tunnel
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		r, err := ProvisionWireGuard(tx, &l, in.Subnet, in.PortA)
		res = r
		return err
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "private-links.provision_wireguard", ResourceType: "private-links", ResourceID: l.ID, Summary: l.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(l.ServerAID, l.ServerBID)
	httpx.OK(c, gin.H{"interface": res.Interface, "address_a": res.AddressA, "address_b": res.AddressB, "listen_port": res.ListenPort})
	return nil
}

// Tunnel is a provisioned WireGuard private link.
type Tunnel struct {
	Interface          string
	AddressA, AddressB string
	ListenPort         int
}

// ProvisionWireGuard turns a private link into a WireGuard tunnel: server A
// listens on a UDP port, server B dials A and keeps the tunnel up (B needs
// no public address or open port: a reverse tunnel). subnet "" picks a free
// /30 in 10.231.0.0/16; portA 0 allocates one.
func ProvisionWireGuard(tx *gorm.DB, l *model.PrivateLink, subnet string, portA int) (*Tunnel, error) {
	if subnet == "" {
		sn, err := freeSubnet(tx)
		if err != nil {
			return nil, err
		}
		subnet = sn
	}
	pfx, err := netip.ParsePrefix(subnet)
	if err != nil || !pfx.Addr().Is4() || pfx.Bits() > 30 {
		return nil, httpx.InvalidField("subnet", "an IPv4 /30 (or larger) prefix is required")
	}
	a1 := pfx.Masked().Addr().Next()
	a2 := a1.Next()
	var sa, sb model.Server
	if err := tx.Where("id = ?", l.ServerAID).Take(&sa).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("id = ?", l.ServerBID).Take(&sb).Error; err != nil {
		return nil, err
	}
	privA, pubA, _ := protocol.WireGuardKeyPair()
	privB, pubB, _ := protocol.WireGuardKeyPair()
	port := portA
	if port == 0 {
		p, err := portalloc.Allocate(tx, &sa, "udp", 1)
		if err != nil {
			return nil, httpx.BadRequest(err.Error())
		}
		port = p
	}
	endpointA := sa.CommAddress
	if endpointA == "" {
		endpointA = sa.PublicIPv4
	}
	if endpointA == "" {
		return nil, httpx.BadRequest(sa.Name + " has no public address for the tunnel endpoint")
	}
	name := "mh" + strings.ToLower(l.ID[len(l.ID)-6:])
	bits := pfx.Bits()
	ia := model.WireGuardInterface{ServerID: sa.ID, Name: name, PrivateKey: secret.String(privA), PublicKey: pubA,
		Addresses: model.J([]string{fmt.Sprintf("%s/%d", a1, bits)}), ListenPort: port, MTU: 1420, Enabled: true, Remark: "link " + l.Name}
	ib := model.WireGuardInterface{ServerID: sb.ID, Name: name, PrivateKey: secret.String(privB), PublicKey: pubB,
		Addresses: model.J([]string{fmt.Sprintf("%s/%d", a2, bits)}), MTU: 1420, Enabled: true, Remark: "link " + l.Name}
	if err := tx.Create(&ia).Error; err != nil {
		return nil, err
	}
	if err := tx.Create(&ib).Error; err != nil {
		return nil, err
	}
	if err := tx.Create(&model.WireGuardPeer{InterfaceID: ia.ID, Name: sb.Name, PublicKey: pubB, AllowedIPs: model.J([]string{a2.String() + "/32"}),
		PeerServerID: &sb.ID, Enabled: true}).Error; err != nil {
		return nil, err
	}
	if err := tx.Create(&model.WireGuardPeer{InterfaceID: ib.ID, Name: sa.Name, PublicKey: pubA, AllowedIPs: model.J([]string{a1.String() + "/32"}),
		Endpoint: net.JoinHostPort(endpointA, fmt.Sprint(port)), KeepaliveSec: 25, PeerServerID: &sa.ID, Enabled: true}).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(l).Updates(map[string]any{"kind": "wireguard", "address_a": a1.String(), "address_b": a2.String(), "subnet": pfx.Masked().String(),
		"interface_a": name, "interface_b": name, "WireGuardIfaceID": ia.ID}).Error; err != nil {
		return nil, err
	}
	return &Tunnel{Interface: name, AddressA: a1.String(), AddressB: a2.String(), ListenPort: port}, nil
}

// freeSubnet picks the first /30 of 10.231.0.0/16 no private link uses.
func freeSubnet(tx *gorm.DB) (string, error) {
	var used []string
	tx.Model(&model.PrivateLink{}).Where("subnet <> ''").Pluck("subnet", &used)
	taken := map[string]bool{}
	for _, u := range used {
		taken[u] = true
	}
	for i := 0; i < 16384; i++ {
		sn := fmt.Sprintf("10.231.%d.%d/30", i/64, (i%64)*4)
		if !taken[sn] {
			return sn, nil
		}
	}
	return "", errors.New("no free tunnel subnet left in 10.231.0.0/16")
}

// EnsureTunnel returns the WireGuard tunnel between entry (listening) and
// target (dialing out), creating it when the two have none.
func EnsureTunnel(tx *gorm.DB, entryID, targetID string) (*model.PrivateLink, error) {
	var l model.PrivateLink
	err := tx.Where("kind = ? AND ((server_a_id = ? AND server_b_id = ?) OR (server_a_id = ? AND server_b_id = ?)) AND address_a <> ''",
		"wireguard", entryID, targetID, targetID, entryID).Take(&l).Error
	if err == nil {
		return &l, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var ea, tb model.Server
	if err := tx.Select("id", "name").Where("id = ?", entryID).Take(&ea).Error; err != nil {
		return nil, err
	}
	if err := tx.Select("id", "name").Where("id = ?", targetID).Take(&tb).Error; err != nil {
		return nil, err
	}
	l = model.PrivateLink{Name: "反向隧道 " + tb.Name + " → " + ea.Name, Kind: "wireguard", ServerAID: entryID, ServerBID: targetID, Status: "active",
		Remark: "目标服务器主动连到入口服务器（无需公网入站）"}
	if err := tx.Create(&l).Error; err != nil {
		return nil, err
	}
	if _, err := ProvisionWireGuard(tx, &l, "", 0); err != nil {
		return nil, err
	}
	return &l, tx.Where("id = ?", l.ID).Take(&l).Error
}
