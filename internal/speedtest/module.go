// Package speedtest schedules measurements on agents (TCP ping, HTTP(S),
// download throughput, real proxy connections through a node, egress
// detection, traceroute/MTR) and stores results, updating node health.
package speedtest

import (
	"context"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/core"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/nodespec"
	"mahiru/internal/protocol"
	"mahiru/internal/server"
	"mahiru/internal/subscription"
)

type module struct {
	d     *deps.Deps
	local *localRunner
}

var kinds = []string{"tcp_ping", "http", "https", "download", "proxy", "egress", "traceroute", "mtr"}

// Register mounts endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	m.local = newLocalRunner(m)
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.SpeedtestTask]{
		Name: "speedtest-tasks", Perm: "speedtests",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: kinds, Required: true, List: true, Filter: true},
			{Name: "targets", Type: crud.TJSON, Required: true},
			{Name: "server_ids", Type: crud.TRefs, Ref: "servers", Required: true},
			{Name: "params", Type: crud.TJSON},
			{Name: "schedule", Type: crud.TString, List: true},
			{Name: "status", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "last_run_at", Type: crud.TTime, List: true, ReadOnly: true},
		},
		Validate: func(c *crud.Ctx, t *model.SpeedtestTask, old *model.SpeedtestTask) error {
			if t.Schedule != "" {
				if _, err := parseEvery(t.Schedule); err != nil {
					return httpx.InvalidField("schedule", err.Error())
				}
			}
			if len(t.Targets.V) == 0 || len(t.Targets.V) > 200 {
				return httpx.InvalidField("targets", "1-200 targets")
			}
			return nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.SpeedtestResult]{
		Name: "speedtest-results", Perm: "speedtests", ReadOnly: true, DefaultSort: "at desc",
		Fields: []crud.Field{
			{Name: "task_id", Type: crud.TRef, Ref: "speedtest-tasks", List: true, Filter: true},
			{Name: "server_id", Type: crud.TRef, Ref: "servers", List: true, Filter: true},
			{Name: "target_kind", Type: crud.TString, List: true, Filter: true},
			{Name: "target_id", Type: crud.TString, List: true, Filter: true},
			{Name: "kind", Type: crud.TString, List: true, Filter: true},
			{Name: "ok", Type: crud.TBool, List: true, Filter: true},
			{Name: "latency_ms", Type: crud.TFloat, List: true, Sort: true},
			{Name: "jitter_ms", Type: crud.TFloat, List: true},
			{Name: "loss_pct", Type: crud.TFloat, List: true},
			{Name: "down_bps", Type: crud.TBps, List: true},
			{Name: "egress_ip", Type: crud.TString, List: true},
			{Name: "error", Type: crud.TText},
			{Name: "detail", Type: crud.TJSON},
			{Name: "at", Type: crud.TTime, List: true, Sort: true},
		},
	})
	d.Admin.POST("/speedtests/run", auth.Perm("speedtests:write"), httpx.Handler(m.run))
	d.Root.GET("/speedtest/download", serveDownload)
	d.Admin.GET("/speedtests/sources", auth.Perm("speedtests:read"), httpx.Handler(func(c *gin.Context) error {
		ok, reason := m.local.available()
		httpx.OK(c, gin.H{"panel": gin.H{"available": ok, "reason": reason}})
		return nil
	}))
	d.Admin.POST("/speedtest-tasks/:id/run", auth.Perm("speedtests:write"), httpx.Handler(m.runSaved))
	d.Bus.Handle("task.done", m.onTaskDone)
	d.Background(m.scheduler)
	d.Background(m.local.run)
	d.Background(m.detectPanelIP)
}

func parseEvery(s string) (time.Duration, error) {
	if !strings.HasPrefix(s, "@every ") {
		return 0, fmt.Errorf("use @every <duration>, e.g. @every 30m")
	}
	d, err := time.ParseDuration(strings.TrimPrefix(s, "@every "))
	if err != nil || d < 5*time.Minute {
		return 0, fmt.Errorf("interval must be a duration of at least 5m")
	}
	return d, nil
}

type runInput struct {
	Kind      string              `json:"kind"`
	Targets   []model.SpeedTarget `json:"targets"`
	ServerIDs []string            `json:"server_ids"`
	Params    map[string]any      `json:"params"`
	Name      string              `json:"name"`
}

