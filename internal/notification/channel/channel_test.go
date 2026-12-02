package channel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahiru/pkg/redact"
	"mahiru/pkg/safehttp"
)

func decodeBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Errorf("body is not JSON: %v: %s", err, b)
	}
	return m
}

func noLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, s := range secrets {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks secret %q: %v", s, err)
		}
	}
}

const (
	tgToken      = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"
	discordToken = "abcDEF_123-ghiJKLmnoPQRstuVWXyz0123456789"
)

func TestRegistry(t *testing.T) {
	want := []string{"telegram", "smtp", "webhook", "discord", "bark"}
	if got := Kinds(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Kinds() = %v", got)
	}
	for _, k := range want {
		fields := ConfigFields(k)
		if len(fields) == 0 {
			t.Errorf("%s: no fields", k)
		}
		for _, f := range fields {
			switch f.Type {
			case FieldString, FieldSecret, FieldInt, FieldBool:
			case FieldEnum:
				if len(f.Enum) == 0 {
					t.Errorf("%s.%s: enum without values", k, f.Name)
				}
			default:
				t.Errorf("%s.%s: bad type %q", k, f.Name, f.Type)
			}
		}
	}
	if ConfigFields("pager") != nil {
		t.Error("unknown kind should have nil fields")
	}
	if _, err := New("pager", nil, Options{}); !errors.Is(err, ErrUnknownKind) {
		t.Errorf("New(unknown) = %v", err)
	}
}

// Audit diffs and logs mask values by key name: every secret config field of
// every channel kind must be stored under a recognised key, or it would be
// shown in clear text.
func TestSecretFieldsAreRedacted(t *testing.T) {
	for _, kind := range Kinds() {
		for _, f := range ConfigFields(kind) {
			if f.Type == FieldSecret && !redact.IsSensitiveKey(StoredKey(kind, f.Name)) {
				t.Errorf("%s.%s is a secret but pkg/redact does not mask it", kind, f.Name)
			}
		}
	}
	for _, name := range []string{"url", "headers"} {
		if !redact.IsSensitiveKey(StoredKey(KindWebhook, name)) {
			t.Errorf("webhook.%s is not masked", name)
		}
	}
}

