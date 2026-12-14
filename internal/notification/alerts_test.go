package notification

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/config"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/notification/channel"
	"mahiru/pkg/secret"
)

// hookMsg is one delivery received by the test webhook.
type hookMsg struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Severity string `json:"severity"`
}

type hook struct {
	srv *httptest.Server
	got chan hookMsg
}

// newHook starts a webhook receiver and returns it with an enabled webhook
// channel pointing at it.
func newHook(t *testing.T, e *Engine) (*hook, *model.NotificationChannel) {
	t.Helper()
	h := &hook{got: make(chan hookMsg, 32)}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m hookMsg
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Errorf("webhook body: %v", err)
		}
		h.got <- m
	}))
	t.Cleanup(h.srv.Close)
	ch := &model.NotificationChannel{Name: "test-hook", Kind: channel.KindWebhook, Enabled: true,
		Config: secret.JSON[map[string]string]{V: channel.ToStored(channel.KindWebhook, map[string]string{"url": h.srv.URL + "/alert", "allow_private": "true"})}}
	if err := e.d.DB.Create(ch).Error; err != nil {
		t.Fatal(err)
	}
	return h, ch
}

// next waits for the next delivery (sent asynchronously by the engine).
func (h *hook) next(t *testing.T) hookMsg {
	t.Helper()
	select {
	case m := <-h.got:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook delivery")
		return hookMsg{}
	}
}

// none checks nothing else was delivered. Deliveries are dispatched before
// notify returns, so a short grace period is enough.
func (h *hook) none(t *testing.T) {
	t.Helper()
	select {
	case m := <-h.got:
		t.Fatalf("unexpected webhook delivery: %+v", m)
	case <-time.After(150 * time.Millisecond):
	}
}

func addRule(t *testing.T, e *Engine, r model.AlertRule) *model.AlertRule {
	t.Helper()
	if r.Severity == "" {
		r.Severity = "warning"
	}
	r.Enabled, r.NotifyResolve = true, true
	if err := e.d.DB.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	return &r
}

