package speedtest

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/agenthub"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

// An outbound test started from the outbound itself (no speed test) records
// the outbound's health, latency and egress IP.
func TestOutboundTestUpdatesHealth(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	ob := model.Outbound{Name: "landing", Kind: model.OutboundDirect}
	db.Create(&ob)
	task := model.AgentTask{ServerID: "srv_1", Kind: agentproto.TaskOutboundTest, Status: model.TaskSucceeded,
		Params: model.J(map[string]any{"outbound_id": ob.ID}), Result: model.J(map[string]any{"ok": true, "latency_ms": 1012.0, "egress_ip": "203.0.113.7"})}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	m := &module{d: &deps.Deps{DB: db, Bus: events.New()}}
	m.onTaskDone(events.Event{Topic: "task.done", Data: map[string]any{"task_id": task.ID}})
	var got model.Outbound
	db.Where("id = ?", ob.ID).Take(&got)
	if got.Health != "healthy" || got.LatencyMs != 1012 || got.EgressIP != "203.0.113.7" || got.CheckedAt == nil {
		t.Fatalf("outbound not updated: health=%q latency=%d egress=%q", got.Health, got.LatencyMs, got.EgressIP)
	}
}

func TestExplicitSourceServerNotOverriddenByNodeServer(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	_ = st.SetSite(settings.Site{PublicURL: "https://panel.example.com", LatencyType: "tcp", LatencyTarget: "1.1.1.1:443"})
	bus := events.New()
	des := desired.New(db, st)
	hub := agenthub.New(db, bus)
	d := &deps.Deps{DB: db, Bus: bus, Settings: st, Desired: des, Hub: hub}
	m := &module{d: d}
	m.local = newLocalRunner(m)

	srvNode := model.Server{Name: "node-srv", PublicIPv4: "198.51.100.10", AppliedRevision: 999}
	srvSource := model.Server{Name: "source-srv", PublicIPv4: "198.51.100.20", AppliedRevision: 999}
	db.Create(&srvNode)
	db.Create(&srvSource)
	ci := model.CoreInstance{ServerID: srvNode.ID, Name: "xray", Kind: "xray", Enabled: true}
	db.Create(&ci)
	ib := model.Inbound{ServerID: srvNode.ID, CoreInstanceID: ci.ID, Name: "socks", Tag: "in-socks", Protocol: "socks", Port: 1080, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
	db.Create(&ib)
	node := model.Node{Name: "HK-Node", Type: model.NodeDirect, ServerID: &srvNode.ID, InboundID: &ib.ID, Host: "198.51.100.10", Port: 1080, Enabled: true}
	db.Create(&node)

	// Explicit Source server `srvSource` (!= `srvNode`): task must be queued on `srvSource`, NOT `srvNode`!
	taskExplicit := model.SpeedtestTask{
		Name:      "from-source",
		Kind:      "proxy",
		ServerIDs: model.J([]string{srvSource.ID}),
		Targets:   model.J([]model.SpeedTarget{{Kind: "node", ID: node.ID}}),
		Params:    model.J(map[string]any{"mode": "latency"}),
	}
	db.Create(&taskExplicit)
	if n, err := m.dispatch(context.Background(), &taskExplicit); err != nil || n != 1 {
		t.Fatalf("dispatch explicit source failed: n=%d err=%v", n, err)
	}
	var agentTasks []model.AgentTask
	db.Find(&agentTasks)
	if len(agentTasks) != 1 || agentTasks[0].ServerID != srvSource.ID {
		t.Fatalf("expected AgentTask on selected source server %s, got %+v", srvSource.ID, agentTasks)
	}
}

func TestDeployProbeLocalizedTimeoutError(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	oldTimeout := probeWaitTimeout
	probeWaitTimeout = 10 * time.Millisecond
	t.Cleanup(func() { probeWaitTimeout = oldTimeout })

	st := settings.New(db)
	des := desired.New(db, st)
	m := &module{d: &deps.Deps{DB: db, Settings: st, Desired: des}}

	srv := model.Server{Name: "unapplied-srv", PublicIPv4: "198.51.100.99", AppliedRevision: 0, LastApplyError: "xray syntax error"}
	db.Create(&srv)

	err = m.deployProbe(context.Background(), srv.ID)
	if err == nil || !strings.Contains(err.Error(), "目标节点所在服务器尚未成功应用最新配置") {
		t.Fatalf("expected localized Chinese deployProbe error, got: %v", err)
	}
}