func (m *module) run(c *gin.Context) error {
	var in runInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if !slices.Contains(kinds, in.Kind) {
		return httpx.InvalidField("kind", "unknown measurement")
	}
	if in.Kind == "proxy" {
		if mode := fmt.Sprint(in.Params["mode"]); in.Params["mode"] != nil && mode != "latency" && mode != "speed" {
			return httpx.InvalidField("params.mode", "latency or speed")
		}
		if th, ok := in.Params["threads"]; ok {
			if n := int(f64(th)); n < 1 || n > 8 {
				return httpx.InvalidField("params.threads", "1 to 8")
			}
		}
	}
	t := &model.SpeedtestTask{Name: in.Name, Kind: in.Kind, Targets: model.J(in.Targets), ServerIDs: model.J(in.ServerIDs), Params: model.J(in.Params),
		Status: "running", CreatedBy: auth.FromGin(c).ID}
	if t.Name == "" {
		t.Name = KindName(in.Kind) + " 测速"
	}
	if err := m.d.DB.Create(t).Error; err != nil {
		return err
	}
	n, err := m.dispatch(c.Request.Context(), t)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "speedtests.run", ResourceType: "speedtest-tasks", ResourceID: t.ID, Summary: fmt.Sprintf("%s：%d 个任务", KindName(in.Kind), n), Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, t)
	return nil
}

func (m *module) runSaved(c *gin.Context) error {
	var t model.SpeedtestTask
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&t).Error; err != nil {
		return err
	}
	if _, err := m.dispatch(c.Request.Context(), &t); err != nil {
		return err
	}
	httpx.OK(c, t)
	return nil
}

// dispatch creates agent tasks for every (server, target) pair.
func (m *module) dispatch(ctx context.Context, t *model.SpeedtestTask) (int, error) {
	if len(t.ServerIDs.V) == 0 || len(t.Targets.V) == 0 {
		return 0, httpx.BadRequest("choose servers and targets")
	}
	if len(t.ServerIDs.V)*len(t.Targets.V) > 500 {
		return 0, httpx.BadRequest("too many measurements in one run (max 500)")
	}
	params := t.Params.V
	if params == nil {
		params = map[string]any{}
	}
	// bounded consumption: download tests are capped (bytes and seconds)
	if t.Kind == "download" {
		if _, ok := params["max_bytes"]; !ok {
			params["max_bytes"] = 50 << 20
		}
		if _, ok := params["max_seconds"]; !ok {
			params["max_seconds"] = 15
		}
	}
	// a download test takes ~8 s plus the core start; one server runs them one
	// after another, so the last one waits for all the others
	timeout := 180
	if params["mode"] == "speed" {
		timeout = 60 + 25*len(t.Targets.V)
	}
	n := 0
	now := time.Now().UTC()
	// running before the first job goes out: a fast result must not be
	// overwritten afterwards
	m.d.DB.Model(t).Updates(map[string]any{"last_run_at": now, "status": "running", "finished_at": nil})
	for _, sid := range t.ServerIDs.V {
		if sid == PanelSource {
			if t.Kind != "proxy" {
				return n, httpx.BadRequest("the panel itself only runs node tests")
			}
			if ok, reason := m.local.available(); !ok {
				return n, httpx.BadRequest(reason)
			}
		}
		for _, tg := range t.Targets.V {
			// 延迟检测: a node's latency is measured on its own server ONLY when no
			// different Source server (or PanelSource) was explicitly selected.
			if t.Kind == "proxy" && tg.Kind == "node" && params["mode"] != "speed" {
				nodeServerID := m.nodeServer(tg.ID)
				if sid == "" || (nodeServerID != "" && sid == nodeServerID) {
					ok, err := m.latencyOnServer(ctx, t, tg)
					if err != nil {
						m.d.DB.Create(&model.SpeedtestResult{TaskID: t.ID, ServerID: resultServer(sid), TargetKind: tg.Kind, TargetID: targetID(tg), Kind: t.Kind, OK: false, Error: err.Error(), At: now})
						continue
					}
					if ok {
						n++
						continue
					}
				}
			}
			kind, p, err := m.taskFor(ctx, t.Kind, sid, tg, params)
			if err != nil {
				m.d.DB.Create(&model.SpeedtestResult{TaskID: t.ID, ServerID: resultServer(sid), TargetKind: tg.Kind, TargetID: targetID(tg), Kind: t.Kind, OK: false, Error: err.Error(), At: now})
				continue
			}
			p["speedtest_task_id"] = t.ID
			p["target_kind"] = tg.Kind
			p["target_id"] = targetID(tg)
			p["measure"] = t.Kind
			if sid == PanelSource {
				m.local.enqueue(t.ID, p)
				n++
				continue
			}
			if _, err := server.CreateTask(ctx, m.d, sid, kind, p, timeout, 1, nil, t.CreatedBy); err != nil {
				return n, err
			}
			n++
		}
	}
	if n == 0 { // every job failed before reaching an agent; the results say why
		m.d.DB.Model(t).Updates(map[string]any{"status": "done", "finished_at": time.Now().UTC()})
	}
	return n, nil
}