func addServer(t *testing.T, e *Engine, name string) string {
	t.Helper()
	s := model.Server{Name: name, Status: model.ServerOnline}
	if err := e.d.DB.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// inApp counts in-app notifications: notify writes one synchronously, so it
// tells whether an alert was notified at all.
func inApp(e *Engine) int64 {
	var n int64
	e.d.DB.Model(&model.InAppNotification{}).Count(&n)
	return n
}

func alertEvents(e *Engine, event string) []model.AlertEvent {
	var evs []model.AlertEvent
	e.d.DB.Where("event = ?", event).Order("fired_at, created_at").Find(&evs)
	return evs
}

func serverStatus(e *Engine, sid, name, status, previous string) {
	e.onServerStatus(events.Event{Topic: "server.status", Data: map[string]any{"server_id": sid, "name": name, "status": status, "previous": previous}})
}

// A server going offline fires the rule and reaches its webhook; repeated
// offline reports are one incident (deduplicated, cooldown respected) until
// the cooldown is over; coming back online resolves it with a resolve
// notification, and a later outage is a new incident.
func TestServerOfflineAlertLifecycle(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	rule := addRule(t, e, model.AlertRule{Name: "offline", Event: "server_offline", Severity: "critical", CooldownSec: 1800,
		ChannelIDs: model.J([]string{ch.ID})})
	sid := addServer(t, e, "tokyo-1")

	serverStatus(e, sid, "tokyo-1", model.ServerOffline, model.ServerOnline)
	m := h.next(t)
	if m.Title != "[严重] 服务器 tokyo-1 离线" || m.Severity != "critical" || m.Body != "没有收到 tokyo-1 的心跳" {
		t.Fatalf("delivery: %+v", m)
	}
	evs := alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Status != "firing" || evs[0].Count != 1 || evs[0].RuleID == nil || *evs[0].RuleID != rule.ID ||
		evs[0].RefKind != "server" || evs[0].RefID != sid || evs[0].Severity != "critical" || evs[0].NotifiedAt == nil {
		t.Fatalf("event: %+v", evs)
	}
	if inApp(e) != 1 {
		t.Fatalf("in-app notifications: %d", inApp(e))
	}

	// still offline: same incident, counted, not notified again within the cooldown
	serverStatus(e, sid, "tokyo-1", model.ServerOffline, model.ServerOffline)
	evs = alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Count != 2 || evs[0].Status != "firing" {
		t.Fatalf("deduplicated event: %+v", evs)
	}
	if inApp(e) != 1 {
		t.Fatal("notified again within the cooldown")
	}
	h.none(t)

	// cooldown over: notified again, still one incident
	e.d.DB.Model(&model.AlertEvent{}).Where("id = ?", evs[0].ID).Update("notified_at", time.Now().UTC().Add(-31*time.Minute))
	serverStatus(e, sid, "tokyo-1", model.ServerOffline, model.ServerOffline)
	if m := h.next(t); m.Title != "[严重] 服务器 tokyo-1 离线" {
		t.Fatalf("repeat delivery: %+v", m)
	}
	evs = alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Count != 3 || inApp(e) != 2 {
		t.Fatalf("after cooldown: %+v (in-app %d)", evs, inApp(e))
	}

	// back online: resolved, resolve notification sent
	serverStatus(e, sid, "tokyo-1", model.ServerOnline, model.ServerOffline)
	m = h.next(t)
	if m.Title != "[已恢复] 服务器 tokyo-1 离线" || m.Severity != "resolved" {
		t.Fatalf("resolve delivery: %+v", m)
	}
	evs = alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Status != "resolved" || evs[0].ResolvedAt == nil {
		t.Fatalf("resolved event: %+v", evs)
	}
	// the recovery itself is kept as history (no rule: in-app only)
	if rec := alertEvents(e, "server_recovered"); len(rec) != 1 || rec[0].Status != "resolved" || rec[0].RuleID != nil {
		t.Fatalf("recovery event: %+v", rec)
	}
	h.none(t)

	// online again without having been offline: nothing happens
	before := inApp(e)
	serverStatus(e, sid, "tokyo-1", model.ServerOnline, model.ServerOnline)
	if inApp(e) != before || len(alertEvents(e, "server_recovered")) != 1 {
		t.Fatal("an online heartbeat produced an alert")
	}

	// a new outage is a new incident, notified at once
	serverStatus(e, sid, "tokyo-1", model.ServerOffline, model.ServerOnline)
	if m := h.next(t); m.Severity != "critical" {
		t.Fatalf("new incident delivery: %+v", m)
	}
	evs = alertEvents(e, "server_offline")
	if len(evs) != 2 || evs[1].Status != "firing" || evs[1].Count != 1 {
		t.Fatalf("new incident: %+v", evs)
	}
	h.none(t)
}

// A rule template shapes the delivered body; resolve notifications can be
// switched off per rule.
func TestAlertTemplateAndNoResolveNotification(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	rule := addRule(t, e, model.AlertRule{Name: "deploy", Event: "deploy_failed", Severity: "critical",
		ChannelIDs: model.J([]string{ch.ID}), Template: "{{.Event.Subject}} | {{.Data.error}}"})
	e.d.DB.Model(rule).Update("notify_resolve", false)
	sid := addServer(t, e, "osaka-1")

	e.onDeploy(events.Event{Topic: "deploy", Data: map[string]any{"server_id": sid, "status": "failed", "error": "xray: bad config"}})
	if m := h.next(t); m.Body != "服务器 osaka-1 配置下发失败 | xray: bad config" {
		t.Fatalf("templated body: %+v", m)
	}
	e.onDeploy(events.Event{Topic: "deploy", Data: map[string]any{"server_id": sid, "status": "applied"}})
	if s := status(t, e, "deploy_failed"); s != "resolved" {
		t.Fatalf("applied deploy: %s", s)
	}
	h.none(t)
}

// Disabled rules and disabled channels deliver nothing; the alert is still
// kept as history.
func TestDisabledRuleAndChannelDeliverNothing(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	rule := addRule(t, e, model.AlertRule{Name: "offline", Event: "server_offline", ChannelIDs: model.J([]string{ch.ID})})
	e.d.DB.Model(rule).Update("enabled", false)
	sid := addServer(t, e, "s1")

	serverStatus(e, sid, "s1", model.ServerOffline, model.ServerOnline)
	evs := alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].RuleID != nil || evs[0].Status != "firing" {
		t.Fatalf("history without an enabled rule: %+v", evs)
	}
	h.none(t)

	e.d.DB.Model(rule).Update("enabled", true)
	e.d.DB.Model(ch).Update("enabled", false)
	sid2 := addServer(t, e, "s2")
	serverStatus(e, sid2, "s2", model.ServerOffline, model.ServerOnline)
	var ev model.AlertEvent
	if err := e.d.DB.Where("ref_id = ?", sid2).Take(&ev).Error; err != nil || ev.RuleID == nil || ev.NotifiedAt == nil {
		t.Fatalf("rule event: %+v %v", ev, err)
	}
	h.none(t)
}

