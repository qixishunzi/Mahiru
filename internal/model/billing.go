package model

import (
	"time"

	"mahiru/pkg/secret"
)

// Plan types.
const (
	PlanPeriodic  = "periodic"  // periodic traffic
	PlanOneTime   = "one_time"  // one-off traffic
	PlanTime      = "time"      // time based
	PlanUnlimited = "unlimited" // unlimited traffic
	PlanPermanent = "permanent" // permanent traffic
	PlanDedicated = "dedicated" // dedicated resources
)

// Plan is a product template.
type Plan struct {
	Base
	Name          string         `gorm:"size:128" json:"name"`
	Description   string         `gorm:"size:2048" json:"description"`
	Type          string         `gorm:"size:16" json:"type"`
	TrafficBytes  int64          `json:"traffic_bytes"`
	Unlimited     bool           `json:"unlimited"`
	DurationDays  int            `json:"duration_days"`
	FixedExpireAt *time.Time     `json:"fixed_expire_at"`
	Permanent     bool           `json:"permanent"`
	SpeedUpBps    int64          `json:"speed_up_bps"`
	SpeedDownBps  int64          `json:"speed_down_bps"`
	DeviceLimit   int            `json:"device_limit"`
	ConnLimit     int            `json:"conn_limit"`
	NodeIDs       JSON[[]string] `json:"node_ids"`
	NodeGroupIDs  JSON[[]string] `json:"node_group_ids"`
	// NodeLimits limit the plan's users on single nodes (node id -> override).
	NodeLimits  JSON[map[string]NodeLimitOverride] `json:"node_limits"`
	Permissions JSON[PlanPermissions]              `json:"permissions"`
	// TrafficMode is what counts against the quota: both directions
	// (default), upload only or download only.
	TrafficMode string `gorm:"size:8;default:both" json:"traffic_mode"`
	// AutoLimits slow a user down for a while when they run too fast (自动限速);
	// empty = the site's default rules.
	AutoLimits JSON[[]AutoLimitRule] `json:"auto_limits"`
	Reset      JSON[ResetPolicy]     `json:"reset"`
	RatioNum   uint64                `gorm:"default:1" json:"ratio_num"`
	RatioDen   uint64                `gorm:"default:1" json:"ratio_den"`
	Status     string                `gorm:"size:16;default:active" json:"status"`
	Sort       int                   `json:"sort"`
	GroupName  string                `gorm:"size:64" json:"group_name"`
	TemplateID *string               `gorm:"size:40" json:"template_id"`
	Version    int                   `gorm:"default:1" json:"version"`
}

func (Plan) IDPrefix() string { return "pln" }

// Entitlement statuses.
const (
	EntActive    = "active"
	EntExhausted = "exhausted"
	EntExpired   = "expired"
	EntSuspended = "suspended"
	EntCancelled = "cancelled"
	EntPending   = "pending" // starts in the future
)

// UserEntitlement is a plan instance owned by a user.
type UserEntitlement struct {
	Base
	UserID       string                     `gorm:"size:40;index;index:idx_ent_user_status,priority:1" json:"user_id"`
	PlanID       string                     `gorm:"size:40;index;index:idx_ent_plan_status,priority:1" json:"plan_id"`
	PlanVersion  int                        `json:"plan_version"`
	Snapshot     JSON[PlanSnapshot]         `json:"snapshot"`
	Priority     int                        `json:"priority"`
	TrafficLimit int64                      `json:"traffic_limit"`
	Unlimited    bool                       `json:"unlimited"`
	UsedUp       int64                      `json:"used_up"`
	UsedDown     int64                      `json:"used_down"`
	StartsAt     time.Time                  `json:"starts_at"`
	ExpiresAt    *time.Time                 `gorm:"index;index:idx_ent_status_exp,priority:2" json:"expires_at"`
	Reset        JSON[ResetPolicy]          `json:"reset"`
	NextResetAt  *time.Time                 `gorm:"index" json:"next_reset_at"`
	LastResetAt  *time.Time                 `json:"last_reset_at"`
	Status       string                     `gorm:"size:16;index;index:idx_ent_user_status,priority:2;index:idx_ent_plan_status,priority:2;index:idx_ent_status_exp,priority:1" json:"status"`
	Overrides    JSON[EntitlementOverrides] `json:"overrides"`
	Remark       string                     `gorm:"size:512" json:"remark"`
}

func (UserEntitlement) IDPrefix() string { return "ent" }

// Used returns billed bytes used.
func (e *UserEntitlement) Used() int64 { return e.UsedUp + e.UsedDown }

