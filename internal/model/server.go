package model

import "github.com/qixishunzi/Mahiru-Agent/agentproto"

import "time"

// Server status values.
const (
	ServerPending = "pending"
	ServerOnline  = "online"
	ServerOffline = "offline"
	ServerError   = "error"
)

// ServerGroup groups servers.
type ServerGroup struct {
	Base
	Name        string `gorm:"size:64;uniqueIndex" json:"name"`
	Description string `gorm:"size:255" json:"description"`
	Sort        int    `json:"sort"`
}

func (ServerGroup) IDPrefix() string { return "sgr" }

// ServerCapabilities is what an agent reports (shared with the agent).
type ServerCapabilities = agentproto.ServerCapabilities

// CoreCapability is one proxy core on a server (shared with the agent).
type CoreCapability = agentproto.CoreCapability

// Server is a managed machine running the agent.
type Server struct {
	Base
	Name        string         `gorm:"size:128;index" json:"name"`
	GroupID     *string        `gorm:"size:40;index" json:"group_id"`
	Tags        JSON[[]string] `json:"tags"`
	Roles       JSON[[]string] `json:"roles"` // entry relay exit speedtest proxy
	Remark      string         `gorm:"size:1024" json:"remark"`
	Region      string         `gorm:"size:64" json:"region"`
	CountryCode string         `gorm:"size:8" json:"country_code"`
	Status      string         `gorm:"size:16;default:pending;index" json:"status"`
	Maintenance bool           `json:"maintenance"`
	// TrafficMonitor records the destinations (host, port, bytes) of user
	// connections on this server (流量监听). Off unless an administrator with
	// traffic:monitor switches it on.
	TrafficMonitor    bool   `json:"traffic_monitor"`
	CommAddress       string `gorm:"size:255" json:"comm_address"` // address clients/other servers connect to
	PublicIPv4        string `gorm:"size:64" json:"public_ipv4"`
	PublicIPv6        string `gorm:"size:64" json:"public_ipv6"`
	PortRangeStart    int    `gorm:"default:20000" json:"port_range_start"`
	PortRangeEnd      int    `gorm:"default:40000" json:"port_range_end"`
	BandwidthMbps     int    `json:"bandwidth_mbps"`
	MonthlyQuotaBytes int64  `json:"monthly_quota_bytes"`
	QuotaResetDay     int    `gorm:"default:1" json:"quota_reset_day"`
	// QuotaMode is how the provider counts the server's traffic: both
	// directions (default), up (out of the server) only, down only, or the
	// larger of the two
	QuotaMode string `gorm:"size:8;default:both" json:"quota_mode"`
	// QuotaUsedBytes is this cycle's usage: the network cards' traffic since
	// the cycle began, counted by QuotaMode, plus QuotaAdjustBytes (the
	// administrator's correction, e.g. to match the provider's panel; it
	// starts at 0 with every cycle)
	QuotaUsedBytes   int64                    `json:"quota_used_bytes"`
	QuotaAdjustBytes int64                    `json:"quota_adjust_bytes"`
	QuotaCycleStart  *time.Time               `json:"quota_cycle_start"`
	ExpireAt         *time.Time               `json:"expire_at"`
	RenewNote        string                   `gorm:"size:255" json:"renew_note"`
	AgentVersion     string                   `gorm:"size:32" json:"agent_version"`
	AgentSHA256      string                   `gorm:"size:64" json:"agent_sha256"` // checksum of the running agent binary
	Hostname         string                   `gorm:"size:128" json:"hostname"`
	OS               string                   `gorm:"size:128" json:"os"`
	Kernel           string                   `gorm:"size:128" json:"kernel"`
	Arch             string                   `gorm:"size:16" json:"arch"`
	CPUModel         string                   `gorm:"size:128" json:"cpu_model"`
	CPUCores         int                      `json:"cpu_cores"`
	MemTotal         int64                    `json:"mem_total"`
	DiskTotal        int64                    `json:"disk_total"`
	BootTime         *time.Time               `json:"boot_time"`
	ConnectedVia     string                   `gorm:"size:8" json:"connected_via"` // ws | poll
	ConnectedAt      *time.Time               `json:"connected_at"`
	LastHeartbeatAt  *time.Time               `json:"last_heartbeat_at"`
	DesiredRevision  int64                    `json:"desired_revision"`
	DesiredDigest    string                   `gorm:"size:80" json:"desired_digest"`
	AppliedRevision  int64                    `json:"applied_revision"`
	AppliedDigest    string                   `gorm:"size:80" json:"applied_digest"`
	LastApplyError   string                   `gorm:"size:1024" json:"last_apply_error"`
	Capabilities     JSON[ServerCapabilities] `json:"capabilities"`
	LastMetrics      JSON[map[string]any]     `json:"last_metrics"`
	OfflineGraceSec  int                      `gorm:"default:259200" json:"offline_grace_sec"`
}