// A server in maintenance records its alerts as suppressed and notifies
// nobody, neither when firing nor when resolving.
func TestMaintenanceSuppressesAlerts(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "offline", Event: "server_offline", ChannelIDs: model.J([]string{ch.ID})})
	sid := addServer(t, e, "s1")
	e.d.DB.Model(&model.Server{}).Where("id = ?", sid).Update("maintenance", true)

	serverStatus(e, sid, "s1", model.ServerOffline, model.ServerOnline)
	evs := alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Status != "suppressed" || evs[0].NotifiedAt != nil {
		t.Fatalf("suppressed event: %+v", evs)
	}
	serverStatus(e, sid, "s1", model.ServerOnline, model.ServerOffline)
	if evs = alertEvents(e, "server_offline"); evs[0].Status != "resolved" {
		t.Fatalf("suppressed event not resolved: %+v", evs)
	}
	if inApp(e) != 0 {
		t.Fatalf("in-app notifications: %d", inApp(e))
	}
	h.none(t)
}

func TestQuietHours(t *testing.T) {
	loc := clock.Loc()
	at := func(hh, mm int) time.Time { return time.Date(2026, 12, 2, hh, mm, 0, 0, loc) }
	night := &model.AlertRule{QuietStart: "23:00", QuietEnd: "07:00"}
	day := &model.AlertRule{QuietStart: "12:00", QuietEnd: "13:30"}
	for _, tc := range []struct {
		r    *model.AlertRule
		t    time.Time
		want bool
	}{
		{night, at(23, 0), true}, {night, at(2, 0), true}, {night, at(6, 59), true}, {night, at(7, 0), false}, {night, at(22, 59), false},
		{day, at(12, 0), true}, {day, at(13, 29), true}, {day, at(13, 30), false}, {day, at(11, 59), false},
		{&model.AlertRule{QuietStart: "23:00"}, at(23, 30), false}, {nil, at(23, 30), false},
	} {
		if got := inQuiet(tc.r, tc.t); got != tc.want {
			t.Errorf("inQuiet(%v, %s) = %v", tc.r, tc.t.Format("15:04"), got)
		}
	}

	// Verify UTC timestamp is converted into clock.Loc() before checking quiet hours
	prevZone := clock.Loc().String()
	if err := clock.SetZone("Asia/Shanghai"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clock.SetZone(prevZone) })
	// 15:30 UTC == 23:30 Asia/Shanghai (inside 23:00-07:00 local quiet window)
	utc1530 := time.Date(2026, 12, 2, 15, 30, 0, 0, time.UTC)
	if !inQuiet(night, utc1530) {
		t.Fatal("15:30 UTC should be inside 23:00-07:00 Asia/Shanghai quiet hours")
	}

	// during quiet hours the alert is recorded but not notified
	e := engineDB(t)
	h, ch := newHook(t, e)
	now := time.Now().In(clock.Loc())
	addRule(t, e, model.AlertRule{Name: "offline", Event: "server_offline", ChannelIDs: model.J([]string{ch.ID}),
		QuietStart: now.Add(-time.Hour).Format("15:04"), QuietEnd: now.Add(time.Hour).Format("15:04")})
	sid := addServer(t, e, "s1")
	serverStatus(e, sid, "s1", model.ServerOffline, model.ServerOnline)
	evs := alertEvents(e, "server_offline")
	if len(evs) != 1 || evs[0].Status != "firing" || evs[0].NotifiedAt != nil || inApp(e) != 0 {
		t.Fatalf("quiet hours: %+v (in-app %d)", evs, inApp(e))
	}
	h.none(t)
}

