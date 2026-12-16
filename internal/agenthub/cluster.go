package agenthub

import (
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
)

// Cluster limits: a user's speed limit, devices and connections are totals
// across servers. Every agent reports the users with limits online on it
// (agentproto.UserUsage, every few seconds); the hub answers each agent with
// what the other servers use (agentproto.ClusterLimits): their devices and
// connections, which the agent counts against the limits, and this server's
// share of the user's speed, split max-min fairly by measured demand. An
// agent that stops hearing from the panel falls back to per-server limits.

const (
	// clusterFresh: a usage report older than this no longer counts.
	clusterFresh = 10 * time.Second
	// clusterTTL: the agent drops what it was sent after this.
	clusterTTL = 15 * time.Second
	// clusterResend: unchanged state is sent again this often.
	clusterResend = 5 * time.Second
	// minShareBps: the smallest share a server with the user online gets.
	minShareBps = 64_000
)

type usageReport struct {
	at       time.Time
	interval time.Duration
	users    map[string]agentproto.UserUse
}

type clusterState struct {
	mu      sync.Mutex
	reports map[string]usageReport         // server id -> its last report
	shares  map[string]map[string][2]int64 // server id -> user id -> the share last sent (up, down; 0 = full)
	sent    map[string]string              // server id -> the payload last sent
	sentAt  map[string]time.Time
}

func (h *Hub) clusterInit() *clusterState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cluster == nil {
		h.cluster = &clusterState{reports: map[string]usageReport{}, shares: map[string]map[string][2]int64{},
			sent: map[string]string{}, sentAt: map[string]time.Time{}}
	}
	return h.cluster
}

// onUsage takes an agent's report and sends every online agent its updated
// view of the others.
func (h *Hub) onUsage(serverID string, u agentproto.UserUsage) {
	c := h.clusterInit()
	now := time.Now()
	h.mu.Lock()
	online := make([]string, 0, len(h.sessions))
	for id := range h.sessions {
		online = append(online, id)
	}
	h.mu.Unlock()

	c.mu.Lock()
	iv := time.Duration(u.IntervalMs) * time.Millisecond
	if iv <= 0 || iv > clusterFresh {
		iv = 3 * time.Second
	}
	c.reports[serverID] = usageReport{at: now, interval: iv, users: u.Users}
	for id, r := range c.reports {
		if now.Sub(r.at) > clusterFresh {
			delete(c.reports, id)
		}
	}
	out := planCluster(c.reports, c.shares, online)
	type msg struct {
		server  string
		payload agentproto.ClusterLimits
	}
	var send []msg
	for _, sid := range online {
		p := out[sid]
		b, _ := json.Marshal(p.Users) // map keys are sorted: equal states compare equal
		// nothing to say and nothing said before: stay quiet
		if len(p.Users) == 0 && c.sent[sid] == "" {
			continue
		}
		if string(b) == c.sent[sid] && now.Sub(c.sentAt[sid]) < clusterResend {
			continue
		}
		if len(p.Users) == 0 {
			c.sent[sid] = ""
		} else {
			c.sent[sid] = string(b)
		}
		c.sentAt[sid] = now
		send = append(send, msg{sid, p})
		shares := map[string][2]int64{}
		for uid, cu := range p.Users {
			shares[uid] = [2]int64{cu.UpBps, cu.DownBps}
		}
		c.shares[sid] = shares
	}
	c.mu.Unlock()
	for _, m := range send {
		_ = h.Send(m.server, agentproto.TypeCluster, m.payload) // offline: it falls back on its own
	}
}

