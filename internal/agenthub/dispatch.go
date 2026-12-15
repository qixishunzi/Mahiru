package agenthub

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
	"mahiru/internal/traffic"
	"mahiru/pkg/redact"
)

func http_MaxBytes(c *gin.Context, n int64) io.Reader { return io.LimitReader(c.Request.Body, n) }

// ring is a bounded log buffer.
type ring struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func (r *ring) add(lines ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, lines...)
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
}

func (r *ring) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

// Logs returns buffered agent log lines.
func (h *Hub) Logs(serverID string) []string {
	h.mu.Lock()
	r := h.logs[serverID]
	h.mu.Unlock()
	if r == nil {
		return nil
	}
	return r.snapshot()
}

func (h *Hub) dispatch(ctx context.Context, s *session, env agentproto.Envelope) {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return
	}
	switch env.Type {
	case agentproto.TypeHello:
		var m agentproto.Hello
		if env.Decode(&m) == nil {
			h.onHello(s, m)
			if h.H.Connected != nil {
				h.mu.Lock()
				host := s.host
				h.mu.Unlock()
				go h.H.Connected(s.serverID, host)
			}
		}
	case agentproto.TypeHeartbeat:
		var m agentproto.Heartbeat
		if env.Decode(&m) == nil {
			h.onHeartbeat(s, m)
		}
	case agentproto.TypeStateReport:
		var m agentproto.StateReport
		if env.Decode(&m) == nil {
			h.onStateReport(s, m)
		}
	case agentproto.TypeTraffic:
		var m agentproto.TrafficBatch
		if env.Decode(&m) != nil {
			return
		}
		ack := agentproto.Ack{Ref: m.BatchID}
		var postAck func()
		switch {
		case h.H.TrafficCommit != nil:
			res, err := h.H.TrafficCommit(ctx, s.serverID, m)
			if errors.Is(err, traffic.ErrForeignBatch) {
				// left over from an earlier registration of this agent: it can
				// never be booked, so it is acknowledged (dropped) instead of
				// being resent ahead of every newer batch
				slog.Warn("dropping a traffic batch of an earlier registration", "server_id", s.serverID, "batch", m.BatchID)
				ack.Duplicate = true
			} else if err != nil {
				slog.Error("traffic ingest failed", "server_id", s.serverID, "batch", m.BatchID, "err", err)
				ack.Error = "ingest failed; retry"
			} else {
				ack.Duplicate = res.Duplicate
				postAck = res.Publish
				// booked: its traffic is no longer pending
				h.setPending(s.serverID, nil)
			}
		case h.H.Traffic != nil:
			if dup, err := h.H.Traffic(ctx, s.serverID, m); errors.Is(err, traffic.ErrForeignBatch) {
				slog.Warn("dropping a traffic batch of an earlier registration", "server_id", s.serverID, "batch", m.BatchID)
				ack.Duplicate = true
			} else if err != nil {
				slog.Error("traffic ingest failed", "server_id", s.serverID, "batch", m.BatchID, "err", err)
				ack.Error = "ingest failed; retry"
			} else {
				ack.Duplicate = dup
				// booked: its traffic is no longer pending
				h.setPending(s.serverID, nil)
			}
		default:
			ack.Error = "traffic ingestion unavailable"
		}
		// Enqueue TypeAck BEFORE publishing traffic.billed / access.changed so on
		// the ordered WebSocket stream the agent always processes TypeAck(B) before
		// any TypeAccess triggered by B.
		h.reply(s, agentproto.TypeAck, env.ID, ack)
		if postAck != nil {
			postAck()
		}
	case agentproto.TypeHealth:
		var m agentproto.HealthReport
		if env.Decode(&m) == nil {
			h.onHealth(s, m)
		}
	case agentproto.TypeTaskProg:
		var m agentproto.TaskProgress
		if env.Decode(&m) == nil {
			h.onTaskProgress(s, m)
		}
	case agentproto.TypeTaskResult:
		var m agentproto.TaskResult
		if env.Decode(&m) == nil {
			h.onTaskResult(s, m)
		}
	case agentproto.TypeLogBatch:
		var m agentproto.LogBatch
		if env.Decode(&m) == nil {
			h.mu.Lock()
			r := h.logs[s.serverID]
			if r == nil {
				r = &ring{max: 2000}
				h.logs[s.serverID] = r
			}
			h.mu.Unlock()
			for i, l := range m.Lines {
				m.Lines[i] = "[" + m.Source + "] " + redact.String(l)
			}
			r.add(m.Lines...)
		}
	case agentproto.TypeUsage:
		var m agentproto.UserUsage
		if env.Decode(&m) == nil {
			h.onUsage(s.serverID, m)
		}
	case agentproto.TypeLiveConns:
		var m agentproto.LiveConns
		if h.H.Live != nil && env.Decode(&m) == nil {
			h.H.Live(s.serverID, m)
		}
	case agentproto.TypeAck:
		// credential rotation acknowledgements etc.
		var m agentproto.Ack
		if env.Decode(&m) == nil && m.Ref == "credential_rotate" && m.Error == "" {
			slog.Info("agent confirmed credential rotation", "server_id", s.serverID)
		}
	}
}

