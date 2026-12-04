package model

import (
	"time"

	"mahiru/pkg/secret"
)

// DNSPolicy is a server side DNS configuration compiled into cores.
type DNSPolicy struct {
	Base
	Name         string                    `gorm:"size:128" json:"name"`
	Scope        string                    `gorm:"size:24;index" json:"scope"` // global server core_instance
	ScopeID      *string                   `gorm:"size:40;index" json:"scope_id"`
	Servers      JSON[[]DNSServerSpec]     `json:"servers"`
	Rules        JSON[[]DNSRuleSpec]       `json:"rules"`
	Hosts        JSON[map[string][]string] `json:"hosts"`
	Strategy     string                    `gorm:"size:16" json:"strategy"`
	DisableCache bool                      `json:"disable_cache"`
	// Xray DNS options: answer from expired cache while refreshing, ask
	// every server at once, never fall back to other servers (or not when
	// a server's domains matched), read the system hosts file, EDNS client subnet
	ServeStale             bool   `json:"serve_stale"`
	ParallelQuery          bool   `json:"parallel_query"`
	DisableFallback        bool   `json:"disable_fallback"`
	DisableFallbackIfMatch bool   `json:"disable_fallback_if_match"`
	UseSystemHosts         bool   `json:"use_system_hosts"`
	ClientIP               string `gorm:"size:64" json:"client_ip"`
	Final                  string `gorm:"size:64" json:"final"`
	Enabled                bool   `gorm:"default:true" json:"enabled"`
	Remark                 string `gorm:"size:255" json:"remark"`
}

func (DNSPolicy) IDPrefix() string { return "dnp" }

// DNSProvider is a DNS hosting API account.
type DNSProvider struct {
	Base
	Name         string                         `gorm:"size:64" json:"name"`
	Kind         string                         `gorm:"size:24" json:"kind"` // cloudflare aliyun dnspod huaweicloud
	Credentials  secret.JSON[map[string]string] `json:"credentials"`
	AllowedZones JSON[[]string]                 `json:"allowed_zones"`
	Remark       string                         `gorm:"size:255" json:"remark"`
}

func (DNSProvider) IDPrefix() string { return "dpv" }

// Domain is a DNS zone managed through a provider.
type Domain struct {
	Base
	Name       string     `gorm:"size:255;uniqueIndex" json:"name"`
	ProviderID *string    `gorm:"size:40;index" json:"provider_id"`
	ZoneID     string     `gorm:"size:128" json:"zone_id"`
	ExpireAt   *time.Time `json:"expire_at"`
	AutoSync   bool       `json:"auto_sync"`
	Remark     string     `gorm:"size:255" json:"remark"`
}

func (Domain) IDPrefix() string { return "dom" }

// DNSRecord is a record within a managed domain.
type DNSRecord struct {
	Base
	DomainID         string     `gorm:"size:40;index" json:"domain_id"`
	Name             string     `gorm:"size:255" json:"name"` // relative name, "@" for apex
	Type             string     `gorm:"size:8" json:"type"`   // A AAAA CNAME TXT
	Content          string     `gorm:"size:1024" json:"content"`
	TTL              int        `gorm:"default:60" json:"ttl"`
	Proxied          bool       `json:"proxied"`
	ProviderRecordID string     `gorm:"size:128" json:"provider_record_id"`
	Source           string     `gorm:"size:16;default:manual" json:"source"` // manual node health template
	ServerID         *string    `gorm:"size:40;index" json:"server_id"`
	HealthLinked     bool       `json:"health_linked"`
	Status           string     `gorm:"size:24" json:"status"` // synced pending error withdrawn
	LastSyncAt       *time.Time `json:"last_sync_at"`
	Error            string     `gorm:"size:512" json:"error"`
}

func (DNSRecord) IDPrefix() string { return "dnr" }

// Certificate is a TLS certificate.
type Certificate struct {
	Base
	Name            string         `gorm:"size:128" json:"name"`
	Domains         JSON[[]string] `json:"domains"`
	Source          string         `gorm:"size:16" json:"source"` // acme import self_signed
	ChallengeType   string         `gorm:"size:16" json:"challenge_type"`
	DNSProviderID   *string        `gorm:"size:40" json:"dns_provider_id"`
	ACMEEmail       string         `gorm:"size:255" json:"acme_email"`
	CAURL           string         `gorm:"size:255" json:"ca_url"`
	CertPEM         string         `gorm:"type:text" json:"cert_pem"`
	KeyPEM          secret.String  `json:"key_pem"`
	Issuer          string         `gorm:"size:255" json:"issuer"`
	Serial          string         `gorm:"size:128" json:"serial"`
	NotBefore       *time.Time     `json:"not_before"`
	NotAfter        *time.Time     `gorm:"index" json:"not_after"`
	Status          string         `gorm:"size:16" json:"status"` // pending valid expiring expired failed revoked
	AutoRenew       bool           `gorm:"default:true" json:"auto_renew"`
	RenewBeforeDays int            `gorm:"default:30" json:"renew_before_days"`
	Version         int            `json:"version"`
	LastError       string         `gorm:"size:1024" json:"last_error"`
	Remark          string         `gorm:"size:255" json:"remark"`
}

func (Certificate) IDPrefix() string { return "crt" }

