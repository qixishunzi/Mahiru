package usercenter

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

var hidden = []string{"speed_up_bps", "speed_down_bps", "conn_limit", "device_limit", "node_limits",
	"node_ids", "node_group_ids", "ratio_num", "ratio_den", "remark", "overrides", "snapshot", "permissions"}

func assertHidden(t *testing.T, what string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range hidden {
		if strings.Contains(string(raw), `"`+k+`"`) {
			t.Errorf("%s shows %q: %s", what, k, raw)
		}
	}
}

func TestSelfViews(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close() // test teardown
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}

	u := model.User{Username: "alice", Status: "active", SpeedUpBps: 1e6, SpeedDownBps: 2e6, ConnLimit: 5, DeviceLimit: 2,
		Remark: "vip", RatioNum: 2, RatioDen: 1}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	assertHidden(t, "me", u.Self())

	dev, conn := 3, 9
	e := model.UserEntitlement{UserID: u.ID, PlanID: "pln_x", Status: model.EntActive, TrafficLimit: 100 << 30, UsedUp: 1, UsedDown: 2,
		StartsAt:  time.Now().Add(-time.Hour),
		Snapshot:  model.JSON[model.PlanSnapshot]{V: model.PlanSnapshot{Name: "月付", SpeedUpBps: 1e6, DeviceLimit: 2, ConnLimit: 4, NodeIDs: []string{"nod_a"}}},
		Overrides: model.JSON[model.EntitlementOverrides]{V: model.EntitlementOverrides{DeviceLimit: &dev, ConnLimit: &conn}},
		Remark:    "note"}
	if err := db.Create(&e).Error; err != nil {
		t.Fatal(err)
	}
	ents, err := selfEntitlements(db, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].PlanName != "月付" || ents[0].Remaining != 100<<30-3 || !ents[0].Usable {
		t.Fatalf("entitlement view: %+v", ents)
	}
	assertHidden(t, "entitlements", ents)
}
