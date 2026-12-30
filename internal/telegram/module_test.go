package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/subscription"
	"mahiru/pkg/secret"
)

const botToken = "123456:TEST-token"

// tgCall is one request the bot made to the Bot API.
type tgCall struct {
	Token       string
	Method      string
	ContentType string
	Body        map[string]any
}

// fakeTelegram stands in for api.telegram.org. sendMessage is checked like
// the real API checks it; getUpdates hands out the queued batches, then
// long-polls until the client gives up.
type fakeTelegram struct {
	srv     *httptest.Server
	mu      sync.Mutex
	calls   []tgCall
	updates [][]map[string]any
	sent    chan tgCall
	answer  func(method string) (int, string) // overrides the answer when set
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{sent: make(chan tgCall, 64)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/bot")
		token, method, ok2 := strings.Cut(rest, "/")
		if !ok || !ok2 || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		c := tgCall{Token: token, Method: method, ContentType: r.Header.Get("Content-Type")}
		if err := json.Unmarshal(raw, &c.Body); err != nil {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: invalid JSON"}`)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, c)
		answer := f.answer
		var batch []map[string]any
		if method == "getUpdates" && len(f.updates) > 0 {
			batch, f.updates = f.updates[0], f.updates[1:]
		}
		f.mu.Unlock()
		if answer != nil {
			code, body := answer(method)
			w.WriteHeader(code)
			fmt.Fprint(w, body)
			return
		}
		switch method {
		case "sendMessage":
			if token != botToken {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
				return
			}
			if s, _ := c.Body["text"].(string); strings.TrimSpace(s) == "" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: message text is empty"}`)
				return
			}
			f.sent <- c
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":1}}`)
		case "getUpdates":
			if batch == nil {
				<-r.Context().Done() // long poll: nothing new
				return
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "result": batch})
			w.Write(b)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) all() []tgCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tgCall(nil), f.calls...)
}

// next returns the next delivered message.
func (f *fakeTelegram) next(t *testing.T) tgCall {
	t.Helper()
	select {
	case c := <-f.sent:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no message was sent")
		return tgCall{}
	}
}

// none checks that nothing else was delivered.
func (f *fakeTelegram) none(t *testing.T) {
	t.Helper()
	select {
	case c := <-f.sent:
		t.Fatalf("unexpected message %v", c.Body)
	default:
	}
}

type botEnv struct {
	d         *deps.Deps
	m         *module
	tg        *fakeTelegram
	e         *gin.Engine
	principal *auth.Principal
	loops     []func(context.Context)
}

func newBotEnv(t *testing.T) *botEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	bus := events.New()
	env := &botEnv{e: gin.New()}
	admin := env.e.Group("/api/v1/admin", func(c *gin.Context) {
		if env.principal == nil {
			c.AbortWithStatus(401)
			return
		}
		auth.SetPrincipal(c, env.principal)
		c.Next()
	})
	st := settings.New(db)
	env.d = &deps.Deps{Cfg: cfg, DB: db, Bus: bus, Auth: auth.NewService(db, 0, 0), Settings: st, Hub: agenthub.New(db, bus),
		Admin: admin, User: env.e.Group("/api/v1/user"), Public: env.e.Group("/api/v1"), Root: env.e,
		Background: func(fn func(ctx context.Context)) { env.loops = append(env.loops, fn) }}
	site := st.Site()
	site.PublicURL = "https://panel.example"
	if err := st.SetSite(site); err != nil {
		t.Fatal(err)
	}
	sub := subscription.Register(env.d)
	Register(env.d, sub) // the HTTP endpoints; the bot under test talks to the fake API
	env.tg = newFakeTelegram(t)
	env.m = &module{d: env.d, sub: sub, hc: env.tg.srv.Client(), base: env.tg.srv.URL}
	env.setBot(t, true)
	return env
}

func (env *botEnv) setBot(t *testing.T, enabled bool) {
	t.Helper()
	if err := env.d.Settings.Set("telegram", settings.Telegram{Enabled: enabled, BotToken: botToken, BotName: "mahiru_bot"}); err != nil {
		t.Fatal(err)
	}
}

// msg builds an update as Telegram delivers it.
func msg(from int64, chatType, text string) update {
	chat := from
	if chatType != "private" {
		chat = -100 - from
	}
	var u update
	raw := fmt.Sprintf(`{"update_id":1,"message":{"message_id":7,"from":{"id":%d,"username":"someone"},"chat":{"id":%d,"type":%q},"text":%q}}`, from, chat, chatType, text)
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		panic(err)
	}
	return u
}