func (h *Hub) onHello(s *session, m agentproto.Hello) {
	s.bootID = m.BootID
	now := time.Now().UTC()
	var srv model.Server
	if err := h.DB.Where("id = ?", s.serverID).Take(&srv).Error; err != nil {
		return
	}
	upd := map[string]any{
		"agent_version": m.AgentVersion, "agent_sha256": m.BinarySHA256, "hostname": m.Host.Hostname, "os": m.Host.OS, "kernel": m.Host.Kernel,
		"arch": m.Host.Arch, "cpu_model": m.Host.CPUModel, "cpu_cores": m.Host.CPUCores, "mem_total": m.Host.MemTotal,
		"disk_total": m.Host.DiskTotal, "capabilities": model.J(m.Capabilities), "status": model.ServerOnline,
		"last_heartbeat_at": now, "applied_revision": m.AppliedRevision, "applied_digest": m.AppliedDigest,
	}
	if !m.Host.BootTime.IsZero() {
		upd["boot_time"] = m.Host.BootTime
	}
	if srv.PublicIPv4 == "" || srv.PublicIPv6 == "" {
		var addrs []string
		for _, it := range m.Host.Interfaces {
			for _, a := range it.Addresses {
				addrs = append(addrs, strings.Split(a, "/")[0])
			}
		}
		// A NAT server (or one whose interface only has a private address)
		// shows no public address on its interfaces: the address its agent
		// connects from is then the one clients can reach.
		h.mu.Lock()
		addrs = append(addrs, s.ip)
		h.mu.Unlock()
		for _, a := range addrs {
			ip := net.ParseIP(a)
			if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || isSharedNAT(ip) {
				continue
			}
			if ip.To4() != nil && srv.PublicIPv4 == "" {
				upd["public_ipv4"] = ip.String()
				srv.PublicIPv4 = ip.String()
			} else if ip.To4() == nil && srv.PublicIPv6 == "" {
				upd["public_ipv6"] = ip.String()
				srv.PublicIPv6 = ip.String()
			}
		}
	}
	h.DB.Model(&model.Server{}).Where("id = ?", s.serverID).Updates(upd)
	h.syncInterfaces(s.serverID, m.Host.Interfaces, true)
	if srv.Status != model.ServerOnline {
		h.Bus.Publish("server.status", map[string]any{"server_id": srv.ID, "name": srv.Name, "status": model.ServerOnline, "previous": srv.Status})
	}
	// desired state reconciliation
	if srv.DesiredRevision == 0 {
		if h.H.Rebuild != nil {
			h.H.Rebuild(s.serverID)
		}
	} else if srv.DesiredRevision != m.AppliedRevision || srv.DesiredDigest != m.AppliedDigest {
		if h.H.Latest != nil {
			if b, err := h.H.Latest(s.serverID); err == nil && b != nil {
				h.reply(s, agentproto.TypeDesired, "", b)
			} else if err != nil {
				slog.Error("load desired bundle failed", "server_id", s.serverID, "err", err)
			}
		}
	}
	if h.H.Access != nil {
		if a, err := h.H.Access(s.serverID); err == nil && a != nil {
			h.reply(s, agentproto.TypeAccess, "", a)
		}
	}
	h.redispatchTasks(s)
}

