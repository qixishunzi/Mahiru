// Package ruleset manages reusable domain/IP rule sets: inline content,
// remote sources with scheduled updates (SSRF-safe, hash pinned optionally),
// version history with rollback, and a public client endpoint.
package ruleset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/safehttp"
)

type module struct {
	d       *deps.Deps
	http    *safehttp.Client
	geo     *geoLists // nil without the panel's geo store (tests)
	trigger chan string
}

// Register mounts rule set endpoints.
func Register(d *deps.Deps) {
	m := &module{
		d:       d,
		http:    safehttp.New(safehttp.Options{MaxBodyBytes: 20 << 20, Timeout: 60 * time.Second, UserAgent: "Mahiru-RuleSet"}),
		trigger: make(chan string, 64),
	}
	if d.Geo != nil {
		m.geo = newGeoLists(d.Geo, geoDir(d.Cfg.DataDir))
	}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.RuleSet]{
		Name: "rule-sets", Perm: "rule_sets",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "kind", Type: crud.TEnum, Enum: []string{"domain", "ip", "mixed", "geoip", "geosite", "asn"}, Required: true, List: true, Filter: true},
			{Name: "source", Type: crud.TEnum, Enum: []string{"inline", "remote"}, Required: true, List: true, Filter: true},
			{Name: "url", Type: crud.TString},
			{Name: "format", Type: crud.TEnum, Enum: []string{"text", "yaml", "srs", "mrs"}, List: true},
			{Name: "content", Type: crud.TCode},
			{Name: "interval_hours", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(720)},
			{Name: "expected_sha256", Type: crud.TString},
			{Name: "sha256", Type: crud.TString, ReadOnly: true},
			{Name: "version", Type: crud.TInt, ReadOnly: true, List: true},
			{Name: "entries", Type: crud.TInt, ReadOnly: true, List: true},
			{Name: "size", Type: crud.TBytes, ReadOnly: true},
			{Name: "last_updated_at", Type: crud.TTime, ReadOnly: true, List: true},
			{Name: "last_status", Type: crud.TString, ReadOnly: true, List: true},
			{Name: "last_error", Type: crud.TText, ReadOnly: true},
			{Name: "client_url", Type: crud.TString},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, r *model.RuleSet) {
			r.Enabled, r.Source, r.Format, r.IntervalHours = true, "inline", "text", 24
		},
		Validate: func(c *crud.Ctx, r *model.RuleSet, old *model.RuleSet) error {
			if r.Source == "remote" {
				if !strings.HasPrefix(r.URL, "https://") {
					return httpx.InvalidField("url", "remote rule sets must use https")
				}
			}
			if r.Kind == "asn" && !strings.HasPrefix(strings.ToUpper(r.Name), "AS") {
				return httpx.InvalidField("name", "ASN rule sets are named AS<number>")
			}
			if r.Source == "inline" && (r.Format == "text" || r.Format == "" || r.Format == "yaml") {
				n, err := ValidateFormat(r.Kind, r.Format, r.Content)
				if err != nil {
					return httpx.InvalidField("content", err.Error())
				}
				sum := sha256.Sum256([]byte(r.Content))
				if old == nil || old.SHA256 != hex.EncodeToString(sum[:]) {
					r.Version++
					r.SHA256 = hex.EncodeToString(sum[:])
					r.Entries, r.Size = n, int64(len(r.Content))
					now := time.Now().UTC()
					r.LastUpdatedAt, r.LastStatus = &now, "ok"
				}
			}
			return nil
		},
		Present: func(c *crud.Ctx, r *model.RuleSet) any {
			if c != nil && c.Gin != nil && c.Gin.Request.Method == "GET" && c.Gin.Param("id") == "" {
				cp := *r
				cp.Content = ""
				return &cp
			}
			return r
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, r *model.RuleSet, old *model.RuleSet) error {
			if old == nil || old.Version != r.Version {
				return snapshot(tx, r)
			}
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var rules []model.RoutingRule
			if err := db.Where("CAST(match AS TEXT) LIKE ?", "%\""+id+"\"%").Limit(20).Find(&rules).Error; err != nil {
				return nil, err
			}
			var out []httpx.Reference
			for _, r := range rules {
				out = append(out, httpx.Reference{Type: "routing-rules", ID: r.ID, Name: r.Name})
			}
			return out, nil
		},
	})
	if d.Bus != nil {
		d.Bus.Handle("resource.rule-sets", func(ev events.Event) {
			rc, ok := ev.Data.(events.ResourceChange)
			if !ok || (rc.Op != "create" && rc.Op != "update") {
				return
			}
			after, ok := rc.After.(*model.RuleSet)
			if !ok || after == nil || after.Source != "remote" || !after.Enabled {
				return
			}
			needFetch := after.LastUpdatedAt == nil
			if before, ok := rc.Before.(*model.RuleSet); ok && before != nil {
				if before.URL != after.URL || before.Format != after.Format || (!before.Enabled && after.Enabled && after.LastUpdatedAt == nil) {
					needFetch = true
				}
			}
			if needFetch {
				select {
				case m.trigger <- after.ID:
				default:
				}
			}
		})
	}
	a := d.Admin
	a.POST("/rule-sets/:id/update", auth.Perm("rule_sets:write"), httpx.Handler(m.update))
	a.GET("/rule-sets/:id/versions", auth.Perm("rule_sets:read"), httpx.Handler(m.versions))
	a.POST("/rule-sets/:id/versions/:v/restore", auth.Perm("rule_sets:write"), httpx.Handler(m.restore))
	a.GET("/rule-sets/:id/preview", auth.Perm("rule_sets:read"), httpx.Handler(m.preview))
	// clients fetch rule providers through the panel (plain text, no secrets)
	d.Root.GET("/rules/:name", m.public)
	d.Background(m.loop)
}

