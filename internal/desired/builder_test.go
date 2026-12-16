package desired

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/database"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

// Scenario 10: expiry, exhaustion and bans revoke access on the proxy server
// itself (the identity disappears from the compiled core configuration).
func TestRevocationRemovesIdentityFromCoreConfig(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s, _ := db.DB(); s.Close() }()
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "s", PublicIPv4: "198.51.100.7", Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}})}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "x", Kind: "xray", APIPort: 10085, Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Name: "vless", Tag: "in-1", Protocol: "vless", Port: 443, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
	db.Create(&ib)
	n := model.Node{Name: "n", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true, BillingPoint: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&n)
	u := model.User{Username: "u", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&u)
	exp := time.Now().UTC().Add(24 * time.Hour)
	e := model.UserEntitlement{UserID: u.ID, PlanID: "pln", TrafficLimit: 1 << 30, StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp,
		Status: model.EntActive, Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1})}
	db.Create(&e)

	b := New(db, settings.New(db))
	ident := "u." + u.ID + "." + n.ID
	has := func() bool {
		t.Helper()
		bundle, _, err := b.Build(context.Background(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(bundle.Cores) != 1 {
			t.Fatalf("expected one core, got %d", len(bundle.Cores))
		}
		inCfg := strings.Contains(string(bundle.Cores[0].Config), ident)
		inAccess := false
		for _, id := range bundle.Access.Identities {
			if id.Identity == ident {
				inAccess = true
			}
		}
		if inCfg != inAccess {
			t.Fatalf("config and access list disagree (config=%v access=%v)", inCfg, inAccess)
		}
		return inCfg
	}
	if !has() {
		t.Fatal("active user must be present")
	}
	// exhausted
	db.Model(&e).Updates(map[string]any{"used_down": 1 << 30, "status": model.EntExhausted})
	if has() {
		t.Fatal("exhausted user must be removed from the core configuration")
	}
	// restored, then expired
	past := time.Now().UTC().Add(-time.Minute)
	db.Model(&e).Updates(map[string]any{"used_down": 0, "status": model.EntActive, "expires_at": past})
	if has() {
		t.Fatal("expired user must be removed")
	}
	// valid again, then banned
	// (GORM writes updated values back through e.ExpiresAt, which aliases exp: use a fresh value)
	future := time.Now().UTC().Add(48 * time.Hour)
	db.Model(&e).Updates(map[string]any{"expires_at": future})
	if !has() {
		t.Fatal("user must come back once the entitlement is valid")
	}
	db.Model(&u).Update("status", model.StatusBanned)
	if has() {
		t.Fatal("banned user must be removed")
	}
	// credentials survive revocation, so re-enabling restores the same identity/UUID
	var creds int64
	db.Model(&model.UserCredential{}).Where("user_id = ?", u.ID).Count(&creds)
	if creds != 1 {
		t.Fatalf("credential must persist across revocations, got %d", creds)
	}
}

// 节点限速: a plan's limit for one node reaches the agent as "<user>/<node>".
func TestPerNodeLimitIsCompiled(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s, _ := db.DB(); s.Close() }()
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "s", PublicIPv4: "198.51.100.7", Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}})}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "x", Kind: "xray", APIPort: 10085, Enabled: true}
	db.Create(&ci)
	var nodes []model.Node
	for i, port := range []int{443, 8443} {
		ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Name: "vless", Tag: "in-" + string(rune('a'+i)), Protocol: "vless", Port: port, Enabled: true,
			Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
		db.Create(&ib)
		n := model.Node{Name: "n", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true, BillingPoint: true,
			RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
		db.Create(&n)
		nodes = append(nodes, n)
	}
	u := model.User{Username: "u", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&u)
	speed, conns := int64(30_000_000), 150
	exp := time.Now().UTC().Add(24 * time.Hour)
	e := model.UserEntitlement{UserID: u.ID, PlanID: "pln", TrafficLimit: 1 << 30, StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp,
		Status: model.EntActive, Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{nodes[0].ID, nodes[1].ID}, RatioNum: 1, RatioDen: 1,
			SpeedUpBps: 100_000_000, SpeedDownBps: 100_000_000,
			NodeLimits: map[string]model.NodeLimitOverride{nodes[1].ID: {SpeedBps: &speed, ConnLimit: &conns}}})}
	db.Create(&e)

	bundle, _, err := New(db, settings.New(db)).Build(context.Background(), srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	lim := bundle.Access.Limits.Users
	if g := lim[u.ID]; g.DownBps != 100_000_000 || g.MaxConns != 0 {
		t.Fatalf("general limit %+v", g)
	}
	if _, ok := lim[u.ID+"/"+nodes[0].ID]; ok {
		t.Fatal("a node without its own limit needs no entry")
	}
	if l := lim[u.ID+"/"+nodes[1].ID]; l.DownBps != 30_000_000 || l.UpBps != 30_000_000 || l.MaxConns != 150 {
		t.Fatalf("per-node limit %+v (all: %+v)", l, lim)
	}
}

