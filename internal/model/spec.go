package model

import (
	"strings"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
)

// ---------------------------------------------------------------------------
// Proxy / transport / security specifications shared by inbounds, outbounds,
// external nodes and the subscription generators.
// ---------------------------------------------------------------------------

// TransportSpec describes the stream transport.
type TransportSpec struct {
	Type            string            `json:"type"` // raw, ws, grpc, xhttp, httpupgrade, h2, quic
	Path            string            `json:"path,omitempty"`
	Host            string            `json:"host,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	ServiceName     string            `json:"service_name,omitempty"`
	Mode            string            `json:"mode,omitempty"` // xhttp: auto | packet-up | stream-up | stream-one
	MaxEarlyData    int               `json:"max_early_data,omitempty"`
	EarlyDataHeader string            `json:"early_data_header,omitempty"`

	// XHTTP, on the server and in subscriptions. Ranges are "n" or "from-to".
	XPaddingBytes      string `json:"x_padding_bytes,omitempty"`        // padding per request (Xray default 100-1000); the server rejects others
	ScMaxEachPostBytes string `json:"sc_max_each_post_bytes,omitempty"` // packet-up: largest upload request (default 1000000)
	NoSSEHeader        bool   `json:"no_sse_header,omitempty"`          // server: no text/event-stream on the download (CDNs that buffer it)
	// XHTTP, in subscriptions only.
	NoGRPCHeader       bool     `json:"no_grpc_header,omitempty"`       // stream-up / stream-one upload without the gRPC content type
	ExtraHeaders       []string `json:"extra_headers,omitempty"`        // "Name: value", sent with every request
	XmuxMaxConcurrency string   `json:"xmux_max_concurrency,omitempty"` // connection reuse; empty = client default
	XmuxMaxConnections string   `json:"xmux_max_connections,omitempty"`
	XmuxMaxRequests    string   `json:"xmux_max_requests,omitempty"`   // requests per connection (hMaxRequestTimes)
	XmuxMaxReuseSecs   string   `json:"xmux_max_reuse_secs,omitempty"` // seconds a connection is reused (hMaxReusableSecs)
	// Up/down split: the download goes to another address (same inbound,
	// same security, SNI unchanged). Not possible with stream-one.
	DownloadAddress string `json:"download_address,omitempty"`
	DownloadPort    int    `json:"download_port,omitempty"` // 0 = the main connection's port
}

// XHTTPHeaders merges Headers and ExtraHeaders ("Name: value"); Host is
// never taken from them (it has its own field).
func (t TransportSpec) XHTTPHeaders() map[string]string {
	out := map[string]string{}
	for k, v := range t.Headers {
		out[k] = v
	}
	for _, h := range t.ExtraHeaders {
		k, v, ok := strings.Cut(h, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && !strings.EqualFold(k, "host") {
			out[k] = v
		}
	}
	return out
}

// XMux is the client connection-reuse setting, nil when every value is the
// client default.
func (t TransportSpec) XMux() map[string]any {
	m := map[string]any{}
	if t.XmuxMaxConcurrency != "" {
		m["maxConcurrency"] = t.XmuxMaxConcurrency
	}
	if t.XmuxMaxConnections != "" {
		m["maxConnections"] = t.XmuxMaxConnections
	}
	if t.XmuxMaxRequests != "" {
		m["hMaxRequestTimes"] = t.XmuxMaxRequests
	}
	if t.XmuxMaxReuseSecs != "" {
		m["hMaxReusableSecs"] = t.XmuxMaxReuseSecs
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// SplitDownload reports whether the XHTTP download goes to another address.
func (t TransportSpec) SplitDownload() bool {
	return t.TransportType() == "xhttp" && t.DownloadAddress != "" && t.Mode != "stream-one"
}

// TransportType returns the normalised transport type ("raw" for empty/tcp).
func (t TransportSpec) TransportType() string {
	switch t.Type {
	case "", "tcp", "raw":
		return "raw"
	}
	return t.Type
}

// RealitySpec holds REALITY parameters. The server private key is stored
// encrypted on the inbound row, never inside this JSON.
type RealitySpec struct {
	PublicKey   string   `json:"public_key,omitempty"`
	ShortIDs    []string `json:"short_ids,omitempty"`
	ShortID     string   `json:"short_id,omitempty"` // client side
	Dest        string   `json:"dest,omitempty"`     // server: handshake target host:port
	ServerNames []string `json:"server_names,omitempty"`
	SpiderX     string   `json:"spider_x,omitempty"`
	MaxTimeDiff int      `json:"max_time_diff_ms,omitempty"`
	// FallbackLimitKbps caps traffic that is not REALITY (forwarded to the
	// target site) after its first MiB, so the server cannot be used as a free
	// relay to that site: 0 = default (512 kbit/s), negative = no limit.
	FallbackLimitKbps int `json:"fallback_limit_kbps,omitempty"`
	// Guard sends what is not REALITY through a tunnel that only this host
	// can reach and that lets only the TLS server names in ServerNames on to
	// the target: any other name, or anything that is not TLS, is dropped,
	// so nobody can use the port to reach other sites behind the target.
	// On unless set to false (nil = on).
	Guard *bool `json:"guard,omitempty"`
}

// GuardOn reports whether the REALITY guard is on (the default).
func (r *RealitySpec) GuardOn() bool { return r != nil && (r.Guard == nil || *r.Guard) }

// SecuritySpec describes the security layer.
type SecuritySpec struct {
	Type          string   `json:"type"` // none, tls, reality
	SNI           string   `json:"sni,omitempty"`
	ServerNames   []string `json:"server_names,omitempty"`
	ALPN          []string `json:"alpn,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"`    // client uTLS fingerprint
	AllowInsecure bool     `json:"allow_insecure,omitempty"` // client apps only; Xray needs a pin instead
	// PinnedCertSHA256 pins the server certificate (hex SHA-256 of the DER,
	// comma separated for several); Xray outbounds use it for self-signed
	// servers since Xray removed allowInsecure.
	PinnedCertSHA256 string       `json:"pinned_cert_sha256,omitempty"`
	MinVersion       string       `json:"min_version,omitempty"` // "1.2" | "1.3"
	CertificateID    string       `json:"certificate_id,omitempty"`
	Reality          *RealitySpec `json:"reality,omitempty"`
	ECH              bool         `json:"ech,omitempty"`
}

// MuxSpec describes multiplexing (sing-mux).
type MuxSpec struct {
	Enabled        bool   `json:"enabled"`
	Protocol       string `json:"protocol,omitempty"` // smux | yamux | h2mux
	MaxConnections int    `json:"max_connections,omitempty"`
	MaxStreams     int    `json:"max_streams,omitempty"`
	Padding        bool   `json:"padding,omitempty"`
}

// WireGuardSpec holds WireGuard peer parameters.
type WireGuardSpec struct {
	PrivateKey    string   `json:"private_key,omitempty"`
	PeerPublicKey string   `json:"peer_public_key,omitempty"`
	PresharedKey  string   `json:"preshared_key,omitempty"`
	Address       []string `json:"address,omitempty"`
	AllowedIPs    []string `json:"allowed_ips,omitempty"`
	MTU           int      `json:"mtu,omitempty"`
	Reserved      []int    `json:"reserved,omitempty"`
	Keepalive     int      `json:"keepalive,omitempty"`
}

// ShadowTLSSpec is an optional ShadowTLS v3 wrapper.
type ShadowTLSSpec struct {
	Password  string `json:"password,omitempty"`
	Handshake string `json:"handshake,omitempty"` // server: host:port; client: sni
}

// ProxySpec is the normalised, client-facing description of a proxy endpoint.
// It is used for outbounds, external nodes and subscription generation.
type ProxySpec struct {
	Protocol string `json:"protocol"` // vless vmess trojan shadowsocks hysteria2 tuic anytls naive socks http wireguard
	Server   string `json:"server"`
	Port     int    `json:"port"`
	Ports    string `json:"ports,omitempty"` // port hopping range, e.g. "20000-30000"

	UUID     string `json:"uuid,omitempty"`
	Password string `json:"password,omitempty"`
	Username string `json:"username,omitempty"`
	Method   string `json:"method,omitempty"` // shadowsocks cipher
	Flow     string `json:"flow,omitempty"`   // xtls-rprx-vision
	Security string `json:"security,omitempty"`

	Transport TransportSpec `json:"transport"`
	TLS       SecuritySpec  `json:"tls"`

	Obfs              string `json:"obfs,omitempty"` // hysteria2: salamander
	ObfsPassword      string `json:"obfs_password,omitempty"`
	UpMbps            int    `json:"up_mbps,omitempty"`
	DownMbps          int    `json:"down_mbps,omitempty"`
	HopIntervalSec    int    `json:"hop_interval_sec,omitempty"`
	CongestionControl string `json:"congestion_control,omitempty"` // tuic
	UDPRelayMode      string `json:"udp_relay_mode,omitempty"`     // tuic: native | quic
	ZeroRTT           bool   `json:"zero_rtt,omitempty"`

	ShadowTLS *ShadowTLSSpec `json:"shadow_tls,omitempty"`
	WireGuard *WireGuardSpec `json:"wireguard,omitempty"`
	Mux       *MuxSpec       `json:"mux,omitempty"`
	UDP       bool           `json:"udp"`
}

// ---------------------------------------------------------------------------
// Routing
// ---------------------------------------------------------------------------

// RouteMatch is a conjunction of conditions (all non-empty fields must match;
// list fields match if any element matches).
type RouteMatch struct {
	Domain        []string `json:"domain,omitempty"`
	DomainSuffix  []string `json:"domain_suffix,omitempty"`
	DomainKeyword []string `json:"domain_keyword,omitempty"`
	DomainRegex   []string `json:"domain_regex,omitempty"`
	IPCIDR        []string `json:"ip_cidr,omitempty"`
	IPVersion     int      `json:"ip_version,omitempty"` // 4 | 6
	GeoIP         []string `json:"geoip,omitempty"`      // country codes
	GeoSite       []string `json:"geosite,omitempty"`
	ASN           []int    `json:"asn,omitempty"`
	Network       string   `json:"network,omitempty"` // tcp | udp
	Port          []string `json:"port,omitempty"`    // "443", "1000-2000"
	SourceIP      []string `json:"source_ip,omitempty"`
	SourcePort    []string `json:"source_port,omitempty"`
	InboundTags   []string `json:"inbound_tags,omitempty"`
	Users         []string `json:"users,omitempty"`       // user ids
	UserGroups    []string `json:"user_groups,omitempty"` // user group ids
	Protocol      []string `json:"protocol,omitempty"`    // sniffed: http tls quic bittorrent
	RuleSets      []string `json:"rule_sets,omitempty"`   // rule set ids
}

// IsEmpty reports whether no condition is set (matches everything).
func (m RouteMatch) IsEmpty() bool {
	return len(m.Domain) == 0 && len(m.DomainSuffix) == 0 && len(m.DomainKeyword) == 0 &&
		len(m.DomainRegex) == 0 && len(m.IPCIDR) == 0 && m.IPVersion == 0 && len(m.GeoIP) == 0 &&
		len(m.GeoSite) == 0 && len(m.ASN) == 0 && m.Network == "" && len(m.Port) == 0 &&
		len(m.SourceIP) == 0 && len(m.SourcePort) == 0 && len(m.InboundTags) == 0 &&
		len(m.Users) == 0 && len(m.UserGroups) == 0 && len(m.Protocol) == 0 && len(m.RuleSets) == 0
}

// RouteAction is what happens on match.
type RouteAction struct {
	Type        string   `json:"type"` // direct block outbound node chain egress_ip interface balance failover dns
	OutboundID  string   `json:"outbound_id,omitempty"`
	NodeID      string   `json:"node_id,omitempty"`
	ChainID     string   `json:"chain_id,omitempty"`
	EgressIP    string   `json:"egress_ip,omitempty"`
	Interface   string   `json:"interface,omitempty"`
	DNSPolicyID string   `json:"dns_policy_id,omitempty"`
	Members     []string `json:"members,omitempty"` // outbound ids for balance/failover
	Strategy    string   `json:"strategy,omitempty"`
}

// ---------------------------------------------------------------------------
// Forwarding / topology / health
// ---------------------------------------------------------------------------

// HealthCheckSpec configures target health checks (shared with the agent).
type HealthCheckSpec = agentproto.HealthCheckSpec

// ForwardTarget is one upstream of a forward rule.
type ForwardTarget struct {
	Kind     string `json:"kind,omitempty"` // address | node | server
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port,omitempty"`
	NodeID   string `json:"node_id,omitempty"`
	ServerID string `json:"server_id,omitempty"`
	Weight   int    `json:"weight,omitempty"`
	Backup   bool   `json:"backup,omitempty"`
	EdgeID   string `json:"edge_id,omitempty"` // forward-chain edge this target realises (panel side only)
}