var probeWaitTimeout = 30 * time.Second

// deployProbe rebuilds the desired state of a server and waits (up to 30 s)
// until the agent applied it.
func (m *module) deployProbe(ctx context.Context, serverID string) error {
	rev, _, err := m.d.Desired.Rebuild(ctx, serverID, "测速凭据")
	if err != nil {
		return err
	}
	if rev == nil {
		return nil
	}
	deadline := time.Now().Add(probeWaitTimeout)
	var lastApplyErr string
	for time.Now().Before(deadline) {
		var s model.Server
		if m.d.DB.Select("id", "applied_revision", "last_apply_error").Where("id = ?", serverID).Take(&s).Error == nil {
			if s.AppliedRevision >= rev.Revision {
				return nil
			}
			lastApplyErr = strings.TrimSpace(s.LastApplyError)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	msg := "目标节点所在服务器尚未成功应用最新配置（请先检查该服务器的配置应用状态后再测速）"
	if lastApplyErr != "" {
		msg += "：" + lastApplyErr
	}
	return fmt.Errorf("%s", msg)
}

func targetID(t model.SpeedTarget) string {
	if t.ID != "" {
		return t.ID
	}
	return t.Addr
}

func copyParams(p map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		out[k] = v
	}
	return out
}

// taskFor maps a measurement onto a whitelisted agent task.
func (m *module) taskFor(ctx context.Context, kind, serverID string, tg model.SpeedTarget, params map[string]any) (string, map[string]any, error) {
	p := copyParams(params)
	addr := tg.Addr
	var n *model.Node
	if tg.Kind == "node" {
		n = &model.Node{}
		if err := m.d.DB.Where("id = ?", tg.ID).Take(n).Error; err != nil {
			return "", nil, fmt.Errorf("node not found")
		}
		snap, err := access.Load(m.d.DB, time.Now().UTC())
		if err != nil {
			return "", nil, err
		}
		var ib model.Inbound
		if err := m.d.DB.Where("id = ?", snap.ResolveInbound(n)).Take(&ib).Error; err != nil {
			return "", nil, fmt.Errorf("node has no inbound")
		}
		var srv model.Server
		m.d.DB.Where("id = ?", firstNon(model.Deref(n.ServerID), ib.ServerID)).Take(&srv)
		host := n.Host
		if host == "" {
			host = nodespec.ServerAddress(&srv)
		}
		port := n.Port
		if port == 0 {
			port = ib.Port
		}
		addr = net.JoinHostPort(host, strconv.Itoa(port))
		if kind == "proxy" {
			return m.proxyTask(ctx, serverID, n, &ib, &srv, p)
		}
	}
	switch kind {
	case "tcp_ping":
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return "", nil, fmt.Errorf("target must be host:port")
		}
		p["kind"], p["target"] = "tcp_ping", addr
		return agentproto.TaskSpeedtest, p, nil
	case "http", "https", "download":
		if !strings.HasPrefix(tg.Addr, "http://") && !strings.HasPrefix(tg.Addr, "https://") {
			return "", nil, fmt.Errorf("target must be a URL")
		}
		p["kind"], p["target"] = kind, tg.Addr
		return agentproto.TaskSpeedtest, p, nil
	case "egress":
		return agentproto.TaskProbeEgress, p, nil
	case "traceroute", "mtr":
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		p["target"] = host
		if kind == "mtr" {
			return agentproto.TaskMTR, p, nil
		}
		return agentproto.TaskTraceroute, p, nil
	case "proxy":
		return "", nil, fmt.Errorf("real proxy tests target managed nodes")
	}
	return "", nil, fmt.Errorf("unknown kind %s", kind)
}

