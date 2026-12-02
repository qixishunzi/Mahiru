package database

import (
	"path/filepath"
	"testing"

	"mahiru/internal/model"
)

// REALITY nodes made before the guard existed get it on; a node switched
// off stays off and other nodes are untouched.
func TestRealityGuardMigration(t *testing.T) {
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
	off := false
	reality := func(g *bool) model.JSON[model.SecuritySpec] {
		return model.J(model.SecuritySpec{Type: "reality", Reality: &model.RealitySpec{Dest: "a.example:443", ServerNames: []string{"a.example"}, Guard: g}})
	}
	old := model.Inbound{Name: "old", Tag: "in-old", Protocol: "vless", Port: 1, Security: reality(nil)}
	offIb := model.Inbound{Name: "off", Tag: "in-off", Protocol: "vless", Port: 2, Security: reality(&off)}
	plain := model.Inbound{Name: "ss", Tag: "in-ss", Protocol: "shadowsocks", Port: 3, Security: model.J(model.SecuritySpec{Type: "none"})}
	for _, ib := range []*model.Inbound{&old, &offIb, &plain} {
		if err := db.Create(ib).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := realityGuardOn(db); err != nil {
		t.Fatal(err)
	}
	get := func(id string) model.SecuritySpec {
		var ib model.Inbound
		if err := db.Where("id = ?", id).Take(&ib).Error; err != nil {
			t.Fatal(err)
		}
		return ib.Security.V
	}
	if g := get(old.ID).Reality.Guard; g == nil || !*g {
		t.Fatalf("old REALITY node: guard %v, want on", g)
	}
	if g := get(offIb.ID).Reality.Guard; g == nil || *g {
		t.Fatalf("node switched off: guard %v, want off", g)
	}
	if s := get(plain.ID); s.Type != "none" || s.Reality != nil {
		t.Fatalf("other node changed: %+v", s)
	}
	if r := get(old.ID).Reality; r.Dest != "a.example:443" || len(r.ServerNames) != 1 {
		t.Fatalf("REALITY settings lost: %+v", r)
	}
}
