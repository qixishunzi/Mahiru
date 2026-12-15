package tests

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mahiru/internal/model"
)

// streamVia starts a download through the lab client and counts the bytes as
// they arrive; done closes when the transfer ends (finished or cut).
func streamVia(l *lab, n int) (got *atomic.Int64, done chan error) {
	got, done = &atomic.Int64{}, make(chan error, 1)
	pu, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(l.clientPort))
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 120 * time.Second}
	go func() {
		resp, err := c.Get(l.origin.URL + "/?n=" + strconv.Itoa(n))
		if err != nil {
			done <- err
			return
		}
		defer resp.Body.Close()
		buf := make([]byte, 32<<10)
		for {
			k, err := resp.Body.Read(buf)
			got.Add(int64(k))
			if err != nil {
				if err == io.EOF {
					err = nil
				}
				done <- err
				return
			}
		}
	}()
	return got, done
}

// A download already running is cut when the user's traffic runs out: the
// user has 3 MB left and downloads 40 MB at 16 Mbit/s (about 20 s).
func TestRunningDownloadCutWhenTrafficRunsOut(t *testing.T) {
	const quota = 3 << 20
	l := newLab(t, quota)
	db := l.p.app.DB
	if err := db.Model(&model.User{}).Where("id = ?", l.user.ID).Update("speed_down_bps", 16_000_000).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	time.Sleep(2 * time.Second) // the limit reaches the agent

	start := time.Now()
	got, done := streamVia(l, 40<<20)
	var crossed time.Time
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			total := got.Load()
			after := time.Duration(0)
			if !crossed.IsZero() {
				after = time.Since(crossed)
			}
			t.Logf("download ended after %v: %d bytes (quota %d), %v after the quota was used up, err=%v",
				time.Since(start).Round(time.Millisecond), total, quota, after.Round(time.Millisecond), err)
			if total >= 40<<20 {
				t.Fatal("the download was not cut: the user got everything")
			}
			// cut within 1 MB of the quota (the stream may hold a little in buffers)
			if over := total - quota; over > 1<<20 {
				t.Fatalf("cut %d bytes over the quota: not immediate", over)
			}
			return
		case <-tick.C:
			if crossed.IsZero() && got.Load() >= quota {
				crossed = time.Now()
			}
			if time.Since(start) > 90*time.Second {
				t.Fatalf("still running after 90 s with %d bytes", got.Load())
			}
		}
	}
}

// The connection limit refuses connections over it while others are open.
func TestConnectionLimit(t *testing.T) {
	l := newLab(t, 1<<30)
	db := l.p.app.DB
	// slow downloads keep the connections open
	if err := db.Model(&model.User{}).Where("id = ?", l.user.ID).
		Updates(map[string]any{"conn_limit": 2, "speed_down_bps": 2_000_000}).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	waitFor(t, "connection limit on the agent", 30*time.Second, func() bool {
		var wg sync.WaitGroup
		results := make([]error, 3)
		gots := make([]*atomic.Int64, 3)
		for i := range 3 {
			g, done := streamVia(l, 2<<20) // 2 MB at 2 Mbit/s: about 8 s each
			gots[i] = g
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = <-done
			}()
			time.Sleep(300 * time.Millisecond) // open one after another
		}
		wg.Wait()
		ok, failed := 0, 0
		for i, err := range results {
			if err == nil && gots[i].Load() == 2<<20 {
				ok++
			} else {
				failed++
			}
		}
		t.Logf("3 parallel downloads with a limit of 2: %d complete, %d refused", ok, failed)
		return ok == 2 && failed == 1
	})
	// one at a time works again once the others are closed
	if got, _, err := l.fetch(100_000); err != nil || got != 100_000 {
		t.Fatalf("a single connection after the others closed: %d %v", got, err)
	}
}

// A plan's per-node speed limit (节点限速) slows the user down on that node.
func TestPerNodeSpeedLimit(t *testing.T) {
	l := newLab(t, 1<<30)
	db := l.p.app.DB
	_, free, err := l.fetch(3_000_000)
	if err != nil {
		t.Fatal(err)
	}
	speed := int64(4_000_000) // 4 Mbit/s on this node only
	snap := l.ent.Snapshot.V
	snap.NodeLimits = map[string]model.NodeLimitOverride{l.node.ID: {SpeedBps: &speed}}
	if err := db.Model(&model.UserEntitlement{}).Where("id = ?", l.ent.ID).Update("snapshot", model.J(snap)).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	var el time.Duration
	waitFor(t, "per-node limit enforced", 30*time.Second, func() bool {
		got, e, err := l.fetch(1_500_000)
		el = e
		return err == nil && got == 1_500_000 && e > 2*time.Second
	})
	t.Logf("3 MB without a limit: %v; 1.5 MB at 4 Mbit/s on this node: %v", free.Round(time.Millisecond), el.Round(time.Millisecond))
}

