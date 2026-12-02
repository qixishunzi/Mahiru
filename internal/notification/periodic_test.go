package notification

import (
	"testing"
	"time"

	"mahiru/internal/model"
)

// pass runs one periodic pass at now with the hourly checks due.
func pass(e *Engine, now time.Time) {
	e.mu.Lock()
	delete(e.lastRun, "hourly")
	e.mu.Unlock()
	e.checkPeriodic(now)
}

// only returns the single alert of event, failing if there is not exactly one.
func only(t *testing.T, e *Engine, event string) model.AlertEvent {
	t.Helper()
	evs := alertEvents(e, event)
	if len(evs) != 1 {
		t.Fatalf("%s: want 1 alert, got %+v", event, evs)
	}
	return evs[0]
}

// endCooldown moves the last notification of an alert past the default
// 30-minute cooldown.
func endCooldown(e *Engine, id string) {
	e.d.DB.Model(&model.AlertEvent{}).Where("id = ?", id).Update("notified_at", time.Now().UTC().Add(-31*time.Minute))
}

func quotaServer(t *testing.T, e *Engine, name string, quota, used int64) string {
	t.Helper()
	sid := addServer(t, e, name)
	e.d.DB.Model(&model.Server{}).Where("id = ?", sid).Updates(map[string]any{"monthly_quota_bytes": quota, "quota_used_bytes": used})
	return sid
}

func expiringServer(t *testing.T, e *Engine, name string, at *time.Time) string {
	t.Helper()
	sid := addServer(t, e, name)
	e.d.DB.Model(&model.Server{}).Where("id = ?", sid).Update("expire_at", at)
	return sid
}

func addUser(t *testing.T, e *Engine, name string) string {
	t.Helper()
	u := model.User{Username: name, Status: "active"}
	if err := e.d.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func addEnt(t *testing.T, e *Engine, en model.UserEntitlement) string {
	t.Helper()
	if en.Status == "" {
		en.Status = model.EntActive
	}
	if err := e.d.DB.Create(&en).Error; err != nil {
		t.Fatal(err)
	}
	return en.ID
}

func ptime(t time.Time) *time.Time { return &t }

// A server at or over its monthly quota percentage fires (once per
// incident, respecting the cooldown and the hourly schedule); servers below
// it or without a quota do not; the next quota cycle resolves the incident.
func TestServerTrafficQuotaAlert(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "quota", Event: "server_traffic_quota", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{Percent: 80})})
	over := quotaServer(t, e, "tokyo-1", 1000, 850)
	quotaServer(t, e, "tokyo-2", 1000, 799)         // just under 80%
	quotaServer(t, e, "tokyo-3", 0, 1<<40)          // no quota
	edge := quotaServer(t, e, "tokyo-4", 1000, 800) // exactly 80%
	now := time.Now().UTC()

	pass(e, now)
	got := map[string]bool{h.next(t).Title: true, h.next(t).Title: true}
	if !got["[警告] 服务器 tokyo-1 本月流量已用 85%"] || !got["[警告] 服务器 tokyo-4 本月流量已用 80%"] {
		t.Fatalf("deliveries: %v", got)
	}
	h.none(t)
	evs := alertEvents(e, "server_traffic_quota")
	refs := map[string]bool{}
	for _, ev := range evs {
		if ev.Status != "firing" || ev.RefKind != "server" || ev.Count != 1 {
			t.Fatalf("event: %+v", ev)
		}
		refs[ev.RefID] = true
	}
	if len(evs) != 2 || !refs[over] || !refs[edge] {
		t.Fatalf("alerts: %+v", evs)
	}

	// the hourly checks do not run again within the hour
	e.checkPeriodic(now.Add(30 * time.Minute))
	for _, ev := range alertEvents(e, "server_traffic_quota") {
		if ev.Count != 1 {
			t.Fatalf("checked again within the hour: %+v", ev)
		}
	}
	// an hour later: same incidents, counted, not notified within the cooldown
	e.checkPeriodic(now.Add(61 * time.Minute))
	for _, ev := range alertEvents(e, "server_traffic_quota") {
		if ev.Count != 2 || ev.Status != "firing" {
			t.Fatalf("deduplicated: %+v", ev)
		}
	}
	if inApp(e) != 2 {
		t.Fatalf("notified again within the cooldown: in-app %d", inApp(e))
	}
	h.none(t)

	// a new quota cycle: usage back to 0 resolves the incidents
	e.d.DB.Model(&model.Server{}).Where("id IN ?", []string{over, edge}).Update("quota_used_bytes", 0)
	pass(e, now.Add(2*time.Hour))
	for _, ev := range alertEvents(e, "server_traffic_quota") {
		if ev.Status != "resolved" || ev.ResolvedAt == nil {
			t.Fatalf("after the quota reset: %+v", ev)
		}
	}
	got = map[string]bool{h.next(t).Title: true, h.next(t).Title: true}
	if !got["[已恢复] 服务器 tokyo-1 本月流量已用 85%"] || !got["[已恢复] 服务器 tokyo-4 本月流量已用 80%"] {
		t.Fatalf("resolve deliveries: %v", got)
	}
	h.none(t)
}