// Remaining returns remaining billed bytes (-1 = unlimited).
func (e *UserEntitlement) Remaining() int64 {
	if e.Unlimited {
		return -1
	}
	r := e.TrafficLimit - e.Used()
	if r < 0 {
		return 0
	}
	return r
}

// TrafficBatch is an idempotency record of an agent traffic report.
type TrafficBatch struct {
	ID          string    `gorm:"primaryKey;size:128" json:"id"`
	ServerID    string    `gorm:"size:40;index" json:"server_id"`
	Seq         int64     `json:"seq"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	ReceivedAt  time.Time `gorm:"index" json:"received_at"`
	Items       int       `json:"items"`
}

// Ledger kinds.
const (
	LedgerUsage  = "usage"
	LedgerAdjust = "adjust"
	LedgerReset  = "reset"
	LedgerGrant  = "grant"
)

// TrafficLedger is the billing journal. Usage rows hold an hour each
// (At = the hour's start in the panel's time zone): every traffic batch is
// added to its hour's row for the same user, entitlement, node, server and
// note. Adjustments, resets and grants are one row each.
type TrafficLedger struct {
	ID            uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	At            time.Time `gorm:"index;index:idx_ledger_user_at,priority:2;index:idx_ledger_node_at,priority:2;index:idx_ledger_kind_at,priority:2" json:"at"`
	UserID        string    `gorm:"size:40;index;index:idx_ledger_user_at,priority:1" json:"user_id"`
	EntitlementID string    `gorm:"size:40;index" json:"entitlement_id"`
	NodeID        string    `gorm:"size:40;index:idx_ledger_node_at,priority:1" json:"node_id"`
	ServerID      string    `gorm:"size:40" json:"server_id"`
	BatchID       string    `gorm:"size:128;index" json:"batch_id"`
	Kind          string    `gorm:"size:16;index:idx_ledger_kind_at,priority:1" json:"kind"`
	RawUp         int64     `json:"raw_up"`
	RawDown       int64     `json:"raw_down"`
	BilledUp      int64     `json:"billed_up"`
	BilledDown    int64     `json:"billed_down"`
	Note          string    `gorm:"size:255" json:"note"`
	ActorID       string    `gorm:"size:40" json:"actor_id"`
}

// Aggregate dimensions.
const (
	DimUser        = "user"
	DimNode        = "node"
	DimServer      = "server"
	DimInbound     = "inbound"
	DimOutbound    = "outbound"
	DimForwardRule = "forward_rule"
	DimChain       = "chain"
	DimIface       = "iface"
	DimLink        = "link"
	DimPlan        = "plan"
	DimEntitlement = "entitlement"
	DimTotal       = "total"
)

// TrafficAggregate is a time-bucketed counter.
type TrafficAggregate struct {
	ID     uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Bucket string    `gorm:"size:4;uniqueIndex:idx_agg;index:idx_agg_bdt,priority:1" json:"bucket"` // hour | day
	Dim    string    `gorm:"size:16;uniqueIndex:idx_agg;index:idx_agg_bdt,priority:2" json:"dim"`
	DimID  string    `gorm:"size:96;uniqueIndex:idx_agg" json:"dim_id"`
	TS     time.Time `gorm:"uniqueIndex:idx_agg;index;index:idx_agg_bdt,priority:3" json:"ts"`
	Up     int64     `json:"up"`
	Down   int64     `json:"down"`
	Billed int64     `json:"billed"`
}

// TrafficMonitorRecord is the hourly traffic of one user (through one node)
// to one destination on one server, from traffic monitoring.
type TrafficMonitorRecord struct {
	ID       uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Hour     time.Time `gorm:"uniqueIndex:idx_mon;index" json:"hour"`
	ServerID string    `gorm:"size:40;uniqueIndex:idx_mon" json:"server_id"`
	UserID   string    `gorm:"size:40;uniqueIndex:idx_mon;index" json:"user_id"`
	NodeID   string    `gorm:"size:40;uniqueIndex:idx_mon" json:"node_id"`
	Host     string    `gorm:"size:255;uniqueIndex:idx_mon;index" json:"host"`
	Port     int       `gorm:"uniqueIndex:idx_mon" json:"port"`
	Network  string    `gorm:"size:8;uniqueIndex:idx_mon" json:"network"`
	Protocol string    `gorm:"size:16" json:"protocol"`
	Up       int64     `json:"up"`
	Down     int64     `json:"down"`
	Conns    int64     `json:"conns"`
}

// TrafficIPRecord is the traffic of one user on one node from one client IP
// in one hour (UTC), as the node's server measured it (raw bytes).
type TrafficIPRecord struct {
	ID     uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Hour   time.Time `gorm:"uniqueIndex:idx_ipt;index;index:idx_ip_user_hour,priority:2" json:"hour"`
	UserID string    `gorm:"size:40;uniqueIndex:idx_ipt;index;index:idx_ip_user_hour,priority:1" json:"user_id"`
	NodeID string    `gorm:"size:40;uniqueIndex:idx_ipt" json:"node_id"`
	IP     string    `gorm:"size:64;uniqueIndex:idx_ipt" json:"ip"`
	Up     int64     `json:"up"`
	Down   int64     `json:"down"`
}

// Subscription is a subscription endpoint for a user, plan or admin.
type Subscription struct {
	Base
	OwnerKind  string  `gorm:"size:8;index:idx_sub_owner" json:"owner_kind"` // user plan admin
	OwnerID    string  `gorm:"size:40;index:idx_sub_owner" json:"owner_id"`
	Name       string  `gorm:"size:128" json:"name"`
	TemplateID *string `gorm:"size:40" json:"template_id"`
	// TemplateIDs are the config file templates chosen by format (clash,
	// singbox, surge, loon, quanx); they come before TemplateID.
	TemplateIDs    JSON[map[string]string] `json:"template_ids"`
	EntitlementIDs JSON[[]string]          `json:"entitlement_ids"` // empty = merge all
	Enabled        bool                    `gorm:"default:true" json:"enabled"`
	CustomDomain   string                  `gorm:"size:255" json:"custom_domain"`
	Remark         string                  `gorm:"size:255" json:"remark"`
}

func (Subscription) IDPrefix() string { return "sub" }

// SubscriptionToken is an access token for a subscription.
type SubscriptionToken struct {
	Base
	SubscriptionID string        `gorm:"size:40;index" json:"subscription_id"`
	TokenHash      string        `gorm:"size:64;uniqueIndex" json:"-"`
	Token          secret.String `json:"-"`
	ShortCode      *string       `gorm:"size:16;uniqueIndex" json:"short_code"`
	ExpiresAt      *time.Time    `json:"expires_at"`
	RevokedAt      *time.Time    `json:"revoked_at"`
	LastAccessAt   *time.Time    `json:"last_access_at"`
	AccessCount    int64         `json:"access_count"`
	LastUA         string        `gorm:"size:255" json:"last_ua"`
	LastIP         string        `gorm:"size:64" json:"last_ip"`
}

func (SubscriptionToken) IDPrefix() string { return "stk" }

// Subscription template kinds.
const (
	TemplateRules = "rules" // groups, rules and DNS applied by the generator
	TemplateFile  = "file"  // a complete client profile the nodes are written into
)

// SubscriptionTemplate renders client configuration.
type SubscriptionTemplate struct {
	Base
	Name   string `gorm:"size:128" json:"name"`
	Kind   string `gorm:"size:8;default:rules" json:"kind"` // rules | file
	Format string `gorm:"size:12;index" json:"format"`      // file: clash singbox surge loon quanx
	// UserVisible lets users choose the template for their subscriptions.
	UserVisible bool `json:"user_visible"`
	// Builtin is the key of a template bundled with the panel.
	Builtin   string `gorm:"size:64" json:"builtin"`
	SourceURL string `gorm:"size:512" json:"source_url"`
	// OwnerUserID marks a template a user uploaded for their own subscriptions.
	OwnerUserID *string `gorm:"size:40;index" json:"owner_user_id"`
	// SubscriptionID marks the config of one subscription (编辑配置 / 编辑节点):
	// not listed with the templates and not counted in a user's own ones.
	SubscriptionID *string                `gorm:"size:40;index" json:"subscription_id"`
	Client         string                 `gorm:"size:24;index" json:"client"` // any mihomo singbox surge …
	Scope          string                 `gorm:"size:8" json:"scope"`         // global client plan user
	ScopeID        *string                `gorm:"size:40" json:"scope_id"`
	ParentID       *string                `gorm:"size:40" json:"parent_id"`
	Groups         JSON[[]ProxyGroupSpec] `json:"groups"`
	Rules          JSON[[]string]         `json:"rules"` // "DOMAIN-SUFFIX,openai.com,AI" style
	RuleSets       JSON[[]string]         `json:"rule_sets"`
	DNS            JSON[map[string]any]   `json:"dns"`
	Override       string                 `gorm:"type:text" json:"override"` // YAML/JSON patch merged into output
	Content        string                 `gorm:"type:text" json:"content"`  // optional full text/template body
	Version        int                    `gorm:"default:1" json:"version"`
	IsDefault      bool                   `json:"is_default"`
	Remark         string                 `gorm:"size:255" json:"remark"`
}

func (SubscriptionTemplate) IDPrefix() string { return "stp" }