func metrics(e *Engine, sid string, m agentproto.Metrics) {
	e.onMetrics(events.Event{Topic: "server.metrics", Data: map[string]any{"server_id": sid, "metrics": m}})
}

// Threshold rules fire only after the value stayed at or above the
// threshold for the rule's duration, and resolve when it drops below.
func TestMetricThresholdRules(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	cpu := addRule(t, e, model.AlertRule{Name: "cpu", Event: "cpu_high", Severity: "warning", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{Threshold: 80, DurationSec: 300})})
	addRule(t, e, model.AlertRule{Name: "mem", Event: "mem_high", Severity: "critical", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{Threshold: 90})})
	sid := addServer(t, e, "tokyo-1")
	normal := agentproto.Metrics{CPU: 50, MemUsed: 50, MemTotal: 100, DiskUsed: 10, DiskTotal: 100}

	metrics(e, sid, normal)
	if n := len(alertEvents(e, "cpu_high")) + len(alertEvents(e, "mem_high")); n != 0 {
		t.Fatalf("%d alerts below the thresholds", n)
	}

	// over the CPU threshold, but not yet for 5 minutes
	hot := normal
	hot.CPU = 85
	metrics(e, sid, hot)
	if evs := alertEvents(e, "cpu_high"); len(evs) != 0 {
		t.Fatalf("fired before the duration: %+v", evs)
	}
	// it dropped below in between: the duration starts again
	metrics(e, sid, normal)
	metrics(e, sid, hot)
	e.mu.Lock()
	first := e.over[cpu.ID+"|"+sid]
	e.over[cpu.ID+"|"+sid] = first.Add(-301 * time.Second)
	e.mu.Unlock()
	metrics(e, sid, hot)
	m := h.next(t)
	if m.Title != "[警告] 服务器 tokyo-1 CPU 85%" || m.Body != "当前 85.0，阈值 80.0" {
		t.Fatalf("cpu delivery: %+v", m)
	}
	if evs := alertEvents(e, "cpu_high"); len(evs) != 1 || evs[0].Status != "firing" {
		t.Fatalf("cpu event: %+v", evs)
	}

	// memory: no duration, fires at once at exactly the threshold
	full := hot
	full.MemUsed = 90
	metrics(e, sid, full)
	if m := h.next(t); m.Title != "[严重] 服务器 tokyo-1 内存 90%" {
		t.Fatalf("mem delivery: %+v", m)
	}

	metrics(e, sid, normal)
	for _, ev := range []string{"cpu_high", "mem_high"} {
		if s := status(t, e, ev); s != "resolved" {
			t.Fatalf("%s after recovery: %s", ev, s)
		}
	}
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		got[h.next(t).Title] = true
	}
	if !got["[已恢复] 服务器 tokyo-1 CPU 85%"] || !got["[已恢复] 服务器 tokyo-1 内存 90%"] {
		t.Fatalf("resolve deliveries: %v", got)
	}
	h.none(t)
}