// ForwardACL restricts source addresses (shared with the agent).
type ForwardACL = agentproto.ForwardACL

// LBParams tunes load balancing (shared with the agent).
type LBParams = agentproto.LBParams

// ChainMember is a server (or server group) participating in a chain layer.
type ChainMember struct {
	ServerID      string `json:"server_id,omitempty"`
	ServerGroupID string `json:"server_group_id,omitempty"`
	Address       string `json:"address,omitempty"` // override connect address
	Interface     string `json:"interface,omitempty"`
	Weight        int    `json:"weight,omitempty"`
	Backup        bool   `json:"backup,omitempty"`
}

// ChainExit describes where an exit layer sends traffic.
type ChainExit struct {
	Type           string `json:"type"` // node | inbound | address | external_node
	NodeID         string `json:"node_id,omitempty"`
	InboundID      string `json:"inbound_id,omitempty"`
	Address        string `json:"address,omitempty"`
	Port           int    `json:"port,omitempty"`
	ExternalNodeID string `json:"external_node_id,omitempty"`
}

// Position is a canvas coordinate.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ChainNode is a layer in the chain graph.
type ChainNode struct {
	ID            string        `json:"id"`
	Kind          string        `json:"kind"` // entry | relay | exit
	Label         string        `json:"label,omitempty"`
	Members       []ChainMember `json:"members,omitempty"`
	ListenPort    int           `json:"listen_port,omitempty"` // 0 = auto
	Engine        string        `json:"engine,omitempty"`      // userspace | nftables
	SpeedLimitBps int64         `json:"speed_limit_bps,omitempty"`
	QuotaBytes    int64         `json:"quota_bytes,omitempty"`
	ConnLimit     int           `json:"conn_limit,omitempty"`
	Exit          *ChainExit    `json:"exit,omitempty"`
	Position      Position      `json:"position"`
}