// 自动限速: a user's plan rules reach the agent; a plan without rules gets
// the site's defaults once they are set.
func TestAutoLimitsAreCompiled(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s, _ := db.DB(); s.Close() }()
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "s", PublicIPv4: "198.51.100.7", Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}})}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "x", Kind: "xray", APIPort: 10085, Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Name: "vless", Tag: "in-1", Protocol: "vless", Port: 443, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
	db.Create(&ib)
	n := model.Node{Name: "n", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true, BillingPoint: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&n)
	exp := time.Now().UTC().Add(24 * time.Hour)
	own := []model.AutoLimitRule{{Trigger: "burst", ThresholdBps: 100_000_000, LimitBps: 10_000_000, WindowSec: 60, Count: 3, LimitSec: 300}}
	mk := func(name string, rules []model.AutoLimitRule) string {
		u := model.User{Username: name, Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
		db.Create(&u)
		db.Create(&model.UserEntitlement{UserID: u.ID, PlanID: "pln", TrafficLimit: 1 << 30, StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp,
			Status: model.EntActive, Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1, AutoLimits: rules})})
		return u.ID
	}
	withRules, without := mk("a", own), mk("b", nil)
	st := settings.New(db)
	build := func() map[string][]model.AutoLimitRule {
		t.Helper()
		bundle, _, err := New(db, st).Build(context.Background(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		return bundle.Access.Limits.Auto
	}
	got := build()
	if len(got[withRules]) != 1 || got[withRules][0].Trigger != "burst" || got[without] != nil {
		t.Fatalf("plan rules only: %+v", got)
	}
	site := st.Site()
	site.AutoLimits = []model.AutoLimitRule{{Trigger: "sustained", ThresholdBps: 500_000_000, LimitBps: 50_000_000, DurationSec: 30, LimitSec: 600}}
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}
	got = build()
	if got[withRules][0].Trigger != "burst" || len(got[without]) != 1 || got[without][0].Trigger != "sustained" {
		t.Fatalf("site default for the plan without rules: %+v", got)
	}
}

func TestRedactMasksAllSecretsAndPreservesResourceIDs(t *testing.T) {
	bundle := map[string]any{
		"forward":      []any{map[string]any{"id": "fwd_123", "listen_port": 20001}},
		"certificates": []any{map[string]any{"id": "crt_456", "key_pem": "PRIVATE-KEY-PEM"}},
		"port_hops":    []any{map[string]any{"id": "php_789", "to": 443}},
		"wireguard": []any{map[string]any{
			"name":        "wg0",
			"private_key": "wg-priv-secret",
			"peers":       []any{map[string]any{"public_key": "wg-pub", "preshared_key": "wg-psk-secret"}},
		}},
		"cores": []any{map[string]any{
			"instance_id": "cor_1",
			"config": map[string]any{
				"inbounds": []any{map[string]any{
					"tag": "in-1",
					"settings": map[string]any{
						"clients": []any{map[string]any{"id": "11111111-1111-4111-8111-111111111111", "email": "u.1.1"}},
					},
				}},
				"outbounds": []any{
					map[string]any{
						"tag":      "out-flat-vless",
						"protocol": "vless",
						"settings": map[string]any{"address": "10.0.0.2", "port": 443, "id": "22222222-2222-4222-8222-222222222222"},
					},
					map[string]any{
						"tag":      "out-legacy-vnext",
						"protocol": "vmess",
						"settings": map[string]any{
							"vnext": []any{map[string]any{
								"address": "10.0.0.3",
								"users":   []any{map[string]any{"id": "33333333-3333-4333-8333-333333333333"}},
							}},
						},
					},
					map[string]any{
						"tag":      "out-hy2",
						"protocol": "hysteria",
						"streamSettings": map[string]any{
							"hysteriaSettings": map[string]any{"auth": "hy2-secret-auth", "obfs_password": "hy2-obfs-secret"},
						},
					},
				},
			},
		}},
	}
	redacted := Redact(bundle)
	raw, err := json.Marshal(redacted)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, leaked := range []string{
		"PRIVATE-KEY-PEM", "wg-priv-secret", "wg-psk-secret",
		"11111111-1111-4111-8111-111111111111",
		"22222222-2222-4222-8222-222222222222",
		"33333333-3333-4333-8333-333333333333",
		"hy2-secret-auth", "hy2-obfs-secret",
	} {
		if strings.Contains(s, leaked) {
			t.Errorf("secret %q leaked in redacted bundle: %s", leaked, s)
		}
	}
	for _, kept := range []string{"fwd_123", "crt_456", "php_789", "cor_1", "wg-pub"} {
		if !strings.Contains(s, kept) {
			t.Errorf("non-secret ID %q was clobbered in redacted bundle: %s", kept, s)
		}
	}
}

