// Package tests contains cross-component integration tests: a real panel and
// a real agent talking over WebSocket on loopback.
package tests

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agent"
	"mahiru/internal/config"
	"mahiru/internal/model"
	"mahiru/internal/panel"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type runningPanel struct {
	app    *panel.App
	cancel context.CancelFunc
	done   chan struct{}
}

func startPanel(t *testing.T, dataDir string, port int) *runningPanel {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.Listen = "127.0.0.1:" + strconv.Itoa(port)
	cfg.Database.DSN = filepath.Join(dataDir, "mahiru.db")
	cfg.Agent.BinaryDir = filepath.Join(dataDir, "bin")
	cfg.Agent.OfflineAfter = 10 * time.Second
	app, err := panel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	site := app.Settings.Site()
	site.PublicURL = "http://" + cfg.Listen
	app.Settings.SetSite(site)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { app.Run(ctx); close(done) }()
	for i := 0; i < 50; i++ {
		if resp, err := http.Get("http://" + cfg.Listen + "/healthz"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &runningPanel{app: app, cancel: cancel, done: done}
}

func (p *runningPanel) stop() {
	p.cancel()
	<-p.done
}

// runAgent starts the agent; the returned stop (also run at cleanup, before
// the temporary directories go) waits until the agent has stopped writing.
func runAgent(t *testing.T, ag *agent.Agent) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ag.Run(ctx) // returns nil once ctx is cancelled
	}()
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func echoTarget(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { defer c.Close(); io.Copy(c, c) }(c)
		}
	}()
	return ln.Addr().String()
}

func pump(t *testing.T, addr string, n int) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial forward %s: %v", addr, err)
	}
	defer c.Close()
	buf := make([]byte, n)
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(buf); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("echo through forward failed: %v", err)
	}
}

// TestPanelAgentForwardAndOfflineReplay covers registration, desired-state
// delivery, real forwarding, idempotent traffic accounting and offline
// buffering with replay after the panel comes back (acceptance scenario 11).
func TestPanelAgentForwardAndOfflineReplay(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	p := startPanel(t, filepath.Join(dir, "panel"), port)
	db := p.app.DB

	srv := model.Server{Name: "lab-1", Status: model.ServerPending, PortRangeStart: 20000, PortRangeEnd: 40000}
	if err := db.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	tok, _, err := p.app.Hub.CreateRegistrationToken(srv.ID, "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	reg, err := agent.Register(context.Background(), base, tok, "test", agent.HostInfo(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Register(context.Background(), base, tok, "test", agent.HostInfo(), nil); err == nil {
		t.Fatal("registration token must be single use")
	}
	acfg := &agent.Config{PanelURL: base, ServerID: reg.ServerID, Credential: reg.Credential, WSURL: reg.WSURL, PollURL: reg.PollURL,
		Mode: "ws", DataDir: filepath.Join(dir, "agent")}
	if err := acfg.Save(filepath.Join(dir, "agent.json")); err != nil {
		t.Fatal(err)
	}
	acfg, _ = agent.LoadConfig(filepath.Join(dir, "agent.json"))
	ag, err := agent.New(acfg, agent.NewLogBuffer())
	if err != nil {
		t.Fatal(err)
	}
	acancel := runAgent(t, ag)
	defer acancel()

	waitFor(t, "agent online", 10*time.Second, func() bool {
		var s model.Server
		db.Where("id = ?", srv.ID).Take(&s)
		return s.Status == model.ServerOnline && s.AppliedRevision > 0
	})

	target := echoTarget(t)
	host, ps, _ := net.SplitHostPort(target)
	tport, _ := strconv.Atoi(ps)
	fport := freePort(t)
	rule := model.ForwardRule{ServerID: srv.ID, Name: "e2e", Protocol: "tcp", ListenAddr: "127.0.0.1", ListenPort: fport, PortCount: 1,
		Targets: model.J([]model.ForwardTarget{{Kind: "address", Address: host, Port: tport}}), Strategy: "round_robin", Engine: "userspace",
		Enabled: true, IdleTimeoutSec: 60, ConnectTimeoutMs: 2000, Managed: "manual"}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	p.app.Desired.Invalidate(srv.ID)
	fwd := "127.0.0.1:" + strconv.Itoa(fport)
	waitFor(t, "forward rule applied", 10*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", fwd, 300*time.Millisecond)
		if err == nil {
			c.Close()
			return true
		}
		return false
	})
	pump(t, fwd, 10000)

	sumRule := func() int64 {
		var s struct{ Up, Down int64 }
		db.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND dim_id = ?", "day", model.DimForwardRule, rule.ID).
			Select("COALESCE(SUM(up),0) AS up, COALESCE(SUM(down),0) AS down").Scan(&s)
		return s.Up + s.Down
	}
	waitFor(t, "traffic accounted", 40*time.Second, func() bool { return sumRule() == 20000 })

	// Panel goes away: forwarding keeps working, counters are spooled locally.
	p.stop()
	pump(t, fwd, 5000)
	time.Sleep(12 * time.Second) // at least one collect cycle while offline

	p2 := startPanel(t, filepath.Join(dir, "panel"), port)
	defer p2.stop()
	db = p2.app.DB
	waitFor(t, "spooled traffic replayed exactly once", 90*time.Second, func() bool { return sumRule() == 30000 })
	time.Sleep(3 * time.Second)
	if got := sumRule(); got != 30000 {
		t.Fatalf("traffic double counted after replay: %d", got)
	}
	var batches int64
	db.Model(&model.TrafficBatch{}).Where("server_id = ?", srv.ID).Count(&batches)
	if batches == 0 {
		t.Fatal("no batches recorded")
	}
	fmt.Println("batches:", batches)
}