// say delivers a message to the bot and returns the reply.
func (env *botEnv) say(t *testing.T, from int64, chatType, text string) string {
	t.Helper()
	u := msg(from, chatType, text)
	env.m.handle(context.Background(), u)
	c := env.tg.next(t)
	checkSend(t, c, u.Message.Chat.ID)
	s, _ := c.Body["text"].(string)
	return s
}

// checkSend checks that a sendMessage call is well-formed.
func checkSend(t *testing.T, c tgCall, chat int64) {
	t.Helper()
	if c.Token != botToken || c.Method != "sendMessage" || c.ContentType != "application/json" {
		t.Fatalf("call %+v", c)
	}
	if id, _ := c.Body["chat_id"].(float64); int64(id) != chat {
		t.Fatalf("chat_id %v, want %d", c.Body["chat_id"], chat)
	}
	if c.Body["parse_mode"] != "HTML" || c.Body["disable_web_page_preview"] != true {
		t.Fatalf("body %v", c.Body)
	}
}

func mkRole(t *testing.T, db *gorm.DB, name string, perms ...string) string {
	t.Helper()
	r := model.Role{Name: name, Permissions: model.J(perms)}
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func mkAdmin(t *testing.T, db *gorm.DB, name, role string, tg *int64) *model.Admin {
	t.Helper()
	a := &model.Admin{Username: name, RoleID: role, Status: model.StatusActive, TelegramID: tg}
	if err := db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	return a
}

func mkUser(t *testing.T, db *gorm.DB, name string, tg *int64) *model.User {
	t.Helper()
	u := &model.User{Username: name, Status: model.StatusActive, TelegramID: tg}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func ptr(v int64) *int64 { return &v }

func telegramID(t *testing.T, db *gorm.DB, m any, id string) *int64 {
	t.Helper()
	var row struct{ TelegramID *int64 }
	if err := db.Model(m).Select("telegram_id").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.TelegramID
}

// quiet delivers a message and checks that the bot does not answer.
func (env *botEnv) quiet(t *testing.T, from int64, chatType, text string) {
	t.Helper()
	env.m.handle(context.Background(), msg(from, chatType, text))
	env.tg.none(t)
}

// Unknown accounts get no answer at all; bound ones get help in Chinese.
func TestOnlyBoundAccountsAreAnswered(t *testing.T) {
	env := newBotEnv(t)
	for _, text := range []string{"/start", "/help", "hello there", "/me", "/sub", "/servers", "/bind", "/bind ZZZZZZZZ", "/start ZZZZZZZZ"} {
		env.quiet(t, 42, "private", text)
	}
	mkUser(t, env.d.DB, "bound", ptr(43))
	for _, text := range []string{"/start", "/help", "/HELP", "/help@mahiru_bot", "  /start  "} {
		if r := env.say(t, 43, "private", text); !strings.Contains(r, "/me — 我的套餐与流量") || strings.Contains(r, "/servers") {
			t.Fatalf("%q: %q", text, r)
		}
	}
	if r := env.say(t, 43, "private", "hello"); r != "没有这个命令，发送 /help 查看可用命令。" {
		t.Fatalf("unknown: %q", r)
	}
	// groups: silent, even for bound accounts
	env.quiet(t, 43, "group", "/help")
}

// codes from the panel, single-use, expiring, private chats only; a code
// sent through the t.me link arrives as /start CODE
func TestBindAdmin(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	role := mkRole(t, db, "ops", "servers:read")
	alice := mkAdmin(t, db, "alice", role, nil)
	bob := mkAdmin(t, db, "bob", role, nil)
	aliceUser := mkUser(t, db, "alice-user", nil)
	db.Model(aliceUser).Update("admin_id", alice.ID)

	issue := func(a *model.Admin) string {
		t.Helper()
		env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: a.ID, Name: a.Username, SessionID: "ses_" + a.ID}
		w := httptest.NewRecorder()
		env.e.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/admin/telegram/bind-code", nil))
		var out struct {
			Data struct {
				Code      string    `json:"code"`
				Command   string    `json:"command"`
				Link      string    `json:"link"`
				BotName   string    `json:"bot_name"`
				ExpiresAt time.Time `json:"expires_at"`
			} `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Data.Code) != 8 || out.Data.BotName != "mahiru_bot" ||
			out.Data.Command != "/start "+out.Data.Code || out.Data.Link != "https://t.me/mahiru_bot?start="+out.Data.Code ||
			time.Until(out.Data.ExpiresAt) < 9*time.Minute || time.Until(out.Data.ExpiresAt) > 11*time.Minute {
			t.Fatalf("bind code: %d %s", w.Code, w.Body.String())
		}
		return out.Data.Code
	}

	code := issue(alice)
	env.quiet(t, 1001, "group", "/start "+code)
	if telegramID(t, db, &model.Admin{}, alice.ID) != nil {
		t.Fatal("not bound from a group")
	}
	if r := env.say(t, 1001, "private", "/start "+strings.ToLower(code)); !strings.HasPrefix(r, "✅ 绑定成功（管理员）") || !strings.Contains(r, "/servers") {
		t.Fatalf("bind: %q", r)
	}
	if id := telegramID(t, db, &model.Admin{}, alice.ID); id == nil || *id != 1001 {
		t.Fatalf("alice telegram_id %v", id)
	}
	if id := telegramID(t, db, &model.User{}, aliceUser.ID); id == nil || *id != 1001 {
		t.Fatalf("the administrator's own user account is bound too: %v", id)
	}
	var audits []model.AuditLog
	db.Where("action = ?", "telegram.bind").Find(&audits)
	if len(audits) != 1 || audits[0].ActorKind != auth.KindTelegram || audits[0].ResourceID != alice.ID || audits[0].ResourceType != "admins" {
		t.Fatalf("audit %+v", audits)
	}
	// a used code, an unknown one: silence for unknown accounts
	env.quiet(t, 1002, "private", "/bind "+code)
	env.quiet(t, 1002, "private", "/bind ZZZZZZZZ")
	// a new code replaces the unused one; codes expire
	stale := issue(bob)
	fresh := issue(bob)
	env.quiet(t, 1002, "private", "/start "+stale)
	db.Model(&model.TelegramBindCode{}).Where("code_hash = ?", auth.HashToken(fresh)).Update("expires_at", time.Now().UTC().Add(-time.Second))
	env.quiet(t, 1002, "private", "/start "+fresh)
	// a bound account is told when a code is no good
	if r := env.say(t, 1001, "private", "/bind ZZZZZZZZ"); r != "绑定码无效或已过期，请在面板上重新生成。" {
		t.Fatalf("bad code, bound account: %q", r)
	}
	// the same Telegram account moves from alice to bob
	if r := env.say(t, 1001, "private", "/bind "+issue(bob)); !strings.HasPrefix(r, "✅ 绑定成功") {
		t.Fatalf("rebind: %q", r)
	}
	if telegramID(t, db, &model.Admin{}, alice.ID) != nil || telegramID(t, db, &model.User{}, aliceUser.ID) != nil {
		t.Fatal("alice (and her user account) are unbound when the account binds to bob")
	}
	if id := telegramID(t, db, &model.Admin{}, bob.ID); id == nil || *id != 1001 {
		t.Fatalf("bob telegram_id %v", id)
	}

	// API tokens cannot ask for a code
	env.principal = &auth.Principal{Kind: auth.KindAPIToken, ID: alice.ID, TokenID: "tok_1"}
	w := httptest.NewRecorder()
	env.e.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/admin/telegram/bind-code", nil))
	if w.Code != 403 {
		t.Fatalf("api token: %d", w.Code)
	}
}

// An administrator binds a user from the user dialog (the user's own
// account then binds its administrator too) and unbinds it there.
func TestBindUserFromPanelAndUnbind(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	u := mkUser(t, db, "carol", nil)
	env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_x", Perms: auth.NewPermSet([]string{"users:write"})}
	w := httptest.NewRecorder()
	env.e.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/admin/users/"+u.ID+"/telegram/bind-code", nil))
	var out struct {
		Data struct{ Code string } `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Data.Code == "" {
		t.Fatalf("bind code: %d %s", w.Code, w.Body.String())
	}
	if r := env.say(t, 2001, "private", "/start "+out.Data.Code); !strings.HasPrefix(r, "✅ 绑定成功\n") || strings.Contains(r, "/servers") {
		t.Fatalf("bind: %q", r)
	}
	if id := telegramID(t, db, &model.User{}, u.ID); id == nil || *id != 2001 {
		t.Fatalf("user telegram_id %v", id)
	}
	// /unbind asks first
	if r := env.say(t, 2001, "private", "/unbind"); !strings.Contains(r, "/unbind 确认") {
		t.Fatalf("unbind: %q", r)
	}
	if r := env.say(t, 2001, "private", "/unbind 确认"); r != "已解绑。" {
		t.Fatalf("unbind: %q", r)
	}
	if telegramID(t, db, &model.User{}, u.ID) != nil {
		t.Fatal("still bound")
	}
	env.quiet(t, 2001, "private", "/me") // unbound: silence

	// the panel unbinds too — and MUST NOT clear an Admin sharing the same telegram_id!
	role := mkRole(t, db, "ops", "users:write")
	sharedAdmin := mkAdmin(t, db, "shared-admin", role, ptr(2002))
	db.Model(u).Update("telegram_id", 2002)
	w = httptest.NewRecorder()
	env.e.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/v1/admin/users/"+u.ID+"/telegram", nil))
	if w.Code != 204 || telegramID(t, db, &model.User{}, u.ID) != nil {
		t.Fatalf("panel unbind: %d", w.Code)
	}
	if aid := telegramID(t, db, &model.Admin{}, sharedAdmin.ID); aid == nil || *aid != 2002 {
		t.Fatalf("admin telegram_id was wiped when unbinding user: %v", aid)
	}
	env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_y", Perms: auth.NewPermSet([]string{"users:read"})}
	w = httptest.NewRecorder()
	env.e.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/admin/users/"+u.ID+"/telegram/bind-code", nil))
	if w.Code != 403 {
		t.Fatalf("users:read may not bind: %d", w.Code)
	}
}

// /me, /traffic, /nodes and /sub for bound, active users.
func TestUserQueries(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	u := mkUser(t, db, "al<i>ce", ptr(3001))

	if r := env.say(t, 3001, "private", "/nodes"); r != "没有可用的节点。" {
		t.Fatalf("no plan: %q", r)
	}
	tokyo := model.Node{Name: "Tokyo & Osaka", Type: "vless", Visible: true, Enabled: true, Health: "healthy", LatencyMs: 42}
	hidden := model.Node{Name: "Hidden", Type: "vless", Visible: true, Enabled: true}
	other := model.Node{Name: "Other", Type: "vless", Visible: true, Enabled: true}
	for _, n := range []*model.Node{&tokyo, &hidden, &other} {
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&hidden).Update("visible", false)
	exp := time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC)
	start := time.Now().UTC().Add(-time.Hour)
	ents := []*model.UserEntitlement{
		{UserID: u.ID, Snapshot: model.J(model.PlanSnapshot{Name: "Pro <10G>", NodeIDs: []string{tokyo.ID, hidden.ID}}),
			TrafficLimit: 10 << 30, UsedUp: 1 << 29, UsedDown: 1 << 29, StartsAt: start, ExpiresAt: &exp, Status: model.EntActive, Priority: 1},
		{UserID: u.ID, Snapshot: model.J(model.PlanSnapshot{Name: "Forever"}), Unlimited: true, StartsAt: start, Status: model.EntActive, Priority: 2},
		{UserID: u.ID, Snapshot: model.J(model.PlanSnapshot{Name: "Old", NodeIDs: []string{other.ID}}), TrafficLimit: 1 << 30, StartsAt: start, Status: model.EntCancelled, Priority: 3},
	}
	for _, e := range ents {
		if err := db.Create(e).Error; err != nil {
			t.Fatal(err)
		}
	}

	r := env.say(t, 3001, "private", "/me")
	for _, want := range []string{"<b>al&lt;i&gt;ce</b>", "📦 Pro &lt;10G&gt;（正常）\n已用 1.00 GB，剩余 9.00 GB\n到期 2099-01-02", "📦 Forever（正常）\n已用 0 B，剩余 不限量\n到期 永久"} {
		if !strings.Contains(r, want) {
			t.Fatalf("/me:\n%q\nmissing %q", r, want)
		}
	}
	if strings.Contains(r, "Old") {
		t.Fatalf("/me shows a cancelled plan: %q", r)
	}
	if r := env.say(t, 3001, "private", "/nodes"); r != "<b>可用节点</b>\n🟢 Tokyo &amp; Osaka  42ms" {
		t.Fatalf("/nodes: %q", r)
	}
	if r := env.say(t, 3001, "private", "/traffic"); !strings.Contains(r, "今日：↑ 0 B  ↓ 0 B") {
		t.Fatalf("/traffic: %q", r)
	}

	r = env.say(t, 3001, "private", "/sub")
	var sub model.Subscription
	if err := db.Where("owner_kind = ? AND owner_id = ?", "user", u.ID).Take(&sub).Error; err != nil {
		t.Fatalf("subscription created on demand: %v", err)
	}
	var tok model.SubscriptionToken
	db.Where("subscription_id = ?", sub.ID).Take(&tok)
	url := "https://panel.example" + env.d.Cfg.Subscription.PathPrefix + "/" + tok.Token.Plain()
	if !strings.Contains(r, "<code>"+url+"</code>") {
		t.Fatalf("/sub: %q, want %s", r, url)
	}

	// a disabled account is treated as unbound: silence
	db.Model(u).Update("status", model.StatusDisabled)
	env.quiet(t, 3001, "private", "/me")
}

// /servers, /alerts and /user need a bound, active administrator whose role
// holds the same permission as the web API.
func TestAdminCommandsRBAC(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	observer := mkRole(t, db, "observer", "servers:read", "alerts:read", "users:read")
	userAdmin := mkRole(t, db, "user_admin", "users:write")
	writer := mkRole(t, db, "net", "servers:write") // write implies read
	mkAdmin(t, db, "obs", observer, ptr(4001))
	mkAdmin(t, db, "ua", userAdmin, ptr(4002))
	mkAdmin(t, db, "net", writer, ptr(4004))
	off := mkAdmin(t, db, "off", observer, ptr(4005))
	db.Model(off).Update("status", model.StatusDisabled)
	mkUser(t, db, "plain", ptr(4003))

	if r := env.say(t, 4001, "private", "/servers"); r != "还没有服务器。" {
		t.Fatalf("no servers: %q", r)
	}
	for _, s := range []*model.Server{{Name: "b-node", Status: "offline"}, {Name: "a<node>", Status: "online"}} {
		if err := db.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	if r := env.say(t, 4001, "private", "/servers"); r != "<b>服务器</b>\n🟢 在线  a&lt;node&gt;\n🔴 离线  b-node\n" {
		t.Fatalf("/servers: %q", r)
	}
	if r := env.say(t, 4004, "private", "/servers"); !strings.Contains(r, "b-node") {
		t.Fatalf("servers:write: %q", r)
	}
	if r := env.say(t, 4001, "private", "/alerts"); r != "没有未处理的告警。" {
		t.Fatalf("no alerts: %q", r)
	}
	now := time.Now().UTC()
	db.Create(&model.AlertEvent{Severity: "critical", Subject: "CPU > 90% on <a>", Status: "firing", FiredAt: now})
	db.Create(&model.AlertEvent{Severity: "warning", Subject: "disk", Status: "firing", FiredAt: now.Add(-time.Hour)})
	db.Create(&model.AlertEvent{Severity: "warning", Subject: "gone", Status: "resolved", FiredAt: now})
	if r := env.say(t, 4001, "private", "/alerts"); r != "<b>未处理的告警</b>\n• [严重] CPU &gt; 90% on &lt;a&gt;\n• [警告] disk\n" {
		t.Fatalf("/alerts: %q", r)
	}
	if r := env.say(t, 4001, "private", "/user plain"); !strings.Contains(r, "<b>plain</b>") || !strings.Contains(r, "Telegram：已绑定") {
		t.Fatalf("/user: %q", r)
	}
	if r := env.say(t, 4001, "private", "/user nobody"); r != "没有这个用户：nobody" {
		t.Fatalf("/user unknown: %q", r)
	}

	for _, c := range []struct {
		from int64
		cmd  string
	}{
		{4002, "/servers"}, {4002, "/alerts"}, // role without the permission
		{4004, "/alerts"}, {4004, "/user plain"},
		{4003, "/servers"}, {4003, "/alerts"}, // a user, not an administrator
	} {
		if r := env.say(t, c.from, "private", c.cmd); r != "没有权限。" {
			t.Errorf("%d %s: %q", c.from, c.cmd, r)
		}
	}
	env.quiet(t, 4005, "private", "/servers") // disabled administrator: silence
	env.quiet(t, 4999, "private", "/alerts")  // nobody
}

// Notifications go to bound, active administrators allowed to read alerts,
// as the 通知推送 switches say.
func TestPushes(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	reader := mkRole(t, db, "reader", "alerts:read")
	other := mkRole(t, db, "other", "users:read")
	mkAdmin(t, db, "r1", reader, ptr(5001))
	mkAdmin(t, db, "r2", reader, nil)
	mkAdmin(t, db, "o1", other, ptr(5002))
	off := mkAdmin(t, db, "r3", reader, ptr(5003))
	db.Model(off).Update("status", model.StatusDisabled)

	env.m.onNotify(events.Event{Topic: "notify", Data: map[string]any{"event": "cpu_high", "severity": "critical", "title": "[严重] node <x>", "body": "CPU 95%"}})
	c := env.tg.next(t)
	checkSend(t, c, 5001)
	if c.Body["text"] != "🚨 <b>[严重] node &lt;x&gt;</b>\nCPU 95%" {
		t.Fatalf("text %q", c.Body["text"])
	}
	time.Sleep(200 * time.Millisecond) // pushes run in goroutines
	env.tg.none(t)

	// switches: logins and subscription fetches are off by default
	env.m.onLogin("user", "carol", "1.2.3.4", "curl")
	env.m.onFetch(events.Event{Topic: "subscription.fetch", Data: map[string]any{"name": "x", "client": "clash", "ip": "1.2.3.4"}})
	time.Sleep(100 * time.Millisecond)
	env.tg.none(t)
	tg := env.m.load()
	tg.Notify = &settings.TelegramNotify{Login: true, ServerStatus: false, Alerts: true}
	if err := env.d.Settings.Set("telegram", tg); err != nil {
		t.Fatal(err)
	}
	env.m.onLogin("admin", "root", "1.2.3.4", "Firefox")
	c = env.tg.next(t)
	if txt, _ := c.Body["text"].(string); !strings.HasPrefix(txt, "🔐 <b>管理员登录</b>\nroot") {
		t.Fatalf("login push %q", txt)
	}
	env.m.onNotify(events.Event{Topic: "notify", Data: map[string]any{"event": "server_offline", "severity": "critical", "title": "x"}})
	time.Sleep(100 * time.Millisecond)
	env.tg.none(t) // server status switched off

	env.setBot(t, false)
	env.m.onNotify(events.Event{Topic: "notify", Data: map[string]any{"event": "cpu_high", "severity": "warning", "title": "x"}})
	time.Sleep(100 * time.Millisecond)
	env.tg.none(t)
}

// The daily report sums today's traffic on the panel's calendar.
func TestDailyReport(t *testing.T) {
	env := newBotEnv(t)
	db := env.d.DB
	u := mkUser(t, db, "heavy", nil)
	now := time.Now()
	day := clock.DayStart(now)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: day, Up: 1 << 30, Down: 3 << 30})
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimUser, DimID: u.ID, TS: day, Up: 1 << 30, Down: 1 << 30})
	r := env.m.dailyReport(now)
	for _, want := range []string{"流量日报", "总计 4.00 GB（↑ 1.00 GB  ↓ 3.00 GB）", "1. heavy  2.00 GB", "服务器在线 0 / 0"} {
		if !strings.Contains(r, want) {
			t.Fatalf("report %q misses %q", r, want)
		}
	}
}