// proxyTask compiles a temporary core config whose only outbound is the node
// (with the node's probe credential) so the agent performs a real request
// through the full protocol stack.
func (m *module) proxyTask(ctx context.Context, serverID string, n *model.Node, ib *model.Inbound, srv *model.Server, p map[string]any) (string, map[string]any, error) {
	lc, created, err := subscription.EnsureProbe(m.d.DB, n.ID)
	if err != nil {
		return "", nil, err
	}
	if created {
		// a new probe credential only works once the node's server has it
		if err := m.deployProbe(ctx, ib.ServerID); err != nil {
			return "", nil, err
		}
	}
	spec, err := nodespec.Build(nodespec.Input{Node: n, Inbound: ib, Server: srv, Cred: nodespec.Cred{Identity: lc.Identity, UUID: lc.UUID.Plain(), Secret: lc.Secret.Plain()}})
	if err != nil {
		return "", nil, err
	}
	if serverID != PanelSource {
		var tester model.Server
		if err := m.d.DB.Where("id = ?", serverID).Take(&tester).Error; err != nil {
			return "", nil, fmt.Errorf("testing server not found")
		}
	}
	kind := protocol.CoreXray
	if pr, ok := protocol.Lookup(spec.Protocol); !ok || !pr.Cores[kind].Outbound {
		return "", nil, fmt.Errorf("protocol %s is not available as an Xray outbound", spec.Protocol)
	}
	port := 41000 + int(time.Now().UnixNano()%15000)
	in := model.Inbound{Name: "test", Tag: "in-test", Protocol: "socks", Listen: "127.0.0.1", Port: port, AllowAnonymous: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{"udp": false})}
	ad, _ := core.Get(kind)
	out, err := ad.Compile(&core.CompileInput{Instance: model.CoreInstance{Kind: kind}, Inbounds: []core.InboundInput{{Inbound: in}},
		Outbounds: []core.OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock},
			{Tag: "probe", Kind: model.OutboundProxy, Proxy: &spec}}, FinalTag: "probe"})
	if err != nil {
		return "", nil, err
	}
	var cfg map[string]any
	if err := jsonUnmarshal(out.Config, &cfg); err != nil {
		return "", nil, err
	}
	p["kind"], p["config"], p["socks_port"] = kind, cfg, port
	if p["mode"] == "speed" {
		if _, set := p["download_url"]; !set {
			if u := speedDownloadURL(m.d.Settings.Site()); u != "" {
				p["download_url"] = u
			}
		}
	}
	return agentproto.TaskOutboundTest, p, nil
}

func firstNon(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func f64(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int64:
		return float64(t)
	case int:
		return float64(t)
	}
	return 0
}

// onTaskDone stores measurement results and updates node health.
func (m *module) onTaskDone(ev events.Event) {
	data, _ := ev.Data.(map[string]any)
	tid, _ := data["task_id"].(string)
	var t model.AgentTask
	if m.d.DB.Where("id = ?", tid).Take(&t).Error != nil {
		return
	}
	res := t.Result.V
	// outbound tests (from a speed test or the outbound's own test button)
	// update the outbound's health
	if oid, _ := t.Params.V["outbound_id"].(string); oid != "" && t.Kind == agentproto.TaskOutboundTest {
		ok := t.Status == model.TaskSucceeded
		if res != nil {
			v, _ := res["ok"].(bool)
			ok = ok && v
		}
		h := "healthy"
		if !ok {
			h = "unhealthy"
		}
		upd := map[string]any{"health": h, "checked_at": time.Now().UTC(), "latency_ms": int(f64(res["latency_ms"]))}
		if eg, _ := res["egress_ip"].(string); eg != "" {
			upd["egress_ip"] = eg
		}
		m.d.DB.Model(&model.Outbound{}).Where("id = ?", oid).Updates(upd)
	}
	if stID, _ := t.Params.V["speedtest_task_id"].(string); stID != "" {
		m.record(stID, t.ServerID, t.Params.V, res, t.Status == model.TaskSucceeded, t.Error)
	}
}

