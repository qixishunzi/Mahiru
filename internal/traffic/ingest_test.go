package traffic

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/database"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

const GB = int64(1 << 30)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	return db
}

type fixture struct {
	db   *gorm.DB
	svc  *Service
	user model.User
	node model.Node
	ent1 model.UserEntitlement
	bus  *events.Bus
	ac   *atomic.Int64
}

func setup(t *testing.T, nodeRatioUp, nodeRatioDen uint64, limits ...int64) *fixture {
	db := testDB(t)
	bus := events.New()
	var ac atomic.Int64
	bus.Handle("access.changed", func(events.Event) { ac.Add(1) })
	f := &fixture{db: db, svc: &Service{DB: db, Bus: bus}, bus: bus, ac: &ac}
	f.user = model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	db.Create(&f.user)
	// the node terminates on srv_a: only srv_a may report its users' traffic
	ib := model.Inbound{ServerID: "srv_a", Name: "in1", Tag: "in-1", Protocol: "vless"}
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	f.node = model.Node{Name: "n1", Type: model.NodeDirect, Enabled: true, BillingPoint: true, InboundID: &ib.ID,
		RatioUpNum: nodeRatioUp, RatioUpDen: nodeRatioDen, RatioDownNum: 1, RatioDownDen: 1}
	db.Create(&f.node)
	exp := time.Now().UTC().Add(30 * 24 * time.Hour)
	for i, lim := range limits {
		e := model.UserEntitlement{UserID: f.user.ID, PlanID: "pln_" + string(rune('a'+i)), Priority: i, TrafficLimit: lim,
			Unlimited: lim < 0, StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp, Status: model.EntActive,
			Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{f.node.ID}, RatioNum: 1, RatioDen: 1})}
		db.Create(&e)
		if i == 0 {
			f.ent1 = e
		}
	}
	return f
}

func batch(server string, seq int64, items ...agentproto.TrafficItem) agentproto.TrafficBatch {
	return agentproto.TrafficBatch{BatchID: server + ":boot:" + string(rune('0'+seq)), Seq: seq, PeriodEnd: time.Now().UTC(), Items: items}
}

func ident(f *fixture, up, down int64) agentproto.TrafficItem {
	return agentproto.TrafficItem{Kind: agentproto.ItemIdentity, ID: "u." + f.user.ID + "." + f.node.ID, Up: up, Down: down}
}

func TestIngestIdempotentWithRatio(t *testing.T) {
	f := setup(t, 2, 1, 10*GB) // upload billed x2
	ctx := context.Background()
	b := batch("srv_a", 1, ident(f, 100, 1000))
	dup, err := f.svc.Ingest(ctx, "srv_a", b)
	if err != nil || dup {
		t.Fatalf("first ingest: dup=%v err=%v", dup, err)
	}
	dup, err = f.svc.Ingest(ctx, "srv_a", b)
	if err != nil || !dup {
		t.Fatalf("second ingest must be a duplicate: dup=%v err=%v", dup, err)
	}
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.UsedUp != 200 || e.UsedDown != 1000 {
		t.Fatalf("billed up=%d down=%d (want 200/1000)", e.UsedUp, e.UsedDown)
	}
	var agg model.TrafficAggregate
	f.db.Where("bucket = ? AND dim = ? AND dim_id = ?", "day", model.DimUser, f.user.ID).Take(&agg)
	if agg.Up != 100 || agg.Down != 1000 || agg.Billed != 1200 {
		t.Fatalf("aggregate %+v", agg)
	}
	if _, err := f.svc.Ingest(ctx, "srv_b", b); err != ErrForeignBatch {
		t.Fatalf("foreign batch must be rejected, got %v", err)
	}
}