func (Server) IDPrefix() string { return "srv" }

// ServerInterface is a network interface reported by the agent.
type ServerInterface struct {
	Base
	ServerID  string         `gorm:"size:40;uniqueIndex:idx_srv_iface" json:"server_id"`
	Name      string         `gorm:"size:64;uniqueIndex:idx_srv_iface" json:"name"`
	MAC       string         `gorm:"size:32" json:"mac"`
	MTU       int            `json:"mtu"`
	Up        bool           `json:"up"`
	Addresses JSON[[]string] `json:"addresses"`
	RxBytes   int64          `json:"rx_bytes"`
	TxBytes   int64          `json:"tx_bytes"`
	RxRate    int64          `json:"rx_rate"`
	TxRate    int64          `json:"tx_rate"`
}

func (ServerInterface) IDPrefix() string { return "sif" }

// ServerAddress is an IP address of a server (agent detected or manual).
type ServerAddress struct {
	Base
	ServerID  string `gorm:"size:40;index" json:"server_id"`
	Interface string `gorm:"size:64" json:"interface"`
	Address   string `gorm:"size:64" json:"address"`
	Family    int    `json:"family"`               // 4 | 6
	Scope     string `gorm:"size:16" json:"scope"` // public | private
	Label     string `gorm:"size:64" json:"label"`
	Source    string `gorm:"size:16" json:"source"` // agent | manual
	Egress    bool   `json:"egress"`                // usable as egress (sendThrough)
}

func (ServerAddress) IDPrefix() string { return "sad" }

// ServerMetric is a resource usage sample.
type ServerMetric struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	ServerID  string    `gorm:"size:40;index:idx_metric_srv_ts" json:"server_id"`
	TS        time.Time `gorm:"index:idx_metric_srv_ts" json:"ts"`
	CPU       float64   `json:"cpu"`
	Load1     float64   `json:"load1"`
	MemUsed   int64     `json:"mem_used"`
	MemTotal  int64     `json:"mem_total"`
	SwapUsed  int64     `json:"swap_used"`
	SwapTotal int64     `json:"swap_total"`
	DiskUsed  int64     `json:"disk_used"`
	DiskTotal int64     `json:"disk_total"`
	NetRxRate int64     `json:"net_rx_rate"`
	NetTxRate int64     `json:"net_tx_rate"`
	TCPConns  int       `json:"tcp_conns"`
	UDPConns  int       `json:"udp_conns"`
	Bucket    string    `gorm:"size:8" json:"bucket"` // raw | 5m | 1h
}

// AgentCredential authenticates an agent.
type AgentCredential struct {
	Base
	ServerID      string     `gorm:"size:40;uniqueIndex" json:"server_id"`
	TokenHash     string     `gorm:"size:64;index" json:"-"`
	PrevTokenHash string     `gorm:"size:64" json:"-"` // accepted until RotatedAt + grace
	RotatedAt     *time.Time `json:"rotated_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	LastIP        string     `gorm:"size:64" json:"last_ip"`
}

func (AgentCredential) IDPrefix() string { return "acr" }

// RegistrationToken is a short-lived one-time agent registration token.
type RegistrationToken struct {
	Base
	ServerID  string     `gorm:"size:40;index" json:"server_id"`
	TokenHash string     `gorm:"size:64;uniqueIndex" json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	CreatedBy string     `gorm:"size:40" json:"created_by"`
}

func (RegistrationToken) IDPrefix() string { return "rgt" }