func (h *Hub) syncInterfaces(serverID string, ifs []agentproto.Interface, full bool) {
	if len(ifs) == 0 {
		return
	}
	names := make([]string, 0, len(ifs))
	for _, it := range ifs {
		names = append(names, it.Name)
		row := model.ServerInterface{ServerID: serverID, Name: it.Name, MAC: it.MAC, MTU: it.MTU, Up: it.Up,
			Addresses: model.J(it.Addresses), RxBytes: int64(it.RxBytes), TxBytes: int64(it.TxBytes), RxRate: it.RxRate, TxRate: it.TxRate}
		h.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "server_id"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"mac", "mtu", "up", "addresses", "rx_bytes", "tx_bytes", "rx_rate", "tx_rate", "updated_at"})}).Create(&row)
	}
	if full {
		h.DB.Where("server_id = ? AND name NOT IN ?", serverID, names).Delete(&model.ServerInterface{})
		// agent-detected addresses
		var cur []model.ServerAddress
		h.DB.Where("server_id = ? AND source = ?", serverID, "agent").Find(&cur)
		seen := map[string]bool{}
		for _, it := range ifs {
			for _, a := range it.Addresses {
				ipStr := strings.Split(a, "/")[0]
				ip := net.ParseIP(ipStr)
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
					continue
				}
				key := it.Name + "|" + ip.String()
				seen[key] = true
				exists := false
				for _, c := range cur {
					if c.Interface+"|"+c.Address == key {
						exists = true
					}
				}
				if !exists {
					fam := 6
					if ip.To4() != nil {
						fam = 4
					}
					scope := "public"
					if ip.IsPrivate() {
						scope = "private"
					}
					h.DB.Create(&model.ServerAddress{ServerID: serverID, Interface: it.Name, Address: ip.String(), Family: fam, Scope: scope, Source: "agent", Egress: scope == "public"})
				}
			}
		}
		for _, c := range cur {
			if !seen[c.Interface+"|"+c.Address] {
				h.DB.Delete(&c)
			}
		}
	}
}

