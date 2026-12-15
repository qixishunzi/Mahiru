// Package settings stores typed system settings in the system_settings table.
// Values of secret keys are encrypted before storage.
package settings

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

// Site holds general settings edited in the UI.
type Site struct {
	Name string `json:"name"`
	// IconVersion changes with every uploaded panel icon (0 = the built-in
	// one); pages add it to the icon address so browsers fetch the new one.
	IconVersion        int64  `json:"icon_version"`
	PublicURL          string `json:"public_url"`
	AgentURL           string `json:"agent_url"` // address agents use to reach the panel (defaults to public_url)
	SubscriptionURL    string `json:"subscription_url"`
	Initialized        bool   `json:"initialized"`
	DefaultLocale      string `json:"default_locale"`
	OfflineGraceSec    int    `json:"offline_grace_sec"`
	OfflineBudgetBytes int64  `json:"offline_budget_bytes"`
	TrafficRetainDays  int    `json:"traffic_retain_days"` // ledger and per-IP traffic (流量统计)
	MetricsRetainDays  int    `json:"metrics_retain_days"`
	AuditRetainDays    int    `json:"audit_retain_days"`
	MonitorRetainDays  int    `json:"monitor_retain_days"` // traffic monitoring records
	// MonitorNotice tells users in the user center that traffic monitoring
	// is on for servers of their nodes.
	MonitorNotice   bool `json:"monitor_notice"`
	MCPEnabled      bool `json:"mcp_enabled"`
	TelegramMiniApp bool `json:"telegram_mini_app"`
	SubRatePerMin   int  `json:"sub_rate_per_min"`
	// AllowInsecureAgent lets agents connect over plain HTTP from non-loopback
	// addresses. Bundles contain credentials and private keys: lab use only.
	AllowInsecureAgent bool `json:"allow_insecure_agent"`
	// UserPortalOnSubscription (用户入口): the user center is served on the
	// subscription address as well, so users never need the panel address;
	// the admin side is never served there.
	UserPortalOnSubscription bool `json:"user_portal_on_subscription"`
	// BlockUserLoginOnPanel: with the user entrance on, users cannot sign in
	// on the panel address (answered like a wrong password).
	BlockUserLoginOnPanel bool `json:"block_user_login_on_panel"`
	// RealIP*: where the visitor's address comes from behind proxies / CDNs
	// (internal/realip): "" auto, direct, proxy, cloudflare, edgeone, esa,
	// header; the CDN's ranges, or trust every source when the origin only
	// accepts the CDN.
	RealIPMode     string   `json:"real_ip_mode"`
	RealIPHeader   string   `json:"real_ip_header"`
	RealIPTrusted  []string `json:"real_ip_trusted"`
	RealIPTrustAll bool     `json:"real_ip_trust_all"`
	// 延迟检测: how node latency is measured on each node's server: tcp
	// (default), icmp or http, to LatencyTarget ("" = the panel)
	LatencyType   string `json:"latency_type"`
	LatencyTarget string `json:"latency_target"`
	// SpeedSource: where node speed tests download from: speedtest
	// (default), cloudflare or panel
	SpeedSource string `json:"speed_source"`
	// AutoLimits are the default 自动限速 rules of plans that set none
	AutoLimits []model.AutoLimitRule `json:"auto_limits"`
	// Timezone (时区, IANA name): where calendar days and months begin —
	// today's and this month's traffic, plan and server quota resets
	Timezone string `json:"timezone"`
}

// DefaultSite returns defaults.
func DefaultSite() Site {
	return Site{
		Name: "Mahiru", DefaultLocale: "zh-CN", OfflineGraceSec: 72 * 3600, OfflineBudgetBytes: 1 << 30,
		TrafficRetainDays: 30, MetricsRetainDays: 7, AuditRetainDays: 7, MonitorRetainDays: 7, MonitorNotice: true, SubRatePerMin: 30,
		Timezone: "Asia/Shanghai",
	}
}

// Telegram bot settings. Only accounts bound in the panel (users and
// administrators) are answered; everyone else gets no reply at all.
type Telegram struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token"` // secret
	BotName  string `json:"bot_name"`  // the bot's @username, read from Telegram
	// Notify: what the bot pushes to bound administrators (nil = defaults)
	Notify *TelegramNotify `json:"notify,omitempty"`
}

// TelegramNotify switches the bot's pushes to bound administrators (通知推送).
type TelegramNotify struct {
	Alerts       bool   `json:"alerts"`        // alert rules: thresholds, expiries, failures (with recoveries)
	ServerStatus bool   `json:"server_status"` // servers going offline / back online
	Login        bool   `json:"login"`         // panel and user center sign-ins
	Subscription bool   `json:"subscription"`  // subscriptions fetched by clients
	Daily        bool   `json:"daily"`         // a daily traffic report
	DailyAt      string `json:"daily_at"`      // "20:00", the panel's time zone
}

// DefaultTelegramNotify: alerts and server status on, the chattier ones off.
func DefaultTelegramNotify() TelegramNotify {
	return TelegramNotify{Alerts: true, ServerStatus: true, DailyAt: "20:00"}
}

// Notifications returns the push switches with defaults.
func (t Telegram) Notifications() TelegramNotify {
	if t.Notify == nil {
		return DefaultTelegramNotify()
	}
	n := *t.Notify
	if n.DailyAt == "" {
		n.DailyAt = "20:00"
	}
	return n
}

