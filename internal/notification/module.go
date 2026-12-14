// Package notification implements alert rules, the alert engine
// (deduplication, cooldown, quiet hours, maintenance suppression, resolve
// notifications), notification channels, in-app notifications and
// announcements.
package notification

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"text/template"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/notification/channel"
	"mahiru/pkg/secret"
)

// Event names.
var EventNames = []string{"server_offline", "server_recovered", "node_unhealthy", "core_stopped", "chain_failed", "high_latency",
	"high_loss", "egress_error", "cpu_high", "mem_high", "disk_high", "server_traffic_quota", "user_traffic_low", "plan_expiring",
	"server_expiring", "cert_expiring", "cert_renew_failed", "deploy_failed", "agent_upgrade_failed", "backup_failed", "abnormal_login",
	"ruleset_failed", "dns_withdrawn"}

// Engine evaluates alerts.
type Engine struct {
	d       *deps.Deps
	mu      sync.Mutex
	over    map[string]time.Time // threshold state: rule|server -> first exceeded
	lastRun map[string]time.Time
}

// Register mounts endpoints and starts the engine.
func Register(d *deps.Deps) *Engine {
	e := &Engine{d: d, over: map[string]time.Time{}, lastRun: map[string]time.Time{}}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.NotificationChannel]{
		Name: "notification-channels", Perm: "notifications",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: append([]string{"inapp"}, channel.Kinds()...), Required: true, List: true, Filter: true},
			{Name: "config", Type: crud.TJSON},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, ch *model.NotificationChannel) { ch.Enabled = true },
		Present: func(c *crud.Ctx, ch *model.NotificationChannel) any {
			cp := *ch
			cp.Config = secret.JSON[map[string]string]{V: maskConfig(ch.Kind, ch.Config.V)}
			return &cp
		},
		Validate: func(c *crud.Ctx, ch *model.NotificationChannel, old *model.NotificationChannel) error {
			if ch.Kind == "inapp" {
				return nil
			}
			var oldKind string
			var oldCfg map[string]string
			if old != nil {
				oldKind, oldCfg = old.Kind, old.Config.V
			}
			cfg, err := mergeConfig(ch.Kind, ch.Config.V, oldKind, oldCfg)
			if err != nil {
				return err
			}
			if _, err := channel.New(ch.Kind, cfg, channel.Options{}); err != nil {
				return httpx.InvalidField("config", err.Error())
			}
			ch.Config.V = cfg
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var rules []model.AlertRule
			if err := db.Where("CAST(channel_ids AS TEXT) LIKE ?", "%\""+id+"\"%").Limit(20).Find(&rules).Error; err != nil {
				return nil, err
			}
			var out []httpx.Reference
			for _, r := range rules {
				out = append(out, httpx.Reference{Type: "alert-rules", ID: r.ID, Name: r.Name})
			}
			return out, nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.AlertRule]{
		Name: "alert-rules", Perm: "alerts",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "event", Type: crud.TEnum, Enum: EventNames, Required: true, List: true, Filter: true},
			{Name: "condition", Type: crud.TJSON},
			{Name: "severity", Type: crud.TEnum, Enum: []string{"info", "warning", "critical"}, List: true, Filter: true},
			{Name: "channel_ids", Type: crud.TRefs, Ref: "notification-channels"},
			{Name: "cooldown_sec", Type: crud.TInt, Min: crud.I64(0)},
			{Name: "quiet_start", Type: crud.TString},
			{Name: "quiet_end", Type: crud.TString},
			{Name: "notify_resolve", Type: crud.TBool},
			{Name: "group_key", Type: crud.TString},
			{Name: "template", Type: crud.TCode},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
		},
		Defaults: func(c *crud.Ctx, r *model.AlertRule) {
			r.Enabled, r.Severity, r.CooldownSec, r.NotifyResolve = true, "warning", 1800, true
		},
		Validate: func(c *crud.Ctx, r *model.AlertRule, old *model.AlertRule) error {
			if r.Template != "" {
				if _, err := template.New("t").Option("missingkey=zero").Parse(r.Template); err != nil {
					return httpx.InvalidField("template", err.Error())
				}
			}
			if r.QuietStart != "" {
				if _, err := time.Parse("15:04", r.QuietStart); err != nil {
					return httpx.InvalidField("quiet_start", "use HH:MM")
				}
			}
			if r.QuietEnd != "" {
				if _, err := time.Parse("15:04", r.QuietEnd); err != nil {
					return httpx.InvalidField("quiet_end", "use HH:MM")
				}
			}
			if (r.QuietStart == "") != (r.QuietEnd == "") {
				if r.QuietStart == "" {
					return httpx.InvalidField("quiet_start", "quiet_start and quiet_end must both be set")
				}
				return httpx.InvalidField("quiet_end", "quiet_start and quiet_end must both be set")
			}
			if r.Condition.V.Metric != "" {
				switch r.Condition.V.Metric {
				case "cpu", "mem", "disk", "load1", "conns":
				default:
					return httpx.InvalidField("condition", "metric must be cpu, mem, disk, load1 or conns")
				}
			}
			if r.Condition.V.Op != "" {
				switch r.Condition.V.Op {
				case ">", ">=", "<", "<=":
				default:
					return httpx.InvalidField("condition", "op must be >, >=, < or <=")
				}
			}
			return nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.AlertEvent]{
		Name: "alert-events", Perm: "alerts", NoCreate: true,
		Fields: []crud.Field{
			{Name: "event", Type: crud.TString, List: true, Filter: true},
			{Name: "severity", Type: crud.TString, List: true, Filter: true},
			{Name: "subject", Type: crud.TString, List: true, Search: true},
			{Name: "message", Type: crud.TText},
			{Name: "ref_kind", Type: crud.TString, Filter: true},
			{Name: "ref_id", Type: crud.TString, Filter: true},
			{Name: "status", Type: crud.TEnum, Enum: []string{"firing", "resolved", "suppressed"}, List: true, Filter: true},
			{Name: "count", Type: crud.TInt, List: true},
			{Name: "fired_at", Type: crud.TTime, List: true, Sort: true, ReadOnly: true},
			{Name: "resolved_at", Type: crud.TTime, List: true, ReadOnly: true},
		},
		DefaultSort: "fired_at desc",
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Announcement]{
		Name: "announcements", Perm: "announcements", DefaultSort: "created_at desc",
		Fields: []crud.Field{
			{Name: "title", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "content", Type: crud.TText, Required: true},
			{Name: "pinned", Type: crud.TBool, List: true},
			{Name: "popup", Type: crud.TBool, List: true},
			{Name: "visible", Type: crud.TBool, List: true, Filter: true, Default: true},
			{Name: "audience", Type: crud.TEnum, Enum: []string{"all", "plan"}, List: true, Default: "all"},
			{Name: "audience_ids", Type: crud.TTags},
			{Name: "published_at", Type: crud.TTime, List: true, Sort: true},
			{Name: "expires_at", Type: crud.TTime},
		},
		Defaults: func(c *crud.Ctx, a *model.Announcement) {
			now := time.Now().UTC()
			a.Visible, a.Audience, a.PublishedAt = true, "all", &now
		},
	})
	a := d.Admin
	a.POST("/notification-channels/:id/test", auth.Perm("notifications:write"), httpx.Handler(e.test))
	a.GET("/notifications", httpx.Handler(e.inbox))
	a.POST("/notifications/read", httpx.Handler(e.markRead))
	a.GET("/alert-events/catalog", auth.Perm("alerts:read"), func(c *gin.Context) { httpx.OK(c, EventNames) })
	d.Bus.Handle("server.status", e.onServerStatus)
	d.Bus.Handle("server.metrics", e.onMetrics)
	d.Bus.Handle("deploy", e.onDeploy)
	d.Bus.Handle("alert.", e.onAlertTopic)
	d.Bus.Handle("deploy.chain", e.onChain)
	d.Bus.Handle("task.done", e.onTaskDone)
	d.Background(e.periodic)
	return e
}

