package desired

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func TestXrayManageSettings(t *testing.T) {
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
	caps := model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}}
	srv := model.Server{Name: "s", PublicIPv4: "198.51.100.7", Capabilities: model.J(caps)}
	db.Create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "xray", Kind: "xray", Enabled: true, Metrics: true, GRPC: true,
		Overrides: model.J(map[string]any{"log": map[string]any{"loglevel": "debug"}})}
	db.Create(&ci)
	b := New(db, settings.New(db))
	build := func() (map[string]any, bool) {
		t.Helper()
		bundle, _, err := b.Build(context.Background(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.Unmarshal(bundle.Cores[0].Config, &m)
		return m, bundle.Cores[0].DNSAuto
	}
	var stored model.CoreInstance
	db.Take(&stored, "id = ?", ci.ID)
	if stored.DNSMode != "auto" {
		t.Fatalf("dns mode defaults to auto, got %q", stored.DNSMode)
	}
	// an agent before 0.1.1: no services, no DNS auto; the custom config still applies
	m, auto := build()
	if m["metrics"] != nil || m["api"] != nil || auto {
		t.Fatalf("old agent: %v %v %v", m["metrics"], m["api"], auto)
	}
	if m["log"].(map[string]any)["loglevel"] != "debug" {
		t.Fatal("custom config must apply")
	}
	caps.XrayManage = true
	db.Model(&srv).Update("capabilities", model.J(caps))
	m, auto = build()
	if m["metrics"].(map[string]any)["listen"] != "127.0.0.1:11111" || m["api"].(map[string]any)["listen"] != "127.0.0.1:10085" || !auto {
		t.Fatalf("managed: %v %v %v", m["metrics"], m["api"], auto)
	}
	db.Model(&model.CoreInstance{}).Where("id = ?", ci.ID).Update("dns_mode", "system")
	if _, auto = build(); auto {
		t.Fatal("system mode")
	}
	db.Model(&model.CoreInstance{}).Where("id = ?", ci.ID).Update("dns_mode", "auto")
	db.Create(&model.DNSPolicy{Name: "d", Scope: "server", ScopeID: &srv.ID, Enabled: true,
		Servers: model.J([]model.DNSServerSpec{{Tag: "cf", Address: "https://1.1.1.1/dns-query"}}), Final: "cf"})
	if m, auto = build(); auto || m["dns"] == nil {
		t.Fatal("a DNS policy wins over auto mode")
	}
}