// Backup settings.
type Backup struct {
	Schedule   string            `json:"schedule"` // "@daily" etc.
	Keep       int               `json:"keep"`
	Encrypt    bool              `json:"encrypt"`
	Passphrase string            `json:"passphrase"` // secret
	Storage    string            `json:"storage"`    // local s3 r2 webdav gdrive telegram (one target; older settings)
	Targets    []string          `json:"targets"`    // remote copies, any of s3 r2 webdav gdrive telegram (a local copy is always kept)
	S3         map[string]string `json:"s3"`         // endpoint bucket region access_key secret_key prefix
	R2         map[string]string `json:"r2"`         // account_id bucket access_key secret_key prefix
	WebDAV     map[string]string `json:"webdav"`     // url username password
	GDrive     map[string]string `json:"gdrive"`     // client_id client_secret refresh_token folder_id
}

// Service reads and writes settings with a small cache.
type Service struct {
	db        *gorm.DB
	mu        sync.RWMutex
	cache     map[string]json.RawMessage
	siteCache atomic.Pointer[Site]
	siteGen   atomic.Uint64
}

// New creates the service.
func New(db *gorm.DB) *Service { return &Service{db: db, cache: map[string]json.RawMessage{}} }

// secretKeys are stored encrypted. Values saved in plain text before a key
// was added here still load, and are encrypted the first time they are read.
var secretKeys = map[string]bool{
	"telegram": true, "backup": true, "smtp": true,
	"acme_accounts": true, // ACME account private keys
}

// Get loads key into dst (leaving dst untouched if missing).
func (s *Service) Get(key string, dst any) error {
	s.mu.RLock()
	raw, ok := s.cache[key]
	s.mu.RUnlock()
	if !ok {
		var row model.SystemSetting
		err := s.db.Where("key = ?", key).Take(&row).Error
		if err != nil {
			if model.IsNotFound(err) {
				s.mu.Lock()
				if _, exists := s.cache[key]; !exists {
					s.cache[key] = nil
				}
				s.mu.Unlock()
				return nil
			}
			return err
		}
		v := row.Value.V
		if str, isStr := v.(string); isStr && secretKeys[key] && secret.IsEncrypted(str) {
			kr := secret.Default()
			plain, err := kr.Decrypt(str)
			if err != nil {
				return err
			}
			raw = plain
		} else {
			raw, _ = json.Marshal(v)
			if secretKeys[key] {
				s.reseal(key, raw)
			}
		}
		s.mu.Lock()
		s.cache[key] = raw
		s.mu.Unlock()
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

// reseal encrypts a secret key that is still stored in plain text (saved
// before the key became secret), unless it changed in the meantime.
func (s *Service) reseal(key string, plain json.RawMessage) {
	enc, err := secret.Default().Encrypt(plain)
	if err != nil {
		slog.Warn("settings: cannot encrypt plain secret setting", "key", key, "err", err)
		return
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var row model.SystemSetting
		if err := tx.Where("key = ?", key).Take(&row).Error; err != nil {
			return err
		}
		cur, err := json.Marshal(row.Value.V)
		if err != nil || !bytes.Equal(cur, plain) {
			return err // already rewritten by someone else
		}
		return tx.Model(&model.SystemSetting{}).Where("key = ?", key).
			Updates(map[string]any{"value": model.J[any](enc), "updated_at": time.Now().UTC()}).Error
	})
	if err != nil {
		slog.Warn("settings: cannot encrypt plain secret setting", "key", key, "err", err)
	}
}

// Set stores v under key.
func (s *Service) Set(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var stored any
	if secretKeys[key] {
		enc, err := secret.Default().Encrypt(raw)
		if err != nil {
			return err
		}
		stored = enc
	} else {
		if err := json.Unmarshal(raw, &stored); err != nil {
			return err
		}
	}
	row := model.SystemSetting{Key: key, Value: model.J(stored), UpdatedAt: time.Now().UTC()}
	if err := s.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"})}).Create(&row).Error; err != nil {
		return err
	}
	s.mu.Lock()
	s.cache[key] = raw
	if key == "site" {
		s.siteGen.Add(1)
		s.siteCache.Store(nil)
	}
	s.mu.Unlock()
	return nil
}

func cloneSite(in *Site) Site {
	cp := *in
	if len(in.RealIPTrusted) > 0 {
		cp.RealIPTrusted = append([]string(nil), in.RealIPTrusted...)
	}
	if len(in.AutoLimits) > 0 {
		cp.AutoLimits = append([]model.AutoLimitRule(nil), in.AutoLimits...)
	}
	return cp
}

// Site returns site settings with defaults.
func (s *Service) Site() Site {
	if p := s.siteCache.Load(); p != nil {
		return cloneSite(p)
	}
	gen := s.siteGen.Load()
	v := DefaultSite()
	if err := s.Get("site", &v); err == nil {
		s.mu.RLock()
		if s.siteGen.Load() == gen {
			cp := cloneSite(&v)
			s.siteCache.Store(&cp)
		}
		s.mu.RUnlock()
	}
	return v
}

// SetSite saves site settings.
func (s *Service) SetSite(v Site) error { return s.Set("site", v) }