// Scenario 9: traffic through a multi-hop chain is billed once, at the inbound
// where the user authenticates; hop forward rules only record transport traffic.
func TestMultiHopBilledOnce(t *testing.T) {
	f := setup(t, 1, 1, 10*GB)
	ctx := context.Background()
	for _, r := range []model.ForwardRule{{Base: model.Base{ID: "fwd_entry"}, ServerID: "srv_entry"}, {Base: model.Base{ID: "fwd_relay"}, ServerID: "srv_relay"}} {
		if err := f.db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.svc.Ingest(ctx, "srv_entry", batch("srv_entry", 1, agentproto.TrafficItem{Kind: agentproto.ItemForward, ID: "fwd_entry", Up: 5000, Down: 50000}))
	f.svc.Ingest(ctx, "srv_relay", batch("srv_relay", 1, agentproto.TrafficItem{Kind: agentproto.ItemForward, ID: "fwd_relay", Up: 5000, Down: 50000}))
	f.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(f, 5000, 50000))) // landing server
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 55000 {
		t.Fatalf("user must be billed exactly once: %d", e.Used())
	}
	var n int64
	f.db.Model(&model.TrafficLedger{}).Where("user_id = ?", f.user.ID).Count(&n)
	if n != 1 {
		t.Fatalf("expected one ledger row, got %d", n)
	}
	var hop model.TrafficAggregate
	f.db.Where("bucket = ? AND dim = ? AND dim_id = ?", "day", model.DimForwardRule, "fwd_relay").Take(&hop)
	if hop.Up+hop.Down != 55000 || hop.Billed != 0 {
		t.Fatalf("hop aggregate %+v", hop)
	}
}

func TestMultiEntitlementSplitAndExhaustion(t *testing.T) {
	f := setup(t, 1, 1, 1000, 500) // two plans: 1000 then 500 bytes
	ctx := context.Background()
	f.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(f, 400, 800))) // 1200: 1000 to first, 200 to second
	var ents []model.UserEntitlement
	f.db.Where("user_id = ?", f.user.ID).Order("priority").Find(&ents)
	if ents[0].Used() != 1000 || ents[0].Status != model.EntExhausted {
		t.Fatalf("first entitlement %+v", ents[0])
	}
	if ents[1].Used() != 200 || ents[1].Status != model.EntActive {
		t.Fatalf("second entitlement %+v", ents[1])
	}
	if f.ac.Load() == 0 {
		t.Fatal("exhaustion must publish access.changed so access is revoked on servers")
	}
	// overage beyond all limits lands on the last entitlement and exhausts it
	f.svc.Ingest(ctx, "srv_a", batch("srv_a", 2, ident(f, 0, 1000)))
	f.db.Where("user_id = ?", f.user.ID).Order("priority").Find(&ents)
	if ents[1].Used() != 1200 || ents[1].Status != model.EntExhausted {
		t.Fatalf("overage handling wrong: %+v", ents[1])
	}
	var total int64
	f.db.Model(&model.TrafficLedger{}).Where("user_id = ?", f.user.ID).Select("SUM(billed_up + billed_down)").Scan(&total)
	if total != 2200 {
		t.Fatalf("ledger total %d != 2200", total)
	}
}

func TestUnlimitedAndNonBillingNode(t *testing.T) {
	f := setup(t, 1, 1, -1)
	ctx := context.Background()
	f.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(f, 10, 10)))
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 20 || e.Status != model.EntActive {
		t.Fatalf("unlimited entitlement %+v", e)
	}
	f.db.Model(&model.Node{}).Where("id = ?", f.node.ID).Update("billing_point", false)
	f.svc.Ingest(ctx, "srv_a", batch("srv_a", 2, ident(f, 10, 10)))
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 20 {
		t.Fatalf("non billing node must not deduct: %d", e.Used())
	}
}