// Two rules on one metric (warning at 80, critical at 95) are evaluated
// independently: a value between them fires only the warning rule, and the
// critical rule (not met) does not resolve the warning incident.
func TestMetricRulesWithDifferentThresholds(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	warn := addRule(t, e, model.AlertRule{Name: "cpu warn", Event: "cpu_high", Severity: "warning", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{Threshold: 80})})
	crit := addRule(t, e, model.AlertRule{Name: "cpu crit", Event: "cpu_high", Severity: "critical", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{Threshold: 95})})
	sid := addServer(t, e, "tokyo-1")

	byRule := func() map[string][]model.AlertEvent {
		out := map[string][]model.AlertEvent{}
		for _, ev := range alertEvents(e, "cpu_high") {
			out[model.Deref(ev.RuleID)] = append(out[model.Deref(ev.RuleID)], ev)
		}
		return out
	}
	for i := 0; i < 3; i++ {
		metrics(e, sid, agentproto.Metrics{CPU: 85})
	}
	got := byRule()
	if len(got[crit.ID]) != 0 {
		t.Fatalf("critical rule fired below its threshold: %+v", got[crit.ID])
	}
	if w := got[warn.ID]; len(w) != 1 || w[0].Status != "firing" || w[0].Count != 3 {
		t.Fatalf("warning incident: %+v", w)
	}
	if m := h.next(t); m.Severity != "warning" {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)

	metrics(e, sid, agentproto.Metrics{CPU: 97})
	got = byRule()
	if c := got[crit.ID]; len(c) != 1 || c[0].Status != "firing" {
		t.Fatalf("critical incident: %+v", c)
	}
	if m := h.next(t); m.Severity != "critical" {
		t.Fatalf("critical delivery: %+v", m)
	}
	h.none(t) // the warning incident is still open and in its cooldown

	metrics(e, sid, agentproto.Metrics{CPU: 85})
	got = byRule()
	if c := got[crit.ID]; c[0].Status != "resolved" {
		t.Fatalf("critical incident after dropping to 85: %+v", c)
	}
	if w := got[warn.ID]; len(w) != 1 || w[0].Status != "firing" {
		t.Fatalf("warning incident after dropping to 85: %+v", w)
	}
	if m := h.next(t); m.Severity != "resolved" {
		t.Fatalf("resolve delivery: %+v", m)
	}
	h.none(t)
}

// Alerts published by other modules (backup failure) reach the channel.
func TestBackupFailedAlertDelivered(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "backup", Event: "backup_failed", Severity: "critical", ChannelIDs: model.J([]string{ch.ID})})
	e.onAlertTopic(events.Event{Topic: "alert.backup_failed", Data: map[string]any{"backup_id": "bak_1", "error": "disk full"}})
	if m := h.next(t); m.Title != "[严重] 备份失败" || m.Body != "disk full" {
		t.Fatalf("delivery: %+v", m)
	}
}

func TestServerRecoveredNoDuplicateResolveAndCustomTemplateSubjectMessage(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{
		Name:       "recovered",
		Event:      "server_recovered",
		Severity:   "info",
		ChannelIDs: model.J([]string{ch.ID}),
		Template:   "{{.Subject}} :: {{.Message}} :: {{.Event}}",
	})
	sid := addServer(t, e, "sg-1")
	e.onServerStatus(events.Event{Topic: "server.status", Data: map[string]any{
		"server_id": sid, "name": "sg-1", "status": model.ServerOnline, "previous": model.ServerOffline,
		"message": "custom-up-msg",
	}})
	m := h.next(t)
	if m.Title != "[提示] 服务器 sg-1 已恢复" || m.Body != "[提示] 服务器 sg-1 已恢复 :: custom-up-msg :: server_recovered" {
		t.Fatalf("unexpected recovery delivery: %+v", m)
	}
	// Must NOT deliver a duplicate [已恢复] notification!
	h.none(t)
}