// A disabled bot, or one without a token, never calls Telegram.
func TestSendNeedsEnabledBot(t *testing.T) {
	env := newBotEnv(t)
	env.setBot(t, false)
	env.m.handle(context.Background(), msg(6001, "private", "/help"))
	env.d.Settings.Set("telegram", settings.Telegram{Enabled: true})
	env.m.handle(context.Background(), msg(6001, "private", "/help"))
	if n := len(env.tg.all()); n != 0 {
		t.Fatalf("%d calls", n)
	}
}

// Errors from the Bot API are reported without the token-bearing URL.
func TestCallErrors(t *testing.T) {
	env := newBotEnv(t)
	ctx := context.Background()
	env.tg.mu.Lock()
	env.tg.answer = func(string) (int, string) {
		return 400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
	}
	env.tg.mu.Unlock()
	if err := env.m.call(ctx, botToken, "sendMessage", map[string]any{"chat_id": 1, "text": "x"}, nil); err == nil ||
		err.Error() != "telegram sendMessage: Bad Request: chat not found" {
		t.Fatalf("api error: %v", err)
	}
	env.tg.mu.Lock()
	env.tg.answer = func(string) (int, string) { return 502, `<html>bad gateway</html>` }
	env.tg.mu.Unlock()
	if err := env.m.call(ctx, botToken, "getMe", map[string]any{}, nil); err == nil || err.Error() != "telegram getMe: bad response" {
		t.Fatalf("bad response: %v", err)
	}
	env.tg.mu.Lock()
	env.tg.answer = func(string) (int, string) { return 200, `{"ok":true,"result":{"id":99,"username":"mahiru_bot"}}` }
	env.tg.mu.Unlock()
	var me struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := env.m.call(ctx, botToken, "getMe", map[string]any{}, &me); err != nil || me.ID != 99 || me.Username != "mahiru_bot" {
		t.Fatalf("result: %+v %v", me, err)
	}
	env.tg.srv.Close()
	err := env.m.call(ctx, botToken, "sendMessage", map[string]any{}, nil)
	if err == nil || strings.Contains(err.Error(), botToken) || strings.Contains(err.Error(), "TEST-token") {
		t.Fatalf("transport error must not carry the token: %v", err)
	}
}

