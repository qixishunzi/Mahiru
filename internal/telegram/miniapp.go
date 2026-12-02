package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/hostguard"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
)

// Telegram Mini App (站点设置 → Telegram Mini App): the bot's menu button
// opens <user center>/tg inside Telegram. The page sends the launch data
// Telegram signed with the bot token; a valid launch from a Telegram account
// bound to a user signs that user in, and the page continues to the user
// center.

// initDataMaxAge: launch data older than this is refused (Telegram creates
// it each time the Mini App opens).
const initDataMaxAge = 24 * time.Hour

var errInitData = errors.New("invalid Telegram launch data")

// verifyInitData checks Telegram's signature on Mini App launch data and
// returns the Telegram user id
// (https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app).
func verifyInitData(initData, botToken string, now time.Time) (int64, error) {
	v, err := url.ParseQuery(initData)
	if err != nil || botToken == "" {
		return 0, errInitData
	}
	got, err := hex.DecodeString(v.Get("hash"))
	if err != nil || len(got) != sha256.Size {
		return 0, errInitData
	}
	keys := make([]string, 0, len(v))
	for k := range v {
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = k + "=" + v.Get(k)
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	if !hmac.Equal(mac.Sum(nil), got) {
		return 0, errInitData
	}
	ts, err := strconv.ParseInt(v.Get("auth_date"), 10, 64)
	if err != nil {
		return 0, errInitData
	}
	if age := now.Sub(time.Unix(ts, 0)); age > initDataMaxAge || age < -5*time.Minute {
		return 0, errInitData
	}
	var u struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal([]byte(v.Get("user")), &u) != nil || u.ID == 0 {
		return 0, errInitData
	}
	return u.ID, nil
}

// miniAppURL is where the bot's menu button points: the user center address
// (the subscription address when the user entrance is there) + /tg. Telegram
// only opens https addresses.
func (m *module) miniAppURL() string {
	site := m.d.Settings.Site()
	base := site.PublicURL
	if site.UserPortalOnSubscription && site.SubscriptionURL != "" {
		base = site.SubscriptionURL
	}
	base = strings.TrimRight(base, "/")
	if !strings.HasPrefix(base, "https://") {
		return ""
	}
	return base + "/tg"
}

// miniAppLogin: POST /api/v1/user/auth/telegram {init_data}.
func (m *module) miniAppLogin(c *gin.Context) error {
	if err := auth.RequireJSON(c); err != nil {
		return err
	}
	site := m.d.Settings.Site()
	t := m.load()
	if !site.TelegramMiniApp || !t.Enabled || t.BotToken == "" {
		return httpx.NotFound("telegram mini app")
	}
	if _, users := hostguard.LoginKinds(site, c.Request.Host); !users {
		return httpx.Forbidden("users cannot sign in at this address")
	}
	var in struct {
		InitData string `json:"init_data"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	tgID, err := verifyInitData(in.InitData, t.BotToken, time.Now())
	if err != nil {
		return httpx.Unauthenticated(err.Error())
	}
	var u model.User
	if err := m.d.DB.Where("telegram_id = ?", tgID).Take(&u).Error; err != nil {
		return &httpx.Error{Status: 403, Code: "telegram_not_bound", Message: "this Telegram account is not bound to a user"}
	}
	_, tok, err := m.d.Auth.LoginUserTelegram(c, &u)
	if err != nil {
		return err
	}
	m.d.Auth.SetSessionCookie(c, auth.UserCookie, tok, m.d.Auth.UserTTL)
	httpx.OK(c, gin.H{"username": u.Username})
	return nil
}

// syncMenu points the bot's menu button at the Mini App while it is on, and
// back to the command list when it is off (only when that changed).
func (m *module) syncMenu(ctx context.Context, t settings.Telegram) {
	url := ""
	if m.d.Settings.Site().TelegramMiniApp {
		url = m.miniAppURL()
	}
	key := t.BotToken + "|" + url
	if key == m.menu {
		return
	}
	button := map[string]any{"type": "default"}
	if url != "" {
		button = map[string]any{"type": "web_app", "text": "用户中心", "web_app": map[string]string{"url": url}}
	}
	if err := m.call(ctx, t.BotToken, "setChatMenuButton", map[string]any{"menu_button": button}, nil); err != nil {
		slog.Warn("telegram menu button not set", "err", err)
		return
	}
	m.menu = key
}