// cutLatency starts a long, slow download, runs action once a little has
// arrived, and returns how long the download kept going after it.
func cutLatency(t *testing.T, l *lab, action func()) time.Duration {
	t.Helper()
	got, done := streamVia(l, 200<<20)
	waitFor(t, "download running", 10*time.Second, func() bool { return got.Load() > 256<<10 })
	start := time.Now()
	action()
	select {
	case err := <-done:
		d := time.Since(start)
		t.Logf("download stopped %v after the change (%d bytes, err=%v)", d.Round(time.Millisecond), got.Load(), err)
		return d
	case <-time.After(60 * time.Second):
		t.Fatalf("the download was still running 60 s after the change (%d bytes)", got.Load())
	}
	return 0
}

func slowUser(t *testing.T, l *lab) {
	t.Helper()
	if err := l.p.app.DB.Model(&model.User{}).Where("id = ?", l.user.ID).Update("speed_down_bps", 8_000_000).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	time.Sleep(2 * time.Second)
}

// Banning or disabling a user ends their running connections.
func TestBanCutsRunningDownload(t *testing.T) {
	l := newLab(t, 1<<30)
	slowUser(t, l)
	d := cutLatency(t, l, func() {
		if err := l.p.app.DB.Model(&model.User{}).Where("id = ?", l.user.ID).Update("status", model.StatusBanned).Error; err != nil {
			t.Fatal(err)
		}
		l.p.app.Bus.Publish("access.changed", map[string]any{"reason": "test ban"})
	})
	if d > 5*time.Second {
		t.Fatalf("cut %v after the ban: not immediate", d)
	}
	if got, _, err := l.fetch(10_000); err == nil && got == 10_000 {
		t.Fatal("a banned user must not connect again")
	}
}

// An expired plan ends running connections.
func TestExpiryCutsRunningDownload(t *testing.T) {
	l := newLab(t, 1<<30)
	slowUser(t, l)
	d := cutLatency(t, l, func() {
		past := time.Now().UTC().Add(2 * time.Second) // expires 2 s from now, without telling the panel anything else
		if err := l.p.app.DB.Model(&model.UserEntitlement{}).Where("id = ?", l.ent.ID).Update("expires_at", past).Error; err != nil {
			t.Fatal(err)
		}
		l.apply()
	})
	if d > 4*time.Second {
		t.Fatalf("cut %v after the change (expiry 2 s after it): not immediate", d)
	}
}

// The device limit refuses a second device (another source address).
func TestDeviceLimit(t *testing.T) {
	l := newLab(t, 1<<30)
	if err := l.p.app.DB.Model(&model.User{}).Where("id = ?", l.user.ID).Update("device_limit", 1).Error; err != nil {
		t.Fatal(err)
	}
	l.apply()
	// each try comes from a new address: a device that connected before the
	// limit arrived keeps its slot (DeviceGrace), like a phone reconnecting
	try := 0
	waitFor(t, "device limit on the agent", 30*time.Second, func() bool {
		try++
		other := l.client(t, "127.0.0."+strconv.Itoa(1+try))
		// device 1 is connected (a running download keeps it busy)
		got, done := streamVia(l, 8<<20)
		defer func() { <-done }()
		for got.Load() == 0 {
			time.Sleep(20 * time.Millisecond)
		}
		n, _, err := fetchVia(other, l.origin.URL, 10_000)
		t.Logf("another device (127.0.0.%d) while the first is connected: %d bytes, err=%v", 1+try, n, err)
		return err != nil || n != 10_000
	})
	// the first device still works
	if got, _, err := l.fetch(10_000); err != nil || got != 10_000 {
		t.Fatalf("the first device: %d %v", got, err)
	}
}

// A regular user downloading well past OfflineBudgetBytes while the agent is
// online must never be cut off or timed out while plan quota remains.
func TestLargeDownloadPastOfflineBudget(t *testing.T) {
	l := newLab(t, 50<<20) // 50 MiB plan quota
	site := l.p.app.Settings.Site()
	site.OfflineBudgetBytes = 256 << 10 // 256 KiB offline budget cap
	if err := l.p.app.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	l.p.app.Desired.InvalidateAll()
	l.apply()

	// Download 2 MiB (8x OfflineBudgetBytes) continuously — must succeed cleanly.
	const chunk = 2 << 20
	if got, _, err := l.fetch(chunk); err != nil || got != chunk {
		t.Fatalf("first download (%d bytes) failed past OfflineBudgetBytes=%d: got=%d err=%v", chunk, site.OfflineBudgetBytes, got, err)
	}
	// A second 2 MiB download immediately after must also succeed without waiting for any 10m timer.
	if got, _, err := l.fetch(chunk); err != nil || got != chunk {
		t.Fatalf("second download (%d bytes) failed: got=%d err=%v", chunk, got, err)
	}
}
