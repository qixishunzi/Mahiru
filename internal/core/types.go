// Package core is the proxy core adapter layer. It compiles Mahiru's unified
// model into the configuration format of each supported core (Xray-core,
// sing-box). Process lifecycle on servers lives in the agent (coresup).
package core

import (
	"encoding/json"
	"fmt"

	"mahiru/internal/model"
)

// UserCred is a resolved user credential on an inbound.
type UserCred struct {
	Identity string // u.<user>.<node> or l.<link>
	UUID     string
	Password string // protocol password / SS user key
	Username string
	Flow     string
}

// InboundInput is an inbound with resolved users and secrets.
type InboundInput struct {
	Inbound           model.Inbound
	Users             []UserCred
	RealityPrivateKey string
	SSServerKey       string
	CertPath          string // full chain path (with agent placeholder)
	KeyPath           string
}

// OutboundInput is a resolved outbound.
//
// JSON tags exist for previews only; credentials (Proxy, Custom) are never
// serialised.
type OutboundInput struct {
	Tag            string           `json:"tag"`
	Kind           string           `json:"kind"` // direct block dns proxy wireguard group custom
	Proxy          *model.ProxySpec `json:"-"`
	SourceIP       string           `json:"source_ip,omitempty"`
	Interface      string           `json:"interface,omitempty"`
	Via            string           `json:"via,omitempty"` // tag of outbound to dial through
	Members        []string         `json:"members,omitempty"`
	Strategy       string           `json:"strategy,omitempty"` // group: random round_robin least_ping failover least_load url_test
	Fallback       string           `json:"fallback,omitempty"` // group: tag used when no member can be picked
	Custom         map[string]any   `json:"-"`
	DomainStrategy string           `json:"domain_strategy,omitempty"`
	ProbeURL       string           `json:"probe_url,omitempty"`
}

// RuleSetRef is a resolved rule set available to the compiler.
type RuleSetRef struct {
	Tag       string
	Kind      string   // domain ip mixed geoip geosite
	Domains   []string // full domains
	Suffix    []string
	Keyword   []string
	Regex     []string
	CIDRs     []string
	RemoteURL string // sing-box remote (srs) for geo sets
	GeoCode   string // geoip/geosite code for xray
}

// HasEntries reports whether the rule set compiles to at least one core match entry.
func (r RuleSetRef) HasEntries() bool {
	return len(r.Domains) > 0 || len(r.Suffix) > 0 || len(r.Keyword) > 0 || len(r.Regex) > 0 || len(r.CIDRs) > 0 ||
		((r.Kind == "geoip" || r.Kind == "geosite") && r.GeoCode != "")
}

// Rule is one compiled routing rule (already ordered by the routing compiler).
type Rule struct {
	Name        string           `json:"name"`
	Match       model.RouteMatch `json:"match"`                  // Users must already be identities; RuleSets are tags present in RuleSets
	Identities  []string         `json:"identities,omitempty"`   // resolved identities (replaces Users/UserGroups)
	OutboundTag string           `json:"outbound_tag,omitempty"` // or
	BalancerTag string           `json:"balancer_tag,omitempty"` // group outbound tag (xray balancer)
	Block       bool             `json:"block,omitempty"`
	IsDefault   bool             `json:"is_default,omitempty"` // true for policy default_action catch-all rules
}

// DNSInput is the server-side DNS configuration.
type DNSInput struct {
	Servers      []model.DNSServerSpec
	Rules        []model.DNSRuleSpec
	Hosts        map[string][]string
	Strategy     string
	DisableCache bool
	Final        string
	// see model.DNSPolicy
	ServeStale, ParallelQuery, DisableFallback, DisableFallbackIfMatch, UseSystemHosts bool
	ClientIP                                                                           string
}

// Features gates optional core features detected on the server.
type Features struct {
	Version string // Xray version built into the agent
}

// CompileInput is everything needed to compile one core instance.
type CompileInput struct {
	Instance  model.CoreInstance
	Inbounds  []InboundInput
	Outbounds []OutboundInput // first matching default is decided by FinalTag
	Rules     []Rule
	FinalTag  string
	RuleSets  map[string]RuleSetRef
	DNS       *DNSInput
	Features  Features
	LogLevel  string
	AssetDir  string // geo data dir (placeholder allowed)
}

// Output is the compiled configuration.
type Output struct {
	Config     json.RawMessage
	Listen     []PortSpec
	Identities []string
	Warnings   []string
}

// PortSpec is a listening socket.
type PortSpec struct {
	Network string
	Port    int
}

// Adapter compiles configuration for one core kind.
type Adapter interface {
	Kind() string
	Compile(in *CompileInput) (*Output, error)
}

var adapters = map[string]Adapter{}

func register(a Adapter) { adapters[a.Kind()] = a }

// Get returns the adapter for kind.
func Get(kind string) (Adapter, error) {
	a, ok := adapters[kind]
	if !ok {
		return nil, fmt.Errorf("core: unsupported core kind %q", kind)
	}
	return a, nil
}

// CompileError is a configuration problem detected at compile time.
type CompileError struct {
	Ref string
	Msg string
}

func (e *CompileError) Error() string {
	if e.Ref != "" {
		return e.Ref + ": " + e.Msg
	}
	return e.Msg
}

func cerr(ref, f string, a ...any) error { return &CompileError{Ref: ref, Msg: fmt.Sprintf(f, a...)} }