func (h *Hub) onHeartbeat(s *session, m agentproto.Heartbeat) {
	now := time.Now().UTC()
	h.setPending(s.serverID, m.Pending)
	var prev model.Server
	h.DB.Select("id", "name", "status").Where("id = ?", s.serverID).Take(&prev)
	metrics := map[string]any{
		"cpu": m.Metrics.CPU, "load1": m.Metrics.Load1, "mem_used": m.Metrics.MemUsed, "mem_total": m.Metrics.MemTotal,
		"swap_used": m.Metrics.SwapUsed, "swap_total": m.Metrics.SwapTotal, "disk_used": m.Metrics.DiskUsed, "disk_total": m.Metrics.DiskTotal,
		"net_rx_rate": m.Metrics.NetRxRate, "net_tx_rate": m.Metrics.NetTxRate, "tcp_conns": m.Metrics.TCPConns, "udp_conns": m.Metrics.UDPConns,
		"uptime": m.Metrics.Uptime, "cores": m.Cores, "forward": m.Forward, "online_ips": m.OnlineIPs, "online": m.Online, "offline_mode": m.Offline, "dns": m.DNS, "at": now,
	}
	h.DB.Model(&model.Server{}).Where("id = ?", s.serverID).Updates(map[string]any{
		"last_heartbeat_at": now, "status": model.ServerOnline, "last_metrics": model.J(metrics)})
	if prev.Status != "" && prev.Status != model.ServerOnline {
		h.Bus.Publish("server.status", map[string]any{"server_id": s.serverID, "name": prev.Name, "status": model.ServerOnline, "previous": prev.Status})
	}
	h.syncInterfaces(s.serverID, m.Interfaces, false)
	h.mu.Lock()
	last := h.lastMetricWrite[s.serverID]
	write := now.Sub(last) >= time.Minute
	if write {
		h.lastMetricWrite[s.serverID] = now
	}
	h.mu.Unlock()
	if write {
		h.DB.Create(&model.ServerMetric{ServerID: s.serverID, TS: now, CPU: m.Metrics.CPU, Load1: m.Metrics.Load1,
			MemUsed: m.Metrics.MemUsed, MemTotal: m.Metrics.MemTotal, SwapUsed: m.Metrics.SwapUsed, SwapTotal: m.Metrics.SwapTotal,
			DiskUsed: m.Metrics.DiskUsed, DiskTotal: m.Metrics.DiskTotal, NetRxRate: m.Metrics.NetRxRate, NetTxRate: m.Metrics.NetTxRate,
			TCPConns: m.Metrics.TCPConns, UDPConns: m.Metrics.UDPConns, Bucket: "raw"})
	}
	h.Bus.Publish("server.metrics", map[string]any{"server_id": s.serverID, "metrics": m.Metrics, "cores": m.Cores, "forward": m.Forward})
	// device observation (online IPs per identity, xray only)
	if len(m.OnlineIPs) > 0 {
		h.Bus.Publish("server.online_ips", map[string]any{"server_id": s.serverID, "online_ips": m.OnlineIPs})
	}
}

func (h *Hub) onStateReport(s *session, m agentproto.StateReport) {
	now := time.Now().UTC()
	upd := map[string]any{"status": m.Status, "error": truncate(redact.String(m.Error), 2000), "stage": m.Stage}
	if m.Status == agentproto.StatusApplied {
		upd["applied_at"] = now
	}
	h.DB.Model(&model.ConfigRevision{}).Where("server_id = ? AND revision = ?", s.serverID, m.Revision).Updates(upd)
	srvUpd := map[string]any{"last_apply_error": ""}
	if m.Status == agentproto.StatusApplied {
		srvUpd["applied_revision"] = m.Revision
		srvUpd["applied_digest"] = m.Digest
	} else {
		srvUpd["last_apply_error"] = truncate(redact.String(m.Stage+": "+m.Error), 1000)
	}
	h.DB.Model(&model.Server{}).Where("id = ?", s.serverID).Updates(srvUpd)
	h.Bus.Publish("deploy", map[string]any{"server_id": s.serverID, "revision": m.Revision, "status": m.Status, "stage": m.Stage, "error": redact.String(m.Error)})
	if h.H.StateReport != nil {
		h.H.StateReport(s.serverID, m)
	}
}

func (h *Hub) onHealth(s *session, m agentproto.HealthReport) {
	rows := make([]model.HealthCheckResult, 0, len(m.Results))
	for _, r := range m.Results {
		at := r.At
		if at.IsZero() {
			at = time.Now().UTC()
		}
		rows = append(rows, model.HealthCheckResult{ServerID: s.serverID, TargetKind: r.TargetKind, TargetID: r.TargetID,
			OK: r.OK, LatencyMs: r.LatencyMs, LossPct: r.LossPct, Error: truncate(r.Error, 255), At: at})
	}
	if len(rows) > 0 {
		h.DB.CreateInBatches(rows, 200)
	}
	if h.H.Health != nil {
		h.H.Health(s.serverID, m)
	}
}