func TestRuleSetYAMLAndUnfetchedSkipAndGroupFallback(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "s", PublicIPv4: "198.51.100.7", Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}})}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "x", Kind: "xray", Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Name: "vless", Tag: "in-1", Protocol: "vless", Port: 443, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
	db.Create(&ib)

	// Member outbound + separate fallback outbound referenced ONLY via OutboundGroup.FallbackID
	obPrimary := model.Outbound{Name: "primary", Tag: "out-primary", Kind: model.OutboundProxy, Enabled: true,
		Proxy: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "socks", Server: "10.0.0.2", Port: 1080}}}
	obFallback := model.Outbound{Name: "fallback", Tag: "out-fallback", Kind: model.OutboundProxy, Enabled: true,
		Proxy: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "socks", Server: "10.0.0.3", Port: 1080}}}
	db.Create(&obPrimary)
	db.Create(&obFallback)
	obGroup := model.Outbound{Name: "grp", Tag: "out-grp", Kind: model.OutboundGroup, Strategy: "least_ping",
		Members: model.J([]string{obPrimary.ID}), FallbackID: &obFallback.ID, Enabled: true}
	db.Create(&obGroup)

	// 1) Clash YAML payload ruleset
	rsYAML := model.RuleSet{Name: "clash-yaml", Kind: "mixed", Source: "inline", Format: "yaml", Enabled: true,
		Content: "payload:\n  - '+.openai.com'\n  - 'DOMAIN,api.anthropic.com'\n  - 'IP-CIDR,1.1.1.0/24'\n"}
	// 2) Unfetched remote text ruleset (Content == "")
	rsUnfetched := model.RuleSet{Name: "unfetched", Kind: "domain", Source: "remote", Format: "text", URL: "https://example.com/rules.txt", Enabled: true}
	// 3) Binary srs non-geo ruleset
	rsSRS := model.RuleSet{Name: "bin-srs", Kind: "domain", Source: "remote", Format: "srs", URL: "https://example.com/rules.srs", Enabled: true}
	db.Create(&rsYAML)
	db.Create(&rsUnfetched)
	db.Create(&rsSRS)

	pol := model.RoutingPolicy{Name: "global", Scope: model.ScopeGlobal, Enabled: true, Inherit: true}
	db.Create(&pol)
	db.Create(&model.RoutingRule{PolicyID: pol.ID, Name: "unfetched-block", Priority: 1, Enabled: true,
		Match: model.J(model.RouteMatch{RuleSets: []string{rsUnfetched.ID}}), Action: model.J(model.RouteAction{Type: "block"})})
	db.Create(&model.RoutingRule{PolicyID: pol.ID, Name: "srs-block", Priority: 2, Enabled: true,
		Match: model.J(model.RouteMatch{RuleSets: []string{rsSRS.ID}}), Action: model.J(model.RouteAction{Type: "block"})})
	db.Create(&model.RoutingRule{PolicyID: pol.ID, Name: "yaml-ai", Priority: 3, Enabled: true,
		Match: model.J(model.RouteMatch{RuleSets: []string{rsYAML.ID}}), Action: model.J(model.RouteAction{Type: "outbound", OutboundID: obGroup.ID})})

	b := New(db, settings.New(db))
	bundle, warnings, err := b.Build(context.Background(), srv.ID)
	if err != nil {
		t.Fatalf("Build failed (FallbackID must resolve!): %v", err)
	}
	cfgStr := string(bundle.Cores[0].Config)
	if !strings.Contains(cfgStr, `"out-fallback"`) || !strings.Contains(cfgStr, `"fallbackTag":"out-fallback"`) {
		t.Fatalf("expected fallback outbound compiled into Xray config:\n%s", cfgStr)
	}
	if !strings.Contains(cfgStr, `"domain:openai.com"`) || !strings.Contains(cfgStr, `"full:api.anthropic.com"`) || !strings.Contains(cfgStr, `"1.1.1.0/24"`) {
		t.Fatalf("YAML payload entries missing from Xray config:\n%s", cfgStr)
	}
	if strings.Contains(cfgStr, `"unfetched-block"`) || strings.Contains(cfgStr, `"srs-block"`) || strings.Contains(cfgStr, `"tcp,udp"`) {
		t.Fatalf("unfetched/srs ruleset must be skipped rather than emitting match-all:\n%s", cfgStr)
	}
	if len(warnings) < 2 {
		t.Fatalf("expected warnings for skipped empty rulesets, got %v", warnings)
	}

	// OutboundTestConfig must also include FallbackID
	_, testCfg, _, err := b.OutboundTestConfig(context.Background(), srv.ID, obGroup.ID)
	if err != nil {
		t.Fatalf("OutboundTestConfig with FallbackID failed: %v", err)
	}
	testRaw, _ := json.Marshal(testCfg)
	if !strings.Contains(string(testRaw), `"out-fallback"`) {
		t.Fatalf("OutboundTestConfig missing fallback outbound: %s", testRaw)
	}
}

