package model

import (
	"time"

	"mahiru/pkg/secret"
)

// Inbound is a real listening proxy service on a core instance.
type Inbound struct {
	Base
	ServerID          string               `gorm:"size:40;index" json:"server_id"`
	CoreInstanceID    string               `gorm:"size:40;index" json:"core_instance_id"`
	Name              string               `gorm:"size:128" json:"name"`
	Tag               string               `gorm:"size:64;index" json:"tag"`
	Protocol          string               `gorm:"size:24" json:"protocol"`
	Listen            string               `gorm:"size:64" json:"listen"` // "" = all addresses (dual stack)
	ExtraListen       JSON[[]string]       `json:"extra_listen"`          // additional listen IPs
	Port              int                  `gorm:"index" json:"port"`
	Transport         JSON[TransportSpec]  `json:"transport"`
	Security          JSON[SecuritySpec]   `json:"security"`
	Settings          JSON[map[string]any] `json:"settings"` // protocol specific (method, flow, obfs, cc…)
	RealityPrivateKey secret.String        `json:"reality_private_key"`
	SSServerKey       secret.String        `json:"ss_server_key"` // shadowsocks 2022 server PSK
	Sniffing          bool                 `gorm:"default:true" json:"sniffing"`
	Enabled           bool                 `gorm:"default:true" json:"enabled"`
	AllowAnonymous    bool                 `json:"allow_anonymous"` // socks/http without auth (requires source ACL)
	SourceACL         JSON[ForwardACL]     `json:"source_acl"`
	Internal          bool                 `json:"internal"` // used by server-side chains only (link credentials)
	Remark            string               `gorm:"size:512" json:"remark"`
}

func (Inbound) IDPrefix() string { return "inb" }

// Outbound kinds.
const (
	OutboundDirect   = "direct"
	OutboundBlock    = "block"
	OutboundDNS      = "dns"
	OutboundProxy    = "proxy"    // explicit proxy spec (external proxy)
	OutboundLanding  = "landing"  // another managed server's internal inbound
	OutboundNode     = "node"     // existing managed node
	OutboundExternal = "external" // external node
	OutboundWG       = "wireguard"
	OutboundGroup    = "group"  // balance / failover over members
	OutboundCustom   = "custom" // raw core JSON (validated)
)

// Outbound is an egress / next hop resource.
type Outbound struct {
	Base
	ServerID         *string                `gorm:"size:40;index" json:"server_id"` // nil = global template usable on any server
	Name             string                 `gorm:"size:128" json:"name"`
	Tag              string                 `gorm:"size:64;index" json:"tag"`
	Kind             string                 `gorm:"size:16;index" json:"kind"`
	Proxy            secret.JSON[ProxySpec] `json:"proxy"`
	SourceIP         string                 `gorm:"size:64" json:"source_ip"`
	Interface        string                 `gorm:"size:64" json:"interface"`
	ViaOutboundID    *string                `gorm:"size:40;index" json:"via_outbound_id"` // chain: dial through
	Members          JSON[[]string]         `json:"members"`
	Strategy         string                 `gorm:"size:32" json:"strategy"`
	FallbackID       *string                `gorm:"size:40" json:"fallback_id"` // group: used when no member can be picked (兜底出站)
	LBPolicyID       *string                `gorm:"size:40" json:"lb_policy_id"`
	NodeID           *string                `gorm:"size:40;index" json:"node_id"`
	ExternalNodeID   *string                `gorm:"size:40;index" json:"external_node_id"`
	LandingServerID  *string                `gorm:"size:40;index" json:"landing_server_id"`
	LandingInboundID *string                `gorm:"size:40;index" json:"landing_inbound_id"`
	LinkCredentialID *string                `gorm:"size:40" json:"link_credential_id"`
	Custom           JSON[map[string]any]   `json:"custom"`
	DomainStrategy   string                 `gorm:"size:16" json:"domain_strategy"`
	Enabled          bool                   `gorm:"default:true" json:"enabled"`
	Health           string                 `gorm:"size:16" json:"health"`
	EgressIP         string                 `gorm:"size:64" json:"egress_ip"`
	LatencyMs        int                    `json:"latency_ms"`
	CheckedAt        *time.Time             `json:"checked_at"`
	Remark           string                 `gorm:"size:512" json:"remark"`
}

func (Outbound) IDPrefix() string { return "out" }

