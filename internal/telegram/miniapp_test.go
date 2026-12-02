package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahiru/internal/auth"
	"mahiru/internal/model"
)

// signInitData builds launch data the way Telegram does.
func signInitData(t *testing.T, token string, fields map[string]string) string {
	t.Helper()
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, len(keys))
	v := url.Values{}
	for i, k := range keys {
		lines[i] = k + "=" + fields[k]
		v.Set(k, fields[k])
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	v.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return v.Encode()
}

func TestVerifyInitData(t *testing.T) {
	const token = "123456:test-bot-token"
	now := time.Unix(1_800_000_000, 0)
	fields := map[string]string{
		"auth_date": strconv.FormatInt(now.Add(-time.Minute).Unix(), 10),
		"query_id":  "AAHdF6IQAAAAAN0XohDhrOrc",
		"user":      `{"id":279058397,"first_name":"Test","username":"tester","language_code":"zh-hans"}`,
	}
	good := signInitData(t, token, fields)
	id, err := verifyInitData(good, token, now)
	if err != nil || id != 279058397 {
		t.Fatalf("valid launch data: id=%d err=%v", id, err)
	}
	if _, err := verifyInitData(good, "123456:another-token", now); err == nil {
		t.Fatal("data signed with another bot's token must be refused")
	}
	// a changed field breaks the signature
	tampered := strings.Replace(good, "279058397", "279058398", 1)
	if _, err := verifyInitData(tampered, token, now); err == nil {
		t.Fatal("tampered user id must be refused")
	}
	if _, err := verifyInitData(good, token, now.Add(25*time.Hour)); err == nil {
		t.Fatal("stale launch data must be refused")
	}
	if _, err := verifyInitData("user=%7B%7D&hash=zz", token, now); err == nil {
		t.Fatal("malformed hash must be refused")
	}
	noUser := signInitData(t, token, map[string]string{"auth_date": fields["auth_date"]})
	if _, err := verifyInitData(noUser, token, now); err == nil {
		t.Fatal("launch data without a user must be refused")
	}
	if _, err := verifyInitData(good, "", now); err == nil {
		t.Fatal("no bot token: nothing verifies")
	}
}

func TestMiniAppLogin(t *testing.T) {
	env := newBotEnv(t)
	mkUser(t, env.d.DB, "alice", ptr(279058397))
	off := mkUser(t, env.d.DB, "bob", ptr(42))
	env.d.DB.Model(off).Update("status", model.StatusDisabled)
	login := func(initData string) (int, string, string) {
		r := httptest.NewRequest("POST", "/api/v1/user/auth/telegram", strings.NewReader(`{"init_data":`+strconv.Quote(initData)+`}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		env.e.ServeHTTP(w, r)
		return w.Code, w.Body.String(), w.Header().Get("Set-Cookie")
	}
	launch := func(tgID int64, token string) string {
		return signInitData(t, token, map[string]string{
			"auth_date": strconv.FormatInt(time.Now().Unix(), 10),
			"user":      `{"id":` + strconv.FormatInt(tgID, 10) + `,"first_name":"T"}`,
		})
	}
	if code, _, _ := login(launch(279058397, botToken)); code != 404 {
		t.Fatalf("Mini App off: %d", code)
	}
	site := env.d.Settings.Site()
	site.TelegramMiniApp = true
	if err := env.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	code, body, cookie := login(launch(279058397, botToken))
	if code != 200 || !strings.Contains(body, `"username":"alice"`) || !strings.HasPrefix(cookie, auth.UserCookie+"=") {
		t.Fatalf("bound account: %d %s %q", code, body, cookie)
	}
	var sessions int64
	env.d.DB.Model(&model.Session{}).Where("subject_kind = ?", auth.KindUser).Count(&sessions)
	if sessions != 1 {
		t.Fatalf("sessions: %d", sessions)
	}
	if code, body, _ := login(launch(777, botToken)); code != 403 || !strings.Contains(body, "telegram_not_bound") {
		t.Fatalf("unbound account: %d %s", code, body)
	}
	if code, _, cookie := login(launch(279058397, "999:other-bot")); code != 401 || cookie != "" {
		t.Fatalf("forged launch data: %d %q", code, cookie)
	}
	if code, _, cookie := login(launch(42, botToken)); code != 401 || cookie != "" {
		t.Fatalf("disabled user: %d %q", code, cookie)
	}
	env.setBot(t, false)
	if code, _, _ := login(launch(279058397, botToken)); code != 404 {
		t.Fatalf("bot off: %d", code)
	}
}

func TestMiniAppMenuButton(t *testing.T) {
	env := newBotEnv(t)
	env.tg.answer = func(string) (int, string) { return 200, `{"ok":true,"result":true}` }
	ctx := context.Background()
	buttons := func() []map[string]any {
		var out []map[string]any
		for _, c := range env.tg.all() {
			if c.Method == "setChatMenuButton" {
				out = append(out, c.Body["menu_button"].(map[string]any))
			}
		}
		return out
	}
	tg := env.m.load()
	env.m.syncMenu(ctx, tg)
	if b := buttons(); len(b) != 1 || b[0]["type"] != "default" {
		t.Fatalf("Mini App off: %v", b)
	}
	site := env.d.Settings.Site()
	site.TelegramMiniApp = true
	if err := env.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	env.m.syncMenu(ctx, tg)
	env.m.syncMenu(ctx, tg) // unchanged: not sent again
	b := buttons()
	if len(b) != 2 || b[1]["type"] != "web_app" || b[1]["web_app"].(map[string]any)["url"] != "https://panel.example/tg" {
		t.Fatalf("Mini App on: %v", b)
	}
	// the user center on the subscription address
	site.SubscriptionURL, site.UserPortalOnSubscription = "https://sub.example/", true
	if err := env.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	env.m.syncMenu(ctx, tg)
	if b := buttons(); len(b) != 3 || b[2]["web_app"].(map[string]any)["url"] != "https://sub.example/tg" {
		t.Fatalf("on the subscription address: %v", b)
	}
	// Telegram opens only https pages: no button for a plain-http panel
	site.UserPortalOnSubscription, site.PublicURL = false, "http://panel.example"
	if err := env.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	env.m.syncMenu(ctx, tg)
	if b := buttons(); len(b) != 4 || b[3]["type"] != "default" {
		t.Fatalf("plain http: %v", b)
	}
}