// The ledger keeps one usage row per hour: batches of the same hour add to
// it, a batch of the next hour starts a new one, totals stay exact.
func TestLedgerHourly(t *testing.T) {
	f := setup(t, 2, 1, 10*GB)
	ctx := context.Background()
	h := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	f.db.Model(&model.UserEntitlement{}).Where("id = ?", f.ent1.ID).Update("starts_at", h.Add(-time.Hour))
	at := func(seq int64, ts time.Time, up, down int64) {
		b := batch("srv_a", seq, ident(f, up, down))
		b.PeriodEnd = ts
		if _, err := f.svc.Ingest(ctx, "srv_a", b); err != nil {
			t.Fatal(err)
		}
	}
	at(1, h.Add(5*time.Minute), 100, 1000)
	at(2, h.Add(30*time.Minute), 10, 100)
	at(3, h.Add(59*time.Minute), 1, 10)
	at(4, h.Add(61*time.Minute), 7, 70)
	var rows []model.TrafficLedger
	f.db.Where("user_id = ? AND kind = ?", f.user.ID, model.LedgerUsage).Order("at").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("rows: %d (%+v)", len(rows), rows)
	}
	if !rows[0].At.Equal(h) || rows[0].RawUp != 111 || rows[0].RawDown != 1110 || rows[0].BilledUp != 222 || rows[0].BilledDown != 1110 ||
		rows[0].BatchID != "" {
		t.Fatalf("first hour: %+v", rows[0])
	}
	if !rows[1].At.Equal(h.Add(time.Hour)) || rows[1].RawUp != 7 || rows[1].BilledUp != 14 {
		t.Fatalf("second hour: %+v", rows[1])
	}
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.UsedUp != 236 || e.UsedDown != 1180 {
		t.Fatalf("entitlement used %d/%d", e.UsedUp, e.UsedDown)
	}
}

func TestDynamicProtocolFilteredNodeGroupBilled(t *testing.T) {
	f := setup(t, 1, 1, 10*GB) // f.node terminates on inbound with Protocol: "vless"
	ctx := context.Background()

	grp := model.NodeGroup{
		Name:   "vless-only",
		Kind:   "dynamic",
		Filter: model.J(model.GroupFilter{Protocols: []string{"vless"}}),
	}
	if err := f.db.Create(&grp).Error; err != nil {
		t.Fatal(err)
	}
	// Entitlement covers the node ONLY via the protocol-filtered dynamic NodeGroup (no static NodeIDs).
	if err := f.db.Model(&model.UserEntitlement{}).Where("id = ?", f.ent1.ID).
		Update("snapshot", model.J(model.PlanSnapshot{
			Name:         "vless-plan",
			TrafficBytes: 10 * GB,
			NodeGroupIDs: []string{grp.ID},
			RatioNum:     1,
			RatioDen:     1,
		})).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(f, 1024, 2048))); err != nil {
		t.Fatal(err)
	}
	var e model.UserEntitlement
	if err := f.db.Where("id = ?", f.ent1.ID).Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if e.UsedUp != 1024 || e.UsedDown != 2048 || e.Used() != 3072 {
		t.Fatalf("traffic on protocol-filtered dynamic NodeGroup was not billed: used=%d/%d", e.UsedUp, e.UsedDown)
	}
}

func TestIngestPublishesTrafficBilledAndAccessChanged(t *testing.T) {
	f := setup(t, 1, 1, 10*GB)
	ctx := context.Background()
	var billedEvents, changedEvents atomic.Int32
	f.svc.Bus.Handle("traffic.billed", func(events.Event) { billedEvents.Add(1) })
	f.svc.Bus.Handle("access.changed", func(events.Event) { changedEvents.Add(1) })

	// Partial consumption on a limited plan publishes traffic.billed (not access.changed).
	if _, err := f.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(f, 0, 2*GB))); err != nil {
		t.Fatal(err)
	}
	if billedEvents.Load() != 1 || changedEvents.Load() != 0 {
		t.Fatalf("after partial limited billing: billed=%d changed=%d, want 1/0", billedEvents.Load(), changedEvents.Load())
	}

	// Exhausting the plan publishes access.changed.
	if _, err := f.svc.Ingest(ctx, "srv_a", batch("srv_a", 2, ident(f, 0, 9*GB))); err != nil {
		t.Fatal(err)
	}
	if changedEvents.Load() != 1 {
		t.Fatalf("after exhaustion: changed=%d, want 1", changedEvents.Load())
	}

	// Unlimited plan consumption does not trigger traffic.billed.
	fu := setup(t, 1, 1, -1)
	var unlimBilled atomic.Int32
	fu.svc.Bus.Handle("traffic.billed", func(events.Event) { unlimBilled.Add(1) })
	if _, err := fu.svc.Ingest(ctx, "srv_a", batch("srv_a", 1, ident(fu, 0, 2*GB))); err != nil {
		t.Fatal(err)
	}
	if unlimBilled.Load() != 0 {
		t.Fatalf("unlimited plan triggered traffic.billed %d times", unlimBilled.Load())
	}
}
