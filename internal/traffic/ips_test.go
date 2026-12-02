package traffic

import (
	"context"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
)

// Per-IP traffic is stored per hour, user, node and IP, added up across
// batches, kept once for a replayed batch, and only for this server's nodes.
func TestIngestStoresIPRecords(t *testing.T) {
	f := setup(t, 1, 1, 10*GB)
	ctx := context.Background()
	id := "u." + f.user.ID + "." + f.node.ID
	mk := func(seq int64, up, down int64) agentproto.TrafficBatch {
		b := batch("srv_a", seq, ident(f, up, down))
		b.IPs = []agentproto.IPItem{
			{Identity: id, IP: "198.51.100.7", Up: up, Down: down},
			{Identity: "u." + f.user.ID + ".node_elsewhere", IP: "198.51.100.8", Up: 5, Down: 5}, // not served here: dropped
		}
		return b
	}
	b1 := mk(1, 100, 1000)
	for i := 0; i < 2; i++ {
		if _, err := f.svc.Ingest(ctx, "srv_a", b1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.Ingest(ctx, "srv_a", mk(2, 50, 500)); err != nil {
		t.Fatal(err)
	}
	var recs []model.TrafficIPRecord
	f.db.Find(&recs)
	if len(recs) != 1 {
		t.Fatalf("want one record, got %+v", recs)
	}
	if r := recs[0]; r.UserID != f.user.ID || r.NodeID != f.node.ID || r.IP != "198.51.100.7" || r.Up != 150 || r.Down != 1500 {
		t.Fatalf("record: %+v", r)
	}
}