// An active, limited entitlement with less than the rule's percentage left
// fires (default 10%); unlimited, inactive and comfortable ones do not; a
// repeat is notified only after the cooldown; a traffic reset resolves it.
func TestUserTrafficLowAlert(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "traffic", Event: "user_traffic_low", ChannelIDs: model.J([]string{ch.ID})})
	uid := addUser(t, e, "alice")
	pro := model.J(model.PlanSnapshot{Name: "Pro"})
	low := addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: pro, TrafficLimit: 1000, UsedUp: 450, UsedDown: 500}) // 5% left
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: pro, TrafficLimit: 1000, UsedUp: 400, UsedDown: 500})        // exactly 10% left
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: pro, Unlimited: true, TrafficLimit: 1000, UsedDown: 1000})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: pro, TrafficLimit: 1000, UsedDown: 1000, Status: model.EntExpired})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: pro, TrafficLimit: 0, UsedDown: 1000})
	now := time.Now().UTC()

	pass(e, now)
	if m := h.next(t); m.Title != "[警告] 用户 alice 的剩余流量不足 10%" || m.Body != "Pro" {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)
	ev := only(t, e, "user_traffic_low")
	if ev.RefKind != "entitlement" || ev.RefID != low || ev.Status != "firing" {
		t.Fatalf("event: %+v", ev)
	}

	pass(e, now.Add(time.Hour))
	if ev = only(t, e, "user_traffic_low"); ev.Count != 2 || inApp(e) != 1 {
		t.Fatalf("deduplicated: %+v (in-app %d)", ev, inApp(e))
	}
	h.none(t)

	endCooldown(e, ev.ID)
	pass(e, now.Add(2*time.Hour))
	if m := h.next(t); m.Title != "[警告] 用户 alice 的剩余流量不足 10%" {
		t.Fatalf("delivery after the cooldown: %+v", m)
	}
	if ev = only(t, e, "user_traffic_low"); ev.Count != 3 || inApp(e) != 2 {
		t.Fatalf("after the cooldown: %+v (in-app %d)", ev, inApp(e))
	}

	// traffic reset: resolved
	e.d.DB.Model(&model.UserEntitlement{}).Where("id = ?", low).Updates(map[string]any{"used_up": 0, "used_down": 0})
	pass(e, now.Add(3*time.Hour))
	if ev = only(t, e, "user_traffic_low"); ev.Status != "resolved" {
		t.Fatalf("after the traffic reset: %+v", ev)
	}
	if m := h.next(t); m.Title != "[已恢复] 用户 alice 的剩余流量不足 10%" || m.Severity != "resolved" {
		t.Fatalf("resolve delivery: %+v", m)
	}
	h.none(t)
}

