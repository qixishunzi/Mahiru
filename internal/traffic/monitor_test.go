package traffic

import (
	"context"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
)

// Monitoring items are stored per hour and destination, added up across
// batches, kept once for a replayed batch and never billed.
func TestIngestStoresMonitorRecords(t *testing.T) {
	f := setup(t, 1, 1, 10*GB)
	ctx := context.Background()
	id := "u." + f.user.ID + "." + f.node.ID
	mk := func(seq int64, up, down int64) agentproto.TrafficBatch {
		b := batch("srv_a", seq, ident(f, up, down))
		b.Monitor = []agentproto.MonitorItem{
			{Identity: id, Host: "WWW.Example.com", Port: 443, Network: "tcp", Protocol: "tls", Up: up, Down: down, Conns: 1},
			{Identity: "l.link1", Host: "internal.example", Port: 1, Network: "tcp", Up: 1, Down: 1, Conns: 1}, // not a user: dropped
		}
		return b
	}
	b1 := mk(1, 100, 1000)
	for i := 0; i < 2; i++ { // the replay is a duplicate
		if _, err := f.svc.Ingest(ctx, "srv_a", b1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.Ingest(ctx, "srv_a", mk(2, 50, 500)); err != nil {
		t.Fatal(err)
	}
	var recs []model.TrafficMonitorRecord
	f.db.Find(&recs)
	if len(recs) != 1 {
		t.Fatalf("want one record, got %+v", recs)
	}
	r := recs[0]
	if r.UserID != f.user.ID || r.NodeID != f.node.ID || r.ServerID != "srv_a" || r.Host != "www.example.com" || r.Port != 443 ||
		r.Protocol != "tls" || r.Up != 150 || r.Down != 1500 || r.Conns != 2 {
		t.Fatalf("record: %+v", r)
	}
	var e model.UserEntitlement
	f.db.Where("id = ?", f.ent1.ID).Take(&e)
	if e.Used() != 1650 {
		t.Fatalf("billing must come from counters only: %d", e.Used())
	}
}
