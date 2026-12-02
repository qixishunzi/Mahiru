package agenthub

import (
	"sync"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/access"
)

// Live watching (概览 实时): while an administrator has the overview open the
// panel asks every connected agent to report every 3 seconds (LiveWatch). Those
// heartbeats carry the traffic counted but not in a traffic batch yet, kept
// here per server until the server's next batch is booked, so live totals
// move every few seconds while billing still runs on the batches alone.

const (
	liveWatchFor   = 15 * time.Second // what each request asks for
	liveWatchEvery = 5 * time.Second  // how often it is sent again per server
	pendingFresh   = 8 * time.Second  // older pending traffic is not shown (heartbeats come every 3 s)
)

type livePending struct {
	at    time.Time
	items map[string]agentproto.PendingTraffic // user identity -> bytes
}

type liveState struct {
	mu      sync.Mutex
	sent    map[string]time.Time // server id -> last LiveWatch
	pending map[string]livePending
}

func (h *Hub) live() *liveState {
	h.liveOnce.Do(func() {
		h.liveSt = &liveState{sent: map[string]time.Time{}, pending: map[string]livePending{}}
	})
	return h.liveSt
}

// Watch asks the connected agents to report every 3 seconds for a while (sent
// at most every few seconds per server; agents that do not know the message
// ignore it).
func (h *Hub) Watch() {
	now := time.Now()
	h.mu.Lock()
	sessions := make([]*session, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.Unlock()
	l := h.live()
	for _, s := range sessions {
		l.mu.Lock()
		due := now.Sub(l.sent[s.serverID]) >= liveWatchEvery
		if due {
			l.sent[s.serverID] = now
		}
		l.mu.Unlock()
		if due {
			h.reply(s, agentproto.TypeLiveWatch, "", agentproto.LiveWatch{Seconds: int(liveWatchFor / time.Second)})
		}
	}
}

// setPending keeps a heartbeat's pending traffic (nil clears it).
func (h *Hub) setPending(serverID string, items map[string]agentproto.PendingTraffic) {
	l := h.live()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(items) == 0 {
		delete(l.pending, serverID)
		return
	}
	l.pending[serverID] = livePending{at: time.Now(), items: items}
}

// Pending is the traffic the agents counted that is not booked yet: in all
// and per user (bytes, raw). Empty unless someone watches live.
func (h *Hub) Pending() (total agentproto.PendingTraffic, users map[string]agentproto.PendingTraffic) {
	users = map[string]agentproto.PendingTraffic{}
	l := h.live()
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, p := range l.pending {
		if now.Sub(p.at) > pendingFresh {
			continue
		}
		for ident, t := range p.items {
			uid, _, ok := access.ParseIdentity(ident)
			if !ok || t.Up < 0 || t.Down < 0 {
				continue
			}
			u := users[uid]
			u.Up += t.Up
			u.Down += t.Down
			users[uid] = u
			total.Up += t.Up
			total.Down += t.Down
		}
	}
	return total, users
}