// The polling loop asks for messages only, skips bots and empty updates,
// answers the rest and moves the offset past what it has seen.
func TestPollingLoop(t *testing.T) {
	env := newBotEnv(t)
	up := func(id int64, from int64, isBot bool, text string) map[string]any {
		return map[string]any{"update_id": id, "message": map[string]any{"message_id": id,
			"from": map[string]any{"id": from, "is_bot": isBot}, "chat": map[string]any{"id": from, "type": "private"}, "text": text}}
	}
	mkUser(t, env.d.DB, "p1", ptr(7002))
	mkUser(t, env.d.DB, "p2", ptr(7003))
	env.tg.mu.Lock()
	env.tg.updates = [][]map[string]any{
		{up(10, 7001, true, "/help"), up(11, 7002, false, "/help"), {"update_id": 12}, up(13, 7009, false, "/help")},
		{up(20, 7003, false, "/nope")},
	}
	env.tg.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { env.m.loop(ctx); close(done) }()

	c := env.tg.next(t)
	checkSend(t, c, 7002)
	if !strings.Contains(c.Body["text"].(string), "/me — 我的套餐与流量") {
		t.Fatalf("first answer %v", c.Body)
	}
	c = env.tg.next(t)
	checkSend(t, c, 7003)
	if c.Body["text"] != "没有这个命令，发送 /help 查看可用命令。" {
		t.Fatalf("second answer %v", c.Body)
	}
	// wait for the third poll, then stop
	deadline := time.Now().Add(5 * time.Second)
	var polls []tgCall
	for time.Now().Before(deadline) {
		polls = polls[:0]
		for _, c := range env.tg.all() {
			if c.Method == "getUpdates" {
				polls = append(polls, c)
			}
		}
		if len(polls) >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop does not stop")
	}
	env.tg.none(t)
	if len(polls) < 3 {
		t.Fatalf("%d polls", len(polls))
	}
	for i, want := range []float64{0, 14, 21} {
		p := polls[i]
		if p.Token != botToken || p.Body["offset"] != want || p.Body["timeout"] != float64(50) {
			t.Fatalf("poll %d: %+v", i, p)
		}
		if au, _ := p.Body["allowed_updates"].([]any); len(au) != 1 || au[0] != "message" {
			t.Fatalf("allowed_updates %v", p.Body["allowed_updates"])
		}
	}
}