func TestStoredKeys(t *testing.T) {
	api := map[string]string{"url": "https://hooks.slack.com/services/T/B/x", "headers": `{"Authorization":"Bearer t"}`, "method": "POST"}
	st := ToStored(KindWebhook, api)
	if _, ok := st["url"]; ok || st["webhook_url"] != api["url"] || st["secret_headers"] != api["headers"] || st["method"] != "POST" {
		t.Fatalf("ToStored = %v", st)
	}
	back := FromStored(KindWebhook, st)
	if back["url"] != api["url"] || back["headers"] != api["headers"] || len(back) != len(api) {
		t.Fatalf("FromStored = %v", back)
	}
	// configurations stored by older versions under the API names still work
	legacy := map[string]string{"url": "https://hooks.example.com/x", "headers": `{"X-Token":"abcd"}`}
	if got := FromStored(KindWebhook, legacy); got["url"] != legacy["url"] || got["headers"] != legacy["headers"] {
		t.Fatalf("FromStored(legacy) = %v", got)
	}
	if _, err := New(KindWebhook, st, Options{}); err != nil {
		t.Fatalf("New(stored keys): %v", err)
	}
	if _, err := New(KindWebhook, legacy, Options{}); err != nil {
		t.Fatalf("New(legacy keys): %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	bad := []struct {
		kind string
		cfg  map[string]string
	}{
		{"telegram", map[string]string{"chat_id": "1"}},
		{"telegram", map[string]string{"bot_token": "nope", "chat_id": "1"}},
		{"telegram", map[string]string{"bot_token": tgToken, "chat_id": "not a chat"}},
		{"telegram", map[string]string{"bot_token": tgToken, "chat_id": "1", "api_base": "ftp://api.telegram.org"}},
		{"telegram", map[string]string{"bot_token": tgToken, "chat_id": "1", "api_base": "http://127.0.0.1:8081"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com", "security": "none"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com", "security": "ssl"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com", "port": "70000"}},
		{"smtp", map[string]string{"host": "smtp.example.com:587", "from": "a@example.com", "to": "b@example.com"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "not-an-address", "to": "b@example.com"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": " , "}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com", "username": "u"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com\r\nBcc: x@evil.test"}},
		{"smtp", map[string]string{"host": "127.0.0.1", "from": "a@example.com", "to": "b@example.com", "security": "none"}},
		{"smtp", map[string]string{"host": "10.0.0.25", "from": "a@example.com", "to": "b@example.com"}},
		{"smtp", map[string]string{"host": "mail.localhost", "from": "a@example.com", "to": "b@example.com"}},
		{"webhook", map[string]string{}},
		{"webhook", map[string]string{"url": "http://10.0.0.5/hook"}},
		{"webhook", map[string]string{"url": "http://localhost:8080/hook"}},
		{"webhook", map[string]string{"url": "gopher://example.com/"}},
		{"webhook", map[string]string{"url": "https://example.com/", "method": "GET"}},
		{"webhook", map[string]string{"url": "https://example.com/", "headers": "[1,2]"}},
		{"webhook", map[string]string{"url": "https://example.com/", "headers": `{"Content-Type":"text/plain"}`}},
		{"webhook", map[string]string{"url": "https://example.com/", "headers": `{"X-Mahiru-Signature":"forged"}`}},
		{"webhook", map[string]string{"url": "https://example.com/", "headers": `{"Bad Name":"x"}`}},
		{"webhook", map[string]string{"url": "https://example.com/", "headers": `{"X-Inject":"a\r\nHost: evil"}`}},
		{"webhook", map[string]string{"url": "https://example.com/", "allow_private": "maybe"}},
		{"discord", map[string]string{"webhook_url": "https://evil.example/api/webhooks/1/" + discordToken}},
		{"discord", map[string]string{"webhook_url": "http://discord.com/api/webhooks/1/" + discordToken}},
		{"discord", map[string]string{"webhook_url": "https://discord.com/api/users/1/" + discordToken}},
		{"discord", map[string]string{"webhook_url": "https://discord.com:8443/api/webhooks/1/" + discordToken}},
		{"bark", map[string]string{}},
		{"bark", map[string]string{"device_key": "has space"}},
		{"bark", map[string]string{"device_key": "key123", "server": "http://192.168.1.10:8080"}},
		{"bark", map[string]string{"device_key": "key123", "level": "loud"}},
	}
	for _, tc := range bad {
		if _, err := New(tc.kind, tc.cfg, Options{}); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("New(%s, %v) err = %v, want ErrInvalidConfig", tc.kind, tc.cfg, err)
		} else {
			noLeak(t, err, tgToken, discordToken)
		}
	}
	good := []struct {
		kind string
		cfg  map[string]string
	}{
		{"telegram", map[string]string{"bot_token": tgToken, "chat_id": "-1001234567890"}},
		{"telegram", map[string]string{"bot_token": tgToken, "chat_id": "@mahiru_alerts"}},
		{"smtp", map[string]string{"host": "smtp.example.com", "from": "Alerts <a@example.com>", "to": "b@example.com, c@example.com", "security": "TLS"}},
		{"smtp", map[string]string{"host": "::1", "from": "a@example.com", "to": "b@example.com", "security": "none", "allow_private": "true"}},
		{"webhook", map[string]string{"url": "https://hooks.example.com/x", "headers": "{\r\n  \"Authorization\": \"Bearer t\"\n}"}},
		{"webhook", map[string]string{"url": "http://10.0.0.5/hook", "allow_private": "TRUE", "method": "put"}},
		{"discord", map[string]string{"webhook_url": "https://discordapp.com/api/webhooks/123/" + discordToken}},
		{"discord", map[string]string{"webhook_url": "https://discord.com/api/v10/webhooks/123/" + discordToken + "?thread_id=5"}},
		{"bark", map[string]string{"device_key": "key123"}},
	}
	for _, tc := range good {
		s, err := New(tc.kind, tc.cfg, Options{})
		if err != nil {
			t.Errorf("New(%s, %v): %v", tc.kind, tc.cfg, err)
			continue
		}
		if s.Kind() != tc.kind {
			t.Errorf("Kind() = %s", s.Kind())
		}
	}
	// Smtp port defaults follow security.
	for sec, port := range map[string]int{"tls": 465, "starttls": 587} {
		s, _ := New("smtp", map[string]string{"host": "smtp.example.com", "from": "a@example.com", "to": "b@example.com", "security": sec}, Options{})
		if got := s.(*smtpSender).port; got != port {
			t.Errorf("%s default port = %d", sec, got)
		}
	}
}

func TestProductionDefaultsAreSSRFSafe(t *testing.T) {
	s, err := New("webhook", map[string]string{"url": "https://hooks.example.com/x"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*webhook).d.(*safehttp.Client); !ok {
		t.Fatalf("default webhook client is %T, want *safehttp.Client", s.(*webhook).d)
	}
	// A hostname is accepted at config time but blocked at dial time when it
	// resolves to loopback: exercise safehttp with a loopback server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached a loopback server without allow_private")
	}))
	defer srv.Close()
	wh := s.(*webhook)
	wh.url = srv.URL // bypass config validation to simulate DNS resolving to 127.0.0.1
	err = wh.Send(context.Background(), Message{Title: "t"})
	if !errors.Is(err, safehttp.ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
}

func TestEmptyMessage(t *testing.T) {
	s, _ := New("bark", map[string]string{"device_key": "key123"}, Options{})
	if err := s.Send(context.Background(), Message{Title: "  ", Body: "\n"}); !errors.Is(err, ErrEmptyMessage) {
		t.Fatalf("err = %v", err)
	}
}

func TestTelegramText(t *testing.T) {
	m, _ := normalizeMessage(Message{Title: "<b>DB</b> & co", Body: `x < 3 > "y"`, Severity: "Critical", URL: "https://example.com/?a=1&b=2"})
	want := "<b>[CRITICAL] &lt;b&gt;DB&lt;/b&gt; &amp; co</b>\n\nx &lt; 3 &gt; &quot;y&quot;\n\n<a href=\"https://example.com/?a=1&amp;b=2\">Open</a>"
	if got := telegramText(m); got != want {
		t.Fatalf("telegramText\n got %q\nwant %q", got, want)
	}
	m, _ = normalizeMessage(Message{Title: "x", URL: "javascript:alert(1)"})
	if strings.Contains(telegramText(m), "href") {
		t.Error("non-http URL rendered")
	}
}

func TestTelegramSend(t *testing.T) {
	var reply func(w http.ResponseWriter)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/bot"+tgToken+"/sendMessage" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		body := decodeBody(t, r)
		if body["chat_id"] != "-100123" || body["parse_mode"] != "HTML" || body["disable_web_page_preview"] != true {
			t.Errorf("body = %v", body)
		}
		if body["text"] != "<b>[WARNING] CPU &gt; 90%</b>\n\nnode &lt;a&gt;" {
			t.Errorf("text = %q", body["text"])
		}
		reply(w)
	}))
	defer srv.Close()
	s, err := New("telegram", map[string]string{"bot_token": tgToken, "chat_id": "-100123"}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{Title: "CPU > 90%", Body: "node <a>", Severity: "warning"}
	ctx := context.Background()

	reply = func(w http.ResponseWriter) { io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`) }
	if err := s.Send(ctx, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	reply = func(w http.ResponseWriter) {
		w.WriteHeader(400)
		io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	}
	err = s.Send(ctx, msg)
	var he *HTTPStatusError
	if !errors.As(err, &he) || he.StatusCode != 400 || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("err = %v", err)
	}
	noLeak(t, err, tgToken)
	reply = func(w http.ResponseWriter) {
		io.WriteString(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked"}`)
	}
	err = s.Send(ctx, msg)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("ok=false err = %v", err)
	}

	// Transport errors must not include the URL (it contains the token).
	srv.Close()
	err = s.Send(ctx, msg)
	noLeak(t, err, tgToken, "123456789")
}

