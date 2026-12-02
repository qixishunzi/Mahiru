package traffic

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/access"
)

// Live monitoring sums a batch per destination, largest first, with its users.
func TestLiveMonitor(t *testing.T) {
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	b := agentproto.TrafficBatch{PeriodStart: start, PeriodEnd: start.Add(10 * time.Second), Monitor: []agentproto.MonitorItem{
		{Identity: access.Identity("usr_a", "nod_1"), Host: "Example.com", Port: 443, Network: "tcp", Up: 10, Down: 100, Conns: 1},
		{Identity: access.Identity("usr_b", "nod_1"), Host: "example.com", Port: 443, Network: "tcp", Up: 5, Down: 50, Conns: 2},
		{Identity: access.Identity("usr_a", "nod_1"), Host: "big.example", Port: 443, Network: "udp", Up: 1000, Down: 1000, Conns: 1},
		{Identity: "garbage", Host: "skip.me", Port: 80, Up: 1, Down: 1},
	}}
	out := liveMonitor("srv_x", b)
	if out["server_id"] != "srv_x" || out["seconds"].(float64) != 10 {
		t.Fatalf("header = %v", out)
	}
	items := out["items"]
	b2, _ := jsonRound(items)
	want := `[{"host":"big.example","port":443,"network":"udp","protocol":"","up":1000,"down":1000,"conns":1,"users":["usr_a"]},` +
		`{"host":"example.com","port":443,"network":"tcp","protocol":"","up":15,"down":150,"conns":3,"users":["usr_a","usr_b"]}]`
	if b2 != want {
		t.Fatalf("items = %s", b2)
	}
}

func jsonRound(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
