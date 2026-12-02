package desired

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahiru/internal/database"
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