func snapshot(tx *gorm.DB, r *model.RuleSet) error {
	return tx.Create(&model.ResourceVersion{ResourceType: "rule-sets", ResourceID: r.ID, Version: r.Version,
		Data: model.J(map[string]any{"content": r.Content, "sha256": r.SHA256, "entries": r.Entries})}).Error
}

// Validate checks text rule content and returns the number of entries.
func Validate(kind, content string) (int, error) {
	return ValidateFormat(kind, "text", content)
}

// ValidateFormat checks text or Clash YAML payload rule content and returns the number of entries.
func ValidateFormat(kind, format, content string) (int, error) {
	var rawLines []string
	if format == "yaml" {
		var doc struct {
			Payload []string `yaml:"payload"`
		}
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			return 0, fmt.Errorf("invalid yaml: %w", err)
		}
		rawLines = doc.Payload
	} else {
		rawLines = strings.Split(content, "\n")
	}
	n := 0
	for i, line := range rawLines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		n++
		typ, val, hasType := strings.Cut(line, ",")
		if !hasType {
			val = line
			if strings.Contains(line, "/") || net.ParseIP(line) != nil {
				typ = "IP-CIDR"
			} else {
				typ = "DOMAIN-SUFFIX"
			}
		}
		val = strings.TrimSpace(strings.Split(val, ",")[0])
		switch strings.ToUpper(strings.TrimSpace(typ)) {
		case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN_SUFFIX", "DOMAIN-KEYWORD", "FULL", "KEYWORD":
			if kind == "ip" || kind == "asn" {
				return 0, fmt.Errorf("line %d: domain entries are not allowed in an %s rule set", i+1, kind)
			}
			clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(val, "+."), "*."), ".")
			if clean == "" || strings.ContainsAny(clean, " \t") {
				return 0, fmt.Errorf("line %d: invalid domain", i+1)
			}
		case "DOMAIN-REGEX", "REGEXP":
			if kind == "ip" || kind == "asn" {
				return 0, fmt.Errorf("line %d: regex entries are not allowed in an %s rule set", i+1, kind)
			}
		case "IP-CIDR", "IP-CIDR6", "IP_CIDR":
			if kind == "domain" {
				return 0, fmt.Errorf("line %d: IP entries are not allowed in a domain rule set", i+1)
			}
			if _, err := netip.ParsePrefix(val); err != nil {
				if _, err2 := netip.ParseAddr(val); err2 != nil {
					return 0, fmt.Errorf("line %d: invalid CIDR %q", i+1, val)
				}
			}
		default:
			return 0, fmt.Errorf("line %d: unsupported entry type %q", i+1, typ)
		}
	}
	if n == 0 {
		return 0, fmt.Errorf("rule set is empty")
	}
	return n, nil
}

