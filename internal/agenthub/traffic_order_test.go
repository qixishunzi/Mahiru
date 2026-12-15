package agenthub

import (
	"context"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/traffic"
)

// Bug #3a: TypeAck for a traffic batch MUST be enqueued on the agent's ordered
// stream BEFORE traffic.billed or access.changed triggers TypeAccess/TypeDesired,
// so the agent never double-counts the batch against a refreshed budget.
func TestTrafficAckEnqueuedBeforeAccessRefresh(t *testing.T) {
	h := helloHub(t)
	ts := &traffic.Service{DB: h.DB, Bus: h.Bus}
	h.H.Traffic = ts.Ingest
	h.H.TrafficCommit = ts.IngestCommit

	srv := model.Server{Name: "srv-order", Status: model.ServerOnline}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{ServerID: srv.ID, Name: "in1", Tag: "in-1", Protocol: "vless"}
	if err := h.DB.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	n := model.Node{
		Name: "n1", Type: model.NodeDirect, Enabled: true, BillingPoint: true, InboundID: &ib.ID,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1,
	}
	if err := h.DB.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "alice", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	if err := h.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	exp := time.Now().UTC().Add(24 * time.Hour)
	ent := model.UserEntitlement{
		UserID: u.ID, PlanID: "pln_1", TrafficLimit: 1000,
		StartsAt: time.Now().UTC().Add(-time.Hour), ExpiresAt: &exp, Status: model.EntActive,
		Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{n.ID}, RatioNum: 1, RatioDen: 1}),
	}
	if err := h.DB.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	// Synchronous subscribers simulate an immediate PushAccess / PushDesired on traffic.billed / access.changed.
	h.Bus.Handle("traffic.billed", func(events.Event) {
		h.PushAccess(srv.ID, &agentproto.Access{Version: 101})
	})
	h.Bus.Handle("access.changed", func(events.Event) {
		h.PushDesired(srv.ID, &agentproto.Bundle{ServerID: srv.ID, Revision: 2})
	})

	s := h.attach(srv.ID, "ws", nil)
	ident := "u." + u.ID + "." + n.ID

	// 1) Partial billing -> traffic.billed -> PushAccess MUST follow TypeAck.
	b1 := agentproto.TrafficBatch{
		BatchID:   srv.ID + ":boot:1",
		Seq:       1,
		PeriodEnd: time.Now().UTC(),
		Items:     []agentproto.TrafficItem{{Kind: agentproto.ItemIdentity, ID: ident, Up: 100, Down: 200}},
	}
	env1, err := agentproto.NewEnvelope(agentproto.TypeTraffic, "msg-1", b1)
	if err != nil {
		t.Fatal(err)
	}
	h.dispatch(context.Background(), s, env1)

	if len(s.out) != 2 {
		t.Fatalf("expected 2 queued envelopes (ack + access), got %d", len(s.out))
	}
	first := <-s.out
	second := <-s.out
	if first.Type != agentproto.TypeAck || second.Type != agentproto.TypeAccess {
		t.Fatalf("wrong wire order after traffic.billed: got [%s, %s], want [ack, access_update]", first.Type, second.Type)
	}
	var ack1 agentproto.Ack
	if err := first.Decode(&ack1); err != nil || ack1.Ref != b1.BatchID || ack1.Error != "" {
		t.Fatalf("unexpected ack1: %+v err=%v", ack1, err)
	}

	// 2) Exhaustion -> access.changed -> PushDesired MUST also follow TypeAck.
	b2 := agentproto.TrafficBatch{
		BatchID:   srv.ID + ":boot:2",
		Seq:       2,
		PeriodEnd: time.Now().UTC(),
		Items:     []agentproto.TrafficItem{{Kind: agentproto.ItemIdentity, ID: ident, Up: 0, Down: 900}},
	}
	env2, err := agentproto.NewEnvelope(agentproto.TypeTraffic, "msg-2", b2)
	if err != nil {
		t.Fatal(err)
	}
	h.dispatch(context.Background(), s, env2)

	if len(s.out) != 2 {
		t.Fatalf("expected 2 queued envelopes (ack + desired), got %d", len(s.out))
	}
	first2 := <-s.out
	second2 := <-s.out
	if first2.Type != agentproto.TypeAck || second2.Type != agentproto.TypeDesired {
		t.Fatalf("wrong wire order after access.changed: got [%s, %s], want [ack, desired_state]", first2.Type, second2.Type)
	}
}