// CertificateBinding binds a certificate to a deployment target.
type CertificateBinding struct {
	Base
	CertificateID   string `gorm:"size:40;index" json:"certificate_id"`
	TargetKind      string `gorm:"size:16" json:"target_kind"` // inbound nginx server
	TargetID        string `gorm:"size:40;index" json:"target_id"`
	ServerID        string `gorm:"size:40;index" json:"server_id"`
	DeployedVersion int    `json:"deployed_version"`
	Status          string `gorm:"size:16" json:"status"`
	Error           string `gorm:"size:512" json:"error"`
}

func (CertificateBinding) IDPrefix() string { return "cbd" }

// NginxService is a Mahiru-managed nginx site or stream.
type NginxService struct {
	Base
	ServerID      string               `gorm:"size:40;index" json:"server_id"`
	Name          string               `gorm:"size:64" json:"name"`
	Kind          string               `gorm:"size:24" json:"kind"` // static http_proxy ws_proxy grpc_proxy stream_tcp stream_udp
	ServerNames   JSON[[]string]       `json:"server_names"`
	ListenPort    int                  `json:"listen_port"`
	TLS           bool                 `json:"tls"`
	CertificateID *string              `gorm:"size:40" json:"certificate_id"`
	Upstreams     JSON[[]string]       `json:"upstreams"`
	Path          string               `gorm:"size:255" json:"path"`
	Root          string               `gorm:"size:255" json:"root"`
	ACL           JSON[ForwardACL]     `json:"acl"`
	Extra         JSON[map[string]any] `json:"extra"`
	Enabled       bool                 `gorm:"default:true" json:"enabled"`
	Version       int                  `json:"version"`
	Status        string               `gorm:"size:16" json:"status"`
	Error         string               `gorm:"size:512" json:"error"`
}

func (NginxService) IDPrefix() string { return "ngx" }

// ExternalSubscription is a third-party subscription source.
type ExternalSubscription struct {
	Base
	Name        string            `gorm:"size:128" json:"name"`
	URL         secret.String     `json:"url"`
	IntervalMin int               `gorm:"default:360" json:"interval_min"`
	UserAgent   string            `gorm:"size:128" json:"user_agent"`
	Filter      JSON[GroupFilter] `json:"filter"`
	Enabled     bool              `gorm:"default:true" json:"enabled"`
	OwnerUserID *string           `gorm:"size:40;index" json:"owner_user_id"`
	LastSyncAt  *time.Time        `json:"last_sync_at"`
	LastStatus  string            `gorm:"size:16" json:"last_status"`
	LastError   string            `gorm:"size:512" json:"last_error"`
	NodeCount   int               `json:"node_count"`
	Remark      string            `gorm:"size:255" json:"remark"`
}

func (ExternalSubscription) IDPrefix() string { return "exs" }

// ExternalNode is an unmanaged node imported from a URI or subscription.
type ExternalNode struct {
	Base
	SubscriptionID *string                `gorm:"size:40;uniqueIndex:idx_extnode_key" json:"subscription_id"`
	StableKey      string                 `gorm:"size:64;uniqueIndex:idx_extnode_key" json:"stable_key"`
	Name           string                 `gorm:"size:255" json:"name"`
	Protocol       string                 `gorm:"size:24;index" json:"protocol"`
	Server         string                 `gorm:"size:255" json:"server"`
	Port           int                    `json:"port"`
	Spec           secret.JSON[ProxySpec] `json:"spec"`
	Region         string                 `gorm:"size:64" json:"region"`
	CountryCode    string                 `gorm:"size:8" json:"country_code"`
	Tags           JSON[[]string]         `json:"tags"`
	Enabled        bool                   `gorm:"default:true" json:"enabled"`
	Missing        bool                   `json:"missing"` // gone upstream, kept for references
	OwnerUserID    *string                `gorm:"size:40;index" json:"owner_user_id"`
	LatencyMs      int                    `json:"latency_ms"`
	CheckedAt      *time.Time             `json:"checked_at"`
}

func (ExternalNode) IDPrefix() string { return "exn" }

// RuleSet is a reusable domain / IP rule list.
type RuleSet struct {
	Base
	Name           string     `gorm:"size:128;uniqueIndex" json:"name"`
	Kind           string     `gorm:"size:16" json:"kind"`   // domain ip mixed geoip geosite asn
	Source         string     `gorm:"size:16" json:"source"` // inline remote builtin
	URL            string     `gorm:"size:1024" json:"url"`
	Format         string     `gorm:"size:16" json:"format"` // text yaml json srs mrs
	Content        string     `gorm:"type:text" json:"content,omitempty"`
	IntervalHours  int        `gorm:"default:24" json:"interval_hours"`
	ExpectedSHA256 string     `gorm:"size:64" json:"expected_sha256"`
	SHA256         string     `gorm:"size:64" json:"sha256"`
	Version        int        `json:"version"`
	Entries        int        `json:"entries"`
	Size           int64      `json:"size"`
	LastUpdatedAt  *time.Time `json:"last_updated_at"`
	LastStatus     string     `gorm:"size:16" json:"last_status"`
	LastError      string     `gorm:"size:512" json:"last_error"`
	Enabled        bool       `gorm:"default:true" json:"enabled"`
	ClientURL      string     `gorm:"size:1024" json:"client_url"` // public URL for client rule providers
	Remark         string     `gorm:"size:255" json:"remark"`
}

func (RuleSet) IDPrefix() string { return "rls" }