// fetch downloads a remote rule set; on failure the last valid version stays.
func (m *module) fetch(ctx context.Context, r *model.RuleSet) error {
	body, _, status, err := m.http.Get(ctx, r.URL, nil)
	now := time.Now().UTC()
	fail := func(e error) error {
		m.d.DB.Model(r).Updates(map[string]any{"last_status": "failed", "last_error": e.Error(), "last_updated_at": now})
		return e
	}
	if err != nil {
		return fail(err)
	}
	if status != 200 {
		return fail(fmt.Errorf("HTTP %d", status))
	}
	sum := sha256.Sum256(body)
	hexsum := hex.EncodeToString(sum[:])
	if r.ExpectedSHA256 != "" && !strings.EqualFold(r.ExpectedSHA256, hexsum) {
		return fail(fmt.Errorf("checksum mismatch: got %s", hexsum))
	}
	if hexsum == r.SHA256 {
		m.d.DB.Model(r).Updates(map[string]any{"last_status": "ok", "last_error": "", "last_updated_at": now})
		return nil
	}
	entries := 0
	content := ""
	if r.Format == "text" || r.Format == "" || r.Format == "yaml" {
		n, err := ValidateFormat(r.Kind, r.Format, string(body))
		if err != nil {
			return fail(err)
		}
		entries, content = n, string(body)
	}
	r.Version++
	upd := map[string]any{"sha256": hexsum, "version": r.Version, "entries": entries, "size": len(body), "content": content,
		"last_status": "ok", "last_error": "", "last_updated_at": now}
	if err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(r).Updates(upd).Error; err != nil {
			return err
		}
		r.Content, r.SHA256, r.Entries = content, hexsum, entries
		return snapshot(tx, r)
	}); err != nil {
		return err
	}
	if m.d.Desired != nil {
		m.d.Desired.InvalidateAll()
	}
	return nil
}

func (m *module) update(c *gin.Context) error {
	var r model.RuleSet
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&r).Error; err != nil {
		return err
	}
	if r.Source != "remote" {
		return httpx.BadRequest("only remote rule sets can be updated")
	}
	err := m.fetch(c.Request.Context(), &r)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "rule-sets.update", ResourceType: "rule-sets", ResourceID: r.ID, Summary: r.Name, Err: err})
	if err != nil {
		return httpx.BadRequest("update failed (the previous version stays active): " + err.Error())
	}
	m.d.DB.Where("id = ?", r.ID).Take(&r)
	httpx.OK(c, r)
	return nil
}

func (m *module) versions(c *gin.Context) error {
	var rows []model.ResourceVersion
	m.d.DB.Select("id", "resource_id", "version", "created_at", "note").Where("resource_type = ? AND resource_id = ?", "rule-sets", c.Param("id")).
		Order("version desc").Limit(50).Find(&rows)
	httpx.OK(c, rows)
	return nil
}

