// Package config loads the panel configuration from YAML and environment.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Panel is the panel configuration.
type Panel struct {
	Listen         string        `yaml:"listen"`
	DataDir        string        `yaml:"data_dir"`
	PublicURL      string        `yaml:"public_url"`
	SecretKey      string        `yaml:"secret_key"`
	TrustedProxies []string      `yaml:"trusted_proxies"`
	Database       Database      `yaml:"database"`
	TLS            TLS           `yaml:"tls"`
	Log            Log           `yaml:"log"`
	Session        Session       `yaml:"session"`
	Agent          AgentOptions  `yaml:"agent"`
	Subscription   SubOptions    `yaml:"subscription"`
	ShutdownGrace  time.Duration `yaml:"shutdown_grace"`
	DevCORSOrigin  string        `yaml:"dev_cors_origin"` // only for local frontend development
}

// Database settings.
type Database struct {
	Driver string `yaml:"driver"` // sqlite | postgres
	DSN    string `yaml:"dsn"`
}

// TLS settings for serving HTTPS directly.
type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// HTTPListen: with HTTPS on, a plain-HTTP listener for ACME HTTP-01
	// challenges (everything else is redirected to HTTPS). "" = ":80" when
	// the port is free; "off" = none.
	HTTPListen string `yaml:"http_listen"`
}

// Log settings.
type Log struct {
	Level string `yaml:"level"`
	File  string `yaml:"file"`
	JSON  bool   `yaml:"json"`
}

// Session settings.
type Session struct {
	AdminTTL time.Duration `yaml:"admin_ttl"`
	UserTTL  time.Duration `yaml:"user_ttl"`
}

// AgentOptions configures agent communication.
type AgentOptions struct {
	RegistrationTTL   time.Duration `yaml:"registration_ttl"`
	HeartbeatInterval time.Duration `yaml:"heartbeat_interval"`
	OfflineAfter      time.Duration `yaml:"offline_after"`
	BinaryDir         string        `yaml:"binary_dir"` // directory with mahiru-agent-linux-{arch} for install script
	// GeoDataURL serves geoip.dat and geosite.dat for agents ("" = Loyalsoldier/v2ray-rules-dat releases)
	GeoDataURL string `yaml:"geodata_url"`
}

// SubOptions configures subscriptions.
type SubOptions struct {
	PathPrefix string        `yaml:"path_prefix"`
	RatePerMin int           `yaml:"rate_per_min"`
	CacheTTL   time.Duration `yaml:"cache_ttl"`
}

// Default returns defaults.
func Default() Panel {
	return Panel{
		Listen:  ":1206",
		DataDir: "/var/lib/mahiru",
		Database: Database{
			Driver: "sqlite",
		},
		Log:     Log{Level: "info"},
		Session: Session{AdminTTL: 12 * time.Hour, UserTTL: 30 * 24 * time.Hour},
		Agent: AgentOptions{
			RegistrationTTL:   30 * time.Minute,
			HeartbeatInterval: 10 * time.Second,
			OfflineAfter:      45 * time.Second,
		},
		Subscription:  SubOptions{PathPrefix: "/sub", RatePerMin: 30, CacheTTL: 5 * time.Minute},
		ShutdownGrace: 15 * time.Second,
	}
}

// Load reads path (optional) then applies MAHIRU_* environment overrides.
func Load(path string) (Panel, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return cfg, err
		}
		if err == nil {
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, fmt.Errorf("config: %w", err)
			}
		}
	}
	env := func(k string, dst *string) {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			*dst = v
		}
	}
	env("MAHIRU_LISTEN", &cfg.Listen)
	env("MAHIRU_DATA_DIR", &cfg.DataDir)
	env("MAHIRU_PUBLIC_URL", &cfg.PublicURL)
	env("MAHIRU_SECRET_KEY", &cfg.SecretKey)
	// the database chosen in the setup wizard; the environment still wins
	if os.Getenv("MAHIRU_DB_DRIVER") == "" && os.Getenv("MAHIRU_DB_DSN") == "" {
		if f, ok, err := ReadDatabaseFile(cfg.DataDir); err != nil {
			return cfg, err
		} else if ok {
			if f.Driver != cfg.Database.Driver || f.DSN != "" {
				cfg.Database.DSN = f.DSN
			}
			cfg.Database.Driver = f.Driver
		}
	}
	env("MAHIRU_DB_DRIVER", &cfg.Database.Driver)
	env("MAHIRU_DB_DSN", &cfg.Database.DSN)
	env("MAHIRU_LOG_LEVEL", &cfg.Log.Level)
	env("MAHIRU_LOG_FILE", &cfg.Log.File)
	env("MAHIRU_TLS_CERT", &cfg.TLS.CertFile)
	env("MAHIRU_TLS_KEY", &cfg.TLS.KeyFile)
	env("MAHIRU_AGENT_BINARY_DIR", &cfg.Agent.BinaryDir)
	env("MAHIRU_GEODATA_URL", &cfg.Agent.GeoDataURL)
	env("MAHIRU_DEV_CORS_ORIGIN", &cfg.DevCORSOrigin)
	if v := os.Getenv("MAHIRU_TRUSTED_PROXIES"); v != "" {
		cfg.TrustedProxies = strings.Split(v, ",")
	}
	if cfg.Database.Driver == "sqlite" && cfg.Database.DSN == "" {
		cfg.Database.DSN = filepath.Join(cfg.DataDir, "mahiru.db")
	}
	if cfg.Agent.BinaryDir == "" {
		cfg.Agent.BinaryDir = filepath.Join(cfg.DataDir, "agent-binaries")
	}
	if cfg.Subscription.PathPrefix == "" || !strings.HasPrefix(cfg.Subscription.PathPrefix, "/") {
		cfg.Subscription.PathPrefix = "/sub"
	}
	return cfg, cfg.Validate()
}

// Validate checks the configuration.
func (c Panel) Validate() error {
	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		return fmt.Errorf("config: unsupported database driver %q", c.Database.Driver)
	}
	if c.DataDir == "" {
		return errors.New("config: data_dir is required")
	}
	return nil
}

// DatabaseFile is <data>/database.json, written by the setup wizard.
type DatabaseFile struct {
	Driver string `json:"driver"`
	DSN    string `json:"dsn,omitempty"`
}

const databaseFileName = "database.json"

// ReadDatabaseFile reads the wizard's database choice, if any.
func ReadDatabaseFile(dataDir string) (DatabaseFile, bool, error) {
	var f DatabaseFile
	b, err := os.ReadFile(filepath.Join(dataDir, databaseFileName))
	if errors.Is(err, os.ErrNotExist) {
		return f, false, nil
	}
	if err != nil {
		return f, false, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return f, false, fmt.Errorf("config: %s: %w", databaseFileName, err)
	}
	return f, true, nil
}

// WriteDatabaseFile records the database chosen in the setup wizard (the
// DSN may hold a password: owner-only).
func WriteDatabaseFile(dataDir string, f DatabaseFile) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dataDir, databaseFileName)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
