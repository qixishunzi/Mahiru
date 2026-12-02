package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Bark (https://github.com/Finb/bark-server) push: POST JSON to <server>/push
// with device_key in the body. Response: {"code":200,"message":"success",...}.
//
// level "auto" maps severity: critical -> critical, warning -> timeSensitive,
// info/resolved -> active.

var (
	barkKeyRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	barkSoundRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

var barkLevels = map[string]string{
	SeverityCritical: "critical",
	SeverityWarning:  "timeSensitive",
	SeverityInfo:     "active",
	SeverityResolved: "active",
}

type bark struct {
	endpoint  string
	deviceKey string
	group     string
	sound     string
	level     string
	d         doer
	red       redactor
}

func newBark(cfg map[string]string, opt Options) (Sender, error) {
	allowPrivate := cfg["allow_private"] == "true"
	u, err := checkHTTPURL("server", cfg["server"], allowPrivate)
	if err != nil {
		return nil, err
	}
	if u.RawQuery != "" || u.User != nil {
		return nil, configErr("server must not contain a query or credentials")
	}
	if !barkKeyRe.MatchString(cfg["device_key"]) {
		return nil, configErr("device_key has an invalid format")
	}
	if s := cfg["sound"]; s != "" && !barkSoundRe.MatchString(s) {
		return nil, configErr("sound has an invalid format")
	}
	if len(cfg["group"]) > 64 {
		return nil, configErr("group is too long")
	}
	if u, err = overrideBase(u, opt.BaseURL); err != nil {
		return nil, err
	}
	return &bark{
		endpoint:  strings.TrimRight(u.String(), "/") + "/push",
		deviceKey: cfg["device_key"],
		group:     cfg["group"],
		sound:     cfg["sound"],
		level:     cfg["level"],
		d:         newDoer(opt, allowPrivate),
		red:       newRedactor(cfg["device_key"]),
	}, nil
}

func (b *bark) Kind() string { return KindBark }

func (b *bark) Send(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	level := b.level
	if level == "" || level == "auto" {
		level = barkLevels[m.Severity]
	}
	body := m.Body
	if body == "" {
		body = m.Title
	}
	payload := map[string]any{
		"device_key": b.deviceKey,
		"title":      truncateRunes(displayTitle(m), 256),
		"body":       truncateRunes(body, 4000),
		"level":      level,
	}
	if b.group != "" {
		payload["group"] = b.group
	}
	if b.sound != "" {
		payload["sound"] = b.sound
	}
	if m.URL != "" {
		payload["url"] = m.URL
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	h := http.Header{"Content-Type": {"application/json; charset=utf-8"}}
	resp, err := doHTTP(ctx, b.d, KindBark, http.MethodPost, b.endpoint, data, h, b.red)
	if err != nil {
		return err
	}
	var r struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(resp, &r) == nil && r.Code != nil && *r.Code != 200 {
		return fmt.Errorf("bark: API error %d: %s", *r.Code, truncateBytes(b.red.apply(r.Message), maxErrorSnippet))
	}
	return nil
}