func TestWebhookSend(t *testing.T) {
	const secret = "whsec_test_secret"
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || r.URL.Path != "/hook" || r.URL.Query().Get("token") != "q-secret-123" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Team") != "ops" {
			t.Errorf("headers = %v", r.Header)
		}
		// Verify the signature the way a receiver would.
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(raw)
		if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); !hmac.Equal([]byte(r.Header.Get("X-Mahiru-Signature")), []byte(want)) {
			t.Errorf("signature = %q, want %q", r.Header.Get("X-Mahiru-Signature"), want)
		}
		var body map[string]string
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("body: %v", err)
		}
		if body["title"] != "Node down" || body["body"] != "node-1 unreachable" || body["severity"] != "critical" || body["url"] != "https://panel.example.com/n/1" {
			t.Errorf("body = %v", body)
		}
		sent, err := time.Parse(time.RFC3339, body["sent_at"])
		if err != nil || strconv.FormatInt(sent.Unix(), 10) != r.Header.Get("X-Mahiru-Timestamp") {
			t.Errorf("sent_at %q vs timestamp %q", body["sent_at"], r.Header.Get("X-Mahiru-Timestamp"))
		}
		if time.Since(sent) > time.Minute {
			t.Errorf("sent_at too old: %v", sent)
		}
		w.WriteHeader(status)
		if status >= 300 {
			io.WriteString(w, "denied token=q-secret-123 "+strings.Repeat("x", 1000))
		}
	}))
	defer srv.Close()
	s, err := New("webhook", map[string]string{
		"url":           srv.URL + "/hook?token=q-secret-123",
		"method":        "PUT",
		"secret":        secret,
		"headers":       `{"X-Team":"ops"}`,
		"allow_private": "true",
	}, Options{}) // real safehttp client with AllowPrivate
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{Title: "Node down", Body: "node-1 unreachable", Severity: "critical", URL: "https://panel.example.com/n/1"}
	status = 204
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	status = 500
	err = s.Send(context.Background(), msg)
	var he *HTTPStatusError
	if !errors.As(err, &he) || he.StatusCode != 500 || len(he.Body) > 200 || !strings.HasPrefix(he.Body, "denied token=***") {
		t.Fatalf("err = %#v", err)
	}
	noLeak(t, err, "q-secret-123", secret)

	// Without a secret no signature headers are sent.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Mahiru-Signature") != "" || r.Header.Get("X-Mahiru-Timestamp") != "" {
			t.Errorf("unsigned request: %s %v", r.Method, r.Header)
		}
	}))
	defer srv2.Close()
	s2, err := New("webhook", map[string]string{"url": srv2.URL, "allow_private": "true"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Send(context.Background(), Message{Body: "only body"}); err != nil {
		t.Fatalf("unsigned Send: %v", err)
	}
}

func TestWebhookSignatureFunction(t *testing.T) {
	// HMAC-SHA256("key", "The quick brown fox jumps over the lazy dog") (RFC 4231-style well-known value).
	got := webhookSignature("key", []byte("The quick brown fox jumps over the lazy dog"))
	if got != "sha256=f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8" {
		t.Fatalf("signature = %s", got)
	}
}

func TestDiscordSend(t *testing.T) {
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/webhooks/123456/"+discordToken {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		body := decodeBody(t, r)
		embeds, _ := body["embeds"].([]any)
		if len(embeds) != 1 {
			t.Fatalf("embeds = %v", body["embeds"])
		}
		e := embeds[0].(map[string]any)
		if e["title"] != "[RESOLVED] Disk OK" || e["description"] != "space freed" || e["url"] != "https://panel.example.com/" ||
			e["color"] != float64(0x2ECC71) {
			t.Errorf("embed = %v", e)
		}
		if am, _ := body["allowed_mentions"].(map[string]any); am == nil || len(am["parse"].([]any)) != 0 {
			t.Errorf("allowed_mentions = %v", body["allowed_mentions"])
		}
		w.WriteHeader(status)
		if status >= 300 {
			io.WriteString(w, `{"message": "Invalid Webhook Token", "code": 50027}`)
		}
	}))
	defer srv.Close()
	s, err := New("discord", map[string]string{"webhook_url": "https://discord.com/api/webhooks/123456/" + discordToken},
		Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{Title: "Disk OK", Body: "space freed", Severity: "resolved", URL: "https://panel.example.com/"}
	status = 204
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	status = 401
	err = s.Send(context.Background(), msg)
	var he *HTTPStatusError
	if !errors.As(err, &he) || he.StatusCode != 401 || !strings.Contains(he.Body, "50027") {
		t.Fatalf("err = %v", err)
	}
	noLeak(t, err, discordToken)
}

