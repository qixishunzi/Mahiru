package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"mahiru/internal/deps"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/safehttp"
)

// MaxDocument is the largest file a bot may send.
const MaxDocument = 50 << 20

// apiBase is the Bot API address (tests point it elsewhere).
var apiBase = "https://api.telegram.org"

// SendDocument sends a file through the panel's bot to every bound, active
// administrator who may manage backups (备份 → Telegram).
func SendDocument(ctx context.Context, d *deps.Deps, name string, data []byte, caption string) error {
	var t settings.Telegram
	_ = d.Settings.Get("telegram", &t)
	if !t.Enabled || t.BotToken == "" {
		return errors.New("the Telegram bot is not enabled")
	}
	if len(data) > MaxDocument {
		return fmt.Errorf("the file is %d MB; Telegram bots send at most 50 MB", len(data)>>20)
	}
	var admins []model.Admin
	d.DB.Where("telegram_id IS NOT NULL AND status = ?", model.StatusActive).Find(&admins)
	var chats []int64
	for _, a := range admins {
		if d.Auth == nil || d.Auth.RolePerms(a.RoleID).Has("backups:write") {
			chats = append(chats, *a.TelegramID)
		}
	}
	if len(chats) == 0 {
		return errors.New("no administrator who manages backups has bound Telegram")
	}
	hc := safehttp.NewHTTPClient(safehttp.Options{Timeout: 10 * time.Minute})
	for _, chat := range chats {
		if err := sendDocument(ctx, hc, t.BotToken, chat, name, data, caption); err != nil {
			return err
		}
	}
	return nil
}

func sendDocument(ctx context.Context, hc *http.Client, token string, chat int64, name string, data []byte, caption string) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("chat_id", strconv.FormatInt(chat, 10)) // writes to memory
	if caption != "" {
		_ = mw.WriteField("caption", caption) // writes to memory
	}
	fw, err := mw.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	_, _ = fw.Write(data) // writes to memory
	_ = mw.Close()        // writes to memory
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/bot"+token+"/sendDocument", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := hc.Do(req)
	if err != nil {
		return errors.New("telegram sendDocument: request failed") // never echo the token-bearing URL
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return errors.New("telegram sendDocument: bad response")
	}
	if !env.OK {
		return fmt.Errorf("telegram sendDocument: %s", env.Description)
	}
	return nil
}
