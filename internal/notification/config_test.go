package notification

import (
	"testing"

	"mahiru/pkg/secret"
)

func TestMaskConfigHidesWebhookURLAndHeaders(t *testing.T) {
	for _, stored := range []map[string]string{
		{"webhook_url": "https://hooks.slack.com/services/T0/B0/tok", "secret_headers": `{"Authorization":"Bearer x"}`, "method": "POST"},
		{"url": "https://hooks.slack.com/services/T0/B0/tok", "headers": `{"Authorization":"Bearer x"}`, "method": "POST"}, // older versions
	} {
		got := maskConfig("webhook", stored)
		if got["url"] != secret.Masked || got["headers"] != secret.Masked || got["method"] != "POST" {
			t.Fatalf("maskConfig(%v) = %v", stored, got)
		}
		if _, ok := got["webhook_url"]; ok {
			t.Fatalf("stored key leaked into API output: %v", got)
		}
	}
}

func TestMergeConfigReusesSecretsOnlyForSameDestination(t *testing.T) {
	m := secret.Masked
	cases := []struct {
		name    string
		kind    string
		old     map[string]string
		in      map[string]string
		wantErr bool
		check   map[string]string // expected stored values
	}{
		{name: "telegram same api_base", kind: "telegram",
			old: map[string]string{"bot_token": "123:tok", "chat_id": "1"}, in: map[string]string{"bot_token": m, "chat_id": "2", "api_base": "https://api.telegram.org"},
			check: map[string]string{"bot_token": "123:tok", "chat_id": "2"}},
		{name: "telegram api_base changed", kind: "telegram",
			old: map[string]string{"bot_token": "123:tok", "chat_id": "1"}, in: map[string]string{"bot_token": m, "chat_id": "1", "api_base": "https://evil.example"},
			wantErr: true},
		{name: "telegram api_base changed, token re-entered", kind: "telegram",
			old: map[string]string{"bot_token": "123:tok", "chat_id": "1"}, in: map[string]string{"bot_token": "456:new", "chat_id": "1", "api_base": "https://tg.example"},
			check: map[string]string{"bot_token": "456:new", "api_base": "https://tg.example"}},
		{name: "smtp host changed", kind: "smtp",
			old: map[string]string{"host": "smtp.example.com", "username": "u", "password": "pw"}, in: map[string]string{"host": "smtp.evil.example", "username": "u", "password": m},
			wantErr: true},
		{name: "smtp port changed", kind: "smtp",
			old: map[string]string{"host": "smtp.example.com", "port": "587", "username": "u", "password": "pw"}, in: map[string]string{"host": "smtp.example.com", "port": "2525", "username": "u", "password": m},
			wantErr: true},
		{name: "smtp same host", kind: "smtp",
			old: map[string]string{"host": "smtp.example.com", "username": "u", "password": "pw"}, in: map[string]string{"host": " smtp.example.com", "username": "u2", "password": m, "security": "STARTTLS"},
			check: map[string]string{"password": "pw", "username": "u2"}},
		{name: "bark server changed", kind: "bark",
			old: map[string]string{"device_key": "dk"}, in: map[string]string{"device_key": m, "server": "https://bark.evil.example"},
			wantErr: true},
		{name: "bark default server spelled out", kind: "bark",
			old: map[string]string{"device_key": "dk"}, in: map[string]string{"device_key": m, "server": "https://api.day.app"},
			check: map[string]string{"device_key": "dk"}},
		{name: "webhook url changed keeps nothing", kind: "webhook",
			old: map[string]string{"webhook_url": "https://hooks.example.com/a", "secret": "hmac", "secret_headers": `{"X-Token":"t"}`},
			in:  map[string]string{"url": "https://evil.example/", "secret": m, "headers": ""}, wantErr: true},
		{name: "webhook headers masked with new url", kind: "webhook",
			old: map[string]string{"webhook_url": "https://hooks.example.com/a", "secret_headers": `{"X-Token":"t"}`},
			in:  map[string]string{"url": "https://evil.example/", "headers": m}, wantErr: true},
		{name: "webhook all masked", kind: "webhook",
			old:   map[string]string{"url": "https://hooks.example.com/a", "secret": "hmac", "headers": `{"X-Token":"t"}`}, // stored by an older version
			in:    map[string]string{"url": m, "secret": m, "headers": m, "method": "PUT"},
			check: map[string]string{"webhook_url": "https://hooks.example.com/a", "secret": "hmac", "secret_headers": `{"X-Token":"t"}`, "method": "PUT"}},
		{name: "kind changed", kind: "bark", old: nil, in: map[string]string{"device_key": m}, wantErr: true},
		{name: "create with mask", kind: "discord", old: nil, in: map[string]string{"webhook_url": m}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergeConfig(tc.kind, tc.in, tc.kind, tc.old)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("accepted: %v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.check {
				if got[k] != v {
					t.Errorf("%s = %q, want %q (got %v)", k, got[k], v, got)
				}
			}
			for k, v := range got {
				if v == secret.Masked {
					t.Errorf("mask stored for %s", k)
				}
			}
		})
	}
	// a channel whose kind changed never reuses the old secrets
	if _, err := mergeConfig("bark", map[string]string{"device_key": m}, "telegram", map[string]string{"bot_token": "x"}); err == nil {
		t.Fatal("secret reused across kinds")
	}
}
