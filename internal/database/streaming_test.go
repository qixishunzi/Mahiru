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
