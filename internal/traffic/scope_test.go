package traffic

import (
	"context"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
)

// A server reports only its own users, forward rules and outbounds: items
// naming another server's node, forward rule or outbound are dropped.
func TestIngestDropsForeignItems(t *testing.T) {
	f := setup(t, 1, 1, 10*GB) // f.node terminates on srv_a
	ctx := context.Background()

	// a relay node whose target is f.node is served by srv_a as well
	relay := model.Node{Name: "relay", Type: model.NodeDirect, Enabled: true, BillingPoint: true, TargetNodeID: &f.node.ID,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	f.db.Create(&relay)
	f.db.Model(&model.UserEntitlement{}).Where("id = ?", f.ent1.ID).
		Update("snapshot", model.J(model.PlanSnapshot{NodeIDs: []string{f.node.ID, relay.ID}, RatioNum: 1, RatioDen: 1}))

	rules := []model.ForwardRule{
		{Base: model.Base{ID: "fwd_mine"}, ServerID: "srv_a"},
		{Base: model.Base{ID: "fwd_other"}, ServerID: "srv_b", QuotaBytes: 100},
	}
	for i := range rules {
		if err := f.db.Create(&rules[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	srvB := "srv_b"
	outs := []model.Outbound{
		{Name: "mine", Tag: "out-mine", Kind: "direct", ServerID: nil},
		{Name: "other", Tag: "out-other", Kind: "direct", ServerID: &srvB},
	}
	for i := range outs {
		if err := f.db.Create(&outs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	// srv_b claims f.node's user traffic and srv_a's forward rule: nothing is booked
	evil := batch("srv_b", 1,
		ident(f, 1000, 1000),
		agentproto.TrafficItem{Kind: agentproto.ItemForward, ID: "fwd_mine", Up: 1000, Down: 1000},
	)
	evil.Monitor = []agentproto.MonitorItem{{Identity: "u." + f.user.ID + "." + f.node.ID, Host: "x.example", Port: 443, Up: 1, Down: 1}}
	if _, err := f.svc.Ingest(ctx, "srv_b", evil); err != nil {
		t.Fatal(err)
	}
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 0 {
		t.Fatalf("a foreign server billed the user: %d", e.Used())
	}
	var n int64
	f.db.Model(&model.TrafficLedger{}).Count(&n)
	if n != 0 {
		t.Fatalf("foreign identity left %d ledger rows", n)
	}
	f.db.Model(&model.TrafficMonitorRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("foreign identity left %d monitor records", n)
	}
	var r model.ForwardRule
	f.db.Where("id = ?", "fwd_mine").Take(&r)
	if r.UsedBytes != 0 {
		t.Fatalf("a foreign server charged srv_a's forward rule: %d", r.UsedBytes)
	}
	f.db.Model(&model.TrafficAggregate{}).Where("dim IN ?", []string{model.DimUser, model.DimNode, model.DimForwardRule}).Count(&n)
	if n != 0 {
		t.Fatalf("foreign items aggregated: %d rows", n)
	}

	// srv_a reports its own node, the relay targeting it, its own rule and outbounds;
	// srv_b's rule and srv_b's outbound are ignored
	own := batch("srv_a", 1,
		ident(f, 10, 20),
		agentproto.TrafficItem{Kind: agentproto.ItemIdentity, ID: "u." + f.user.ID + "." + relay.ID, Up: 1, Down: 2},
		agentproto.TrafficItem{Kind: agentproto.ItemForward, ID: "fwd_mine", Up: 5, Down: 5},
		agentproto.TrafficItem{Kind: agentproto.ItemForward, ID: "fwd_other", Up: 500, Down: 500},
		agentproto.TrafficItem{Kind: agentproto.ItemOutbound, ID: "out-mine", Up: 7, Down: 7},
		agentproto.TrafficItem{Kind: agentproto.ItemOutbound, ID: "out-other", Up: 9, Down: 9},
	)
	if _, err := f.svc.Ingest(ctx, "srv_a", own); err != nil {
		t.Fatal(err)
	}
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 33 {
		t.Fatalf("own traffic billed %d, want 33", e.Used())
	}
	r = model.ForwardRule{}
	f.db.Where("id = ?", "fwd_mine").Take(&r)
	if r.UsedBytes != 10 {
		t.Fatalf("own forward rule used %d, want 10", r.UsedBytes)
	}
	r = model.ForwardRule{}
	f.db.Where("id = ?", "fwd_other").Take(&r)
	if r.ID != "fwd_other" || r.UsedBytes != 0 {
		t.Fatalf("srv_b's forward rule charged by srv_a: %d", r.UsedBytes)
	}
	f.db.Model(&model.TrafficAggregate{}).Where("dim = ? AND dim_id = ?", model.DimOutbound, outs[0].ID).Count(&n)
	if n == 0 {
		t.Fatal("global outbound template not aggregated")
	}
	f.db.Model(&model.TrafficAggregate{}).Where("dim = ? AND dim_id = ?", model.DimOutbound, outs[1].ID).Count(&n)
	if n != 0 {
		t.Fatal("srv_b's outbound aggregated from srv_a's batch")
	}
}