// DispatchTask sends a task to its server (if online).
func (h *Hub) DispatchTask(t *model.AgentTask) error {
	payload := agentproto.Task{TaskID: t.ID, Kind: t.Kind, Params: t.Params.V, TimeoutSec: t.TimeoutSec}
	if t.IdempotencyKey != nil {
		payload.IdempotencyKey = *t.IdempotencyKey
	} else {
		payload.IdempotencyKey = t.ID
	}
	if err := h.Send(t.ServerID, agentproto.TypeTask, payload); err != nil {
		return err
	}
	now := time.Now().UTC()
	h.DB.Model(t).Updates(map[string]any{"status": model.TaskDispatched, "dispatched_at": now, "attempts": gorm.Expr("attempts + 1")})
	return nil
}

// CancelTask asks the agent to cancel a task.
func (h *Hub) CancelTask(t *model.AgentTask) error {
	return h.Send(t.ServerID, agentproto.TypeTaskCancel, map[string]string{"task_id": t.ID})
}

// maxResends is how often a task interrupted by the agent going away is
// sent again when it reconnects.
const maxResends = 3

// failInterrupted ends a task the agent kept restarting on.
func (h *Hub) failInterrupted(t *model.AgentTask) {
	msg := "the agent restarted while running this task several times (out of memory?); it is not sent again"
	h.DB.Model(t).Updates(map[string]any{"status": model.TaskFailed, "error": msg, "finished_at": time.Now().UTC()})
	h.Bus.Publish("task.progress", map[string]any{"task_id": t.ID, "server_id": t.ServerID, "status": model.TaskFailed, "progress": 100, "error": msg, "kind": t.Kind})
	h.Bus.Publish("task.done", map[string]any{"task_id": t.ID, "server_id": t.ServerID, "status": model.TaskFailed, "kind": t.Kind})
}

func (h *Hub) redispatchTasks(s *session) {
	var tasks []model.AgentTask
	h.DB.Where("server_id = ? AND status IN ?", s.serverID, []string{model.TaskQueued, model.TaskDispatched, model.TaskRunning}).
		Order("created_at").Limit(100).Find(&tasks)
	for i := range tasks {
		t := &tasks[i]
		if !h.dependenciesDone(t) {
			continue
		}
		// it was running when the agent went away: an agent that keeps
		// restarting while running it (out of memory, say) would get it again
		// on every reconnect, so it gives up after a few rounds
		if t.Status != model.TaskQueued && t.Attempts >= maxResends {
			h.failInterrupted(t)
			continue
		}
		if err := h.DispatchTask(t); err != nil {
			slog.Warn("task redispatch failed", "task", t.ID, "err", err)
		}
	}
}

func (h *Hub) dependenciesDone(t *model.AgentTask) bool {
	if len(t.DependsOn.V) == 0 {
		return true
	}
	var n int64
	h.DB.Model(&model.AgentTask{}).Where("id IN ? AND status <> ?", t.DependsOn.V, model.TaskSucceeded).Count(&n)
	return n == 0
}

// dependencyFailed tells whether a task it waits for ended without success.
func (h *Hub) dependencyFailed(t *model.AgentTask) bool {
	if len(t.DependsOn.V) == 0 {
		return false
	}
	var n int64
	h.DB.Model(&model.AgentTask{}).Where("id IN ? AND status IN ?", t.DependsOn.V,
		[]string{model.TaskFailed, model.TaskTimeout, model.TaskCancelled}).Count(&n)
	return n > 0
}

func (h *Hub) onTaskProgress(s *session, m agentproto.TaskProgress) {
	now := time.Now().UTC()
	h.DB.Model(&model.AgentTask{}).Where("id = ? AND server_id = ?", m.TaskID, s.serverID).
		Updates(map[string]any{"status": model.TaskRunning, "progress": m.Progress, "message": truncate(redact.String(m.Message), 1000),
			"started_at": gorm.Expr("COALESCE(started_at, ?)", now)})
	h.Bus.Publish("task.progress", map[string]any{"task_id": m.TaskID, "server_id": s.serverID, "progress": m.Progress, "message": redact.String(m.Message), "status": model.TaskRunning})
}

