// Package telegram runs the Telegram bot. Accounts are bound in the panel
// (a one-time code, or a t.me link that sends it), never by username; the
// bot answers bound accounts only and stays silent to everyone else — it
// does not even say that it does not know them. Bound users query their plan,
// traffic, subscription and nodes; bound administrators also query servers,
// alerts and users (with the same RBAC permissions as the web API), and get
// the pushes switched on under 通知推送 (alerts, server status, sign-ins,
// subscription fetches, a daily traffic report).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/subscription"
	"mahiru/internal/user"
	"mahiru/pkg/safehttp"
)

type module struct {
	d    *deps.Deps
	sub  *subscription.Service
	hc   *http.Client
	base string
	menu string // the menu button last set: token + Mini App address

	mu        sync.Mutex
	known     string    // the token whose name and commands are set
	dailySent time.Time // the day the daily report went out
}

// Register mounts settings endpoints and starts the bot loop.
func Register(d *deps.Deps, sub *subscription.Service) {
	// 70s: getUpdates long-polls for up to a minute.
	m := &module{d: d, sub: sub, hc: safehttp.NewHTTPClient(safehttp.Options{Timeout: 70 * time.Second}), base: "https://api.telegram.org"}
	a := d.Admin
	a.GET("/settings/telegram", auth.Perm("settings:read"), httpx.Handler(func(c *gin.Context) error {
		t := m.load()
		if t.BotToken != "" {
			t.BotToken = "******"
		}
		n := t.Notifications()
		t.Notify = &n
		httpx.OK(c, t)
		return nil
	}))
	a.PUT("/settings/telegram", auth.Perm("settings:write"), httpx.Handler(func(c *gin.Context) error {
		var in settings.Telegram
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
		old := m.load()
		if in.BotToken == "******" {
			in.BotToken = old.BotToken
		}
		if in.Enabled && in.BotToken == "" {
			return httpx.InvalidField("bot_token", "required when the bot is enabled")
		}
		if in.Notify != nil {
			if _, err := time.Parse("15:04", in.Notify.DailyAt); in.Notify.DailyAt != "" && err != nil {
				return httpx.InvalidField("notify.daily_at", "a time such as 20:00")
			}
		}
		if in.BotToken != old.BotToken {
			in.BotName = "" // read again from Telegram
		} else if in.BotName == "" {
			in.BotName = old.BotName
		}
		err := d.Settings.Set("telegram", in)
		audit.Record(c.Request.Context(), d.DB, audit.Entry{Action: "settings.telegram", ResourceType: "settings", ResourceID: "telegram", Err: err})
		if err != nil {
			return err
		}
		httpx.NoContent(c)
		return nil
	}))
	// an administrator binds their own Telegram (their own user account with it)
	a.POST("/telegram/bind-code", httpx.Handler(func(c *gin.Context) error {
		p := auth.FromGin(c)
		if p.TokenID != "" {
			return httpx.Forbidden("not available for API tokens")
		}
		return m.issue(c, "admin", p.ID)
	}))
	// an administrator binds a user's Telegram: the user sends the command (or opens the link)
	a.POST("/users/:id/telegram/bind-code", auth.Perm("users:write"), httpx.Handler(func(c *gin.Context) error {
		var u model.User
		if err := d.DB.Select("id").Where("id = ?", c.Param("id")).Take(&u).Error; err != nil {
			return httpx.NotFound("user not found")
		}
		return m.issue(c, "user", u.ID)
	}))
	a.DELETE("/users/:id/telegram", auth.Perm("users:write"), httpx.Handler(func(c *gin.Context) error {
		var u model.User
		if err := d.DB.Where("id = ?", c.Param("id")).Take(&u).Error; err != nil {
			return httpx.NotFound("user not found")
		}
		if u.TelegramID != nil {
			if err := d.DB.Model(&model.User{}).Where("id = ?", u.ID).Update("telegram_id", nil).Error; err != nil {
				return err
			}
		}
		audit.Record(c.Request.Context(), d.DB, audit.Entry{Action: "telegram.unbind", ResourceType: "users", ResourceID: u.ID})
		httpx.NoContent(c)
		return nil
	}))
	d.Public.POST("/user/auth/telegram", httpx.Handler(m.miniAppLogin))
	d.Bus.Handle("notify", m.onNotify)
	d.Bus.Handle("subscription.fetch", m.onFetch)
	if d.Auth != nil {
		prev := d.Auth.OnLogin
		d.Auth.OnLogin = func(kind, username, ip, ua string) {
			if prev != nil {
				prev(kind, username, ip, ua)
			}
			m.onLogin(kind, username, ip, ua)
		}
	}
	d.Background(m.loop)
	d.Background(m.daily)
}