// ChainEdge connects two layers.
type ChainEdge struct {
	ID               string `json:"id"`
	From             string `json:"from"`
	To               string `json:"to"`
	Protocol         string `json:"protocol,omitempty"` // tcp | udp | both
	Strategy         string `json:"strategy,omitempty"`
	Backup           bool   `json:"backup,omitempty"`
	LBPolicyID       string `json:"lb_policy_id,omitempty"`
	ConnectTimeoutMs int    `json:"connect_timeout_ms,omitempty"`
	TargetPort       int    `json:"target_port,omitempty"`
}

// ChainOptions are chain wide defaults.
type ChainOptions struct {
	HealthCheck    HealthCheckSpec `json:"health_check"`
	IdleTimeoutSec int             `json:"idle_timeout_sec,omitempty"`
	DrainSec       int             `json:"drain_sec,omitempty"`
	ProxyProtocol  int             `json:"proxy_protocol,omitempty"`
	CreateNodes    bool            `json:"create_nodes"`
	NodeNamePrefix string          `json:"node_name_prefix,omitempty"`
	UnifiedEntry   bool            `json:"unified_entry,omitempty"` // one node + DNS multi-record
}

// ChainGraph is the authoritative topology of a forward chain.
type ChainGraph struct {
	Nodes   []ChainNode  `json:"nodes"`
	Edges   []ChainEdge  `json:"edges"`
	Options ChainOptions `json:"options"`
}