func TestBarkSend(t *testing.T) {
	var reply string
	var wantLevel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/bark/push" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		body := decodeBody(t, r)
		want := map[string]any{"device_key": "devKey_123", "title": "[WARNING] Traffic", "body": "80% used",
			"group": "Mahiru", "sound": "alarm", "level": wantLevel, "url": "https://panel.example.com/t"}
		if !reflect.DeepEqual(body, want) {
			t.Errorf("body = %v\nwant %v", body, want)
		}
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	// Real safehttp client: loopback is reachable only because of allow_private.
	s, err := New("bark", map[string]string{"server": srv.URL + "/bark/", "device_key": "devKey_123", "sound": "alarm", "allow_private": "true"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{Title: "Traffic", Body: "80% used", Severity: "warning", URL: "https://panel.example.com/t"}
	wantLevel, reply = "timeSensitive", `{"code":200,"message":"success","timestamp":1}`
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	reply = `{"code":400,"message":"failed to get device token for devKey_123"}`
	err = s.Send(context.Background(), msg)
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("err = %v", err)
	}
	noLeak(t, err, "devKey_123")

	s, _ = New("bark", map[string]string{"server": srv.URL + "/bark", "device_key": "devKey_123", "sound": "alarm", "level": "passive", "allow_private": "true"}, Options{})
	wantLevel, reply = "passive", `{"code":200}`
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send(level override): %v", err)
	}

	// Without allow_private the same loopback server is refused.
	if _, err := New("bark", map[string]string{"server": srv.URL, "device_key": "devKey_123"}, Options{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("private server without allow_private: %v", err)
	}
}

func TestBarkLevelMapping(t *testing.T) {
	for sev, want := range map[string]string{"critical": "critical", "warning": "timeSensitive", "info": "active", "resolved": "active", "bogus": "active"} {
		if got := barkLevels[normalizeSeverity(sev)]; got != want {
			t.Errorf("%s -> %s, want %s", sev, got, want)
		}
	}
}
