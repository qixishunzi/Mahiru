package model

import (
	"time"

	"mahiru/pkg/secret"
)

// SpeedTarget is a target of a speed test.
type SpeedTarget struct {
	Kind string `json:"kind"` // node outbound address chain external_node
	ID   string `json:"id,omitempty"`
	Addr string `json:"addr,omitempty"`
}

// SpeedtestTask is a (possibly scheduled) measurement job.
type SpeedtestTask struct {
	Base
	Name       string               `gorm:"size:128" json:"name"`
	Kind       string               `gorm:"size:16" json:"kind"` // tcp_ping http https icmp proxy download upload udp egress traceroute mtr
	Targets    JSON[[]SpeedTarget]  `json:"targets"`
	ServerIDs  JSON[[]string]       `json:"server_ids"` // probing servers
	Params     JSON[map[string]any] `json:"params"`
	Schedule   string               `gorm:"size:64" json:"schedule"` // "" one-off, or "@every 30m"
	Status     string               `gorm:"size:16" json:"status"`
	CreatedBy  string               `gorm:"size:40" json:"created_by"`
	LastRunAt  *time.Time           `json:"last_run_at"`
	FinishedAt *time.Time           `json:"finished_at"`
}

func (SpeedtestTask) IDPrefix() string { return "spt" }

// SpeedtestResult is one measurement.
type SpeedtestResult struct {
	ID         uint64               `gorm:"primaryKey;autoIncrement" json:"id"`
	TaskID     string               `gorm:"size:40;index" json:"task_id"`
	ServerID   string               `gorm:"size:40;index" json:"server_id"`
	TargetKind string               `gorm:"size:16" json:"target_kind"`
	TargetID   string               `gorm:"size:96;index" json:"target_id"`
	Kind       string               `gorm:"size:16" json:"kind"`
	OK         bool                 `json:"ok"`
	LatencyMs  float64              `json:"latency_ms"`
	JitterMs   float64              `json:"jitter_ms"`
	LossPct    float64              `json:"loss_pct"`
	DownBps    int64                `json:"down_bps"`
	UpBps      int64                `json:"up_bps"`
	EgressIP   string               `gorm:"size:64" json:"egress_ip"`
	ASN        string               `gorm:"size:64" json:"asn"`
	Country    string               `gorm:"size:8" json:"country"`
	Detail     JSON[map[string]any] `json:"detail"`
	Error      string               `gorm:"size:512" json:"error"`
	At         time.Time            `gorm:"index" json:"at"`
}

// AlertRule defines when to alert.
type AlertRule struct {
	Base
	Name          string               `gorm:"size:128" json:"name"`
	Event         string               `gorm:"size:48;index" json:"event"`
	Condition     JSON[AlertCondition] `json:"condition"`
	Severity      string               `gorm:"size:16;default:warning" json:"severity"`
	ChannelIDs    JSON[[]string]       `json:"channel_ids"`
	CooldownSec   int                  `gorm:"default:1800" json:"cooldown_sec"`
	QuietStart    string               `gorm:"size:5" json:"quiet_start"` // "23:00"
	QuietEnd      string               `gorm:"size:5" json:"quiet_end"`
	NotifyResolve bool                 `gorm:"default:true" json:"notify_resolve"`
	GroupKey      string               `gorm:"size:64" json:"group_key"`
	Template      string               `gorm:"type:text" json:"template"`
	Enabled       bool                 `gorm:"default:true" json:"enabled"`
}

func (AlertRule) IDPrefix() string { return "alr" }

