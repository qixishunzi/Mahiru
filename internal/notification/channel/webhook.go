package channel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Generic JSON webhook.
//
// Body: {"title","body","severity","url","sent_at"} (sent_at RFC 3339 UTC).
// With a secret configured the request carries
//
//	X-Mahiru-Timestamp: <unix seconds, equal to sent_at>
//	X-Mahiru-Signature: sha256=<hex HMAC-SHA256(secret, raw request body)>
//
// The timestamp is part of the signed body (sent_at), so receivers can reject
// replays by checking sent_at/X-Mahiru-Timestamp freshness after verifying
// the signature.

const (
	webhookSignatureHeader = "X-Mahiru-Signature"
	webhookTimestampHeader = "X-Mahiru-Timestamp"
	webhookMaxHeaders      = 20
)

// Headers users may not set through the headers field.
var webhookReservedHeaders = map[string]bool{
	"host": true, "content-length": true, "content-type": true, "transfer-encoding": true,
	"connection": true, "te": true, "upgrade": true, "trailer": true, "keep-alive": true,
	"proxy-authorization": true, "proxy-connection": true,
	strings.ToLower(webhookSignatureHeader): true, strings.ToLower(webhookTimestampHeader): true,
}

type webhook struct {
	url     string
	method  string
	secret  string
	headers http.Header
	d       doer
	red     redactor
	now     func() time.Time
}

func validHeaderName(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

func newWebhook(cfg map[string]string, opt Options) (Sender, error) {
	allowPrivate := cfg["allow_private"] == "true"
	u, err := checkHTTPURL("url", cfg["url"], allowPrivate)
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	var secrets []string
	if raw := cfg["headers"]; raw != "" {
		var m map[string]string
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, configErr("headers must be a JSON object of string values")
		}
		if len(m) > webhookMaxHeaders {
			return nil, configErr("headers allows at most %d entries", webhookMaxHeaders)
		}
		for k, v := range m {
			if !validHeaderName(k) {
				return nil, configErr("headers: invalid header name %q", truncateRunes(k, 40))
			}
			if webhookReservedHeaders[strings.ToLower(k)] {
				return nil, configErr("headers: %s cannot be overridden", k)
			}
			if strings.ContainsAny(v, "\r\n\x00") || len(v) > 4096 {
				return nil, configErr("headers: invalid value for %s", k)
			}
			h.Set(k, v)
			secrets = append(secrets, v) // header values are often credentials
		}
	}
	secrets = append(secrets, cfg["secret"])
	if u.User != nil {
		if p, ok := u.User.Password(); ok {
			secrets = append(secrets, p)
		}
	}
	for _, v := range u.Query() {
		secrets = append(secrets, v...) // tokens in query strings
	}
	return &webhook{
		url:     u.String(),
		method:  cfg["method"],
		secret:  cfg["secret"],
		headers: h,
		d:       newDoer(opt, allowPrivate),
		red:     newRedactor(secrets...),
		now:     time.Now,
	}, nil
}

func (w *webhook) Kind() string { return KindWebhook }

// webhookSignature returns the X-Mahiru-Signature value for body.
func webhookSignature(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func (w *webhook) Send(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	now := w.now().UTC()
	body, err := json.Marshal(struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		Severity string `json:"severity"`
		URL      string `json:"url"`
		SentAt   string `json:"sent_at"`
	}{m.Title, m.Body, m.Severity, m.URL, now.Format(time.RFC3339)})
	if err != nil {
		return err
	}
	h := w.headers.Clone()
	h.Set("Content-Type", "application/json")
	if w.secret != "" {
		h.Set(webhookTimestampHeader, strconv.FormatInt(now.Unix(), 10))
		h.Set(webhookSignatureHeader, webhookSignature(w.secret, body))
	}
	_, err = doHTTP(ctx, w.d, KindWebhook, w.method, w.url, body, h, w.red)
	return err
}