// maskConfig returns a stored channel config as the API shows it: API field
// names, secret values replaced by the mask.
func maskConfig(kind string, stored map[string]string) map[string]string {
	out := channel.FromStored(kind, stored)
	for _, f := range channel.ConfigFields(kind) {
		if f.Type == channel.FieldSecret && out[f.Name] != "" {
			out[f.Name] = secret.Masked
		}
	}
	return out
}

// mergeConfig resolves masked secrets in a submitted config (API names)
// against the stored config of the same channel and returns the config to
// store. A masked secret is only reused while every destination field
// (address, host, server...) is unchanged; otherwise it must be entered
// again, so a stored credential is never sent somewhere new.
func mergeConfig(kind string, in map[string]string, oldKind string, oldStored map[string]string) (map[string]string, error) {
	cfg := channel.FromStored(kind, in)
	var old map[string]string
	if oldStored != nil && oldKind == kind {
		old = channel.FromStored(kind, oldStored)
	}
	fields := channel.ConfigFields(kind)
	// a masked destination (webhook url) stands for the stored, unchanged one
	for _, f := range fields {
		if f.Destination && f.Type == channel.FieldSecret && cfg[f.Name] == secret.Masked {
			if old == nil {
				return nil, httpx.InvalidField("config", f.Name+" must be entered")
			}
			cfg[f.Name] = old[f.Name]
		}
	}
	moved := ""
	for _, f := range fields {
		if f.Destination && (old == nil || channel.Normalized(kind, cfg, f.Name) != channel.Normalized(kind, old, f.Name)) {
			moved = f.Name
			break
		}
	}
	for _, f := range fields {
		if f.Type != channel.FieldSecret || cfg[f.Name] != secret.Masked {
			continue
		}
		if old == nil {
			return nil, httpx.InvalidField("config", f.Name+" must be entered")
		}
		if moved != "" {
			return nil, httpx.InvalidField("config", fmt.Sprintf("%s changed: enter %s again", moved, f.Name))
		}
		cfg[f.Name] = old[f.Name]
	}
	return channel.ToStored(kind, cfg), nil
}

