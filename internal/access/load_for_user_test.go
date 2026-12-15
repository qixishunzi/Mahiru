package access

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func accessTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestLoadForUser(t *testing.T) {
	db := accessTestDB(t)
	now := time.Now().UTC()

	srv := model.Server{Name: "srv-1", Status: model.ServerOnline}
	db.Create(&srv)
	ibVless := model.Inbound{ServerID: srv.ID, Name: "vless", Tag: "in-vless", Protocol: "vless", Port: 443, Enabled: true}
	ibTrojan := model.Inbound{ServerID: srv.ID, Name: "trojan", Tag: "in-trojan", Protocol: "trojan", Port: 8443, Enabled: true}
	db.Create(&ibVless)
	db.Create(&ibTrojan)

	nDirect := model.Node{Name: "US-1", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ibVless.ID, Region: "US", Enabled: true}
	nTarget := model.Node{Name: "JP-Target", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ibTrojan.ID, Region: "JP", Enabled: true}
	db.Create(&nDirect)
	db.Create(&nTarget)
	nRelay := model.Node{Name: "CN-Relay", Type: model.NodeRelay, TargetNodeID: &nTarget.ID, Host: "198.51.100.1", Port: 30000, Region: "CN", Enabled: true}
	nStatic := model.Node{Name: "SG-Static", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ibVless.ID, Region: "SG", Enabled: true}
	db.Create(&nRelay)
	db.Create(&nStatic)

	grpStatic := model.NodeGroup{Name: "static-g", Kind: "static", Members: model.J([]string{nStatic.ID})}
	grpDynamic := model.NodeGroup{Name: "dyn-g", Kind: "dynamic", Filter: model.J(model.GroupFilter{Regions: []string{"US"}})}
	db.Create(&grpStatic)
	db.Create(&grpDynamic)

	uAlice := model.User{Username: "alice", Status: model.StatusActive}
	uBob := model.User{Username: "bob", Status: model.StatusActive}
	uDisabled := model.User{Username: "disabled", Status: model.StatusDisabled}
	uEmpty := model.User{Username: "empty", Status: model.StatusActive}
	uAdmin := model.User{Username: "admuser", Status: model.StatusActive, AdminID: model.Ptr("adm_1")}
	db.Create(&uAlice)
	db.Create(&uBob)
	db.Create(&uDisabled)
	db.Create(&uEmpty)
	db.Create(&uAdmin)

	nOwned := model.Node{Name: "Alice-Own", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ibVless.ID, OwnerUserID: &uAlice.ID, Enabled: true}
	db.Create(&nOwned)

	// Alice has relay (whose target is NOT directly in plan), static group, and her own node.
	db.Create(&model.UserEntitlement{
		UserID: uAlice.ID, PlanID: "pln_1", Status: model.EntActive, StartsAt: now.Add(-time.Hour), Unlimited: true,
		Snapshot: model.J(model.PlanSnapshot{Name: "P1", NodeIDs: []string{nRelay.ID}, NodeGroupIDs: []string{grpStatic.ID}}),
	})
	// Bob has a dynamic group matching Region=US (nDirect).
	db.Create(&model.UserEntitlement{
		UserID: uBob.ID, PlanID: "pln_2", Status: model.EntActive, StartsAt: now.Add(-time.Hour), TrafficLimit: 1000,
		Snapshot: model.J(model.PlanSnapshot{Name: "P2", NodeGroupIDs: []string{grpDynamic.ID}}),
	})
	// Disabled user has an active entitlement row but must get no nodes.
	db.Create(&model.UserEntitlement{
		UserID: uDisabled.ID, PlanID: "pln_1", Status: model.EntActive, StartsAt: now.Add(-time.Hour), Unlimited: true,
		Snapshot: model.J(model.PlanSnapshot{Name: "P1", NodeIDs: []string{nDirect.ID}}),
	})

	full, err := Load(db, now)
	if err != nil {
		t.Fatal(err)
	}

	for _, uid := range []string{uAlice.ID, uBob.ID, uDisabled.ID, uEmpty.ID, uAdmin.ID, "usr_missing"} {
		scoped, err := LoadForUser(db, uid, now)
		if err != nil {
			t.Fatalf("LoadForUser(%s): %v", uid, err)
		}
		if len(scoped.Users) > 1 {
			t.Fatalf("LoadForUser(%s) loaded %d users, want <= 1", uid, len(scoped.Users))
		}
		wantGrants := full.UserNodes(uid)
		gotGrants := scoped.UserNodes(uid)
		if len(gotGrants) != len(wantGrants) {
			t.Fatalf("user %s grants count got=%d want=%d (got=%v want=%v)", uid, len(gotGrants), len(wantGrants), gotGrants, wantGrants)
		}
		for nid, wg := range wantGrants {
			gg, ok := gotGrants[nid]
			if !ok {
				t.Fatalf("user %s missing node %s", uid, nid)
			}
			if gg.Unlimited != wg.Unlimited || gg.Remaining != wg.Remaining {
				t.Fatalf("user %s node %s grant mismatch: got=%+v want=%+v", uid, nid, gg, wg)
			}
			// Verify ResolveInbound and NodeProtocol match too (including relay -> target).
			if scoped.ResolveInbound(scoped.Nodes[nid]) != full.ResolveInbound(full.Nodes[nid]) {
				t.Fatalf("user %s node %s ResolveInbound mismatch", uid, nid)
			}
			if scoped.NodeProtocol(scoped.Nodes[nid]) != full.NodeProtocol(full.Nodes[nid]) {
				t.Fatalf("user %s node %s NodeProtocol mismatch: got=%q want=%q",
					uid, nid, scoped.NodeProtocol(scoped.Nodes[nid]), full.NodeProtocol(full.Nodes[nid]))
			}
		}
	}

	// Verify Alice's scoped snapshot did NOT load Bob's entitlements or unrelated nodes.
	aliceSnap, err := LoadForUser(db, uAlice.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(aliceSnap.Entitlements[uBob.ID]) != 0 {
		t.Fatal("alice snapshot should not include bob entitlements")
	}
	if aliceSnap.Nodes[nDirect.ID] != nil {
		t.Fatal("alice static snapshot should not load unrelated US-1 node")
	}
	if proto := aliceSnap.NodeProtocol(aliceSnap.Nodes[nRelay.ID]); proto != "trojan" {
		t.Fatalf("alice relay protocol got=%q, want trojan", proto)
	}
}