func TestWatchInboundInvalidatesAllServers(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	b := New(db, settings.New(db))
	t.Cleanup(func() {
		b.mu.Lock()
		if b.timer != nil {
			b.timer.Stop()
		}
		b.mu.Unlock()
	})
	b.Watch(bus)
	ib := &model.Inbound{Base: model.Base{ID: "inb_landing"}, ServerID: "srv_landing", Name: "landing", Port: 8443}
	bus.Publish("resource.inbounds", events.ResourceChange{Resource: "inbounds", Op: "update", ID: ib.ID, After: ib})
	b.mu.Lock()
	all := b.all
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	if !all {
		t.Fatal("inbound change must invalidate all servers so entry servers referencing landing inbounds rebuild too")
	}
}

type recordPusher struct {
	mu      sync.Mutex
	desired int
	access  map[string]*agentproto.Access
	accessN int
}

func (p *recordPusher) PushDesired(_ string, _ *agentproto.Bundle) {
	p.mu.Lock()
	p.desired++
	p.mu.Unlock()
}

func (p *recordPusher) PushAccess(serverID string, a *agentproto.Access) {
	p.mu.Lock()
	if p.access == nil {
		p.access = map[string]*agentproto.Access{}
	}
	p.access[serverID] = a
	p.accessN++
	p.mu.Unlock()
}

