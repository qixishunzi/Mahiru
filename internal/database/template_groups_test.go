package database

import (
	"path/filepath"
	"testing"

	"mahiru/internal/model"
)

// The seeded service groups list the nodes afterwards; groups someone edited
// are left alone.
func TestServiceGroupsListNodes(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close() // Windows cannot remove an open file
		}
	})
	if err := db.AutoMigrate(model.All()...); err != nil {
		t.Fatal(err)
	}
	sel := "🚀 节点选择"
	tpl := model.SubscriptionTemplate{Name: "默认分流模板", Client: "any", Groups: model.J([]model.ProxyGroupSpec{
		{Name: "🎮 游戏服务", Type: "select", Proxies: []string{"DIRECT", sel}},
		{Name: "💬 即时通信", Type: "select", Proxies: []string{"DIRECT", sel}}, // edited: order changed
		{Name: "🛑 广告拦截", Type: "select", Proxies: []string{"REJECT", "DIRECT"}},
	})}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	if err := serviceGroupsListNodes(db); err != nil {
		t.Fatal(err)
	}
	var got model.SubscriptionTemplate
	db.First(&got, "id = ?", tpl.ID)
	g := got.Groups.V
	if !g[0].IncludeAll || g[1].IncludeAll || g[2].IncludeAll {
		t.Fatalf("include_all: 游戏服务 %v 即时通信 %v 广告拦截 %v", g[0].IncludeAll, g[1].IncludeAll, g[2].IncludeAll)
	}
}

func TestByteUnitsMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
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
	a := model.TrafficLedger{Note: "分配套餐 Basic（流量 100 GiB）"}
	b := model.TrafficLedger{Note: "手动重置 GiBberish"}
	db.Create(&a)
	db.Create(&b)
	if err := byteUnits(db); err != nil {
		t.Fatal(err)
	}
	db.First(&a, a.ID)
	db.First(&b, b.ID)
	if a.Note != "分配套餐 Basic（流量 100 GB）" || b.Note != "手动重置 GiBberish" {
		t.Fatalf("%q / %q", a.Note, b.Note)
	}
}

func TestTrafficRetain30(t *testing.T) {
	for _, tc := range []struct{ before, after float64 }{{7, 30}, {14, 14}} {
		dir := t.TempDir()
		db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(model.All()...); err != nil {
			t.Fatal(err)
		}
		db.Create(&model.SystemSetting{Key: "site", Value: model.JSON[any]{V: map[string]any{"name": "x", "traffic_retain_days": tc.before}}})
		if err := trafficRetain30(db); err != nil {
			t.Fatal(err)
		}
		var row model.SystemSetting
		db.Where(&model.SystemSetting{Key: "site"}).Take(&row)
		got, _ := row.Value.V.(map[string]any)["traffic_retain_days"].(float64)
		if got != tc.after {
			t.Fatalf("%v days became %v, want %v", tc.before, got, tc.after)
		}
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	}
}