// Fire records and dispatches an alert for event (idempotent per fingerprint).
func (e *Engine) Fire(event, severity, subject, message, refKind, refID string, data map[string]any) {
	var rules []model.AlertRule
	e.d.DB.Where("event = ? AND enabled = ?", event, true).Find(&rules)
	now := time.Now().UTC()
	fp := event + "|" + refKind + "|" + refID
	suppressed := e.inMaintenance(refKind, refID)
	if len(rules) == 0 {
		// no rule: still keep history (in-app only, default severity)
		e.record(nil, event, severity, subject, message, refKind, refID, fp, now, suppressed, data)
		return
	}
	for i := range rules {
		e.record(&rules[i], event, firstNonEmpty(rules[i].Severity, severity), subject, message, refKind, refID, fp+"|"+rules[i].ID, now, suppressed, data)
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (e *Engine) inMaintenance(kind, id string) bool {
	if kind != "server" || id == "" {
		return false
	}
	var s model.Server
	if e.d.DB.Select("id", "maintenance").Where("id = ?", id).Take(&s).Error != nil {
		return false
	}
	return s.Maintenance
}

func inQuiet(r *model.AlertRule, now time.Time) bool {
	if r == nil || r.QuietStart == "" || r.QuietEnd == "" {
		return false
	}
	s, err1 := time.Parse("15:04", r.QuietStart)
	en, err2 := time.Parse("15:04", r.QuietEnd)
	if err1 != nil || err2 != nil {
		return false
	}
	local := now.In(clock.Loc())
	cur := local.Hour()*60 + local.Minute()
	a, b := s.Hour()*60+s.Minute(), en.Hour()*60+en.Minute()
	if a <= b {
		return cur >= a && cur < b
	}
	return cur >= a || cur < b
}

func (e *Engine) record(r *model.AlertRule, event, severity, subject, message, refKind, refID, fp string, now time.Time, suppressed bool, data map[string]any) {
	var ev model.AlertEvent
	err := e.d.DB.Where("fingerprint = ? AND status IN ?", fp, []string{"firing", "suppressed"}).Order("fired_at desc").Take(&ev).Error
	if err == nil {
		// deduplicate: same incident still open
		e.d.DB.Model(&ev).Updates(map[string]any{"count": gorm.Expr("count + 1"), "message": truncate(message, 2000)})
		cooldown := 30 * time.Minute
		if r != nil && r.CooldownSec > 0 {
			cooldown = time.Duration(r.CooldownSec) * time.Second
		}
		if ev.NotifiedAt != nil && now.Sub(*ev.NotifiedAt) < cooldown {
			return
		}
	} else {
		status := "firing"
		if suppressed {
			status = "suppressed"
		}
		ev = model.AlertEvent{Event: event, Severity: severity, Subject: truncate(subject, 255), Message: truncate(message, 2000), RefKind: refKind,
			RefID: refID, Fingerprint: fp, Status: status, FiredAt: now, Count: 1}
		if r != nil {
			ev.RuleID = &r.ID
		}
		e.d.DB.Create(&ev)
		e.d.Bus.Publish("alert", map[string]any{"id": ev.ID, "event": event, "severity": severity, "subject": subject})
	}
	if suppressed || inQuiet(r, now) {
		return
	}
	e.notify(r, &ev, data, false)
}

// Resolve closes open incidents for a fingerprint prefix.
func (e *Engine) Resolve(event, refKind, refID string) {
	fp := event + "|" + refKind + "|" + refID
	e.resolve(e.d.DB.Where("(fingerprint = ? OR fingerprint LIKE ?) AND status IN ?", fp, fp+"|%", []string{"firing", "suppressed"}))
}

// resolveRule closes the open incident of one rule only.
func (e *Engine) resolveRule(r *model.AlertRule, refKind, refID string) {
	fp := r.Event + "|" + refKind + "|" + refID + "|" + r.ID
	e.resolve(e.d.DB.Where("fingerprint = ? AND status IN ?", fp, []string{"firing", "suppressed"}))
}

func (e *Engine) resolve(q *gorm.DB) {
	var evs []model.AlertEvent
	q.Find(&evs)
	now := time.Now().UTC()
	for i := range evs {
		ev := &evs[i]
		// read before Updates, which also sets the fields of ev
		firing := ev.Status == "firing"
		e.d.DB.Model(ev).Updates(map[string]any{"status": "resolved", "resolved_at": now})
		if ev.RuleID != nil && firing {
			var r model.AlertRule
			if e.d.DB.Where("id = ?", *ev.RuleID).Take(&r).Error == nil && r.NotifyResolve && !inQuiet(&r, now) {
				e.notify(&r, ev, nil, true)
			}
		}
	}
}

type templateEvent struct {
	*model.AlertEvent
}

func (te templateEvent) String() string {
	if te.AlertEvent == nil {
		return ""
	}
	return te.AlertEvent.Event
}

type templateContext struct {
	Title    string
	Subject  string
	Message  string
	Severity string
	RefKind  string
	RefID    string
	FiredAt  time.Time
	Count    int
	Event    templateEvent
	Data     map[string]any
	Resolved bool
}

func renderCustom(tpl, title, sev string, ev *model.AlertEvent, data map[string]any, resolved bool) (string, bool) {
	t, err := template.New("t").Option("missingkey=zero").Parse(tpl)
	if err != nil {
		return "", false
	}
	msg := ""
	if data != nil {
		if s, ok := data["message"].(string); ok {
			msg = s
		}
	}
	if msg == "" && ev != nil {
		msg = ev.Message
	}
	ctx := templateContext{
		Title:    title,
		Subject:  title,
		Message:  msg,
		Severity: sev,
		Event:    templateEvent{AlertEvent: ev},
		Data:     data,
		Resolved: resolved,
	}
	if ev != nil {
		ctx.RefKind = ev.RefKind
		ctx.RefID = ev.RefID
		ctx.FiredAt = ev.FiredAt
		ctx.Count = ev.Count
		if ctx.Subject == "" {
			ctx.Subject = ev.Subject
		}
	}
	var buf bytes.Buffer
	if t.Execute(&buf, ctx) != nil || buf.Len() >= 4096 {
		return "", false
	}
	return buf.String(), true
}

func (e *Engine) notify(r *model.AlertRule, ev *model.AlertEvent, data map[string]any, resolved bool) {
	title := "[" + SeverityName(ev.Severity) + "] " + ev.Subject
	body := ev.Message
	sev := ev.Severity
	if resolved {
		title, sev = "[已恢复] "+ev.Subject, "resolved"
	}
	if r != nil && r.Template != "" {
		if rendered, ok := renderCustom(r.Template, title, sev, ev, data, resolved); ok {
			body = rendered
		}
	}
	// in-app notification for administrators always
	e.d.DB.Create(&model.InAppNotification{RecipientKind: "all_admins", Title: truncate(title, 255), Body: truncate(body, 4000), Severity: sev})
	// the Telegram bot pushes it to bound administrators (its 通知推送 switches decide)
	e.d.Bus.Publish("notify", map[string]any{"event": ev.Event, "title": title, "body": body, "severity": sev, "resolved": resolved})
	var chans []model.NotificationChannel
	if r != nil && len(r.ChannelIDs.V) > 0 {
		e.d.DB.Where("id IN ? AND enabled = ?", r.ChannelIDs.V, true).Find(&chans)
	}
	for _, ch := range chans {
		if ch.Kind == "inapp" {
			continue
		}
		go func(ch model.NotificationChannel) {
			s, err := channel.New(ch.Kind, ch.Config.V, channel.Options{})
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				err = s.Send(ctx, channel.Message{Title: title, Body: body, Severity: sev})
				cancel()
			}
			if err != nil {
				slog.Warn("notification failed", "channel", ch.Name, "err", err)
			}
		}(ch)
	}
	now := time.Now().UTC()
	e.d.DB.Model(ev).Update("notified_at", now)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (e *Engine) onServerStatus(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	sid, _ := m["server_id"].(string)
	name, _ := m["name"].(string)
	switch m["status"] {
	case model.ServerOffline:
		e.Fire("server_offline", "critical", "服务器 "+name+" 离线", "没有收到 "+name+" 的心跳", "server", sid, m)
	case model.ServerOnline:
		if prev, _ := m["previous"].(string); prev == model.ServerOffline {
			e.Resolve("server_offline", "server", sid)
			e.Fire("server_recovered", "info", "服务器 "+name+" 已恢复", name+" 重新上线", "server", sid, m)
			// server_recovered is a one-shot recovery record, not an ongoing outage:
			// close its history rows quietly without calling e.Resolve (which would
			// emit a duplicate "[已恢复]" notification).
			now := time.Now().UTC()
			fp := "server_recovered|server|" + sid
			e.d.DB.Model(&model.AlertEvent{}).
				Where("(fingerprint = ? OR fingerprint LIKE ?) AND status IN ?", fp, fp+"|%", []string{"firing", "suppressed"}).
				Updates(map[string]any{"status": "resolved", "resolved_at": now})
		}
	}
}

// onMetrics evaluates threshold rules with a minimum duration.
func (e *Engine) onMetrics(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	sid, _ := m["server_id"].(string)
	mm, ok := m["metrics"].(agentproto.Metrics)
	if !ok {
		return
	}
	e.EvaluateMetrics(sid, mm, m)
}

// EvaluateMetrics evaluates all metric threshold rules for server sid.
func (e *Engine) EvaluateMetrics(sid string, mm agentproto.Metrics, data map[string]any) {
	var all []model.AlertRule
	e.d.DB.Where("enabled = ? AND (event IN ? OR CAST(condition AS TEXT) LIKE ?)", true, []string{"cpu_high", "mem_high", "disk_high"}, "%\"metric\"%").Find(&all)
	if len(all) == 0 {
		return
	}
	var memPct, diskPct float64
	if mm.MemTotal > 0 {
		memPct = float64(mm.MemUsed) * 100 / float64(mm.MemTotal)
	}
	if mm.DiskTotal > 0 {
		diskPct = float64(mm.DiskUsed) * 100 / float64(mm.DiskTotal)
	}
	vals := map[string]float64{
		"cpu":   mm.CPU,
		"mem":   memPct,
		"disk":  diskPct,
		"load1": mm.Load1,
		"conns": float64(mm.TCPConns + mm.UDPConns),
	}
	now := time.Now()
	// each rule fires and resolves only its own incident: two rules on one
	// metric (warning at 80, critical at 95) have different thresholds
	for i := range all {
		r := &all[i]
		metric := ruleMetric(r)
		val, ok := vals[metric]
		if !ok {
			continue
		}
		cond := r.Condition.V
		op := cond.Op
		if op == "" {
			op = ">="
		}
		th := cond.Threshold
		if th <= 0 && (op == ">" || op == ">=") && (metric == "cpu" || metric == "mem" || metric == "disk") {
			th = 90
		}
		key := r.ID + "|" + sid
		e.mu.Lock()
		if matchMetricOp(val, op, th) {
			first, ok := e.over[key]
			if !ok {
				e.over[key] = now
				first = now
			}
			dur := time.Duration(cond.DurationSec) * time.Second
			e.mu.Unlock()
			if now.Sub(first) >= dur {
				e.record(r, r.Event, firstNonEmpty(r.Severity, "warning"), formatMetricSubject(e.serverName(sid), metric, val),
					fmt.Sprintf("当前 %.1f，阈值 %.1f", val, th), "server", sid, r.Event+"|server|"+sid+"|"+r.ID, time.Now().UTC(), e.inMaintenance("server", sid), data)
			}
		} else {
			delete(e.over, key)
			e.mu.Unlock()
			e.resolveRule(r, "server", sid)
		}
	}
}

func ruleMetric(r *model.AlertRule) string {
	if r.Condition.V.Metric != "" {
		return r.Condition.V.Metric
	}
	switch r.Event {
	case "cpu_high":
		return "cpu"
	case "mem_high":
		return "mem"
	case "disk_high":
		return "disk"
	}
	return ""
}

func matchMetricOp(val float64, op string, th float64) bool {
	switch op {
	case ">":
		return val > th
	case "<":
		return val < th
	case "<=":
		return val <= th
	default: // ">=" or ""
		return val >= th
	}
}

func formatMetricSubject(serverName, metric string, val float64) string {
	switch metric {
	case "load1":
		return fmt.Sprintf("服务器 %s 负载 %.2f", serverName, val)
	case "conns":
		return fmt.Sprintf("服务器 %s 连接数 %.0f", serverName, val)
	default:
		return fmt.Sprintf("服务器 %s %s %.0f%%", serverName, metricLabel(metric), val)
	}
}

func (e *Engine) onDeploy(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	sid, _ := m["server_id"].(string)
	if st, _ := m["status"].(string); st == "failed" || st == "rolled_back" {
		msg, _ := m["error"].(string)
		e.Fire("deploy_failed", "critical", "服务器 "+e.serverName(sid)+" 配置下发失败", msg, "server", sid, m)
	} else if st == "applied" {
		e.Resolve("deploy_failed", "server", sid)
	}
}

func (e *Engine) onChain(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	cid, _ := m["chain_id"].(string)
	switch m["status"] {
	case model.ChainPartialFail, model.ChainError, model.ChainRollingBack:
		msg, _ := m["error"].(string)
		e.Fire("chain_failed", "critical", "转发链 "+e.chainName(cid)+" 部署失败", msg, "chain", cid, m)
	case model.ChainActive:
		e.Resolve("chain_failed", "chain", cid)
	}
}

func (e *Engine) onTaskDone(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	if m["kind"] != "agent.upgrade" {
		return
	}
	sid, _ := m["server_id"].(string)
	switch m["status"] {
	case model.TaskSucceeded:
		e.Resolve("agent_upgrade_failed", "server", sid)
	case model.TaskFailed:
		// a cancelled upgrade was an administrator's choice, not a failure
		e.Fire("agent_upgrade_failed", "warning", "服务器 "+e.serverName(sid)+" 的 Agent 升级失败", fmt.Sprint(m["error"]), "server", sid, m)
	}
}

// onAlertTopic maps "alert.<x>" events published by other modules.
func (e *Engine) onAlertTopic(ev events.Event) {
	m, _ := ev.Data.(map[string]any)
	switch ev.Topic {
	case "alert.certificate_failed":
		id, _ := m["certificate_id"].(string)
		e.Fire("cert_renew_failed", "critical", "证书签发失败", fmt.Sprint(m["error"]), "certificate", id, m)
	case "alert.certificate_expiring":
		id, _ := m["certificate_id"].(string)
		e.Fire("cert_expiring", "warning", fmt.Sprintf("证书 %v 即将过期", m["name"]), fmt.Sprintf("有效期至 %v", m["not_after"]), "certificate", id, m)
	case "alert.ruleset_failed":
		id, _ := m["rule_set_id"].(string)
		e.Fire("ruleset_failed", "warning", fmt.Sprintf("规则集 %v 更新失败", m["name"]), fmt.Sprint(m["error"]), "rule_set", id, m)
	case "alert.dns_withdrawn":
		id, _ := m["record_id"].(string)
		e.Fire("dns_withdrawn", "warning", "服务器离线，DNS 记录已撤下", e.serverName(fmt.Sprint(m["server_id"])), "dns_record", id, m)
	case "alert.backup_failed":
		e.Fire("backup_failed", "critical", "备份失败", fmt.Sprint(m["error"]), "backup", fmt.Sprint(m["backup_id"]), m)
	case "alert.node_unhealthy":
		id, _ := m["node_id"].(string)
		e.Fire("node_unhealthy", "warning", fmt.Sprintf("节点 %v 不健康", m["name"]), fmt.Sprint(m["error"]), "node", id, m)
	case "alert.node_healthy":
		id, _ := m["node_id"].(string)
		e.Resolve("node_unhealthy", "node", id)
	}
}

// periodic checks expiry, quotas and abnormal logins.
func (e *Engine) periodic(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.checkPeriodic(time.Now().UTC())
	}
}

// checkPeriodic runs one pass of the periodic checks at now: abnormal logins
// on every pass, expiry and quotas at most once an hour.
func (e *Engine) checkPeriodic(now time.Time) {
	// abnormal logins: many failures from one IP in 10 minutes
	type row struct {
		IP string
		N  int
	}
	var rows []row
	e.d.DB.Model(&model.LoginLog{}).Select("ip, COUNT(*) AS n").Where("success = ? AND at > ?", false, now.Add(-10*time.Minute)).
		Group("ip").Having("COUNT(*) >= ?", 10).Scan(&rows)
	for _, r := range rows {
		e.Fire("abnormal_login", "critical", "来自 "+r.IP+" 的多次登录失败", fmt.Sprintf("10 分钟内失败 %d 次", r.N), "ip", r.IP, nil)
	}
	e.mu.Lock()
	last := e.lastRun["hourly"]
	due := now.Sub(last) > time.Hour
	if due {
		e.lastRun["hourly"] = now
	}
	e.mu.Unlock()
	if !due {
		return
	}
	var rules []model.AlertRule
	e.d.DB.Where("enabled = ? AND event IN ?", true, []string{"plan_expiring", "server_expiring", "user_traffic_low", "server_traffic_quota"}).Find(&rules)
	// each rule fires and resolves only its own incidents: two rules on one
	// event (30 and 3 days before expiry) have different conditions
	for i := range rules {
		r := &rules[i]
		days := r.Condition.V.DaysBefore
		if days <= 0 {
			days = 3
		}
		switch r.Event {
		case "server_expiring":
			match := func() *gorm.DB {
				return e.d.DB.Model(&model.Server{}).Where("expire_at IS NOT NULL AND expire_at < ? AND expire_at > ?", now.AddDate(0, 0, days), now)
			}
			var ss []model.Server
			match().Find(&ss)
			for _, s := range ss {
				e.fireRule(r, "服务器 "+s.Name+" 即将到期", s.ExpireAt.Format("2006-01-02"), "server", s.ID)
			}
			// expired (not renewed): closed without an "[已恢复]" message
			e.resolveCleared(r, "server", match, func() *gorm.DB {
				return e.d.DB.Model(&model.Server{}).Where("expire_at IS NOT NULL AND expire_at <= ?", now)
			})
		case "plan_expiring":
			match := func() *gorm.DB {
				return e.d.DB.Model(&model.UserEntitlement{}).Where("status = ? AND expires_at IS NOT NULL AND expires_at < ? AND expires_at > ?", model.EntActive, now.AddDate(0, 0, days), now)
			}
			var ents []model.UserEntitlement
			match().Limit(500).Find(&ents)
			for _, en := range ents {
				e.fireRule(r, "用户 "+e.userName(en.UserID)+" 的套餐 "+en.Snapshot.V.Name+" 即将到期", en.ExpiresAt.Format("2006-01-02"), "entitlement", en.ID)
			}
			e.resolveCleared(r, "entitlement", match, func() *gorm.DB {
				return e.d.DB.Model(&model.UserEntitlement{}).Where("status = ? OR (expires_at IS NOT NULL AND expires_at <= ?)", model.EntExpired, now)
			})
		case "user_traffic_low":
			pct := r.Condition.V.Percent
			if pct <= 0 {
				pct = 10
			}
			match := func() *gorm.DB {
				return e.d.DB.Model(&model.UserEntitlement{}).Where("status = ? AND unlimited = ? AND traffic_limit > 0 AND (traffic_limit - used_up - used_down) * 100 < traffic_limit * ?", model.EntActive, false, pct)
			}
			var ents []model.UserEntitlement
			match().Limit(500).Find(&ents)
			for _, en := range ents {
				e.fireRule(r, fmt.Sprintf("用户 %s 的剩余流量不足 %d%%", e.userName(en.UserID), pct), en.Snapshot.V.Name, "entitlement", en.ID)
			}
			e.resolveCleared(r, "entitlement", match, nil)
		case "server_traffic_quota":
			pct := r.Condition.V.Percent
			if pct <= 0 {
				pct = 90
			}
			match := func() *gorm.DB {
				return e.d.DB.Model(&model.Server{}).Where("monthly_quota_bytes > 0 AND quota_used_bytes * 100 >= monthly_quota_bytes * ?", pct)
			}
			var ss []model.Server
			match().Find(&ss)
			for _, s := range ss {
				e.fireRule(r, fmt.Sprintf("服务器 %s 本月流量已用 %d%%", s.Name, s.QuotaUsedBytes*100/s.MonthlyQuotaBytes), "", "server", s.ID)
			}
			e.resolveCleared(r, "server", match, nil)
		}
	}
}

// fireRule records an alert for one rule only (Fire would record it for
// every rule of the event, whatever their own conditions).
func (e *Engine) fireRule(r *model.AlertRule, subject, message, refKind, refID string) {
	e.record(r, r.Event, firstNonEmpty(r.Severity, "warning"), subject, message, refKind, refID,
		r.Event+"|"+refKind+"|"+refID+"|"+r.ID, time.Now().UTC(), e.inMaintenance(refKind, refID), nil)
}

// resolveCleared resolves the open incidents of rule r whose subject no
// longer matches the rule's condition (match: the rows that do), or no
// longer exists. Only the open subjects are checked, so the limit on the
// firing query never resolves a match it did not load. Subjects in lapsed
// (an expiry warning whose subject actually expired) are closed quietly:
// nothing recovered.
func (e *Engine) resolveCleared(r *model.AlertRule, refKind string, match, lapsed func() *gorm.DB) {
	var open []string
	e.d.DB.Model(&model.AlertEvent{}).Where("rule_id = ? AND event = ? AND ref_kind = ? AND status IN ?", r.ID, r.Event, refKind, []string{"firing", "suppressed"}).
		Distinct().Pluck("ref_id", &open)
	if len(open) == 0 {
		return
	}
	var still []string
	match().Where("id IN ?", open).Pluck("id", &still)
	keep := make(map[string]bool, len(still))
	for _, id := range still {
		keep[id] = true
	}
	gone := map[string]bool{}
	if lapsed != nil {
		var ids []string
		lapsed().Where("id IN ?", open).Pluck("id", &ids)
		for _, id := range ids {
			gone[id] = true
		}
	}
	for _, id := range open {
		switch {
		case keep[id]:
		case gone[id]:
			fp := r.Event + "|" + refKind + "|" + id + "|" + r.ID
			e.d.DB.Model(&model.AlertEvent{}).Where("fingerprint = ? AND status IN ?", fp, []string{"firing", "suppressed"}).
				Updates(map[string]any{"status": "resolved", "resolved_at": time.Now().UTC()})
		default:
			e.resolveRule(r, refKind, id)
		}
	}
}

func (e *Engine) test(c *gin.Context) error {
	var ch model.NotificationChannel
	if err := e.d.DB.Where("id = ?", c.Param("id")).Take(&ch).Error; err != nil {
		return err
	}
	if ch.Kind == "inapp" {
		e.d.DB.Create(&model.InAppNotification{RecipientKind: "all_admins", Title: "Mahiru 测试通知", Body: "站内通知正常。", Severity: "info"})
		httpx.OK(c, gin.H{"ok": true})
		return nil
	}
	s, err := channel.New(ch.Kind, ch.Config.V, channel.Options{})
	if err == nil {
		err = s.Send(c.Request.Context(), channel.Message{Title: "Mahiru 测试通知", Body: "看到这条消息说明通知渠道可用。", Severity: "info"})
	}
	audit.Record(c.Request.Context(), e.d.DB, audit.Entry{Action: "notification-channels.test", ResourceType: "notification-channels", ResourceID: ch.ID, Err: err})
	if err != nil {
		httpx.OK(c, gin.H{"ok": false, "error": err.Error()})
		return nil
	}
	httpx.OK(c, gin.H{"ok": true})
	return nil
}

func (e *Engine) inbox(c *gin.Context) error {
	p := auth.FromGin(c)
	var rows []model.InAppNotification
	e.d.DB.Where("(recipient_kind = ? AND recipient_id = ?) OR recipient_kind = ?", "admin", p.ID, "all_admins").Order("created_at desc").Limit(100).Find(&rows)
	var unread int64
	e.d.DB.Model(&model.InAppNotification{}).Where("((recipient_kind = ? AND recipient_id = ?) OR recipient_kind = ?) AND read_at IS NULL", "admin", p.ID, "all_admins").Count(&unread)
	httpx.OK(c, gin.H{"items": rows, "unread": unread})
	return nil
}

func (e *Engine) markRead(c *gin.Context) error {
	p := auth.FromGin(c)
	if p == nil {
		return httpx.Unauthenticated("authentication required")
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	_ = httpx.Bind(c, &in)
	q := e.d.DB.Model(&model.InAppNotification{}).
		Where("read_at IS NULL AND ((recipient_kind = ? AND (recipient_id = ? OR recipient_id = '')) OR recipient_kind = ?)", "admin", p.ID, "all_admins")
	if len(in.IDs) > 0 {
		q = q.Where("id IN ?", in.IDs)
	}
	if err := q.Update("read_at", time.Now().UTC()).Error; err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

// serverName, chainName and userName name what an alert is about: alerts are
// read by people (and sent to chats), so they never carry internal ids.
func (e *Engine) serverName(id string) string {
	var s model.Server
	if id != "" && e.d.DB.Select("name").Where("id = ?", id).Take(&s).Error == nil && s.Name != "" {
		return s.Name
	}
	return "（已删除）"
}

func (e *Engine) chainName(id string) string {
	var c model.ForwardChain
	if id != "" && e.d.DB.Select("name").Where("id = ?", id).Take(&c).Error == nil && c.Name != "" {
		return c.Name
	}
	return "（已删除）"
}

func (e *Engine) userName(id string) string {
	var u model.User
	if id != "" && e.d.DB.Select("username").Where("id = ?", id).Take(&u).Error == nil && u.Username != "" {
		return u.Username
	}
	return "（已删除）"
}

// metricLabel names a metric alert ("cpu_high" / "cpu" → "CPU").
func metricLabel(event string) string {
	switch event {
	case "cpu_high", "cpu":
		return "CPU"
	case "mem_high", "mem":
		return "内存"
	case "disk_high", "disk":
		return "磁盘"
	case "load1":
		return "负载"
	case "conns":
		return "连接数"
	}
	return event
}

// SeverityName is the Chinese tag of an alert severity in notification titles.
func SeverityName(sev string) string {
	switch sev {
	case "critical":
		return "严重"
	case "warning":
		return "警告"
	case "info":
		return "提示"
	case "resolved":
		return "已恢复"
	}
	return sev
}