// Regular users get their full remaining raw budget while online (not clamped
// to OfflineBudgetBytes), OfflineBudgetBytes goes into AccessPolicy, BuildAccess
// matches Build, and traffic.billed triggers a coalesced lightweight PushAccess.
func TestOnlineBudgetAndTrafficBilledRefresh(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}

	srv := model.Server{Name: "s1", Status: model.ServerOnline}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Kind: "xray", Name: "x", Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Tag: "in-vless", Name: "vless", Protocol: "vless", Listen: "0.0.0.0", Port: 443, Enabled: true}
	db.Create(&ib)
	n := model.Node{Name: "n1", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, BillingPoint: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&n)

	u := model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&u)
	adm := model.User{Username: "root", Status: model.StatusActive, AdminID: model.Ptr("adm_1"), RatioNum: 1, RatioDen: 1}
	db.Create(&adm)

	const quota = int64(50) << 30
	exp := time.Now().UTC().Add(24 * time.Hour)
	ent := model.UserEntitlement{
		UserID: u.ID, PlanID: "pln_big", TrafficLimit: quota,
		StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp, Status: model.EntActive,
		Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1}),
	}
	db.Create(&ent)

	st := settings.New(db)
	site := st.Site()
	site.OfflineBudgetBytes = 1 << 30
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}

	bus := events.New()
	p := &recordPusher{}
	b := New(db, st)
	b.Pusher = p
	b.AccessRefreshDelay = 30 * time.Millisecond
	t.Cleanup(b.Close)
	b.Watch(bus)

	bundle, _, err := b.Build(context.Background(), srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Access.Policy.OfflineBudgetBytes != 1<<30 {
		t.Fatalf("Policy.OfflineBudgetBytes = %d, want %d", bundle.Access.Policy.OfflineBudgetBytes, int64(1<<30))
	}
	budgets := map[string]int64{}
	for _, id := range bundle.Access.Identities {
		budgets[id.UserID] = id.BudgetBytes
	}
	if budgets[u.ID] != quota {
		t.Fatalf("regular user BudgetBytes = %d, want full remaining %d (not clamped to 1 GiB)", budgets[u.ID], quota)
	}
	if budgets[adm.ID] != -1 {
		t.Fatalf("admin user BudgetBytes = %d, want -1", budgets[adm.ID])
	}

	accOnly, err := b.BuildAccess(context.Background(), srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accOnly.Policy != bundle.Access.Policy || !reflect.DeepEqual(accOnly.Identities, bundle.Access.Identities) || !reflect.DeepEqual(accOnly.Limits, bundle.Access.Limits) {
		t.Fatalf("BuildAccess diverged from Build:\nBuildAccess=%+v\nBuild=%+v", accOnly, bundle.Access)
	}
	if accOnly.Version <= bundle.Access.Version {
		t.Fatalf("BuildAccess version %d must be strictly greater than Build version %d", accOnly.Version, bundle.Access.Version)
	}

	// Simulate billing 2 GiB on the user's entitlement and emitting traffic.billed.
	const used = int64(2) << 30
	if err := db.Model(&ent).Update("used_down", used).Error; err != nil {
		t.Fatal(err)
	}
	bus.Publish("traffic.billed", map[string]any{"server_id": srv.ID})
	bus.Publish("traffic.billed", map[string]any{"server_id": srv.ID}) // coalesced

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		got := p.access[srv.ID]
		des := p.desired
		p.mu.Unlock()
		if got != nil {
			if des != 0 {
				t.Fatalf("traffic.billed must not trigger PushDesired (got %d)", des)
			}
			for _, id := range got.Identities {
				if id.UserID == u.ID {
					if id.BudgetBytes != quota-used {
						t.Fatalf("refreshed BudgetBytes = %d, want %d", id.BudgetBytes, quota-used)
					}
					return
				}
			}
			t.Fatalf("user missing in refreshed access: %+v", got.Identities)
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for PushAccess after traffic.billed")
}

// Bug #1: Rebuild with unchanged digest updates the stored ConfigRevision.Bundle
// so stale pre-fix Access is never retained in DB, Latest() always overlays fresh
// Access, and Access.Version is strictly monotonic across back-to-back calls.
func TestRebuildAndLatestNeverServeStaleAccess(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}

	srv := model.Server{Name: "s1", Status: model.ServerOnline}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Kind: "xray", Name: "x", Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Tag: "in-vless", Name: "vless", Protocol: "vless", Listen: "0.0.0.0", Port: 443, Enabled: true}
	db.Create(&ib)
	n := model.Node{Name: "n1", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, BillingPoint: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&n)
	u := model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&u)
	const quota = int64(50) << 30
	exp := time.Now().UTC().Add(24 * time.Hour)
	ent := model.UserEntitlement{
		UserID: u.ID, PlanID: "pln_big", TrafficLimit: quota,
		StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp, Status: model.EntActive,
		Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1}),
	}
	db.Create(&ent)

	st := settings.New(db)
	site := st.Site()
	site.OfflineBudgetBytes = 2 << 30
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}

	p := &recordPusher{}
	b := New(db, st)
	b.Pusher = p

	// Initial rebuild stores revision 1.
	rev1, changed, err := b.Rebuild(context.Background(), srv.ID, "init")
	if err != nil || !changed || rev1.Revision != 1 {
		t.Fatalf("initial Rebuild: rev=%+v changed=%v err=%v", rev1, changed, err)
	}

	// Simulate a pre-fix DB revision blob containing stale 1 GiB BudgetBytes and OfflineBudgetBytes=0.
	staleBundle, err := Decode(rev1.Bundle)
	if err != nil {
		t.Fatal(err)
	}
	staleBundle.Access.Policy.OfflineBudgetBytes = 0
	staleBundle.Access.Version = 12345
	for i := range staleBundle.Access.Identities {
		staleBundle.Access.Identities[i].BudgetBytes = 1 << 30
	}
	staleBlob, err := Encode(staleBundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ConfigRevision{}).Where("server_id = ? AND revision = ?", srv.ID, rev1.Revision).Update("bundle", staleBlob).Error; err != nil {
		t.Fatal(err)
	}

	// 1) Even before any Rebuild, Latest() MUST overlay fresh Access rather than returning the stale blob.
	latestBefore, err := b.Latest(srv.ID)
	if err != nil || latestBefore == nil {
		t.Fatalf("Latest before rebuild: %v %v", latestBefore, err)
	}
	if latestBefore.Access.Policy.OfflineBudgetBytes != 2<<30 {
		t.Fatalf("Latest returned stale OfflineBudgetBytes=%d, want %d", latestBefore.Access.Policy.OfflineBudgetBytes, int64(2<<30))
	}
	if len(latestBefore.Access.Identities) != 1 || latestBefore.Access.Identities[0].BudgetBytes != quota {
		t.Fatalf("Latest returned stale identities: %+v", latestBefore.Access.Identities)
	}

	// 2) Bill 5 GiB and call Rebuild: digest is unchanged, yet the stored DB revision blob MUST be refreshed!
	const used = int64(5) << 30
	if err := db.Model(&ent).Update("used_down", used).Error; err != nil {
		t.Fatal(err)
	}
	rev2, changed, err := b.Rebuild(context.Background(), srv.ID, "refresh")
	if err != nil || changed || rev2.Revision != 1 {
		t.Fatalf("second Rebuild: rev=%+v changed=%v err=%v", rev2, changed, err)
	}
	storedAfter, err := b.Revision(srv.ID, rev1.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if storedAfter.Revision != rev1.Revision || storedAfter.Digest != rev1.Digest {
		t.Fatalf("stored revision metadata changed: rev=%d digest=%s", storedAfter.Revision, storedAfter.Digest)
	}
	if storedAfter.Access.Policy.OfflineBudgetBytes != 2<<30 {
		t.Fatalf("stored DB revision retained stale OfflineBudgetBytes=%d", storedAfter.Access.Policy.OfflineBudgetBytes)
	}
	if len(storedAfter.Access.Identities) != 1 || storedAfter.Access.Identities[0].BudgetBytes != quota-used {
		t.Fatalf("stored DB revision retained stale BudgetBytes: %+v", storedAfter.Access.Identities)
	}

	// 3) Back-to-back BuildAccess calls must produce strictly monotonic Version values.
	var prevVer int64
	for i := 0; i < 10; i++ {
		acc, err := b.BuildAccess(context.Background(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if acc.Version <= prevVer {
			t.Fatalf("iter %d: non-monotonic Access.Version %d <= %d", i, acc.Version, prevVer)
		}
		prevVer = acc.Version
	}
}

// Editing user limits, entitlement overrides or site settings must push
// TypeAccess immediately without waiting for the 500ms debounced full Rebuild,
// while still scheduling InvalidateAll to keep DB revisions in sync.
func TestFastAccessPushOnLimitAndSettingsChanges(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}

	srv := model.Server{Name: "s1", Status: model.ServerOnline}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Kind: "xray", Name: "x", Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Tag: "in-vless", Name: "vless", Protocol: "vless", Listen: "0.0.0.0", Port: 443, Enabled: true}
	db.Create(&ib)
	n := model.Node{Name: "n1", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, BillingPoint: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&n)
	u := model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&u)
	exp := time.Now().UTC().Add(24 * time.Hour)
	ent := model.UserEntitlement{
		UserID: u.ID, PlanID: "pln_1", TrafficLimit: 50 << 30,
		StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp, Status: model.EntActive,
		Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1, DeviceLimit: 5}),
	}
	db.Create(&ent)

	st := settings.New(db)
	bus := events.New()
	p := &recordPusher{}
	b := New(db, st)
	b.Pusher = p
	t.Cleanup(b.Close)
	b.Watch(bus)

	waitAccess := func(desc string, check func(*agentproto.Access) bool) *agentproto.Access {
		t.Helper()
		deadline := time.Now().Add(400 * time.Millisecond)
		for time.Now().Before(deadline) {
			p.mu.Lock()
			got := p.access[srv.ID]
			p.mu.Unlock()
			if got != nil && check(got) {
				return got
			}
			time.Sleep(5 * time.Millisecond)
		}
		p.mu.Lock()
		got := p.access[srv.ID]
		p.mu.Unlock()
		t.Fatalf("%s: timed out waiting for fast PushAccess (last=%+v)", desc, got)
		return nil
	}
	assertRebuildScheduledAndClearTimer := func(desc string) {
		t.Helper()
		b.mu.Lock()
		all := b.all
		if b.timer != nil {
			b.timer.Stop()
			b.timer = nil
		}
		b.all = false
		b.mu.Unlock()
		if !all {
			t.Fatalf("%s: expected InvalidateAll to also be scheduled", desc)
		}
	}

	// 1) resource.users update -> immediate TypeAccess with new device_limit & speed_down_bps.
	if err := db.Model(&u).Updates(map[string]any{"device_limit": 2, "speed_down_bps": int64(20_000_000)}).Error; err != nil {
		t.Fatal(err)
	}
	uAfter := u
	uAfter.DeviceLimit = 2
	uAfter.SpeedDownBps = 20_000_000
	bus.Publish("resource.users", events.ResourceChange{Resource: "users", Op: "update", ID: u.ID, Before: &u, After: &uAfter})

	acc1 := waitAccess("resource.users update", func(a *agentproto.Access) bool {
		lim := a.Limits.Users[u.ID]
		return lim.MaxIPs == 2 && lim.DownBps == 20_000_000
	})
	assertRebuildScheduledAndClearTimer("resource.users update")
	p.mu.Lock()
	if p.desired != 0 {
		t.Fatalf("resource.users fast push must not wait on or trigger PushDesired (got %d)", p.desired)
	}
	p.mu.Unlock()

	// 2) access.changed (entitlement override) -> immediate TypeAccess with higher Version.
	upOverride := int64(5_000_000)
	if err := db.Model(&ent).Update("overrides", model.J(model.EntitlementOverrides{SpeedUpBps: &upOverride})).Error; err != nil {
		t.Fatal(err)
	}
	bus.Publish("access.changed", map[string]any{"reason": "entitlement updated"})

	acc2 := waitAccess("access.changed", func(a *agentproto.Access) bool {
		return a.Version > acc1.Version && a.Limits.Users[u.ID].UpBps == upOverride
	})
	assertRebuildScheduledAndClearTimer("access.changed")

	// 3) settings.site -> immediate TypeAccess with new OfflineBudgetBytes and AutoLimits.
	site := st.Site()
	site.OfflineBudgetBytes = 3 << 30
	site.AutoLimits = []model.AutoLimitRule{{Trigger: "sustained", ThresholdBps: 200_000_000, LimitBps: 20_000_000, DurationSec: 10, LimitSec: 60}}
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}
	bus.Publish("settings.site", site)

	waitAccess("settings.site", func(a *agentproto.Access) bool {
		return a.Version > acc2.Version &&
			a.Policy.OfflineBudgetBytes == 3<<30 &&
			len(a.Limits.Auto[u.ID]) == 1 &&
			a.Limits.Auto[u.ID][0].Trigger == "sustained"
	})
	assertRebuildScheduledAndClearTimer("settings.site")

	// 4) Burst + Close() must drain cleanly and ignore subsequent PushAccessNow calls.
	for i := 0; i < 10; i++ {
		b.PushAccessNow()
	}
	b.Close()
	p.mu.Lock()
	afterCloseN := p.accessN
	p.mu.Unlock()
	b.PushAccessNow()
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	if p.accessN != afterCloseN {
		t.Fatalf("PushAccessNow after Close() pushed %d extra times", p.accessN-afterCloseN)
	}
	p.mu.Unlock()
}
