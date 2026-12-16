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

func TestClusterGraceIPsDoNotSplitSpeed(t *testing.T) {
	lim := agentproto.UserLimit{MaxIPs: 2, UpBps: 10_000_000, DownBps: 10_000_000}

	// 1) Active server + server carrying only grace IPs (Conns=0, Up=0, Down=0):
	// RemoteIPs must propagate, while the active server keeps its full speed in both directions.
	reports := map[string]usageReport{
		"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"2.2.2.2"}, Conns: 1, Down: bps(9_000_000)}}),
		"srv_b": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"1.1.1.1"}, Conns: 0, Up: 0, Down: 0}}),
	}
	out := planCluster(reports, nil, []string{"srv_a", "srv_b", "srv_c"})
	a, b, c := out["srv_a"].Users["usr1"], out["srv_b"].Users["usr1"], out["srv_c"].Users["usr1"]
	if !slices.Equal(a.RemoteIPs, []string{"1.1.1.1"}) || a.RemoteConns != 0 {
		t.Fatalf("srv_a remote state = %+v, want RemoteIPs=[1.1.1.1] RemoteConns=0", a)
	}
	if a.UpBps != 0 || a.DownBps != 0 {
		t.Fatalf("grace-IP server must not cut active server's speed share: srv_a=%+v", a)
	}
	if !slices.Equal(b.RemoteIPs, []string{"2.2.2.2"}) || b.UpBps != 5_000_000 || b.DownBps != 5_000_000 {
		t.Fatalf("srv_b = %+v, want RemoteIPs=[2.2.2.2] and precautionary half speed", b)
	}
	if !slices.Equal(c.RemoteIPs, []string{"1.1.1.1", "2.2.2.2"}) || c.UpBps != 5_000_000 || c.DownBps != 5_000_000 {
		t.Fatalf("srv_c = %+v, want both RemoteIPs and precautionary half speed", c)
	}

	// 2) Active server with an open idle connection (Conns=1, Up=0, Down=0) + grace-IP server:
	// the active server must still keep full speed (not be split 50/50 with the grace-IP server).
	idleReports := map[string]usageReport{
		"srv_a": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"2.2.2.2"}, Conns: 1}}),
		"srv_b": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"1.1.1.1"}, Conns: 0}}),
	}
	out2 := planCluster(idleReports, nil, []string{"srv_a", "srv_b"})
	a2 := out2["srv_a"].Users["usr1"]
	if !slices.Equal(a2.RemoteIPs, []string{"1.1.1.1"}) || a2.UpBps != 0 || a2.DownBps != 0 {
		t.Fatalf("idle active server must keep full speed alongside grace-IP server: %+v", a2)
	}

	// 3) Only grace-IP server reporting (no active traffic anywhere):
	// RemoteIPs propagates to other servers without emitting phantom speed caps.
	graceOnly := map[string]usageReport{
		"srv_b": report(map[string]agentproto.UserUse{"usr1": {Limit: lim, IPs: []string{"1.1.1.1"}, Conns: 0}}),
	}
	out3 := planCluster(graceOnly, nil, []string{"srv_a", "srv_b"})
	a3 := out3["srv_a"].Users["usr1"]
	if !slices.Equal(a3.RemoteIPs, []string{"1.1.1.1"}) || a3.UpBps != 0 || a3.DownBps != 0 {
		t.Fatalf("grace-only propagation to srv_a = %+v, want RemoteIPs=[1.1.1.1] with full speed", a3)
	}
	if _, ok := out3["srv_b"].Users["usr1"]; ok {
		t.Fatalf("grace-only server should not receive self entry: %+v", out3["srv_b"].Users["usr1"])
	}
}
