package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Telegram Bot API sendMessage with parse_mode=HTML.
// https://core.telegram.org/bots/api#sendmessage

var (
	telegramTokenRe = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,128}$`)
	telegramChatRe  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$`)
)

const telegramMaxBodyRunes = 3500 // sendMessage text limit is 4096 after entity parsing

type telegram struct {
	endpoint string
	chatID   string
	d        doer
	red      redactor
}

func newTelegram(cfg map[string]string, opt Options) (Sender, error) {
	token := cfg["bot_token"]
	if !telegramTokenRe.MatchString(token) {
		return nil, configErr("bot_token has an invalid format")
	}
	if !telegramChatRe.MatchString(cfg["chat_id"]) {
		return nil, configErr("chat_id must be a numeric ID or @channelusername")
	}
	base, err := checkHTTPURL("api_base", cfg["api_base"], false)
	if err != nil {
		return nil, err
	}
	if base.RawQuery != "" {
		return nil, configErr("api_base must not contain a query")
	}
	if base, err = overrideBase(base, opt.BaseURL); err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(base.String(), "/") + "/bot" + token + "/sendMessage"
	return &telegram{
		endpoint: endpoint,
		chatID:   cfg["chat_id"],
		d:        newDoer(opt, false),
		red:      newRedactor(token),
	}, nil
}

func (t *telegram) Kind() string { return KindTelegram }

// escapeTelegramHTML escapes the characters Telegram's HTML parse mode
// requires (&, <, >) plus '"' for attribute values.
func escapeTelegramHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func telegramText(m Message) string {
	var b strings.Builder
	b.WriteString("<b>")
	b.WriteString(escapeTelegramHTML(truncateRunes(displayTitle(m), 256)))
	b.WriteString("</b>")
	if m.Body != "" {
		b.WriteString("\n\n")
		b.WriteString(escapeTelegramHTML(truncateRunes(m.Body, telegramMaxBodyRunes)))
	}
	if m.URL != "" {
		b.WriteString("\n\n<a href=\"")
		b.WriteString(escapeTelegramHTML(m.URL))
		b.WriteString("\">Open</a>")
	}
	return b.String()
}

func (t *telegram) Send(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{
		"chat_id":                  t.chatID,
		"text":                     telegramText(m),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}
	h := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
	data, err := doHTTP(ctx, t.d, KindTelegram, http.MethodPost, t.endpoint, payload, h, t.red)
	if err != nil {
		return err
	}
	var resp struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("telegram: unexpected response: %s", snippet(data, t.red))
	}
	if !resp.OK {
		return fmt.Errorf("telegram: API error %d: %s", resp.ErrorCode, truncateBytes(t.red.apply(resp.Description), maxErrorSnippet))
	}
	return nil
}
