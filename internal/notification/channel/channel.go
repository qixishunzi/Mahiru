// Package channel implements notification senders (Telegram, SMTP e-mail,
// generic webhook, Discord webhook and Bark).
//
// Outbound HTTP goes through pkg/safehttp and SMTP dials apply the same
// check, so by default a sender cannot reach loopback, private or link-local
// destinations (SSRF protection). Webhook, Bark and SMTP senders accept
// allow_private="true" as an explicit administrator opt-in.
// Options.HTTPClient / Options.Dialer replace the transport entirely (tests).
//
// Errors never contain configured secrets: transport errors drop the request
// URL (which can carry tokens) and every error string is scrubbed of the
// sender's secret values.
package channel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mahiru/pkg/safehttp"
)

// Message is a notification to deliver.
type Message struct {
	Title    string
	Body     string
	Severity string // info, warning, critical, resolved (empty/unknown -> info)
	URL      string // optional link; only http(s) URLs are rendered
}

// Sender delivers messages through one configured channel.
type Sender interface {
	Kind() string
	Send(ctx context.Context, m Message) error
}

// FieldSpec describes one configuration field of a channel kind.
type FieldSpec struct {
	Name     string
	Label    string
	Type     string // string, secret, int, bool, enum
	Enum     []string
	Required bool
	Default  string
	// Destination marks fields naming where the channel connects to. A
	// stored secret is only reused for an unchanged destination.
	Destination bool
	// StoreAs is the key the value is stored under when Name itself is not
	// a key pkg/redact masks (audit diffs mask stored config by key name).
	StoreAs string
}

// Options tunes sender construction. The zero value is ready for production.
type Options struct {
	// HTTPClient replaces the SSRF-safe default client (tests).
	HTTPClient *http.Client
	// BaseURL replaces the scheme and host (plus base path) of the API
	// endpoint for telegram, discord and bark (tests). Ignored by webhook,
	// whose URL is the configuration itself.
	BaseURL string
	// Dialer replaces the TCP dialer used by the smtp sender (tests).
	Dialer func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Channel kinds.
const (
	KindTelegram = "telegram"
	KindSMTP     = "smtp"
	KindWebhook  = "webhook"
	KindDiscord  = "discord"
	KindBark     = "bark"
)

// Severities.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
	SeverityResolved = "resolved"
)

// Field types.
const (
	FieldString = "string"
	FieldSecret = "secret"
	FieldInt    = "int"
	FieldBool   = "bool"
	FieldEnum   = "enum"
)

// Sentinel errors.
var (
	ErrUnknownKind   = errors.New("notification: unknown channel kind")
	ErrInvalidConfig = errors.New("notification: invalid channel config")
	ErrEmptyMessage  = errors.New("notification: message has no title or body")
)

const (
	sendTimeout     = 15 * time.Second
	maxResponseBody = 1 << 20
	maxErrorSnippet = 200
	userAgent       = "Mahiru-Notifier"
)

type kindSpec struct {
	fields []FieldSpec
	build  func(cfg map[string]string, opt Options) (Sender, error)
}

var kindOrder = []string{KindTelegram, KindSMTP, KindWebhook, KindDiscord, KindBark}

var registry = map[string]kindSpec{
	KindTelegram: {
		fields: []FieldSpec{
			{Name: "bot_token", Label: "Bot token", Type: FieldSecret, Required: true},
			{Name: "chat_id", Label: "Chat ID (numeric ID or @channel)", Type: FieldString, Required: true},
			{Name: "api_base", Label: "Bot API base URL", Type: FieldString, Default: "https://api.telegram.org", Destination: true},
		},
		build: newTelegram,
	},
	KindSMTP: {
		fields: []FieldSpec{
			{Name: "host", Label: "SMTP host", Type: FieldString, Required: true, Destination: true},
			{Name: "port", Label: "Port (empty: 465 for tls, 587 for starttls, 25 for none)", Type: FieldInt, Destination: true},
			{Name: "username", Label: "Username", Type: FieldString},
			{Name: "password", Label: "Password", Type: FieldSecret},
			{Name: "from", Label: "From address", Type: FieldString, Required: true},
			{Name: "to", Label: "To addresses (comma separated)", Type: FieldString, Required: true},
			{Name: "security", Label: "Connection security", Type: FieldEnum, Enum: []string{"starttls", "tls", "none"}, Default: "starttls", Destination: true},
			{Name: "allow_private", Label: "Allow private/loopback destinations", Type: FieldBool, Default: "false"},
		},
		build: newSMTP,
	},
	KindWebhook: {
		fields: []FieldSpec{
			// URLs of Slack, Feishu, DingTalk... carry the token
			{Name: "url", Label: "URL", Type: FieldSecret, Required: true, Destination: true, StoreAs: "webhook_url"},
			{Name: "method", Label: "HTTP method", Type: FieldEnum, Enum: []string{"POST", "PUT", "PATCH"}, Default: "POST"},
			{Name: "secret", Label: "Signing secret (HMAC-SHA256)", Type: FieldSecret},
			{Name: "headers", Label: "Extra headers (JSON object)", Type: FieldSecret, StoreAs: "secret_headers"},
			{Name: "allow_private", Label: "Allow private/loopback destinations", Type: FieldBool, Default: "false"},
		},
		build: newWebhook,
	},
	KindDiscord: {
		fields: []FieldSpec{
			{Name: "webhook_url", Label: "Discord webhook URL", Type: FieldSecret, Required: true},
		},
		build: newDiscord,
	},
	KindBark: {
		fields: []FieldSpec{
			{Name: "server", Label: "Bark server", Type: FieldString, Default: "https://api.day.app", Destination: true},
			{Name: "device_key", Label: "Device key", Type: FieldSecret, Required: true},
			{Name: "group", Label: "Group", Type: FieldString, Default: "Mahiru"},
			{Name: "sound", Label: "Sound", Type: FieldString},
			{Name: "level", Label: "Interruption level (auto maps from severity)", Type: FieldEnum,
				Enum: []string{"auto", "active", "timeSensitive", "passive", "critical"}, Default: "auto"},
			{Name: "allow_private", Label: "Allow private/loopback destinations", Type: FieldBool, Default: "false"},
		},
		build: newBark,
	},
}