// An active entitlement expiring within the rule's days fires; later,
// already expired, inactive and open-ended ones do not; renewing resolves.
func TestPlanExpiringAlert(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "plan", Event: "plan_expiring", Severity: "info", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{DaysBefore: 7})})
	uid := addUser(t, e, "bob")
	basic := model.J(model.PlanSnapshot{Name: "Basic"})
	now := time.Now().UTC()
	soon := now.Add(3 * 24 * time.Hour)
	ent := addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: basic, ExpiresAt: ptime(soon)})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: basic, ExpiresAt: ptime(now.Add(8 * 24 * time.Hour))})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: basic, ExpiresAt: ptime(now.Add(-time.Hour))})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: basic, ExpiresAt: ptime(soon), Status: model.EntSuspended})
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: basic})

	pass(e, now)
	m := h.next(t)
	if m.Title != "[提示] 用户 bob 的套餐 Basic 即将到期" || m.Body != soon.Format("2006-01-02") || m.Severity != "info" {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)
	if ev := only(t, e, "plan_expiring"); ev.RefKind != "entitlement" || ev.RefID != ent || ev.Status != "firing" {
		t.Fatalf("event: %+v", ev)
	}

	pass(e, now.Add(time.Hour))
	if ev := only(t, e, "plan_expiring"); ev.Count != 2 || inApp(e) != 1 {
		t.Fatalf("deduplicated: %+v (in-app %d)", ev, inApp(e))
	}
	h.none(t)

	// renewed for a month: resolved
	e.d.DB.Model(&model.UserEntitlement{}).Where("id = ?", ent).Update("expires_at", soon.AddDate(0, 1, 0))
	pass(e, now.Add(2*time.Hour))
	if ev := only(t, e, "plan_expiring"); ev.Status != "resolved" {
		t.Fatalf("after renewal: %+v", ev)
	}
	if m := h.next(t); m.Title != "[已恢复] 用户 bob 的套餐 Basic 即将到期" {
		t.Fatalf("resolve delivery: %+v", m)
	}
	h.none(t)
}

// A server expiring within the rule's days (default 3) fires; later,
// already expired and open-ended servers do not; a server in maintenance is
// recorded as suppressed; renewing resolves.
func TestServerExpiringAlert(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "server expiry", Event: "server_expiring", ChannelIDs: model.J([]string{ch.ID})})
	now := time.Now().UTC()
	soon := now.Add(2 * 24 * time.Hour)
	sid := expiringServer(t, e, "osaka-1", ptime(soon))
	expiringServer(t, e, "osaka-2", ptime(now.Add(4*24*time.Hour)))
	expiringServer(t, e, "osaka-3", ptime(now.Add(-time.Hour)))
	expiringServer(t, e, "osaka-4", nil)
	maint := expiringServer(t, e, "osaka-5", ptime(soon))
	e.d.DB.Model(&model.Server{}).Where("id = ?", maint).Update("maintenance", true)

	pass(e, now)
	if m := h.next(t); m.Title != "[警告] 服务器 osaka-1 即将到期" || m.Body != soon.Format("2006-01-02") {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)
	byRef := map[string]model.AlertEvent{}
	for _, ev := range alertEvents(e, "server_expiring") {
		byRef[ev.RefID] = ev
	}
	if len(byRef) != 2 || byRef[sid].Status != "firing" || byRef[maint].Status != "suppressed" || byRef[maint].NotifiedAt != nil {
		t.Fatalf("events: %+v", byRef)
	}

	pass(e, now.Add(time.Hour))
	for _, ev := range alertEvents(e, "server_expiring") {
		if ev.Count != 2 {
			t.Fatalf("deduplicated: %+v", ev)
		}
	}
	if inApp(e) != 1 {
		t.Fatalf("notified again within the cooldown: in-app %d", inApp(e))
	}
	h.none(t)

	// both renewed: resolved; only the notified incident sends a resolve
	e.d.DB.Model(&model.Server{}).Where("id IN ?", []string{sid, maint}).Update("expire_at", soon.AddDate(1, 0, 0))
	pass(e, now.Add(2*time.Hour))
	for _, ev := range alertEvents(e, "server_expiring") {
		if ev.Status != "resolved" {
			t.Fatalf("after renewal: %+v", ev)
		}
	}
	if m := h.next(t); m.Title != "[已恢复] 服务器 osaka-1 即将到期" {
		t.Fatalf("resolve delivery: %+v", m)
	}
	h.none(t)
}

