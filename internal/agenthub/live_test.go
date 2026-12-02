package agenthub

import (
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
)

func TestLiveWatchAndPending(t *testing.T) {
	h := helloHub(t)
	s := h.attach("srv_a", "ws", nil)

	h.Watch()
	h.Watch() // within liveWatchEvery: not sent again
	if n := len(s.out); n != 1 {
		t.Fatalf("live_watch sent %d times, want 1", n)
	}
	if env := <-s.out; env.Type != agentproto.TypeLiveWatch {
		t.Fatalf("sent %q", env.Type)
	}

	h.setPending("srv_a", map[string]agentproto.PendingTraffic{
		"u.usr_1.nod_1": {Up: 10, Down: 100},
		"u.usr_1.nod_2": {Up: 1, Down: 2},
		"u.usr_2.nod_1": {Up: 5, Down: 50},
		"bogus":         {Up: 9, Down: 9},
	})
	h.setPending("srv_b", map[string]agentproto.PendingTraffic{"u.usr_2.nod_3": {Up: 1, Down: 1}})
	total, users := h.Pending()
	if total.Up != 17 || total.Down != 153 {
		t.Fatalf("total %+v", total)
	}
	if u := users["usr_1"]; u.Up != 11 || u.Down != 102 {
		t.Fatalf("usr_1 %+v", u)
	}
	if u := users["usr_2"]; u.Up != 6 || u.Down != 51 {
		t.Fatalf("usr_2 %+v", u)
	}

	// a booked batch (or a heartbeat without pending traffic) clears the server
	h.setPending("srv_a", nil)
	if total, _ := h.Pending(); total.Up != 1 || total.Down != 1 {
		t.Fatalf("after clearing: %+v", total)
	}
	// stale pending traffic is not shown
	h.live().mu.Lock()
	p := h.live().pending["srv_b"]
	p.at = time.Now().Add(-pendingFresh - time.Second)
	h.live().pending["srv_b"] = p
	h.live().mu.Unlock()
	if total, _ := h.Pending(); total.Up != 0 || total.Down != 0 {
		t.Fatalf("stale: %+v", total)
	}
}