// Kinds returns the supported channel kinds in a stable order.
func Kinds() []string { return append([]string(nil), kindOrder...) }

// ConfigFields returns the configuration fields of kind, or nil if unknown.
func ConfigFields(kind string) []FieldSpec {
	spec, ok := registry[kind]
	if !ok {
		return nil
	}
	out := make([]FieldSpec, len(spec.fields))
	for i, f := range spec.fields {
		f.Enum = append([]string(nil), f.Enum...)
		out[i] = f
	}
	return out
}

// StoredKey is the key under which field name of kind is stored.
func StoredKey(kind, name string) string {
	for _, f := range registry[kind].fields {
		if f.Name == name && f.StoreAs != "" {
			return f.StoreAs
		}
	}
	return name
}

// FromStored returns cfg (as stored) with field names as the API uses them.
// Values stored under the field name itself (older versions) are kept.
func FromStored(kind string, cfg map[string]string) map[string]string {
	out := make(map[string]string, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	for _, f := range registry[kind].fields {
		if f.StoreAs == "" {
			continue
		}
		if v, ok := out[f.StoreAs]; ok {
			out[f.Name] = v
			delete(out, f.StoreAs)
		}
	}
	return out
}

// ToStored returns cfg (API field names) keyed for storage.
func ToStored(kind string, cfg map[string]string) map[string]string {
	out := make(map[string]string, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	for _, f := range registry[kind].fields {
		if f.StoreAs == "" {
			continue
		}
		if v, ok := out[f.Name]; ok {
			out[f.StoreAs] = v
			delete(out, f.Name)
		}
	}
	return out
}

// Normalized returns the value of field name as New uses it (trimmed, with
// the default applied), for comparing configurations.
func Normalized(kind string, cfg map[string]string, name string) string {
	for _, f := range registry[kind].fields {
		if f.Name == name {
			v := strings.TrimSpace(cfg[name])
			if v == "" {
				v = f.Default
			}
			if f.Type == FieldEnum || f.Type == FieldBool {
				v = strings.ToLower(v)
			}
			return v
		}
	}
	return strings.TrimSpace(cfg[name])
}

// New validates cfg against the kind's fields and builds a sender. Values are
// trimmed, defaults applied, and unknown keys ignored. cfg may use API or
// stored (StoreAs) key names.
func New(kind string, cfg map[string]string, opt Options) (Sender, error) {
	spec, ok := registry[kind]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	cfg = FromStored(kind, cfg)
	clean := make(map[string]string, len(spec.fields))
	for _, f := range spec.fields {
		v := strings.TrimSpace(cfg[f.Name])
		if v == "" {
			v = f.Default
		}
		if v == "" {
			if f.Required {
				return nil, configErr("%s is required", f.Name)
			}
			clean[f.Name] = ""
			continue
		}
		// Pretty-printed JSON is fine for headers; its values are checked later.
		if strings.ContainsAny(v, "\r\n\x00") && !(kind == KindWebhook && f.Name == "headers") {
			return nil, configErr("%s contains control characters", f.Name)
		}
		switch f.Type {
		case FieldInt:
			if _, err := strconv.Atoi(v); err != nil {
				return nil, configErr("%s must be an integer", f.Name)
			}
		case FieldBool:
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, configErr("%s must be true or false", f.Name)
			}
			v = strconv.FormatBool(b)
		case FieldEnum:
			match := ""
			for _, e := range f.Enum {
				if strings.EqualFold(e, v) {
					match = e
				}
			}
			if match == "" {
				return nil, configErr("%s must be one of %s", f.Name, strings.Join(f.Enum, ", "))
			}
			v = match
		}
		clean[f.Name] = v
	}
	return spec.build(clean, opt)
}

func configErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidConfig, fmt.Sprintf(format, args...))
}

// ---------------------------------------------------------------------------
// messages