func TestEvaluateMetricsCustomMetricAndOperators(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{
		Name:       "load1 gt",
		Event:      "cpu_high",
		Severity:   "warning",
		ChannelIDs: model.J([]string{ch.ID}),
		Condition:  model.J(model.AlertCondition{Metric: "load1", Op: ">", Threshold: 4.0}),
	})
	addRule(t, e, model.AlertRule{
		Name:       "conns lt",
		Event:      "mem_high",
		Severity:   "info",
		ChannelIDs: model.J([]string{ch.ID}),
		Condition:  model.J(model.AlertCondition{Metric: "conns", Op: "<=", Threshold: 2}),
	})
	sid := addServer(t, e, "lax-1")

	// load1 == 4.0 (not > 4.0), conns == 5 (not <= 2) -> neither fires
	e.EvaluateMetrics(sid, agentproto.Metrics{Load1: 4.0, TCPConns: 3, UDPConns: 2}, nil)
	h.none(t)

	// load1 == 4.5 (> 4.0) and conns == 2 (<= 2) -> both fire
	e.EvaluateMetrics(sid, agentproto.Metrics{Load1: 4.5, TCPConns: 1, UDPConns: 1}, nil)
	got := map[string]bool{h.next(t).Title: true, h.next(t).Title: true}
	if !got["[警告] 服务器 lax-1 负载 4.50"] || !got["[提示] 服务器 lax-1 连接数 2"] {
		t.Fatalf("got metric deliveries: %v", got)
	}
	h.none(t)
}

func TestQuietValidationAndMarkReadAdminScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := engineDB(t)
	r := gin.New()
	var currentPrincipal *auth.Principal
	adm := r.Group("/api/v1/admin", func(c *gin.Context) {
		if currentPrincipal != nil {
			auth.SetPrincipal(c, currentPrincipal)
		}
		c.Next()
	})
	admDeps := &deps.Deps{
		Cfg:        config.Default(),
		DB:         e.d.DB,
		Bus:        e.d.Bus,
		Admin:      adm,
		Background: func(fn func(ctx context.Context)) {},
	}
	Register(admDeps)

	currentPrincipal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_1", Name: "a1", Perms: auth.NewPermSet([]string{"*"})}

	// 1. quiet_start without quiet_end -> field "quiet_end"
	doRule := func(body string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/alert-rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, body := doRule(`{"name":"q1","event":"server_offline","quiet_start":"23:00"}`); code != 400 || !strings.Contains(body, `"field":"quiet_end"`) {
		t.Fatalf("missing quiet_end: %d %s", code, body)
	}
	if code, body := doRule(`{"name":"q2","event":"server_offline","quiet_start":"23:00","quiet_end":"99:99"}`); code != 400 || !strings.Contains(body, `"field":"quiet_end"`) {
		t.Fatalf("invalid quiet_end: %d %s", code, body)
	}

	// 2. markRead must NEVER mark recipient_kind='user' or other admin's notifications as read
	nUser := model.InAppNotification{RecipientKind: "user", RecipientID: "usr_1", Title: "u", Body: "u"}
	nOtherAdmin := model.InAppNotification{RecipientKind: "admin", RecipientID: "adm_2", Title: "a2", Body: "a2"}
	nMyAdmin := model.InAppNotification{RecipientKind: "admin", RecipientID: "adm_1", Title: "a1", Body: "a1"}
	nAllAdmins := model.InAppNotification{RecipientKind: "all_admins", Title: "all", Body: "all"}
	for _, n := range []*model.InAppNotification{&nUser, &nOtherAdmin, &nMyAdmin, &nAllAdmins} {
		if err := e.d.DB.Create(n).Error; err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/notifications/read", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("markRead: %d %s", w.Code, w.Body.String())
	}
	isRead := func(id string) bool {
		var row model.InAppNotification
		e.d.DB.Where("id = ?", id).Take(&row)
		return row.ReadAt != nil
	}
	if !isRead(nMyAdmin.ID) || !isRead(nAllAdmins.ID) {
		t.Fatal("own admin and all_admins notifications should be marked read")
	}
	if isRead(nUser.ID) || isRead(nOtherAdmin.ID) {
		t.Fatalf("user (%v) or other admin (%v) notification was wrongly marked read", isRead(nUser.ID), isRead(nOtherAdmin.ID))
	}
}