// planCluster computes what to send each online server from the fresh
// reports and the shares sent last time.
func planCluster(reports map[string]usageReport, prev map[string]map[string][2]int64, online []string) map[string]agentproto.ClusterLimits {
	type onServer struct {
		server   string
		use      agentproto.UserUse
		interval time.Duration
	}
	byUser := map[string][]onServer{}
	servers := make([]string, 0, len(reports))
	for sid := range reports {
		servers = append(servers, sid)
	}
	sort.Strings(servers)
	for _, sid := range servers {
		r := reports[sid]
		for uid, u := range r.users {
			byUser[uid] = append(byUser[uid], onServer{sid, u, r.interval})
		}
	}
	out := make(map[string]agentproto.ClusterLimits, len(online))
	for _, sid := range online {
		out[sid] = agentproto.ClusterLimits{TTLSec: int(clusterTTL / time.Second), Users: map[string]agentproto.ClusterUser{}}
	}
	for uid, list := range byUser {
		lim := list[0].use.Limit
		var up, down []demand
		for _, o := range list {
			// A server reporting only recently-seen grace IPs (no open connections
			// and no traffic in this interval) still contributes to RemoteIPs for
			// cross-server MaxIPs, but must not dilute active servers' speed shares.
			if o.use.Conns <= 0 && o.use.Up <= 0 && o.use.Down <= 0 {
				continue
			}
			sec := o.interval.Seconds()
			up = append(up, demand{o.server, float64(o.use.Up) * 8 / sec})
			down = append(down, demand{o.server, float64(o.use.Down) * 8 / sec})
		}
		upShare := speedShares(lim.UpBps, up, online, prev, uid, 0)
		downShare := speedShares(lim.DownBps, down, online, prev, uid, 1)
		for _, sid := range online {
			var cu agentproto.ClusterUser
			if lim.MaxIPs > 0 {
				seen := map[string]bool{}
				for _, o := range list {
					if o.server == sid {
						continue
					}
					for _, ip := range o.use.IPs {
						if !seen[ip] {
							seen[ip] = true
							cu.RemoteIPs = append(cu.RemoteIPs, ip)
						}
					}
				}
				slices.Sort(cu.RemoteIPs)
			}
			if lim.MaxConns > 0 {
				for _, o := range list {
					if o.server != sid {
						cu.RemoteConns += o.use.Conns
					}
				}
			}
			cu.UpBps, cu.DownBps = upShare[sid], downShare[sid]
			if len(cu.RemoteIPs) > 0 || cu.RemoteConns > 0 || cu.UpBps > 0 || cu.DownBps > 0 {
				out[sid].Users[uid] = cu
			}
		}
	}
	return out
}

// demand is one server's measured speed for a user (bits per second).
type demand struct {
	server string
	bps    float64
}

// speedShares splits one direction of a user's speed limit among the online
// servers (0 = the full limit): one server with the user online keeps the
// full limit; with several, servers that use less than their share keep what
// they use plus headroom and the rest is split equally among those that are
// at their share (max-min fair). A server without the user online gets an
// equal part, so a new connection there is not unlimited until the next round.
func speedShares(limit int64, list []demand, online []string, prev map[string]map[string][2]int64, uid string, dir int) map[string]int64 {
	out := map[string]int64{}
	if limit <= 0 || len(list) == 0 {
		return out
	}
	type srv struct {
		id     string
		rate   float64
		hungry bool
	}
	var active []srv
	here := map[string]bool{}
	for _, d := range list {
		sid, r := d.server, d.bps
		here[sid] = true
		share := float64(limit)
		if p := prev[sid][uid][dir]; p > 0 {
			share = float64(p)
		}
		active = append(active, srv{sid, r, r >= 0.85*share})
	}
	if len(active) == 1 {
		// alone: the full limit; elsewhere half of it until it shows up there
		for _, sid := range online {
			if !here[sid] {
				out[sid] = limit / 2
			}
		}
		return out
	}
	n := len(active)
	remaining := float64(limit)
	// water-fill: the modest users get what they use (+25%), the hungry split the rest
	sort.Slice(active, func(i, j int) bool {
		if active[i].hungry != active[j].hungry {
			return !active[i].hungry
		}
		return active[i].rate < active[j].rate
	})
	alloc := make([]float64, n)
	for i, s := range active {
		fair := remaining / float64(n-i)
		want := fair
		if !s.hungry {
			want = max(s.rate*1.25, minShareBps)
		}
		alloc[i] = min(want, fair)
		remaining -= alloc[i]
	}
	// what nobody needs goes to everyone equally
	if remaining > 0 {
		for i := range alloc {
			alloc[i] += remaining / float64(n)
		}
	}
	for i, s := range active {
		out[s.id] = max(int64(alloc[i]), minShareBps)
	}
	for _, sid := range online {
		if !here[sid] {
			out[sid] = max(limit/int64(n+1), minShareBps)
		}
	}
	return out
}