// Node types.
const (
	NodeDirect      = "direct"
	NodeExternal    = "external"
	NodeRelay       = "relay"
	NodePortForward = "port_forward"
	NodeMultiHop    = "multi_hop"
	NodeServerChain = "server_chain"
	NodeClientChain = "client_chain"
	NodeRouteSub    = "route_sub"
	NodeSplit       = "split"
	NodeDedicated   = "dedicated_exit"
	NodeBalance     = "load_balance"
	NodeHA          = "high_availability"
	NodeLeased      = "leased_line"
)

// Node is a logical service offered to users / subscriptions.
type Node struct {
	Base
	Name            string               `gorm:"size:128;index" json:"name"`
	Type            string               `gorm:"size:24;index" json:"type"`
	ServerID        *string              `gorm:"size:40;index" json:"server_id"`
	InboundID       *string              `gorm:"size:40;index" json:"inbound_id"`     // terminating inbound
	TargetNodeID    *string              `gorm:"size:40;index" json:"target_node_id"` // for relays: node whose inbound authenticates
	ParentNodeID    *string              `gorm:"size:40;index" json:"parent_node_id"` // route sub-node parent
	OutboundID      *string              `gorm:"size:40;index" json:"outbound_id"`
	ChainID         *string              `gorm:"size:40;index" json:"chain_id"`
	ForwardRuleID   *string              `gorm:"size:40;index" json:"forward_rule_id"`
	RoutingPolicyID *string              `gorm:"size:40;index" json:"routing_policy_id"`
	ExternalNodeID  *string              `gorm:"size:40;index" json:"external_node_id"`
	ClientChain     JSON[[]string]       `json:"client_chain"`         // ordered node ids (front proxies) for client side chains
	Host            string               `gorm:"size:255" json:"host"` // public connect address
	Port            int                  `json:"port"`                 // public connect port (0 = inbound port)
	Region          string               `gorm:"size:64;index" json:"region"`
	CountryCode     string               `gorm:"size:8" json:"country_code"`
	Tags            JSON[[]string]       `json:"tags"`
	GroupIDs        JSON[[]string]       `json:"group_ids"`
	RatioUpNum      uint64               `gorm:"default:1" json:"ratio_up_num"`
	RatioUpDen      uint64               `gorm:"default:1" json:"ratio_up_den"`
	RatioDownNum    uint64               `gorm:"default:1" json:"ratio_down_num"`
	RatioDownDen    uint64               `gorm:"default:1" json:"ratio_down_den"`
	SpeedLimitBps   int64                `json:"speed_limit_bps"`
	Sort            int                  `gorm:"index" json:"sort"`
	Visible         bool                 `gorm:"default:true" json:"visible"`
	Enabled         bool                 `gorm:"default:true" json:"enabled"`
	Maintenance     bool                 `json:"maintenance"`
	Health          string               `gorm:"size:16" json:"health"` // healthy unhealthy unknown
	HealthAt        *time.Time           `json:"health_at"`
	LatencyMs       int                  `json:"latency_ms"`
	EgressIP        string               `gorm:"size:64" json:"egress_ip"`
	BillingPoint    bool                 `gorm:"default:true" json:"billing_point"`
	ShareOverrides  JSON[map[string]any] `json:"share_overrides"`                    // sni, host, path overrides for clients
	OwnerUserID     *string              `gorm:"size:40;index" json:"owner_user_id"` // user self-service node
	Remark          string               `gorm:"size:512" json:"remark"`
}

func (Node) IDPrefix() string { return "nod" }

// NodeGroup groups nodes statically or by filter.
type NodeGroup struct {
	Base
	Name        string            `gorm:"size:64;uniqueIndex" json:"name"`
	Kind        string            `gorm:"size:16;default:static" json:"kind"` // static | dynamic
	Members     JSON[[]string]    `json:"members"`
	Filter      JSON[GroupFilter] `json:"filter"`
	Purpose     string            `gorm:"size:16" json:"purpose"` // node relay outbound exit
	Description string            `gorm:"size:255" json:"description"`
	Sort        int               `json:"sort"`
}

func (NodeGroup) IDPrefix() string { return "ngr" }

