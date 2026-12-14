package main

import (
	"strings"
	"testing"

	"mahiru/internal/config"
	"mahiru/internal/panel"
)

func TestSetupBaseURLFallback(t *testing.T) {
	cases := []struct {
		name    string
		siteURL string
		cfg     config.Panel
		want    string
	}{
		{
			name:    "site public_url wins",
			siteURL: "https://site.example.com/",
			cfg:     config.Panel{PublicURL: "https://cfg.example.com", Listen: "127.0.0.1:1206"},
			want:    "https://site.example.com",
		},
		{
			name:    "falls back to config public_url",
			siteURL: "",
			cfg:     config.Panel{PublicURL: "https://cfg.example.com/", Listen: "127.0.0.1:1206"},
			want:    "https://cfg.example.com",
		},
		{
			name:    "falls back to concrete loopback HTTP listener",
			siteURL: "",
			cfg:     config.Panel{Listen: "127.0.0.1:1206"},
			want:    "http://127.0.0.1:1206",
		},
		{
			name:    "falls back to concrete IPv6 HTTPS listener",
			siteURL: "",
			cfg:     config.Panel{Listen: "[::1]:8443", TLS: config.TLS{CertFile: "/etc/mahiru/cert.pem"}},
			want:    "https://[::1]:8443",
		},
		{
			name:    "wildcard listener uses placeholder host with concrete port",
			siteURL: "",
			cfg:     config.Panel{Listen: ":1206", TLS: config.TLS{CertFile: "/etc/mahiru/cert.pem"}},
			want:    "https://<面板地址>:1206",
		},
		{
			name:    "empty config leaves empty for default placeholder",
			siteURL: "",
			cfg:     config.Panel{},
			want:    "",
		},
	}
	for _, tc := range cases {
		got := setupBaseURL(tc.siteURL, tc.cfg)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		link := panel.SetupLink(got, "tok123")
		if tc.want != "" && !strings.HasPrefix(link, tc.want+"/setup?token=") {
			t.Errorf("%s: link %q missing prefix %q", tc.name, link, tc.want)
		}
	}
}