// record stores one measurement (from an agent task or the panel's own run),
// updates the node's health and closes the run when nothing is left.
func (m *module) record(stID, serverID string, params, res map[string]any, succeeded bool, errText string) {
	if mode, _ := params["mode"].(string); mode != "" {
		// the workbench tells latency from download results by it (failures included)
		if res == nil {
			res = map[string]any{}
		}
		res["mode"] = mode
	}
	r := model.SpeedtestResult{TaskID: stID, ServerID: serverID, Kind: fmt.Sprint(params["measure"]), At: time.Now().UTC(),
		Detail: model.J(res)}
	r.TargetKind, _ = params["target_kind"].(string)
	r.TargetID, _ = params["target_id"].(string)
	r.OK = succeeded
	r.Error = errText
	if res != nil {
		if v, ok := res["ok"].(bool); ok {
			r.OK = r.OK && v
		}
		r.LatencyMs = f64(res["avg_ms"])
		if r.LatencyMs == 0 {
			r.LatencyMs = f64(res["latency_ms"])
		}
		r.JitterMs = f64(res["jitter_ms"])
		r.LossPct = f64(res["loss_pct"])
		r.DownBps = int64(f64(res["down_bps"]))
		r.EgressIP, _ = res["egress_ip"].(string)
		if e, ok := res["error"].(string); ok && r.Error == "" {
			r.Error = e
		}
		if (r.Kind == "tcp_ping" || r.Kind == "icmp" || r.Kind == "http") && f64(res["samples"]) == 0 {
			r.OK = false
		}
	}
	m.d.DB.Create(&r)
	if r.TargetKind == "node" && r.TargetID != "" && (r.Kind == "proxy" || r.Kind == "tcp_ping" || r.Kind == "icmp" || r.Kind == "http") {
		health := "healthy"
		if !r.OK {
			health = "unhealthy"
		}
		upd := map[string]any{"health": health, "health_at": r.At, "latency_ms": int(math.Round(r.LatencyMs))}
		if r.EgressIP != "" {
			upd["egress_ip"] = r.EgressIP
		}
		var prev model.Node
		m.d.DB.Select("id", "name", "health").Where("id = ?", r.TargetID).Take(&prev)
		m.d.DB.Model(&model.Node{}).Where("id = ?", r.TargetID).Updates(upd)
		if health == "unhealthy" && prev.Health != "unhealthy" {
			m.d.Bus.Publish("alert.node_unhealthy", map[string]any{"node_id": r.TargetID, "name": prev.Name, "error": r.Error})
		}
		if health == "healthy" && prev.Health == "unhealthy" {
			m.d.Bus.Publish("alert.node_healthy", map[string]any{"node_id": r.TargetID, "name": prev.Name})
		}
	}
	var pending int64
	m.d.DB.Model(&model.AgentTask{}).Where("status IN ? AND CAST(params AS TEXT) LIKE ?", []string{model.TaskQueued, model.TaskDispatched, model.TaskRunning}, "%"+stID+"%").Count(&pending)
	if pending == 0 && m.local.pending(stID) == 0 {
		now := time.Now().UTC()
		m.d.DB.Model(&model.SpeedtestTask{}).Where("id = ?", stID).Updates(map[string]any{"status": "done", "finished_at": now})
	}
}

func (m *module) scheduler(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var tasks []model.SpeedtestTask
		m.d.DB.Where("schedule <> ''").Find(&tasks)
		now := time.Now().UTC()
		for i := range tasks {
			every, err := parseEvery(tasks[i].Schedule)
			if err != nil {
				continue
			}
			if tasks[i].LastRunAt != nil && now.Sub(*tasks[i].LastRunAt) < every {
				continue
			}
			m.dispatch(ctx, &tasks[i])
		}
	}
}

// KindName names a measurement kind for people ("tcp_ping" → "TCP 延迟").
func KindName(kind string) string {
	switch kind {
	case "tcp_ping":
		return "TCP 延迟"
	case "http":
		return "HTTP"
	case "https":
		return "HTTPS"
	case "download":
		return "下载"
	case "proxy":
		return "代理"
	case "egress":
		return "出口"
	case "traceroute":
		return "路由追踪"
	case "mtr":
		return "MTR"
	}
	return kind
}