func (m *module) restore(c *gin.Context) error {
	v, _ := strconv.Atoi(c.Param("v"))
	var rv model.ResourceVersion
	if err := m.d.DB.Where("resource_type = ? AND resource_id = ? AND version = ?", "rule-sets", c.Param("id"), v).Take(&rv).Error; err != nil {
		return err
	}
	var r model.RuleSet
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&r).Error; err != nil {
		return err
	}
	content, _ := rv.Data.V["content"].(string)
	n, _ := ValidateFormat(r.Kind, r.Format, content)
	sum := sha256.Sum256([]byte(content))
	r.Version++
	err := m.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&r).Updates(map[string]any{"content": content, "sha256": hex.EncodeToString(sum[:]), "version": r.Version, "entries": n}).Error; err != nil {
			return err
		}
		r.Content, r.SHA256 = content, hex.EncodeToString(sum[:])
		return snapshot(tx, &r)
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "rule-sets.restore", ResourceType: "rule-sets", ResourceID: r.ID, Summary: fmt.Sprintf("恢复到版本 %d", v), Err: err})
	if err != nil {
		return err
	}
	if m.d.Desired != nil {
		m.d.Desired.InvalidateAll()
	}
	httpx.OK(c, r)
	return nil
}

func (m *module) preview(c *gin.Context) error {
	var r model.RuleSet
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&r).Error; err != nil {
		return err
	}
	lines := strings.Split(r.Content, "\n")
	if len(lines) > 500 {
		lines = lines[:500]
	}
	httpx.OK(c, gin.H{"lines": lines, "entries": r.Entries, "truncated": r.Entries > 500})
	return nil
}

// public serves enabled text rule sets as Clash classical providers.
func (m *module) public(c *gin.Context) {
	name := strings.TrimSuffix(c.Param("name"), ".list")
	var r model.RuleSet
	if err := m.d.DB.Where("name = ? AND enabled = ?", name, true).Take(&r).Error; err != nil || r.Content == "" {
		// geosite-<code>.<ext> / geoip-<code>.<ext>: the panel's geo lists
		if kind, code, ext, ok := parseGeoName(c.Param("name")); ok && m.geo != nil {
			m.geo.serve(c, kind, code, ext)
			return
		}
		c.Status(404)
		return
	}
	c.Header("Cache-Control", "public, max-age=3600")
	c.Header("ETag", `"`+r.SHA256+`"`)
	c.Data(200, "text/plain; charset=utf-8", []byte(r.Content))
}

func (m *module) syncDue(ctx context.Context) {
	var due []model.RuleSet
	m.d.DB.Where("source = ? AND enabled = ?", "remote", true).Find(&due)
	now := time.Now().UTC()
	for i := range due {
		if ctx.Err() != nil {
			return
		}
		r := &due[i]
		iv := time.Duration(r.IntervalHours) * time.Hour
		if iv <= 0 {
			iv = 24 * time.Hour
		}
		if r.LastUpdatedAt != nil && now.Sub(*r.LastUpdatedAt) < iv {
			continue
		}
		if err := m.fetch(ctx, r); err != nil {
			slog.Warn("rule set update failed; keeping previous version", "rule_set", r.Name, "err", err)
			if m.d.Bus != nil {
				m.d.Bus.Publish("alert.ruleset_failed", map[string]any{"rule_set_id": r.ID, "name": r.Name, "error": err.Error()})
			}
		}
	}
}

func (m *module) loop(ctx context.Context) {
	m.syncDue(ctx)
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.trigger:
			var r model.RuleSet
			if err := m.d.DB.Where("id = ? AND source = ? AND enabled = ?", id, "remote", true).Take(&r).Error; err == nil {
				if err := m.fetch(ctx, &r); err != nil {
					slog.Warn("rule set initial fetch failed", "rule_set", r.Name, "err", err)
					if m.d.Bus != nil {
						m.d.Bus.Publish("alert.ruleset_failed", map[string]any{"rule_set_id": r.ID, "name": r.Name, "error": err.Error()})
					}
				}
			}
		case <-t.C:
			m.syncDue(ctx)
		}
	}
}