// ---------------------------------------------------------------------------
// Plans / entitlements
// ---------------------------------------------------------------------------

// ResetPolicy controls periodic traffic resets.
type ResetPolicy struct {
	Kind         string `json:"kind"` // daily weekly monthly anniversary custom never manual
	Day          int    `json:"day,omitempty"`
	Weekday      int    `json:"weekday,omitempty"`
	IntervalDays int    `json:"interval_days,omitempty"`
}

// PlanPermissions are advanced self-service rights granted by a plan.
type PlanPermissions struct {
	DedicatedExit       bool `json:"dedicated_exit"`
	ChainUse            bool `json:"chain_use"`
	SelfForwardQuota    int  `json:"self_forward_quota"`
	SelfRouteNodeQuota  int  `json:"self_route_node_quota"`
	ExternalImportQuota int  `json:"external_import_quota"`
}

// PlanSnapshot freezes a plan's terms into an entitlement.
type PlanSnapshot struct {
	Name         string          `json:"name"`
	Type         string          `json:"type"`
	TrafficBytes int64           `json:"traffic_bytes"`
	Unlimited    bool            `json:"unlimited"`
	SpeedUpBps   int64           `json:"speed_up_bps"`
	SpeedDownBps int64           `json:"speed_down_bps"`
	DeviceLimit  int             `json:"device_limit"`
	ConnLimit    int             `json:"conn_limit"`
	NodeIDs      []string        `json:"node_ids"`
	NodeGroupIDs []string        `json:"node_group_ids"`
	Permissions  PlanPermissions `json:"permissions"`
	RatioNum     uint64          `json:"ratio_num"`
	RatioDen     uint64          `json:"ratio_den"`
	TemplateID   string          `json:"template_id,omitempty"`
	// per-node limits of the plan, node id -> override
	NodeLimits map[string]NodeLimitOverride `json:"node_limits,omitempty"`
	// "" / both, up or down: what counts against the quota
	TrafficMode string          `json:"traffic_mode,omitempty"`
	AutoLimits  []AutoLimitRule `json:"auto_limits,omitempty"`
}