// UserCredential is the proxy credential of a user on one node.
// Identity ("u.<user>.<node>") is what the core sees as email/name.
type UserCredential struct {
	Base
	UserID    string        `gorm:"size:40;uniqueIndex:idx_uc_user_node" json:"user_id"`
	NodeID    string        `gorm:"size:40;uniqueIndex:idx_uc_user_node;index" json:"node_id"`
	Identity  string        `gorm:"size:96;uniqueIndex" json:"identity"`
	UUID      secret.String `json:"uuid"`
	Secret    secret.String `json:"secret"`
	RotatedAt *time.Time    `json:"rotated_at"`
}

func (UserCredential) IDPrefix() string { return "ucr" }

// LinkCredential is an internal server-to-server credential, isolated from users.
type LinkCredential struct {
	Base
	OwnerKind string        `gorm:"size:16" json:"owner_kind"` // outbound | chain
	OwnerID   string        `gorm:"size:40;index" json:"owner_id"`
	Identity  string        `gorm:"size:96;uniqueIndex" json:"identity"`
	UUID      secret.String `json:"uuid"`
	Secret    secret.String `json:"secret"`
	RotatedAt *time.Time    `json:"rotated_at"`
}

func (LinkCredential) IDPrefix() string { return "lnk" }

// ForwardRule is a port forwarding rule executed by an agent.
type ForwardRule struct {
	Base
	ServerID         string                `gorm:"size:40;index" json:"server_id"`
	Name             string                `gorm:"size:128" json:"name"`
	GroupName        string                `gorm:"size:64;index" json:"group_name"`
	Protocol         string                `gorm:"size:8;default:tcp" json:"protocol"` // tcp udp both
	ListenAddr       string                `gorm:"size:64" json:"listen_addr"`
	ListenPort       int                   `gorm:"index" json:"listen_port"`
	PortCount        int                   `gorm:"default:1" json:"port_count"` // range mapping
	Targets          JSON[[]ForwardTarget] `json:"targets"`
	Strategy         string                `gorm:"size:32;default:round_robin" json:"strategy"`
	Engine           string                `gorm:"size:16;default:userspace" json:"engine"`
	SpeedLimitBps    int64                 `json:"speed_limit_bps"`
	QuotaBytes       int64                 `json:"quota_bytes"`
	UsedBytes        int64                 `json:"used_bytes"`
	ConnLimit        int                   `json:"conn_limit"`
	IdleTimeoutSec   int                   `gorm:"default:300" json:"idle_timeout_sec"`
	ConnectTimeoutMs int                   `gorm:"default:5000" json:"connect_timeout_ms"`
	ACL              JSON[ForwardACL]      `json:"acl"`
	ProxyProtocol    int                   `json:"proxy_protocol"` // 0 off, 1 v1, 2 v2
	HealthCheck      JSON[HealthCheckSpec] `json:"health_check"`
	LBParams         JSON[LBParams]        `json:"lb_params"`
	Enabled          bool                  `gorm:"default:true" json:"enabled"`
	ChainID          *string               `gorm:"size:40;index" json:"chain_id"`
	ChainVersion     int                   `json:"chain_version"`
	EdgeKey          string                `gorm:"size:96" json:"edge_key"`
	OwnerUserID      *string               `gorm:"size:40;index" json:"owner_user_id"`
	Managed          string                `gorm:"size:16;default:manual" json:"managed"` // manual chain user
	Remark           string                `gorm:"size:512" json:"remark"`
}

func (ForwardRule) IDPrefix() string { return "fwd" }

// Chain statuses.
const (
	ChainDraft       = "draft"
	ChainValidated   = "validated"
	ChainPending     = "pending"
	ChainDeploying   = "deploying"
	ChainActive      = "active"
	ChainPartialFail = "partial_failed"
	ChainRollingBack = "rolling_back"
	ChainError       = "error"
)

// ForwardChain is a multi-hop network path.
type ForwardChain struct {
	Base
	Name            string           `gorm:"size:128" json:"name"`
	Mode            string           `gorm:"size:16;default:port_forward" json:"mode"` // port_forward | proxy_chain
	Status          string           `gorm:"size:16;default:draft;index" json:"status"`
	Graph           JSON[ChainGraph] `json:"graph"`
	Version         int              `json:"version"`
	DeployedVersion int              `json:"deployed_version"`
	EntryDomain     string           `gorm:"size:255" json:"entry_domain"`
	LastError       string           `gorm:"size:2048" json:"last_error"`
	DeploymentID    *string          `gorm:"size:40" json:"deployment_id"`
	Remark          string           `gorm:"size:512" json:"remark"`
	// RelatedNodes share the relayed node's inbound (its parent and routed
	// sub-nodes): they connect through the chain's entry too, keeping their
	// own credentials and exits; their addresses before are kept here and
	// restored when the relay goes away.
	RelatedNodes JSON[[]ChainRelatedNode] `json:"related_nodes"`
}

