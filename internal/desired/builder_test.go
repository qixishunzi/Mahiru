package desired

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