// Traffic counting modes of a plan (流量统计方式).
const (
	TrafficBoth = "both"
	TrafficUp   = "up"
	TrafficDown = "down"
)

// AutoLimitRule is one 自动限速 rule (speeds in bits per second).
type AutoLimitRule = agentproto.AutoLimit

// NodeLimitOverride limits a user on one node (节点限速). A nil field
// inherits the next level; 0 means explicitly unlimited. Speed applies to
// both directions, in bits per second.
type NodeLimitOverride struct {
	SpeedBps  *int64 `json:"speed_bps,omitempty"`
	ConnLimit *int   `json:"conn_limit,omitempty"`
}

// EntitlementOverrides take precedence over the snapshot.
type EntitlementOverrides struct {
	SpeedUpBps   *int64   `json:"speed_up_bps,omitempty"`
	SpeedDownBps *int64   `json:"speed_down_bps,omitempty"`
	DeviceLimit  *int     `json:"device_limit,omitempty"`
	ConnLimit    *int     `json:"conn_limit,omitempty"`
	NodeIDs      []string `json:"node_ids,omitempty"`
	RatioNum     uint64   `json:"ratio_num,omitempty"`
	RatioDen     uint64   `json:"ratio_den,omitempty"`
}

// GroupFilter selects resources dynamically.
type GroupFilter struct {
	NameRegex string   `json:"name_regex,omitempty"`
	Regions   []string `json:"regions,omitempty"`
	Protocols []string `json:"protocols,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	ServerIDs []string `json:"server_ids,omitempty"`
	Types     []string `json:"types,omitempty"`
	Enabled   *bool    `json:"enabled,omitempty"`
	Healthy   *bool    `json:"healthy,omitempty"`
}

// ProxyGroupSpec is a client side proxy group in a subscription template.
type ProxyGroupSpec struct {
	Name        string      `json:"name"`
	Type        string      `json:"type"` // select url-test fallback load-balance relay
	Proxies     []string    `json:"proxies,omitempty"`
	IncludeAll  bool        `json:"include_all,omitempty"`
	Filter      GroupFilter `json:"filter"`
	URL         string      `json:"url,omitempty"`
	IntervalSec int         `json:"interval_sec,omitempty"`
	Tolerance   int         `json:"tolerance,omitempty"`
	Strategy    string      `json:"strategy,omitempty"`
	Hidden      bool        `json:"hidden,omitempty"`
	Icon        string      `json:"icon,omitempty"`
}

// DNSServerSpec is one upstream DNS server.
type DNSServerSpec struct {
	Tag        string `json:"tag"`
	Address    string `json:"address"` // udp://1.1.1.1 tcp:// tls:// https:// quic:// local
	DetourID   string `json:"detour_outbound_id,omitempty"`
	Strategy   string `json:"strategy,omitempty"` // prefer_ipv4 prefer_ipv6 ipv4_only ipv6_only
	Bootstrap  string `json:"bootstrap,omitempty"`
	ClientSide bool   `json:"client_side,omitempty"`
}

// DNSRuleSpec routes queries to a server.
type DNSRuleSpec struct {
	Match  RouteMatch `json:"match"`
	Server string     `json:"server"`
}

// AlertCondition is a threshold condition.
type AlertCondition struct {
	Metric      string  `json:"metric,omitempty"`
	Op          string  `json:"op,omitempty"` // > >= < <=
	Threshold   float64 `json:"threshold,omitempty"`
	DurationSec int     `json:"duration_sec,omitempty"`
	DaysBefore  int     `json:"days_before,omitempty"`
	Percent     int     `json:"percent,omitempty"`
}
