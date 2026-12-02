package forward

import (
	"encoding/json"
	"testing"

	"mahiru/internal/model"
)

// The per-edge live status is derived only from agent-reported target health.
func TestEdgeStatusFromTargetHealth(t *testing.T) {
	ch := &model.ForwardChain{Version: 3, DeployedVersion: 3, Graph: model.J(model.ChainGraph{
		Nodes: []model.ChainNode{{ID: "in", Kind: "entry"}, {ID: "mid", Kind: "relay"}, {ID: "out", Kind: "exit"}},
		Edges: []model.ChainEdge{{ID: "e1", From: "in", To: "mid"}, {ID: "e2", From: "mid", To: "out"}},
	})}
	ch.ID = "chn_1"
	entry := model.ForwardRule{EdgeKey: "chn_1:in:srv_a", Targets: model.J([]model.ForwardTarget{
		{Address: "198.51.100.1", Port: 21000, EdgeID: "e1"},
		{Address: "198.51.100.2", Port: 21000, EdgeID: "e1"},
	})}
	// deployed before targets carried edge ids: falls back to the only outgoing edge
	relay := model.ForwardRule{EdgeKey: "chn_1:mid:srv_b", Targets: model.J([]model.ForwardTarget{{Address: "203.0.113.9", Port: 443}})}

	es := newEdgeStatus(ch)
	es.declare(entry)
	es.declare(relay)
	var reported []any
	if err := json.Unmarshal([]byte(`[{"addr":"198.51.100.1:21000","healthy":true,"latency_ms":20},
		{"addr":"198.51.100.2:21000","healthy":false,"latency_ms":0},{"addr":"192.0.2.1:1","healthy":true}]`), &reported); err != nil {
		t.Fatal(err)
	}
	es.observe(entry, reported)

	got := map[string]map[string]any{}
	for _, row := range es.list() {
		got[row["edge_id"].(string)] = row
	}
	e1 := got["e1"]
	if e1["active"] != true || e1["latency_ms"] != 20 || e1["availability"] != 0.5 || e1["reported_targets"] != 2 {
		t.Fatalf("e1 = %v", e1)
	}
	if e1["loss_pct"] != nil {
		t.Fatal("loss is not measured and must not be reported")
	}
	e2 := got["e2"]
	if e2 == nil {
		t.Fatal("e2 must be listed through the single-outgoing-edge fallback")
	}
	if e2["active"] != false || e2["availability"] != nil || e2["latency_ms"] != nil {
		t.Fatalf("an edge without health reports must not look healthy: %v", e2)
	}

	// once the graph changed after deployment the fallback is not trusted
	ch.Version = 4
	es = newEdgeStatus(ch)
	es.declare(relay)
	if len(es.list()) != 0 {
		t.Fatal("targets without edge ids must not be attributed using a newer graph")
	}
}