// CoreInstance is a proxy core process on a server.
type CoreInstance struct {
	Base
	ServerID         string `gorm:"size:40;uniqueIndex:idx_core_srv_name" json:"server_id"`
	Name             string `gorm:"size:64;uniqueIndex:idx_core_srv_name" json:"name"`
	Kind             string `gorm:"size:16" json:"kind"` // xray | sing-box
	Version          string `gorm:"size:32" json:"version"`
	InstalledVersion string `gorm:"size:32" json:"installed_version"`
	Status           string `gorm:"size:16" json:"status"`
	APIPort          int    `json:"api_port"`
	LogLevel         string `gorm:"size:16;default:warning" json:"log_level"`
	// Overrides is the custom Xray configuration merged over the compiled
	// one (服务器 → Xray → 配置; see core.MergeXray)
	Overrides JSON[map[string]any] `json:"overrides"`
	// Metrics / GRPC turn on Xray's metrics (expvar / pprof over HTTP) and
	// its gRPC API, both on 127.0.0.1 only (ports XrayMetricsPort, APIPort
	// or XrayAPIPort)
	Metrics bool `json:"metrics"`
	GRPC    bool `json:"grpc"`
	// DNSMode applies when no DNS policy does: auto (the agent adds a direct
	// DNS over HTTPS when the server's resolver answers Fake-IP or nothing)
	// or system (no dns section)
	DNSMode string `gorm:"size:8;default:auto" json:"dns_mode"`
	Enabled bool   `gorm:"default:true" json:"enabled"`
	Remark  string `gorm:"size:255" json:"remark"`
}

func (CoreInstance) IDPrefix() string { return "cor" }

// ConfigRevision is a versioned desired state bundle for one server.
type ConfigRevision struct {
	Base
	ServerID     string     `gorm:"size:40;uniqueIndex:idx_rev_srv" json:"server_id"`
	Revision     int64      `gorm:"uniqueIndex:idx_rev_srv" json:"revision"`
	Digest       string     `gorm:"size:80" json:"digest"`
	Bundle       []byte     `json:"-"`
	Status       string     `gorm:"size:16;index" json:"status"` // pending applied failed superseded rolled_back
	Error        string     `gorm:"size:2048" json:"error"`
	Stage        string     `gorm:"size:32" json:"stage"`
	Reason       string     `gorm:"size:255" json:"reason"`
	DeploymentID *string    `gorm:"size:40;index" json:"deployment_id"`
	AppliedAt    *time.Time `json:"applied_at"`
}

func (ConfigRevision) IDPrefix() string { return "rev" }

// Task status values.
const (
	TaskQueued     = "queued"
	TaskDispatched = "dispatched"
	TaskRunning    = "running"
	TaskSucceeded  = "succeeded"
	TaskFailed     = "failed"
	TaskCancelled  = "cancelled"
	TaskTimeout    = "timeout"
)

// AgentTask is a structured operation executed by an agent.
type AgentTask struct {
	Base
	ServerID       string               `gorm:"size:40;index" json:"server_id"`
	Kind           string               `gorm:"size:48;index" json:"kind"`
	Params         JSON[map[string]any] `json:"params"`
	Status         string               `gorm:"size:16;index" json:"status"`
	Progress       int                  `json:"progress"`
	Message        string               `gorm:"size:1024" json:"message"`
	Result         JSON[map[string]any] `json:"result"`
	Error          string               `gorm:"size:2048" json:"error"`
	Attempts       int                  `json:"attempts"`
	MaxAttempts    int                  `gorm:"default:1" json:"max_attempts"`
	TimeoutSec     int                  `gorm:"default:300" json:"timeout_sec"`
	DependsOn      JSON[[]string]       `json:"depends_on"`
	IdempotencyKey *string              `gorm:"size:128;uniqueIndex" json:"idempotency_key"`
	CreatedBy      string               `gorm:"size:40" json:"created_by"`
	DispatchedAt   *time.Time           `json:"dispatched_at"`
	StartedAt      *time.Time           `json:"started_at"`
	FinishedAt     *time.Time           `json:"finished_at"`
}

func (AgentTask) IDPrefix() string { return "tsk" }

// DeployStage tracks one server inside a multi-server deployment.
type DeployStage struct {
	ServerID     string `json:"server_id"`
	FromRevision int64  `json:"from_revision"`
	ToRevision   int64  `json:"to_revision"`
	Status       string `json:"status"` // pending applied failed rolled_back
	Error        string `json:"error,omitempty"`
}

// Deployment orchestrates a multi-server change with compensation.
type Deployment struct {
	Base
	Kind       string              `gorm:"size:32" json:"kind"` // chain
	RefID      string              `gorm:"size:40;index" json:"ref_id"`
	Version    int                 `json:"version"`
	Status     string              `gorm:"size:16;index" json:"status"` // deploying active partial_failed rolling_back rolled_back error
	Phase      string              `gorm:"size:32" json:"phase"`        // build_new switch cleanup
	Stages     JSON[[]DeployStage] `json:"stages"`
	Error      string              `gorm:"size:2048" json:"error"`
	CreatedBy  string              `gorm:"size:40" json:"created_by"`
	FinishedAt *time.Time          `json:"finished_at"`
}

func (Deployment) IDPrefix() string { return "dep" }
