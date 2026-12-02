// Package captcha adds Cloudflare Turnstile to the login pages: with both
// keys set, admin and user logins must carry a Turnstile token that
// Cloudflare confirms before any password is checked. The secret key is
// stored encrypted. MAHIRU_DISABLE_CAPTCHA=1 turns the check off (and the
// widget away) without touching the saved keys — the way back in when a
// wrong key locks everyone out.
package captcha

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/settings"
	"mahiru/pkg/safehttp"
	"mahiru/pkg/secret"
)

// VerifyURL is Cloudflare's token check.
var VerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

// client sends the check (tests point it at a local server).
var client = func() *safehttp.Client {
	return safehttp.New(safehttp.Options{Timeout: 10 * time.Second, MaxBodyBytes: 64 << 10})
}

// Config is the saved setting; the secret is encrypted with the panel key.
type Config struct {
	SiteKey   string `json:"site_key"`
	SecretEnc string `json:"secret_enc"`
}

const settingKey = "captcha"

// DisabledByEnv reports MAHIRU_DISABLE_CAPTCHA=1.
func DisabledByEnv() bool { return os.Getenv("MAHIRU_DISABLE_CAPTCHA") == "1" }

func load(s *settings.Service) Config {
	var c Config
	_ = s.Get(settingKey, &c)
	return c
}

// Enabled: both keys saved and not switched off by the environment.
func (c Config) Enabled() bool { return !DisabledByEnv() && c.SiteKey != "" && c.SecretEnc != "" }

// Verify asks Cloudflare whether token is a passed check.
func Verify(ctx context.Context, secretKey, token, ip string) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("missing captcha token")
	}
	form := url.Values{"secret": {secretKey}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, VerifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := safehttp.ReadLimited(resp.Body, 64<<10)
	if err != nil {
		return err
	}
	var r struct {
		Success bool     `json:"success"`
		Codes   []string `json:"error-codes"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return errors.New("unexpected answer from Cloudflare")
	}
	if !r.Success {
		return errors.New("captcha rejected: " + strings.Join(r.Codes, ", "))
	}
	return nil
}

type module struct{ d *deps.Deps }

// Register mounts the endpoints and makes logins require the check.
func Register(d *deps.Deps) {
	m := &module{d: d}
	d.Public.GET("/captcha/config", func(c *gin.Context) {
		cfg := load(d.Settings)
		out := gin.H{"enabled": cfg.Enabled(), "provider": "turnstile"}
		if cfg.Enabled() {
			out["site_key"] = cfg.SiteKey
		}
		httpx.OK(c, out)
	})
	d.Admin.GET("/settings/captcha", auth.Perm("settings:read"), httpx.Handler(m.get))
	d.Admin.PUT("/settings/captcha", auth.Perm("settings:write"), httpx.Handler(m.put))
	d.Auth.Captcha = func(ctx context.Context, token, ip string) error {
		cfg := load(d.Settings)
		if !cfg.Enabled() {
			return nil
		}
		sec, err := secret.Default().Decrypt(cfg.SecretEnc)
		if err != nil {
			return err
		}
		vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return Verify(vctx, string(sec), token, ip)
	}
}

func (m *module) view() gin.H {
	cfg := load(m.d.Settings)
	return gin.H{"site_key": cfg.SiteKey, "secret_set": cfg.SecretEnc != "", "enabled": cfg.Enabled(), "disabled_by_env": DisabledByEnv()}
}

func (m *module) get(c *gin.Context) error {
	httpx.OK(c, m.view())
	return nil
}

func (m *module) put(c *gin.Context) error {
	var in struct {
		SiteKey   string `json:"site_key"`
		SecretKey string `json:"secret_key"` // "" keeps the saved one
		Clear     bool   `json:"clear"`      // remove both keys (turn the check off)
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	cfg := load(m.d.Settings)
	if in.Clear {
		cfg = Config{}
	} else {
		cfg.SiteKey = strings.TrimSpace(in.SiteKey)
		if len(cfg.SiteKey) > 128 || strings.ContainsAny(cfg.SiteKey, " \"'<>") {
			return httpx.InvalidField("site_key", "invalid site key")
		}
		if s := strings.TrimSpace(in.SecretKey); s != "" {
			if len(s) > 256 {
				return httpx.InvalidField("secret_key", "invalid secret key")
			}
			enc, err := secret.Default().Encrypt([]byte(s))
			if err != nil {
				return err
			}
			cfg.SecretEnc = enc
		}
		if cfg.SiteKey == "" {
			cfg.SecretEnc = ""
		}
	}
	err := m.d.Settings.Set(settingKey, cfg)
	state := "关闭"
	if cfg.Enabled() {
		state = "开启"
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "settings.captcha", ResourceType: "settings", ResourceID: settingKey,
		Summary: "登录人机验证（Cloudflare Turnstile）：" + state, Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, m.view())
	return nil
}
