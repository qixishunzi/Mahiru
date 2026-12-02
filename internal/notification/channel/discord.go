package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Discord "Execute Webhook" (https://discord.com/developers/docs/resources/webhook#execute-webhook).
// The message is sent as one embed; allowed_mentions is empty so alert text
// can never ping @everyone or roles.

var discordPathRe = regexp.MustCompile(`^/api(/v[0-9]+)?/webhooks/[0-9]{1,30}/[A-Za-z0-9_-]{1,200}/?$`)

var discordHosts = map[string]bool{
	"discord.com": true, "discordapp.com": true,
	"ptb.discord.com": true, "canary.discord.com": true,
}

var discordColors = map[string]int{
	SeverityInfo:     0x3498DB,
	SeverityWarning:  0xF1C40F,
	SeverityCritical: 0xE74C3C,
	SeverityResolved: 0x2ECC71,
}

type discord struct {
	url string
	d   doer
	red redactor
	now func() time.Time
}

func newDiscord(cfg map[string]string, opt Options) (Sender, error) {
	u, err := checkHTTPURL("webhook_url", cfg["webhook_url"], false)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" || !discordHosts[strings.ToLower(u.Hostname())] || u.Port() != "" || u.User != nil ||
		!discordPathRe.MatchString(u.Path) {
		return nil, configErr("webhook_url must be a https://discord.com/api/webhooks/<id>/<token> URL")
	}
	token := u.Path[strings.LastIndex(strings.TrimSuffix(u.Path, "/"), "/")+1:]
	if u, err = overrideBase(u, opt.BaseURL); err != nil {
		return nil, err
	}
	return &discord{
		url: u.String(),
		d:   newDoer(opt, false),
		red: newRedactor(strings.TrimSuffix(token, "/")),
		now: time.Now,
	}, nil
}

func (s *discord) Kind() string { return KindDiscord }

func (s *discord) Send(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	embed := map[string]any{
		"title":     truncateRunes(displayTitle(m), 256),
		"color":     discordColors[m.Severity],
		"timestamp": s.now().UTC().Format(time.RFC3339),
	}
	if m.Body != "" {
		embed["description"] = truncateRunes(m.Body, 4096)
	}
	if m.URL != "" {
		embed["url"] = m.URL
	}
	payload, err := json.Marshal(map[string]any{
		"embeds":           []any{embed},
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		return err
	}
	_, err = doHTTP(ctx, s.d, KindDiscord, http.MethodPost, s.url, payload, http.Header{"Content-Type": {"application/json"}}, s.red)
	return err
}