func (h *Hub) onTaskResult(s *session, m agentproto.TaskResult) {
	now := time.Now().UTC()
	status := model.TaskFailed
	switch m.Status {
	case agentproto.TaskSucceeded:
		status = model.TaskSucceeded
	case agentproto.TaskCancelled:
		status = model.TaskCancelled
	}
	var t model.AgentTask
	if err := h.DB.Where("id = ? AND server_id = ?", m.TaskID, s.serverID).Take(&t).Error; err != nil {
		return
	}
	if status == model.TaskFailed && t.Attempts < t.MaxAttempts {
		// retry with backoff via the task monitor
		h.DB.Model(&t).Updates(map[string]any{"status": model.TaskQueued, "error": truncate(redact.String(m.Error), 2000), "message": "retry scheduled"})
		h.Bus.Publish("task.progress", map[string]any{"task_id": t.ID, "server_id": s.serverID, "status": model.TaskQueued, "message": "retry scheduled"})
		return
	}
	h.DB.Model(&t).Updates(map[string]any{"status": status, "progress": 100, "result": model.J(m.Result),
		"error": truncate(redact.String(m.Error), 2000), "finished_at": now})
	h.Bus.Publish("task.progress", map[string]any{"task_id": t.ID, "server_id": s.serverID, "status": status, "progress": 100, "error": redact.String(m.Error), "result": m.Result, "kind": t.Kind})
	h.Bus.Publish("task.done", map[string]any{"task_id": t.ID, "server_id": s.serverID, "status": status, "kind": t.Kind})
	// dependent tasks may now run
	var deps []model.AgentTask
	h.DB.Where("server_id = ? AND status = ?", s.serverID, model.TaskQueued).Find(&deps)
	for i := range deps {
		if h.dependenciesDone(&deps[i]) {
			_ = h.DispatchTask(&deps[i])
		}
	}
}

// MonitorTasks enforces task timeouts and retries queued tasks.
func (h *Hub) MonitorTasks(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now().UTC()
		var running []model.AgentTask
		h.DB.Where("status IN ?", []string{model.TaskDispatched, model.TaskRunning}).Find(&running)
		for _, task := range running {
			start := task.DispatchedAt
			if task.StartedAt != nil {
				start = task.StartedAt
			}
			if start != nil && now.Sub(*start) > time.Duration(task.TimeoutSec+30)*time.Second {
				h.DB.Model(&task).Updates(map[string]any{"status": model.TaskTimeout, "finished_at": now, "error": "task timed out"})
				h.Bus.Publish("task.progress", map[string]any{"task_id": task.ID, "server_id": task.ServerID, "status": model.TaskTimeout})
				_ = h.CancelTask(&task)
			}
		}
		var queued []model.AgentTask
		h.DB.Where("status = ?", model.TaskQueued).Order("created_at").Limit(200).Find(&queued)
		for i := range queued {
			task := &queued[i]
			if h.dependencyFailed(task) {
				h.DB.Model(task).Updates(map[string]any{"status": model.TaskCancelled, "finished_at": now, "error": "a task it depends on did not succeed"})
				h.Bus.Publish("task.progress", map[string]any{"task_id": task.ID, "server_id": task.ServerID, "status": model.TaskCancelled})
				continue
			}
			if on, _ := h.Online(task.ServerID); !on || !h.dependenciesDone(task) {
				continue
			}
			backoff := time.Duration(1<<min(task.Attempts, 6)) * 5 * time.Second
			if task.DispatchedAt != nil && now.Sub(*task.DispatchedAt) < backoff {
				continue
			}
			_ = h.DispatchTask(task)
		}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// carrierNAT is 100.64.0.0/10 (RFC 6598): shared NAT space, not reachable from outside.
var carrierNAT = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

func isSharedNAT(ip net.IP) bool { return carrierNAT.Contains(ip) }
