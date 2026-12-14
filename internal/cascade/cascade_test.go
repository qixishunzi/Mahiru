package cascade_test

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"mahiru/internal/cascade"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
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
			_ = s.Close() // test teardown
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return db
}

func mk(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatal(err)
	}
}

func count(db *gorm.DB, v any, where string, args ...any) int64 {
	var n int64
	db.Model(v).Where(where, args...).Count(&n)
	return n
}

func ptr(s string) *string { return &s }

// a server with a direct node (and its inbound), plus a leftover inbound
func fixture(t *testing.T, db *gorm.DB, sid, suffix string) (model.Inbound, model.Node) {
	mk(t, db, &model.Server{Base: model.Base{ID: sid}, Name: "srv-" + suffix})
	ib := model.Inbound{Base: model.Base{ID: "inb_" + suffix}, ServerID: sid, Name: "ib-" + suffix, Tag: "in-" + suffix, Protocol: "vless", Port: 1000}
	mk(t, db, &ib)
	n := model.Node{Base: model.Base{ID: "nod_" + suffix}, Name: "node-" + suffix, Type: model.NodeDirect, InboundID: ptr(ib.ID), ServerID: ptr(sid)}
	mk(t, db, &n)
	return ib, n
}

func TestDeleteNodeUnlinksAndRemovesItsInbound(t *testing.T) {
	db := testDB(t)
	ib, n := fixture(t, db, "srv_a", "a")
	mk(t, db, &model.Plan{Base: model.Base{ID: "pln_1"}, Name: "p", NodeIDs: model.J([]string{n.ID, "nod_other"}),
		NodeLimits: model.J(map[string]model.NodeLimitOverride{n.ID: {}})})
	mk(t, db, &model.User{Base: model.Base{ID: "usr_1"}, Username: "u1", NodeLimits: model.J(map[string]model.NodeLimitOverride{n.ID: {}})})
	mk(t, db, &model.NodeGroup{Base: model.Base{ID: "ngr_1"}, Name: "g", Members: model.J([]string{n.ID})})
	mk(t, db, &model.RoutingPolicy{Base: model.Base{ID: "rpl_srv"}, Name: "srv", Scope: model.ScopeServer, ScopeID: ptr("srv_b")})
	mk(t, db, &model.RoutingRule{Base: model.Base{ID: "rrl_ai"}, PolicyID: "rpl_srv", Name: "ai via node", Action: model.J(model.RouteAction{Type: "node", NodeID: n.ID})})
	mk(t, db, &model.RoutingRule{Base: model.Base{ID: "rrl_keep"}, PolicyID: "rpl_srv", Name: "direct", Action: model.J(model.RouteAction{Type: "direct"})})
	mk(t, db, &model.RoutingPolicy{Base: model.Base{ID: "rpl_node"}, Name: "node", Scope: model.ScopeNode, ScopeID: ptr(n.ID)})

	if refs := cascade.NodeBlockers(db, n.ID, nil); len(refs) != 0 {
		t.Fatalf("a plan, group or route must not block: %+v", refs)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { _, err := cascade.DeleteNode(tx, &n); return err }); err != nil {
		t.Fatal(err)
	}
	var p model.Plan
	db.Where("id = ?", "pln_1").Take(&p)
	if len(p.NodeIDs.V) != 1 || p.NodeIDs.V[0] != "nod_other" || len(p.NodeLimits.V) != 0 {
		t.Fatalf("plan still names the node: %+v %+v", p.NodeIDs.V, p.NodeLimits.V)
	}
	var u model.User
	db.Where("id = ?", "usr_1").Take(&u)
	var g model.NodeGroup
	db.Where("id = ?", "ngr_1").Take(&g)
	if len(u.NodeLimits.V) != 0 || len(g.Members.V) != 0 {
		t.Fatalf("user limits %+v / group %+v still name the node", u.NodeLimits.V, g.Members.V)
	}
	if count(db, &model.RoutingRule{}, "id = ?", "rrl_ai") != 0 || count(db, &model.RoutingRule{}, "id = ?", "rrl_keep") != 1 {
		t.Fatal("only the rule through the node goes")
	}
	if count(db, &model.RoutingPolicy{}, "id = ?", "rpl_node") != 0 {
		t.Fatal("the node's own routing stays")
	}
	if count(db, &model.Inbound{}, "id = ?", ib.ID) != 0 || count(db, &model.Node{}, "id = ?", n.ID) != 0 {
		t.Fatal("node or its inbound left behind")
	}
}