func (m *module) load() settings.Telegram {
	var t settings.Telegram
	_ = m.d.Settings.Get("telegram", &t)
	return t
}

// issue answers a new one-time bind code for a subject, with the command to
// send and the t.me link that sends it.
func (m *module) issue(c *gin.Context, kind, id string) error {
	code, exp, err := IssueCode(m.d.DB, kind, id)
	if err != nil {
		return err
	}
	name := m.load().BotName
	httpx.OK(c, gin.H{"code": code, "command": "/start " + code, "bot_name": name, "link": Link(name, code), "expires_at": exp})
	return nil
}

// IssueCode creates a one-time bind code (10 minutes) for a user or
// administrator, replacing an unused one.
func IssueCode(db *gorm.DB, kind, id string) (string, time.Time, error) {
	code := strings.ToUpper(auth.RandomToken(6))[:8]
	exp := time.Now().UTC().Add(10 * time.Minute)
	db.Where("subject_kind = ? AND subject_id = ? AND used_at IS NULL", kind, id).Delete(&model.TelegramBindCode{})
	err := db.Create(&model.TelegramBindCode{SubjectKind: kind, SubjectID: id, CodeHash: auth.HashToken(code), ExpiresAt: exp}).Error
	return code, exp, err
}

// Link opens a chat with the bot that sends /start CODE ("" without the bot's name).
func Link(botName, code string) string {
	if botName == "" {
		return ""
	}
	return "https://t.me/" + strings.TrimPrefix(botName, "@") + "?start=" + code
}