// The settings endpoints never return the bot token.
func TestSettingsEndpoints(t *testing.T) {
	env := newBotEnv(t)
	do := func(method, body string) (int, string) {
		var r *http.Request
		if body == "" {
			r = httptest.NewRequest(method, "/api/v1/admin/settings/telegram", nil)
		} else {
			r = httptest.NewRequest(method, "/api/v1/admin/settings/telegram", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		env.e.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_1", Perms: auth.NewPermSet([]string{"settings:write"})}
	code, body := do("GET", "")
	if code != 200 || strings.Contains(body, "TEST-token") || !strings.Contains(body, `"bot_token":"******"`) {
		t.Fatalf("GET: %d %s", code, body)
	}
	// the mask keeps the stored token
	if code, body := do("PUT", `{"enabled":true,"bot_token":"******","bot_name":"renamed_bot"}`); code != 204 {
		t.Fatalf("PUT: %d %s", code, body)
	}
	if got := env.m.load(); got.BotToken != botToken || got.BotName != "renamed_bot" || !got.Enabled {
		t.Fatalf("stored %+v", got)
	}
	// stored encrypted
	var row model.SystemSetting
	env.d.DB.Where("key = ?", "telegram").Take(&row)
	if s, ok := row.Value.V.(string); !ok || !secret.IsEncrypted(s) {
		t.Fatalf("stored in plain text: %v", row.Value.V)
	}
	if code, _ := do("PUT", `{"enabled":true,"bot_token":""}`); code != 400 {
		t.Fatalf("enabled without a token: %d", code)
	}
	if code, _ := do("PUT", `{"enabled":false,"bot_token":""}`); code != 204 {
		t.Fatalf("disable: %d", code)
	}
	env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_2", Perms: auth.NewPermSet([]string{"settings:read"})}
	if code, _ := do("GET", ""); code != 200 {
		t.Fatalf("GET with settings:read: %d", code)
	}
	if code, _ := do("PUT", `{"enabled":false}`); code != 403 {
		t.Fatalf("PUT with settings:read: %d", code)
	}
	env.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_3", Perms: auth.NewPermSet([]string{"users:read"})}
	if code, _ := do("GET", ""); code != 403 {
		t.Fatalf("GET without settings:read: %d", code)
	}
	if len(env.loops) != 2 {
		t.Fatalf("Register starts the bot loop and the daily report, got %d", len(env.loops))
	}
}

func TestPollingLoopResetsOffsetOnBotTokenChange(t *testing.T) {
	env := newBotEnv(t)
	const secondToken = "999999:NEW-token"
	up := func(id int64, from int64, text string) map[string]any {
		return map[string]any{"update_id": id, "message": map[string]any{"message_id": id,
			"from": map[string]any{"id": from, "is_bot": false}, "chat": map[string]any{"id": from, "type": "private"}, "text": text}}
	}

	var pollOffsets []float64
	var pollTokens []string
	var switched bool
	env.tg.mu.Lock()
	env.tg.answer = func(method string) (int, string) {
		switch method {
		case "getMe":
			return 200, `{"ok":true,"result":{"username":"mahiru_bot"}}`
		case "setMyCommands", "setChatMenuButton":
			return 200, `{"ok":true,"result":true}`
		case "getUpdates":
			env.tg.mu.Lock()
			last := env.tg.calls[len(env.tg.calls)-1]
			off, _ := last.Body["offset"].(float64)
			pollOffsets = append(pollOffsets, off)
			pollTokens = append(pollTokens, last.Token)
			n := len(pollOffsets)
			env.tg.mu.Unlock()
			if n == 1 {
				// First bot returns high update_id 500
				b, _ := json.Marshal(map[string]any{"ok": true, "result": []map[string]any{up(500, 9999, "/nope")}})
				return 200, string(b)
			}
			if n == 2 && !switched {
				switched = true
				// Switch to a brand new bot token before the 3rd poll
				_ = env.d.Settings.Set("telegram", settings.Telegram{Enabled: true, BotToken: secondToken, BotName: "new_bot"})
				return 200, `{"ok":true,"result":[]}`
			}
			return 200, `{"ok":true,"result":[]}`
		default:
			return 200, `{"ok":true,"result":{}}`
		}
	}
	env.tg.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { env.m.loop(ctx); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		env.tg.mu.Lock()
		n := len(pollOffsets)
		env.tg.mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	// A cancelled poll may still be finishing in the test HTTP handler.
	env.tg.mu.Lock()
	defer env.tg.mu.Unlock()
	if len(pollOffsets) < 3 {
		t.Fatalf("expected >= 3 polls, got %d", len(pollOffsets))
	}
	// Poll 1: offset 0 on botToken -> saw update 500
	// Poll 2: offset 501 on botToken -> switched token
	// Poll 3: offset MUST reset to 0 on secondToken!
	if pollOffsets[0] != 0 || pollOffsets[1] != 501 || pollOffsets[2] != 0 || pollTokens[2] != secondToken {
		t.Fatalf("offsets=%v tokens=%v", pollOffsets, pollTokens)
	}
}