func TestDeleteServer(t *testing.T) {
	db := testDB(t)
	_, landing := fixture(t, db, "srv_a", "a")
	// a leftover inbound without a node (what an older node delete left)
	mk(t, db, &model.Inbound{Base: model.Base{ID: "inb_left"}, ServerID: "srv_a", Name: "left", Tag: "in-left", Protocol: "vless", Port: 1001})
	mk(t, db, &model.RoutingPolicy{Base: model.Base{ID: "rpl_a"}, Name: "a", Scope: model.ScopeServer, ScopeID: ptr("srv_a")})
	// another server relays to the node
	_, entry := fixture(t, db, "srv_b", "b")
	relay := model.Node{Base: model.Base{ID: "nod_relay"}, Name: "relay", Type: model.NodeRelay, ServerID: ptr("srv_b"), TargetNodeID: ptr(landing.ID)}
	mk(t, db, &relay)
	// a landing link running on A (goes with A) and one on B landing on A (blocks)
	mk(t, db, &model.Outbound{Base: model.Base{ID: "out_own"}, Name: "A to B", Kind: model.OutboundLanding, ServerID: ptr("srv_a"),
		LandingServerID: ptr("srv_b"), LandingInboundID: ptr("inb_b")})
	mk(t, db, &model.RoutingRule{Base: model.Base{ID: "rrl_own"}, PolicyID: "rpl_x", Name: "via own", Action: model.J(model.RouteAction{Type: "outbound", OutboundID: "out_own"})})
	mk(t, db, &model.Outbound{Base: model.Base{ID: "out_in"}, Name: "B to A", Kind: model.OutboundLanding, ServerID: ptr("srv_b"),
		LandingServerID: ptr("srv_a"), LandingInboundID: ptr("inb_a")})

	refs := cascade.ServerBlockers(db, "srv_a")
	if len(refs) != 2 || refs[0].ID != relay.ID || refs[1].ID != "out_in" {
		t.Fatalf("blockers %+v, want the relay node and B's landing link", refs)
	}
	db.Delete(&relay)
	db.Delete(&model.Outbound{}, "id = ?", "out_in")
	if refs := cascade.ServerBlockers(db, "srv_a"); len(refs) != 0 {
		t.Fatalf("own nodes and inbounds must not block: %+v", refs)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { _, err := cascade.DeleteServerContents(tx, "srv_a"); return err }); err != nil {
		t.Fatal(err)
	}
	if n := count(db, &model.Node{}, "server_id = ?", "srv_a"); n != 0 {
		t.Fatalf("%d nodes left", n)
	}
	if n := count(db, &model.Inbound{}, "server_id = ?", "srv_a"); n != 0 {
		t.Fatalf("%d inbounds left", n)
	}
	if count(db, &model.RoutingPolicy{}, "id = ?", "rpl_a") != 0 {
		t.Fatal("server routing left")
	}
	if count(db, &model.Outbound{}, "id = ?", "out_own") != 0 || count(db, &model.RoutingRule{}, "id = ?", "rrl_own") != 0 {
		t.Fatal("the outbound running on the server, or routing through it, left")
	}
	if count(db, &model.Node{}, "id = ?", entry.ID) != 1 {
		t.Fatal("another server's node was deleted")
	}
}

func TestBlockersPropagateDBError(t *testing.T) {
	db := testDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	if _, err := cascade.NodeBlockersErr(db, "nod_1", nil); err == nil {
		t.Fatal("expected NodeBlockersErr to return error on closed DB")
	}
	if _, err := cascade.ServerBlockersErr(db, "srv_1"); err == nil {
		t.Fatal("expected ServerBlockersErr to return error on closed DB")
	}
}