func normalizeSeverity(s string) string {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case SeverityInfo, SeverityWarning, SeverityCritical, SeverityResolved:
		return s
	}
	return SeverityInfo
}

func normalizeMessage(m Message) (Message, error) {
	m.Title = strings.TrimSpace(m.Title)
	m.Body = strings.TrimSpace(strings.ReplaceAll(m.Body, "\r\n", "\n"))
	if m.Title == "" && m.Body == "" {
		return m, ErrEmptyMessage
	}
	m.Severity = normalizeSeverity(m.Severity)
	m.URL = strings.TrimSpace(m.URL)
	if m.URL != "" {
		if u, err := url.Parse(m.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			m.URL = "" // never render non-web links (javascript:, file:, ...)
		}
	}
	return m, nil
}

func severityLabel(s string) string { return "[" + strings.ToUpper(s) + "]" }

// displayTitle is the one-line subject used by text channels.
func displayTitle(m Message) string {
	t := m.Title
	if t == "" {
		t = firstLine(m.Body)
	}
	return severityLabel(m.Severity) + " " + strings.Join(strings.Fields(t), " ")
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return truncateRunes(line, 80)
}

// truncateRunes cuts s to at most n runes, marking the cut with "...".
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n-3]) + "..."
}

// truncateBytes cuts s to at most n bytes on a rune boundary.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ---------------------------------------------------------------------------
// HTTP plumbing

type doer interface {
	Do(*http.Request) (*http.Response, error)
}

func newDoer(opt Options, allowPrivate bool) doer {
	if opt.HTTPClient != nil {
		return opt.HTTPClient
	}
	return safehttp.New(safehttp.Options{
		Timeout:      sendTimeout,
		MaxBodyBytes: maxResponseBody,
		AllowPrivate: allowPrivate,
		UserAgent:    userAgent,
	})
}

// redactor scrubs secret values (and their URL-escaped forms) from strings.
type redactor []string

func newRedactor(secrets ...string) redactor {
	var r redactor
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		r = append(r, s)
		if e := url.QueryEscape(s); e != s {
			r = append(r, e)
		}
		if e := url.PathEscape(s); e != s {
			r = append(r, e)
		}
	}
	return r
}

func (r redactor) apply(s string) string {
	for _, sec := range r {
		s = strings.ReplaceAll(s, sec, "***")
	}
	return s
}

// sendError presents a redacted message while keeping the cause for errors.Is.
type sendError struct {
	msg string
	err error
}

func (e *sendError) Error() string { return e.msg }
func (e *sendError) Unwrap() error { return e.err }

// HTTPStatusError reports a non-2xx response.
type HTTPStatusError struct {
	Kind       string
	StatusCode int
	Body       string // at most 200 bytes, secrets redacted
}

func (e *HTTPStatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("%s: HTTP %d", e.Kind, e.StatusCode)
	}
	return fmt.Sprintf("%s: HTTP %d: %s", e.Kind, e.StatusCode, e.Body)
}

func snippet(body []byte, red redactor) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return ' '
		}
		return r
	}, string(body))
	return truncateBytes(strings.TrimSpace(red.apply(s)), maxErrorSnippet)
}

// doHTTP sends body and returns the 2xx response body. Non-2xx responses
// become *HTTPStatusError.
func doHTTP(ctx context.Context, d doer, kind, method, target string, body []byte, header http.Header, red redactor) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: invalid request", kind) // the URL may hold secrets
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := d.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &sendError{msg: kind + ": request failed: " + red.apply(err.Error()), err: err}
	}
	defer resp.Body.Close()
	data, rerr := safehttp.ReadLimited(resp.Body, maxResponseBody)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return data, &HTTPStatusError{Kind: kind, StatusCode: resp.StatusCode, Body: snippet(data, red)}
	}
	if rerr != nil {
		return nil, &sendError{msg: kind + ": reading response: " + rerr.Error(), err: rerr}
	}
	return data, nil
}

// checkHTTPURL validates an http(s) endpoint. Without allowPrivate, literal
// non-public IPs and localhost are rejected up front (safehttp enforces the
// same rule for resolved names at dial time).
func checkHTTPURL(field, raw string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return nil, configErr("%s must be an http(s) URL", field)
	}
	if u.Fragment != "" {
		return nil, configErr("%s must not contain a fragment", field)
	}
	if !allowPrivate {
		host := strings.ToLower(u.Hostname())
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return nil, configErr("%s points to a private address (set allow_private to permit)", field)
		}
		if ip, err := netip.ParseAddr(host); err == nil && !safehttp.IsPublic(ip) {
			return nil, configErr("%s points to a private address (set allow_private to permit)", field)
		}
	}
	return u, nil
}

// overrideBase replaces scheme and host of u with those of base (tests) and
// prefixes base's path.
func overrideBase(u *url.URL, base string) (*url.URL, error) {
	if base == "" {
		return u, nil
	}
	b, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || b.Host == "" {
		return nil, configErr("invalid BaseURL")
	}
	out := *u
	out.Scheme, out.Host = b.Scheme, b.Host
	out.Path = b.Path + u.Path
	out.RawPath = ""
	return &out, nil
}