// AlertEvent is a fired alert.
type AlertEvent struct {
	Base
	RuleID      *string    `gorm:"size:40;index" json:"rule_id"`
	Event       string     `gorm:"size:48;index" json:"event"`
	Severity    string     `gorm:"size:16" json:"severity"`
	Subject     string     `gorm:"size:255" json:"subject"`
	Message     string     `gorm:"size:2048" json:"message"`
	RefKind     string     `gorm:"size:24" json:"ref_kind"`
	RefID       string     `gorm:"size:40;index" json:"ref_id"`
	Fingerprint string     `gorm:"size:128;index" json:"fingerprint"`
	Status      string     `gorm:"size:16;index" json:"status"` // firing resolved suppressed
	FiredAt     time.Time  `gorm:"index" json:"fired_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	NotifiedAt  *time.Time `json:"notified_at"`
	Count       int        `json:"count"`
}

func (AlertEvent) IDPrefix() string { return "ale" }

// NotificationChannel is a delivery channel.
type NotificationChannel struct {
	Base
	Name    string                         `gorm:"size:64" json:"name"`
	Kind    string                         `gorm:"size:16" json:"kind"` // inapp telegram smtp webhook discord bark
	Config  secret.JSON[map[string]string] `json:"config"`
	Enabled bool                           `gorm:"default:true" json:"enabled"`
	Remark  string                         `gorm:"size:255" json:"remark"`
}

func (NotificationChannel) IDPrefix() string { return "nch" }

// InAppNotification is an in-app message.
type InAppNotification struct {
	Base
	RecipientKind string     `gorm:"size:8;index:idx_inapp_rcpt" json:"recipient_kind"` // admin user all_admins
	RecipientID   string     `gorm:"size:40;index:idx_inapp_rcpt" json:"recipient_id"`
	Title         string     `gorm:"size:255" json:"title"`
	Body          string     `gorm:"size:4096" json:"body"`
	Severity      string     `gorm:"size:16" json:"severity"`
	ReadAt        *time.Time `json:"read_at"`
}

func (InAppNotification) IDPrefix() string { return "ntf" }

// Announcement is shown in the user center.
type Announcement struct {
	Base
	Title       string         `gorm:"size:255" json:"title"`
	Content     string         `gorm:"type:text" json:"content"` // markdown, rendered as text
	Pinned      bool           `json:"pinned"`
	Visible     bool           `gorm:"default:true" json:"visible"`
	Audience    string         `gorm:"size:8;default:all" json:"audience"` // all plan group
	AudienceIDs JSON[[]string] `json:"audience_ids"`
	PublishedAt *time.Time     `json:"published_at"`
	ExpiresAt   *time.Time     `json:"expires_at"`
	// Popup: shown in a dialog when a user opens the user center, until read
	Popup bool `json:"popup"`
}

func (Announcement) IDPrefix() string { return "ann" }

// AnnouncementRead records that a user has read an announcement (the user
// center's bell shows a dot while some are unread).
type AnnouncementRead struct {
	UserID         string    `gorm:"size:40;primaryKey" json:"user_id"`
	AnnouncementID string    `gorm:"size:40;primaryKey" json:"announcement_id"`
	ReadAt         time.Time `json:"read_at"`
}

// BackupRecord tracks backups.
type BackupRecord struct {
	Base
	Kind       string     `gorm:"size:16" json:"kind"`    // full config
	Storage    string     `gorm:"size:16" json:"storage"` // local s3 webdav
	Path       string     `gorm:"size:1024" json:"path"`
	Size       int64      `json:"size"`
	SHA256     string     `gorm:"size:64" json:"sha256"`
	Encrypted  bool       `json:"encrypted"`
	Status     string     `gorm:"size:16" json:"status"`
	Error      string     `gorm:"size:1024" json:"error"`
	CreatedBy  string     `gorm:"size:40" json:"created_by"`
	FinishedAt *time.Time `json:"finished_at"`
}

func (BackupRecord) IDPrefix() string { return "bak" }

// SystemSetting is a key/value setting.
type SystemSetting struct {
	Key       string    `gorm:"primaryKey;size:64" json:"key"`
	Value     JSON[any] `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SchemaMigration records applied migrations.
type SchemaMigration struct {
	Version   int       `gorm:"primaryKey" json:"version"`
	Name      string    `gorm:"size:128" json:"name"`
	AppliedAt time.Time `json:"applied_at"`
}

func (SchemaMigration) TableName() string { return "database_migrations" }

// ResourceVersion stores historical versions of versioned resources
// (topologies, routing policies, templates, rule sets, nginx configs).
type ResourceVersion struct {
	Base
	ResourceType string               `gorm:"size:32;uniqueIndex:idx_resver" json:"resource_type"`
	ResourceID   string               `gorm:"size:40;uniqueIndex:idx_resver" json:"resource_id"`
	Version      int                  `gorm:"uniqueIndex:idx_resver" json:"version"`
	Data         JSON[map[string]any] `json:"data"`
	Note         string               `gorm:"size:255" json:"note"`
	CreatedBy    string               `gorm:"size:40" json:"created_by"`
}

func (ResourceVersion) IDPrefix() string { return "ver" }

// All returns every model for migration.
func All() []any {
	return []any{
		&Role{}, &Admin{}, &UserGroup{}, &User{}, &AccountAvatar{}, &UserInvite{}, &Session{}, &APIToken{}, &AuditLog{}, &LoginLog{}, &TelegramBindCode{},
		&ServerGroup{}, &Server{}, &ServerInterface{}, &ServerAddress{}, &ServerMetric{}, &AgentCredential{},
		&RegistrationToken{}, &CoreInstance{}, &ConfigRevision{}, &AgentTask{}, &Deployment{},
		&Inbound{}, &Outbound{}, &Node{}, &NodeGroup{}, &UserCredential{}, &LinkCredential{},
		&ForwardRule{}, &ForwardChain{}, &LBPolicy{}, &HealthCheckResult{}, &RoutingPolicy{}, &RoutingRule{},
		&UserExitBinding{}, &PrivateLink{}, &WireGuardInterface{}, &WireGuardPeer{}, &WarpAccount{},
		&DNSPolicy{}, &DNSProvider{}, &Domain{}, &DNSRecord{}, &Certificate{}, &CertificateBinding{}, &NginxService{},
		&ExternalSubscription{}, &ExternalNode{}, &RuleSet{},
		&Plan{}, &UserEntitlement{}, &TrafficBatch{}, &TrafficLedger{}, &TrafficAggregate{}, &TrafficMonitorRecord{}, &TrafficIPRecord{},
		&Subscription{}, &SubscriptionToken{}, &SubscriptionTemplate{},
		&SpeedtestTask{}, &SpeedtestResult{}, &AlertRule{}, &AlertEvent{}, &NotificationChannel{}, &InAppNotification{},
		&Announcement{}, &AnnouncementRead{}, &BackupRecord{}, &SystemSetting{}, &ResourceVersion{},
	}
}