// A server that expires without renewal closes its expiry warning quietly:
// nothing recovered, so no "[已恢复]" message.
func TestExpiredSubjectClosesQuietly(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "server expiry", Event: "server_expiring", ChannelIDs: model.J([]string{ch.ID})})
	addRule(t, e, model.AlertRule{Name: "plan", Event: "plan_expiring", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{DaysBefore: 7})})
	now := time.Now().UTC()
	expiringServer(t, e, "kobe-1", ptime(now.Add(2*time.Hour)))
	uid := addUser(t, e, "carol")
	addEnt(t, e, model.UserEntitlement{UserID: uid, Snapshot: model.J(model.PlanSnapshot{Name: "Basic"}), ExpiresAt: ptime(now.Add(2 * time.Hour))})
	pass(e, now)
	h.next(t)
	h.next(t)
	h.none(t)
	// a day later both have expired
	pass(e, now.Add(24*time.Hour))
	for _, kind := range []string{"server_expiring", "plan_expiring"} {
		if ev := only(t, e, kind); ev.Status != "resolved" {
			t.Fatalf("%s after expiry: %+v", kind, ev)
		}
	}
	h.none(t)
}

// Ten or more failed logins from one IP in the last 10 minutes fire on
// every pass (not only hourly); fewer, older or successful logins do not;
// repeats are notified only after the cooldown. The alert is an event, like
// a failed backup: it does not resolve.
func TestAbnormalLoginAlert(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	addRule(t, e, model.AlertRule{Name: "login", Event: "abnormal_login", ChannelIDs: model.J([]string{ch.ID})})
	now := time.Now().UTC()
	logins := func(ip string, n int, ok bool, at time.Time) {
		for i := 0; i < n; i++ {
			if err := e.d.DB.Create(&model.LoginLog{SubjectKind: "admin", Username: "admin", IP: ip, Success: ok, Reason: "bad password", At: at}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	logins("203.0.113.7", 10, false, now.Add(-2*time.Minute))
	logins("203.0.113.8", 9, false, now.Add(-2*time.Minute))
	logins("203.0.113.9", 10, true, now.Add(-2*time.Minute))
	logins("203.0.113.10", 10, false, now.Add(-11*time.Minute))

	e.checkPeriodic(now)
	m := h.next(t)
	if m.Title != "[警告] 来自 203.0.113.7 的多次登录失败" || m.Body != "10 分钟内失败 10 次" {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)
	ev := only(t, e, "abnormal_login")
	if ev.RefKind != "ip" || ev.RefID != "203.0.113.7" || ev.Status != "firing" {
		t.Fatalf("event: %+v", ev)
	}

	// a minute later (hourly checks not due): counted, not notified again
	logins("203.0.113.7", 2, false, now)
	e.checkPeriodic(now.Add(time.Minute))
	if ev = only(t, e, "abnormal_login"); ev.Count != 2 || ev.Message != "10 分钟内失败 12 次" || inApp(e) != 1 {
		t.Fatalf("deduplicated: %+v (in-app %d)", ev, inApp(e))
	}
	h.none(t)

	endCooldown(e, ev.ID)
	e.checkPeriodic(now.Add(2 * time.Minute))
	if m := h.next(t); m.Body != "10 分钟内失败 12 次" {
		t.Fatalf("delivery after the cooldown: %+v", m)
	}

	// the failures aged out: nothing new, the incident stays as it was
	e.checkPeriodic(now.Add(11 * time.Minute))
	if ev = only(t, e, "abnormal_login"); ev.Count != 3 || inApp(e) != 2 {
		t.Fatalf("after the failures aged out: %+v (in-app %d)", ev, inApp(e))
	}
	h.none(t)
}

// Two rules on one periodic event (warning 30 days before, critical 3 days
// before) are evaluated on their own conditions: a server expiring in 10
// days fires only the 30-day rule, once per pass.
func TestPeriodicRulesAreIndependent(t *testing.T) {
	e := engineDB(t)
	h, ch := newHook(t, e)
	month := addRule(t, e, model.AlertRule{Name: "30d", Event: "server_expiring", Severity: "warning", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{DaysBefore: 30})})
	addRule(t, e, model.AlertRule{Name: "3d", Event: "server_expiring", Severity: "critical", ChannelIDs: model.J([]string{ch.ID}),
		Condition: model.J(model.AlertCondition{DaysBefore: 3})})
	now := time.Now().UTC()
	expiringServer(t, e, "osaka-1", ptime(now.Add(10*24*time.Hour)))

	pass(e, now)
	if m := h.next(t); m.Severity != "warning" {
		t.Fatalf("delivery: %+v", m)
	}
	h.none(t)
	ev := only(t, e, "server_expiring")
	if ev.RuleID == nil || *ev.RuleID != month.ID || ev.Count != 1 {
		t.Fatalf("event: %+v", ev)
	}
}