// ChainRelatedNode is a node moved onto a relay's entry, with its address before.
type ChainRelatedNode struct {
	NodeID string `json:"node_id"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
}

func (ForwardChain) IDPrefix() string { return "chn" }

// LBPolicy is a reusable load-balancing policy.
type LBPolicy struct {
	Base
	Name        string                `gorm:"size:64" json:"name"`
	Strategy    string                `gorm:"size:32" json:"strategy"`
	Params      JSON[LBParams]        `json:"params"`
	HealthCheck JSON[HealthCheckSpec] `json:"health_check"`
	Remark      string                `gorm:"size:255" json:"remark"`
}

func (LBPolicy) TableName() string { return "load_balance_policies" }
func (LBPolicy) IDPrefix() string  { return "lbp" }

// HealthCheckResult is a probe sample.
type HealthCheckResult struct {
	ID         uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	ServerID   string    `gorm:"size:40;index" json:"server_id"`
	TargetKind string    `gorm:"size:24" json:"target_kind"`
	TargetID   string    `gorm:"size:96;index:idx_hc_target_at" json:"target_id"`
	OK         bool      `json:"ok"`
	LatencyMs  int       `json:"latency_ms"`
	LossPct    float64   `json:"loss_pct"`
	Error      string    `gorm:"size:255" json:"error"`
	At         time.Time `gorm:"index:idx_hc_target_at" json:"at"`
}

// Routing scopes (most specific first).
const (
	ScopeSubAccount = "user_subaccount"
	ScopeUser       = "user"
	ScopePlan       = "plan"
	ScopeNode       = "node"
	ScopeInbound    = "inbound"
	ScopeCore       = "core_instance"
	ScopeServer     = "server"
	ScopeGlobal     = "global"
)

// RoutingPolicy is an ordered set of rules bound to a scope.
type RoutingPolicy struct {
	Base
	Name          string            `gorm:"size:128" json:"name"`
	Scope         string            `gorm:"size:24;index" json:"scope"`
	ScopeID       *string           `gorm:"size:40;index" json:"scope_id"`
	Priority      int               `json:"priority"`
	Inherit       bool              `gorm:"default:true" json:"inherit"`
	DefaultAction JSON[RouteAction] `json:"default_action"`
	Enabled       bool              `gorm:"default:true" json:"enabled"`
	Version       int               `json:"version"`
	Remark        string            `gorm:"size:512" json:"remark"`
}

func (RoutingPolicy) IDPrefix() string { return "rtp" }

// RoutingRule is one rule within a policy.
type RoutingRule struct {
	Base
	PolicyID  string            `gorm:"size:40;index" json:"policy_id"`
	Name      string            `gorm:"size:128" json:"name"`
	GroupName string            `gorm:"size:64" json:"group_name"`
	Priority  int               `gorm:"index" json:"priority"`
	Enabled   bool              `gorm:"default:true" json:"enabled"`
	Match     JSON[RouteMatch]  `json:"match"`
	Action    JSON[RouteAction] `json:"action"`
	Remark    string            `gorm:"size:512" json:"remark"`
}

func (RoutingRule) IDPrefix() string { return "rtr" }

// UserExitBinding assigns a dedicated exit to a user, user group or plan.
type UserExitBinding struct {
	Base
	SubjectKind        string           `gorm:"size:16;index:idx_exit_subject" json:"subject_kind"` // user group plan
	SubjectID          string           `gorm:"size:40;index:idx_exit_subject" json:"subject_id"`
	Name               string           `gorm:"size:128" json:"name"`
	ExitKind           string           `gorm:"size:16" json:"exit_kind"` // outbound node chain egress_ip interface
	ExitRefID          string           `gorm:"size:40" json:"exit_ref_id"`
	EgressIP           string           `gorm:"size:64" json:"egress_ip"`
	Interface          string           `gorm:"size:64" json:"interface"`
	Scope              string           `gorm:"size:16;default:all" json:"scope"` // all match nodes
	Match              JSON[RouteMatch] `json:"match"`
	NodeIDs            JSON[[]string]   `json:"node_ids"`
	FallbackOutboundID *string          `gorm:"size:40" json:"fallback_outbound_id"`
	Priority           int              `json:"priority"`
	Enabled            bool             `gorm:"default:true" json:"enabled"`
	CreatedByUser      bool             `json:"created_by_user"`
}

func (UserExitBinding) IDPrefix() string { return "uex" }

// PrivateLink is a dedicated line / private network between servers.
type PrivateLink struct {
	Base
	Name              string                `gorm:"size:128" json:"name"`
	Kind              string                `gorm:"size:16" json:"kind"` // dedicated private_net wireguard
	ServerAID         string                `gorm:"size:40;index" json:"server_a_id"`
	ServerBID         string                `gorm:"size:40;index" json:"server_b_id"`
	AddressA          string                `gorm:"size:64" json:"address_a"`
	AddressB          string                `gorm:"size:64" json:"address_b"`
	InterfaceA        string                `gorm:"size:64" json:"interface_a"`
	InterfaceB        string                `gorm:"size:64" json:"interface_b"`
	Subnet            string                `gorm:"size:64" json:"subnet"`
	BandwidthMbps     int                   `json:"bandwidth_mbps"`
	MonthlyQuotaBytes int64                 `json:"monthly_quota_bytes"`
	UsedBytes         int64                 `json:"used_bytes"`
	HealthCheck       JSON[HealthCheckSpec] `json:"health_check"`
	FallbackLinkID    *string               `gorm:"size:40" json:"fallback_link_id"`
	WireGuardIfaceID  *string               `gorm:"size:40" json:"wireguard_interface_id"`
	Status            string                `gorm:"size:16" json:"status"`
	Remark            string                `gorm:"size:512" json:"remark"`
}

func (PrivateLink) IDPrefix() string { return "plk" }

// WireGuardInterface is a managed WireGuard interface.
type WireGuardInterface struct {
	Base
	ServerID   string         `gorm:"size:40;uniqueIndex:idx_wg_srv_name" json:"server_id"`
	Name       string         `gorm:"size:15;uniqueIndex:idx_wg_srv_name" json:"name"`
	PrivateKey secret.String  `json:"private_key"`
	PublicKey  string         `gorm:"size:64" json:"public_key"`
	Addresses  JSON[[]string] `json:"addresses"`
	ListenPort int            `json:"listen_port"`
	MTU        int            `gorm:"default:1420" json:"mtu"`
	Table      string         `gorm:"size:16" json:"table"` // "" auto | off | <id>
	Enabled    bool           `gorm:"default:true" json:"enabled"`
	Remark     string         `gorm:"size:255" json:"remark"`
}

func (WireGuardInterface) IDPrefix() string { return "wgi" }

// WireGuardPeer is a peer of a managed interface.
type WireGuardPeer struct {
	Base
	InterfaceID  string         `gorm:"size:40;index" json:"interface_id"`
	Name         string         `gorm:"size:64" json:"name"`
	PublicKey    string         `gorm:"size:64" json:"public_key"`
	PresharedKey secret.String  `json:"preshared_key"`
	AllowedIPs   JSON[[]string] `json:"allowed_ips"`
	Endpoint     string         `gorm:"size:255" json:"endpoint"`
	KeepaliveSec int            `json:"keepalive_sec"`
	PeerServerID *string        `gorm:"size:40" json:"peer_server_id"`
	Enabled      bool           `gorm:"default:true" json:"enabled"`
}

func (WireGuardPeer) IDPrefix() string { return "wgp" }

// WarpAccount is a server's Cloudflare WARP registration; its WireGuard
// outbound (tag "warp") lives on that server.
type WarpAccount struct {
	Base
	ServerID    string        `gorm:"size:40;uniqueIndex" json:"server_id"`
	OutboundID  string        `gorm:"size:40" json:"outbound_id"`
	AccountID   string        `gorm:"size:64" json:"account_id"`
	Token       secret.String `json:"-"`
	License     secret.String `json:"license"`                     // WARP+ key (masked in output)
	AccountType string        `gorm:"size:32" json:"account_type"` // free / limited / unlimited (WARP+)
}

func (WarpAccount) IDPrefix() string { return "wrp" }
