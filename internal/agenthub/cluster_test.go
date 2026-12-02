package agenthub

import (
	"slices"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
)

func report(users map[string]agentproto.UserUse) usageReport {
	return usageReport{at: time.Now(), interval: time.Second, users: users}
}

// bytes per second for a speed in bits per second
func bps(v int64) int64 { return v / 8 }

func TestClusterDevicesAndConnsAcrossServers(t *testing.T) {
	lim := agentproto.UserLimit{MaxIPs: 2, MaxConns: 5}
	reports := map[string]usageReport{
		"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"198.51.100.1"}, Conns: 2}}),
		"srv_b": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"198.51.100.1", "198.51.100.2"}, Conns: 1}}),
	}
	out := planCluster(reports, nil, []string{"srv_a", "srv_b", "srv_c"})
	a, b, c := out["srv_a"].Users["usr1"], out["srv_b"].Users["usr1"], out["srv_c"].Users["usr1"]
	if !slices.Equal(a.RemoteIPs, []string{"198.51.100.1", "198.51.100.2"}) || a.RemoteConns != 1 {
		t.Fatalf("srv_a sees %+v", a)
	}
	if !slices.Equal(b.RemoteIPs, []string{"198.51.100.1"}) || b.RemoteConns != 2 {
		t.Fatalf("srv_b sees %+v", b)
	}
	// a server the user is not on yet sees every device (each IP once)
	if !slices.Equal(c.RemoteIPs, []string{"198.51.100.1", "198.51.100.2"}) || c.RemoteConns != 3 {
		t.Fatalf("srv_c sees %+v", c)
	}
	if out["srv_a"].TTLSec != int(clusterTTL/time.Second) {
		t.Fatalf("ttl %d", out["srv_a"].TTLSec)
	}
}

func TestClusterSpeedOneServer(t *testing.T) {
	lim := agentproto.UserLimit{DownBps: 10_000_000}
	reports := map[string]usageReport{
		"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, Down: bps(9_000_000), Conns: 1}}),
	}
	out := planCluster(reports, nil, []string{"srv_a", "srv_b"})
	if _, ok := out["srv_a"].Users["usr1"]; ok {
		t.Fatalf("alone on srv_a the user keeps the full limit: %+v", out["srv_a"].Users)
	}
	if got := out["srv_b"].Users["usr1"].DownBps; got != 5_000_000 {
		t.Fatalf("a server the user is not on gets half: %d", got)
	}
}

func TestClusterSpeedSplitsByDemandAndConverges(t *testing.T) {
	lim := agentproto.UserLimit{DownBps: 10_000_000}
	online := []string{"srv_a", "srv_b"}
	use := func(a, b int64) map[string]usageReport {
		return map[string]usageReport{
			"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, Down: bps(a), Conns: 1}}),
			"srv_b": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, Down: bps(b), Conns: 1}}),
		}
	}
	shares := func(out map[string]agentproto.ClusterLimits) (int64, int64) {
		return out["srv_a"].Users["usr1"].DownBps, out["srv_b"].Users["usr1"].DownBps
	}
	prevOf := func(out map[string]agentproto.ClusterLimits) map[string]map[string][2]int64 {
		p := map[string]map[string][2]int64{}
		for sid, cl := range out {
			p[sid] = map[string][2]int64{}
			for uid, cu := range cl.Users {
				p[sid][uid] = [2]int64{cu.UpBps, cu.DownBps}
			}
		}
		return p
	}
	// srv_a downloads at full speed, srv_b only a little
	out := planCluster(use(9_000_000, 1_000_000), nil, online)
	a, b := shares(out)
	if b != 1_250_000 || a != 8_750_000 {
		t.Fatalf("uneven demand: a=%d b=%d", a, b)
	}
	// now srv_b wants more too: it sits at its share, so both are at their
	// shares and split equally
	out = planCluster(use(8_750_000, 1_250_000), prevOf(out), online)
	a, b = shares(out)
	if a != 5_000_000 || b != 5_000_000 {
		t.Fatalf("both at their share: a=%d b=%d", a, b)
	}
	if a+b > lim.DownBps {
		t.Fatalf("shares exceed the limit: %d", a+b)
	}
	// srv_b goes quiet again: srv_a gets the room back
	out = planCluster(use(5_000_000, 100_000), prevOf(out), online)
	a, b = shares(out)
	if b != 125_000 || a != 9_875_000 {
		t.Fatalf("after srv_b slowed down: a=%d b=%d", a, b)
	}
	// nobody near their share: each keeps what it uses plus headroom, and
	// the rest is handed out equally
	out = planCluster(use(1_000_000, 100_000), prevOf(out), online)
	a, b = shares(out)
	if a+b != lim.DownBps || a != 1_250_000+4_312_500 || b != 125_000+4_312_500 {
		t.Fatalf("headroom: a=%d b=%d", a, b)
	}
}

func TestClusterSkipsUsersWithoutLimits(t *testing.T) {
	reports := map[string]usageReport{
		"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: agentproto.UserLimit{MaxIPs: 3}, IPs: []string{"198.51.100.1"}, Conns: 1}}),
	}
	out := planCluster(reports, nil, []string{"srv_a"})
	if len(out["srv_a"].Users) != 0 {
		t.Fatalf("nothing on other servers: %+v", out["srv_a"].Users)
	}
}