type update struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64 `json:"message_id"`
		From      struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			IsBot    bool   `json:"is_bot"`
		} `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
}

func (m *module) call(ctx context.Context, token, method string, payload any, out any) error {
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.base+"/bot"+token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.hc.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s: request failed", method) // never echo the token-bearing URL
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("telegram %s: bad response", method)
	}
	if !env.OK {
		return fmt.Errorf("telegram %s: %s", method, env.Description)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (m *module) send(ctx context.Context, chatID int64, text string) {
	t := m.load()
	if !t.Enabled || t.BotToken == "" {
		return
	}
	if err := m.call(ctx, t.BotToken, "sendMessage", map[string]any{"chat_id": chatID, "text": text, "parse_mode": "HTML",
		"disable_web_page_preview": true}, nil); err != nil {
		slog.Warn("telegram send failed", "err", err)
	}
}

func (m *module) loop(ctx context.Context) {
	var offset int64
	var activeTokenHash string
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		t := m.load()
		if !t.Enabled || t.BotToken == "" {
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
			continue
		}
		if tokHash := auth.HashToken(t.BotToken); tokHash != activeTokenHash {
			activeTokenHash = tokHash
			offset = 0
		}
		m.introduce(ctx, t)
		m.syncMenu(ctx, t)
		var ups []update
		cctx, cancel := context.WithTimeout(ctx, 65*time.Second)
		err := m.call(cctx, t.BotToken, "getUpdates", map[string]any{"offset": offset, "timeout": 50, "allowed_updates": []string{"message"}}, &ups)
		cancel()
		if err != nil {
			slog.Warn("telegram polling failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(15 * time.Second):
			}
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			if u.Message == nil || u.Message.From.IsBot {
				continue
			}
			m.handle(ctx, u)
		}
	}
}

// userCommands is the bot's command menu (Chinese, shown in Telegram).
var userCommands = []map[string]string{
	{"command": "me", "description": "我的套餐与流量"},
	{"command": "traffic", "description": "今日 / 本月流量"},
	{"command": "sub", "description": "订阅链接"},
	{"command": "nodes", "description": "可用节点"},
	{"command": "help", "description": "帮助"},
	{"command": "unbind", "description": "解绑 Telegram"},
}

// introduce reads the bot's @username (for bind links) and sets its command
// menu, once per token.
func (m *module) introduce(ctx context.Context, t settings.Telegram) {
	m.mu.Lock()
	done := m.known == t.BotToken
	m.mu.Unlock()
	if done {
		return
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := m.call(ctx, t.BotToken, "getMe", map[string]any{}, &me); err != nil {
		slog.Warn("telegram getMe failed", "err", err)
		return
	}
	if me.Username != "" && me.Username != t.BotName {
		t.BotName = me.Username
		if err := m.d.Settings.Set("telegram", t); err != nil {
			slog.Warn("telegram bot name not saved", "err", err)
		}
	}
	if err := m.call(ctx, t.BotToken, "setMyCommands", map[string]any{"commands": userCommands}, nil); err != nil {
		slog.Warn("telegram commands not set", "err", err)
	}
	m.mu.Lock()
	m.known = t.BotToken
	m.mu.Unlock()
}

func esc(s string) string { return html.EscapeString(s) }

// size formats bytes as the panel does (1024-based).
func size(b int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f := float64(b)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", b)
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

const helpUser = "<b>Mahiru</b>\n" +
	"/me — 我的套餐与流量\n" +
	"/traffic — 今日 / 本月流量\n" +
	"/sub — 订阅链接\n" +
	"/nodes — 可用节点\n" +
	"/unbind — 解绑 Telegram"

const helpAdmin = "\n\n<b>管理员</b>\n" +
	"/servers — 服务器状态\n" +
	"/alerts — 未处理的告警\n" +
	"/user 用户名 — 查询用户"

// bound is who a Telegram account is in the panel (active accounts only).
type bound struct {
	user  *model.User
	admin *model.Admin
}

func (m *module) who(from int64) bound {
	var b bound
	var u model.User
	if m.d.DB.Where("telegram_id = ?", from).Take(&u).Error == nil && u.Status == model.StatusActive {
		b.user = &u
	}
	var a model.Admin
	if m.d.DB.Where("telegram_id = ?", from).Take(&a).Error == nil && a.Status == model.StatusActive {
		b.admin = &a
	}
	return b
}

func (b bound) any() bool { return b.user != nil || b.admin != nil }

func (m *module) can(b bound, perm string) bool {
	return b.admin != nil && m.d.Auth.RolePerms(b.admin.RoleID).Has(perm)
}

func (m *module) handle(ctx context.Context, u update) {
	msg := u.Message
	// private chats only: in groups the bot says nothing
	if msg.Chat.Type != "private" {
		return
	}
	from, chat := msg.From.ID, msg.Chat.ID
	cmd, arg, _ := strings.Cut(strings.TrimSpace(msg.Text), " ")
	cmd = strings.ToLower(strings.Split(cmd, "@")[0])
	arg = strings.TrimSpace(arg)
	reply := func(s string) { m.send(ctx, chat, s) }
	b := m.who(from)

	// binding: /start CODE (the link from the panel) or /bind CODE
	if (cmd == "/start" || cmd == "/bind") && arg != "" {
		if kind, ok := m.bind(from, arg); ok {
			b = m.who(from)
			text := "✅ 绑定成功"
			if kind == "admin" || b.admin != nil {
				text += "（管理员）"
			}
			reply(text + "\n\n" + m.help(b))
			return
		}
		if !b.any() {
			return // unknown account: no reply at all
		}
		reply("绑定码无效或已过期，请在面板上重新生成。")
		return
	}
	if !b.any() {
		return // only bound accounts get answers
	}
	switch cmd {
	case "/start", "/help":
		reply(m.help(b))
	case "/unbind":
		if arg != "确认" && strings.ToLower(arg) != "confirm" {
			reply("确定解绑吗？解绑后机器人不再回复你，也不再推送通知。\n确认请发送：<code>/unbind 确认</code>")
			return
		}
		unbind(m.d.DB, from)
		ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Kind: auth.KindTelegram, Name: fmt.Sprint(from)})
		audit.Record(ctx, m.d.DB, audit.Entry{Action: "telegram.unbind", ResourceType: "users"})
		reply("已解绑。")
	case "/me":
		if b.user == nil {
			reply("这个 Telegram 绑定的是管理员账号，没有套餐。")
			return
		}
		reply(m.me(b.user))
	case "/traffic":
		if b.user == nil {
			reply("这个 Telegram 绑定的是管理员账号，没有套餐。")
			return
		}
		reply(m.traffic(b.user))
	case "/sub":
		if b.user == nil {
			reply("这个 Telegram 绑定的是管理员账号，没有订阅。")
			return
		}
		sub, err := m.sub.EnsureUserSubscription(b.user.ID)
		if err != nil {
			reply("订阅暂时不可用。")
			return
		}
		t, err := m.sub.ActiveToken(sub.ID)
		if err != nil {
			reply("订阅暂时不可用。")
			return
		}
		reply("你的订阅链接（不要发给别人）：\n<code>" + esc(m.sub.URLs(sub, t)["auto"]) + "</code>")
	case "/nodes":
		if b.user == nil {
			reply("这个 Telegram 绑定的是管理员账号，没有节点。")
			return
		}
		reply(m.nodes(b.user))
	case "/servers":
		if !m.can(b, "servers:read") {
			reply("没有权限。")
			return
		}
		reply(m.servers())
	case "/alerts":
		if !m.can(b, "alerts:read") {
			reply("没有权限。")
			return
		}
		reply(m.alerts())
	case "/user":
		if !m.can(b, "users:read") {
			reply("没有权限。")
			return
		}
		if arg == "" {
			reply("用法：<code>/user 用户名</code>")
			return
		}
		reply(m.userInfo(arg))
	default:
		reply("没有这个命令，发送 /help 查看可用命令。")
	}
}

func (m *module) help(b bound) string {
	s := helpUser
	if b.admin != nil {
		s += helpAdmin
	}
	return s
}

// bind uses a code: the Telegram account becomes the code's subject's (and
// the account linked to it: an administrator's own user account).
func (m *module) bind(from int64, code string) (string, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	var bc model.TelegramBindCode
	if m.d.DB.Where("code_hash = ? AND used_at IS NULL", auth.HashToken(code)).Take(&bc).Error != nil || time.Now().After(bc.ExpiresAt) {
		return "", false
	}
	now := time.Now().UTC()
	if m.d.DB.Model(&model.TelegramBindCode{}).Where("id = ? AND used_at IS NULL", bc.ID).Update("used_at", now).RowsAffected == 0 {
		return "", false // used meanwhile
	}
	unbind(m.d.DB, from) // one panel account (and its linked one) per Telegram account
	switch bc.SubjectKind {
	case "admin":
		m.d.DB.Model(&model.Admin{}).Where("id = ?", bc.SubjectID).Update("telegram_id", from)
		m.d.DB.Model(&model.User{}).Where("admin_id = ?", bc.SubjectID).Update("telegram_id", from)
	default:
		m.d.DB.Model(&model.User{}).Where("id = ?", bc.SubjectID).Update("telegram_id", from)
		var u model.User
		if m.d.DB.Select("id", "admin_id").Where("id = ?", bc.SubjectID).Take(&u).Error == nil && model.Deref(u.AdminID) != "" {
			m.d.DB.Model(&model.Admin{}).Where("id = ?", *u.AdminID).Update("telegram_id", from)
		}
	}
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Kind: auth.KindTelegram, ID: bc.SubjectID, Name: fmt.Sprint(from)})
	audit.Record(ctx, m.d.DB, audit.Entry{Action: "telegram.bind", ResourceType: bc.SubjectKind + "s", ResourceID: bc.SubjectID})
	return bc.SubjectKind, true
}

// unbind frees a Telegram account from every panel account.
func unbind(db *gorm.DB, from int64) {
	db.Model(&model.User{}).Where("telegram_id = ?", from).Update("telegram_id", nil)
	db.Model(&model.Admin{}).Where("telegram_id = ?", from).Update("telegram_id", nil)
}

func statusName(s string) string {
	switch s {
	case model.EntActive:
		return "正常"
	case model.EntExhausted:
		return "流量用完"
	case model.EntExpired:
		return "已过期"
	case model.EntPending:
		return "未开始"
	}
	return s
}

func (m *module) me(u *model.User) string {
	views, _ := user.EntitlementViews(m.d.DB, u.ID)
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\n", esc(u.Username))
	n := 0
	for _, v := range views {
		if v.Status == model.EntCancelled {
			continue
		}
		n++
		exp := "永久"
		if v.ExpiresAt != nil {
			exp = clock.Local(*v.ExpiresAt).Format("2006-01-02")
		}
		left := "不限量"
		if !v.Unlimited {
			left = size(v.Remaining)
		}
		fmt.Fprintf(&b, "\n📦 %s（%s）\n已用 %s，剩余 %s\n到期 %s\n", esc(v.PlanName), statusName(v.Status), size(v.Used()), left, exp)
	}
	if n == 0 {
		b.WriteString("\n还没有套餐。")
	}
	return b.String()
}

// sumDay is a user's traffic since from (daily counters, the panel's calendar).
func (m *module) sumSince(dim, id string, from time.Time) (up, down int64) {
	var r struct{ Up, Down int64 }
	m.d.DB.Model(&model.TrafficAggregate{}).Select("COALESCE(SUM(up),0) AS up, COALESCE(SUM(down),0) AS down").
		Where("bucket = ? AND dim = ? AND dim_id = ? AND ts >= ?", "day", dim, id, from).Scan(&r)
	return r.Up, r.Down
}

func (m *module) traffic(u *model.User) string {
	now := time.Now()
	tu, td := m.sumSince(model.DimUser, u.ID, clock.DayStart(now))
	mu, md := m.sumSince(model.DimUser, u.ID, clock.MonthStart(now))
	return fmt.Sprintf("<b>%s 的流量</b>\n今日：↑ %s  ↓ %s\n本月：↑ %s  ↓ %s", esc(u.Username), size(tu), size(td), size(mu), size(md))
}

func (m *module) nodes(u *model.User) string {
	snap, err := access.Load(m.d.DB, time.Now().UTC())
	if err != nil {
		return "节点暂时查不到。"
	}
	var lines []string
	for nid := range snap.UserNodes(u.ID) {
		n := snap.Nodes[nid]
		if n == nil || !n.Visible {
			continue
		}
		state := "🟢"
		if n.Health == "unhealthy" {
			state = "🔴"
		}
		line := state + " " + esc(n.Name)
		if n.LatencyMs > 0 {
			line += fmt.Sprintf("  %dms", n.LatencyMs)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "没有可用的节点。"
	}
	sort.Strings(lines)
	return "<b>可用节点</b>\n" + strings.Join(lines, "\n")
}

func serverStatusName(s string) string {
	switch s {
	case model.ServerOnline:
		return "🟢 在线"
	case model.ServerOffline:
		return "🔴 离线"
	case model.ServerPending:
		return "⚪ 待接入"
	}
	return "🟠 " + s
}

func (m *module) servers() string {
	var ss []model.Server
	m.d.DB.Select("name", "status", "maintenance").Order("name").Limit(50).Find(&ss)
	if len(ss) == 0 {
		return "还没有服务器。" // Telegram refuses an empty message
	}
	var b strings.Builder
	b.WriteString("<b>服务器</b>\n")
	for _, s := range ss {
		st := serverStatusName(s.Status)
		if s.Maintenance {
			st += "（维护中）"
		}
		fmt.Fprintf(&b, "%s  %s\n", st, esc(s.Name))
	}
	return b.String()
}

func severityName(s string) string {
	switch s {
	case "critical":
		return "严重"
	case "warning":
		return "警告"
	case "info":
		return "提示"
	}
	return s
}

func (m *module) alerts() string {
	var evs []model.AlertEvent
	m.d.DB.Where("status = ?", "firing").Order("fired_at desc").Limit(20).Find(&evs)
	if len(evs) == 0 {
		return "没有未处理的告警。"
	}
	var b strings.Builder
	b.WriteString("<b>未处理的告警</b>\n")
	for _, e := range evs {
		fmt.Fprintf(&b, "• [%s] %s\n", severityName(e.Severity), esc(e.Subject))
	}
	return b.String()
}

func (m *module) userInfo(name string) string {
	var u model.User
	if m.d.DB.Where("username = ?", name).Take(&u).Error != nil {
		return "没有这个用户：" + esc(name)
	}
	var b strings.Builder
	b.WriteString(m.me(&u))
	mu, md := m.sumSince(model.DimUser, u.ID, clock.MonthStart(time.Now()))
	fmt.Fprintf(&b, "\n本月流量：↑ %s  ↓ %s", size(mu), size(md))
	if u.Status != model.StatusActive {
		fmt.Fprintf(&b, "\n账号状态：%s", esc(u.Status))
	}
	tg := "未绑定"
	if u.TelegramID != nil {
		tg = "已绑定"
	}
	fmt.Fprintf(&b, "\nTelegram：%s", tg)
	return b.String()
}

// --- pushes to bound administrators (通知推送) -----------------------------------

// recipients are the bound, active administrators allowed to read alerts.
func (m *module) recipients() []int64 {
	var admins []model.Admin
	m.d.DB.Where("telegram_id IS NOT NULL AND status = ?", model.StatusActive).Find(&admins)
	var out []int64
	for _, a := range admins {
		if m.d.Auth.RolePerms(a.RoleID).Has("alerts:read") {
			out = append(out, *a.TelegramID)
		}
	}
	return out
}

func (m *module) push(text string) {
	for _, id := range m.recipients() {
		go m.send(context.Background(), id, text)
	}
}

// onNotify forwards the notification engine's alerts (with cooldowns, quiet
// hours and recoveries already applied).
func (m *module) onNotify(ev events.Event) {
	data, _ := ev.Data.(map[string]any)
	t := m.load()
	if !t.Enabled {
		return
	}
	n := t.Notifications()
	event, _ := data["event"].(string)
	if event == "server_offline" || event == "server_recovered" {
		if !n.ServerStatus {
			return
		}
	} else if !n.Alerts {
		return
	}
	title, _ := data["title"].(string)
	body, _ := data["body"].(string)
	icon := "⚠️"
	switch data["severity"] {
	case "critical":
		icon = "🚨"
	case "info":
		icon = "ℹ️"
	case "resolved":
		icon = "✅"
	}
	text := icon + " <b>" + esc(title) + "</b>"
	if body != "" && body != title {
		text += "\n" + esc(body)
	}
	m.push(text)
}

func (m *module) onLogin(kind, username, ip, ua string) {
	t := m.load()
	if !t.Enabled || !t.Notifications().Login {
		return
	}
	who := "用户"
	if kind == "admin" {
		who = "管理员"
	}
	m.push(fmt.Sprintf("🔐 <b>%s登录</b>\n%s\nIP：<code>%s</code>\n%s", who, esc(username), esc(ip), esc(trunc(ua, 120))))
}

func (m *module) onFetch(ev events.Event) {
	data, _ := ev.Data.(map[string]any)
	t := m.load()
	if !t.Enabled || !t.Notifications().Subscription {
		return
	}
	owner := fmt.Sprint(data["name"])
	if kind, _ := data["owner_kind"].(string); kind == "user" {
		var u model.User
		if m.d.DB.Select("username").Where("id = ?", data["owner_id"]).Take(&u).Error == nil {
			owner = u.Username
		}
	}
	m.push(fmt.Sprintf("📥 <b>获取订阅</b>\n%s\n客户端：%s\nIP：<code>%s</code>", esc(owner), esc(fmt.Sprint(data["client"])), esc(fmt.Sprint(data["ip"]))))
}

func trunc(s string, n int) string {
	if len([]rune(s)) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

// daily sends the daily traffic report at the set time (the panel's time zone).
func (m *module) daily(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		t := m.load()
		n := t.Notifications()
		if !t.Enabled || !n.Daily {
			continue
		}
		now := time.Now()
		at, err := time.Parse("15:04", n.DailyAt)
		if err != nil {
			continue
		}
		l := clock.Local(now)
		due := clock.DayStart(now).Add(time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute)
		today := clock.DayStart(now)
		m.mu.Lock()
		sent := m.dailySent.Equal(today)
		m.mu.Unlock()
		// at the time, or up to an hour late (a restart): never twice a day
		if sent || now.Before(due) || now.Sub(due) > time.Hour || l.IsZero() {
			continue
		}
		m.mu.Lock()
		m.dailySent = today
		m.mu.Unlock()
		m.push(m.dailyReport(now))
	}
}

func (m *module) dailyReport(now time.Time) string {
	day := clock.DayStart(now)
	up, down := m.sumSince(model.DimTotal, "all", day)
	var b strings.Builder
	fmt.Fprintf(&b, "📊 <b>%s 流量日报</b>\n总计 %s（↑ %s  ↓ %s）\n", clock.Local(now).Format("2006-01-02"), size(up+down), size(up), size(down))
	var top []struct {
		DimID    string
		Up, Down int64
	}
	m.d.DB.Model(&model.TrafficAggregate{}).Select("dim_id, up, down").
		Where("bucket = ? AND dim = ? AND ts >= ? AND up + down > 0", "day", model.DimUser, day).Order("up + down desc").Limit(5).Scan(&top)
	if len(top) > 0 {
		b.WriteString("\n<b>用量最多的用户</b>\n")
		for i, r := range top {
			var u model.User
			name := r.DimID
			if m.d.DB.Select("username").Where("id = ?", r.DimID).Take(&u).Error == nil {
				name = u.Username
			}
			fmt.Fprintf(&b, "%d. %s  %s\n", i+1, esc(name), size(r.Up+r.Down))
		}
	}
	var total, online int64
	m.d.DB.Model(&model.Server{}).Count(&total)
	m.d.DB.Model(&model.Server{}).Where("status = ?", model.ServerOnline).Count(&online)
	var firing int64
	m.d.DB.Model(&model.AlertEvent{}).Where("status = ?", "firing").Count(&firing)
	fmt.Fprintf(&b, "\n服务器在线 %d / %d，未处理告警 %d", online, total, firing)
	return b.String()
}
