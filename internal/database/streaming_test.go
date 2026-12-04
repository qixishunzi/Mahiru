package database

import (
	"path/filepath"
	"slices"
	"testing"

	"mahiru/internal/model"
)

// Rules from the earlier AI / 流媒体分流 quick rules get the full lists; other
// rules are untouched.
func TestQuickRuleSitesMigration(t *testing.T) {
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close() // the temp dir cannot be removed on Windows while the file is open
		}
	})
	if err := db.AutoMigrate(model.All()...); err != nil {
		t.Fatal(err)
	}
	tv := model.RoutingRule{Name: "流媒体分流", Match: model.J(model.RouteMatch{GeoSite: []string{"netflix", "disney", "hbo", "youtube"}})}
	ai := model.RoutingRule{Name: "AI 分流", Match: model.J(model.RouteMatch{GeoSite: []string{"openai", "anthropic", "google-gemini"}})}
	nf := model.RoutingRule{Name: "nf", Match: model.J(model.RouteMatch{GeoSite: []string{"netflix"}})}
	for _, r := range []*model.RoutingRule{&tv, &ai, &nf} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := quickRuleSites(db); err != nil {
		t.Fatal(err)
	}
	get := func(id string) []string {
		var r model.RoutingRule
		if err := db.Take(&r, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return r.Match.V.GeoSite
	}
	if g := get(tv.ID); !slices.Contains(g, "tiktok") || !slices.Equal(g, streamingSites) {
		t.Fatalf("streaming rule: %v", g)
	}
	if g := get(ai.ID); !slices.Equal(g, aiSites) {
		t.Fatalf("AI rule: %v", g)
	}
	if g := get(nf.ID); !slices.Equal(g, []string{"netflix"}) {
		t.Fatalf("other rule changed: %v", g)
	}
}

// Quick rules get the sites their lists miss, IP-only blocks also match by
// name, and AI / 流媒体 move above 防止送中 (google holds Gemini and YouTube).
func TestQuickRuleLeaksMigration(t *testing.T) {
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := db.AutoMigrate(model.All()...); err != nil {
		t.Fatal(err)
	}
	pol := "rtp_x"
	mk := func(name string, prio int, m model.RouteMatch, a model.RouteAction) *model.RoutingRule {
		r := &model.RoutingRule{PolicyID: pol, Name: name, Priority: prio, Enabled: true, Match: model.J(m), Action: model.J(a)}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	warp := model.RouteAction{Type: "outbound", OutboundID: "out_warp"}
	cn := mk("屏蔽回国", 10, model.RouteMatch{GeoIP: []string{"cn"}}, model.RouteAction{Type: "block"})
	sz := mk("防止送中", 20, model.RouteMatch{GeoSite: []string{"google", "meta"}}, warp)
	ai := mk("AI 分流", 30, model.RouteMatch{GeoSite: slices.Clone(aiSites)}, model.RouteAction{Type: "node", NodeID: "nod_us"})
	tv := mk("流媒体分流", 40, model.RouteMatch{GeoSite: slices.Clone(streamingSites)}, model.RouteAction{Type: "node", NodeID: "nod_hk"})
	ip := mk("ip", 50, model.RouteMatch{GeoIP: []string{"telegram"}}, model.RouteAction{Type: "block"})
	if err := quickRuleLeaks(db); err != nil {
		t.Fatal(err)
	}
	get := func(r *model.RoutingRule) model.RoutingRule {
		var x model.RoutingRule
		if err := db.Take(&x, "id = ?", r.ID).Error; err != nil {
			t.Fatal(err)
		}
		return x
	}
	if g := get(cn).Match.V.GeoSite; !slices.Equal(g, []string{"cn"}) {
		t.Fatalf("屏蔽回国 by name: %v", g)
	}
	if g := get(ip).Match.V.GeoSite; len(g) != 0 {
		t.Fatalf("other IP rule changed: %v", g)
	}
	if s := get(ai).Match.V.DomainSuffix; !slices.Contains(s, "claude.site") {
		t.Fatalf("AI extras: %v", s)
	}
	if s := get(tv).Match.V.DomainSuffix; !slices.Contains(s, "atv-ps.amazon.com") || !slices.Contains(s, "ibytedtos.com") {
		t.Fatalf("streaming extras: %v", s)
	}
	var order []model.RoutingRule
	db.Where("policy_id = ?", pol).Order("priority").Find(&order)
	var names []string
	for _, r := range order {
		names = append(names, r.Name)
	}
	if want := []string{"屏蔽回国", "AI 分流", "流媒体分流", "防止送中", "ip"}; !slices.Equal(names, want) {
		t.Fatalf("order %v, want %v", names, want)
	}
	_ = sz
}
