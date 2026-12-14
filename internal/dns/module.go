// Package dns manages DNS provider accounts, domains and records, including
// health-linked records that are withdrawn when a server goes offline and
// restored when it recovers.
package dns

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/dns/provider"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

type module struct {
	d           *deps.Deps
	trigger     chan string
	newProvider func(kind string, creds map[string]string) (provider.Provider, error)
}

// Register mounts DNS endpoints.
func Register(d *deps.Deps) {
	m := &module{
		d:       d,
		trigger: make(chan string, 64),
		newProvider: func(kind string, creds map[string]string) (provider.Provider, error) {
			return provider.New(kind, creds, provider.Options{})
		},
	}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.DNSProvider]{
		Name: "dns-providers", Perm: "dns",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: provider.Kinds(), Required: true, List: true, Filter: true, Immutable: true},
			{Name: "credentials", Type: crud.TJSON, Required: true},
			{Name: "allowed_zones", Type: crud.TTags, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Present: func(c *crud.Ctx, p *model.DNSProvider) any {
			cp := *p
			masked := map[string]string{}
			for k, v := range p.Credentials.V {
				if v != "" {
					masked[k] = secret.Masked
				}
			}
			cp.Credentials = secret.JSON[map[string]string]{V: masked}
			return &cp
		},
		Validate: func(c *crud.Ctx, p *model.DNSProvider, old *model.DNSProvider) error {
			if old != nil {
				for k, v := range p.Credentials.V {
					if v == secret.Masked {
						p.Credentials.V[k] = old.Credentials.V[k]
					}
				}
			}
			for _, f := range provider.CredentialFields(p.Kind) {
				if f.Required && p.Credentials.V[f.Name] == "" {
					return httpx.InvalidField("credentials."+f.Name, "is required")
				}
			}
			if _, err := provider.New(p.Kind, p.Credentials.V, provider.Options{}); err != nil {
				return httpx.InvalidField("credentials", err.Error())
			}
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var out []httpx.Reference
			var doms []model.Domain
			if err := db.Where("provider_id = ?", id).Limit(20).Find(&doms).Error; err != nil {
				return nil, err
			}
			for _, x := range doms {
				out = append(out, httpx.Reference{Type: "domains", ID: x.ID, Name: x.Name})
			}
			var certs []model.Certificate
			if err := db.Where("dns_provider_id = ?", id).Limit(20).Find(&certs).Error; err != nil {
				return nil, err
			}
			for _, x := range certs {
				out = append(out, httpx.Reference{Type: "certificates", ID: x.ID, Name: x.Name})
			}
			return out, nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Domain]{
		Name: "domains", Perm: "domains",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "provider_id", Type: crud.TRef, Ref: "dns-providers", List: true, Filter: true},
			{Name: "zone_id", Type: crud.TString, ReadOnly: true},
			{Name: "expire_at", Type: crud.TTime, List: true, Sort: true},
			{Name: "auto_sync", Type: crud.TBool, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Validate: func(c *crud.Ctx, dm *model.Domain, old *model.Domain) error {
			dm.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(dm.Name), "."))
			if !strings.Contains(dm.Name, ".") {
				return httpx.InvalidField("name", "invalid domain")
			}
			if pid := model.Deref(dm.ProviderID); pid != "" {
				var p model.DNSProvider
				if err := c.DB.Where("id = ?", pid).Take(&p).Error; err != nil {
					return httpx.InvalidField("provider_id", "provider not found")
				}
				if !zoneAllowed(&p, dm.Name) {
					return httpx.InvalidField("name", "this zone is not in the provider's allowed zone list")
				}
			}
			return nil
		},
		BeforeSave: func(c *crud.Ctx, tx *gorm.DB, dm *model.Domain, old *model.Domain) error {
			if old != nil && (dm.Name != old.Name || model.Deref(dm.ProviderID) != model.Deref(old.ProviderID)) {
				dm.ZoneID = ""
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, dm *model.Domain) error {
			return tx.Where("domain_id = ?", dm.ID).Delete(&model.DNSRecord{}).Error
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.DNSRecord]{
		Name: "dns-records", Perm: "domains",
		Fields: []crud.Field{
			{Name: "domain_id", Type: crud.TRef, Ref: "domains", Required: true, List: true, Filter: true, Immutable: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "type", Type: crud.TEnum, Enum: []string{"A", "AAAA", "CNAME", "TXT"}, Required: true, List: true, Filter: true},
			{Name: "content", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "ttl", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(86400), List: true},
			{Name: "proxied", Type: crud.TBool, List: true},
			{Name: "server_id", Type: crud.TRef, Ref: "servers", Filter: true},
			{Name: "health_linked", Type: crud.TBool, List: true},
			{Name: "source", Type: crud.TString, List: true, ReadOnly: true, Filter: true},
			{Name: "status", Type: crud.TString, List: true, ReadOnly: true, Filter: true},
			{Name: "last_sync_at", Type: crud.TTime, ReadOnly: true},
			{Name: "error", Type: crud.TText, ReadOnly: true},
		},
		Defaults: func(c *crud.Ctx, r *model.DNSRecord) { r.TTL, r.Source = 60, "manual" },
		Validate: func(c *crud.Ctx, r *model.DNSRecord, old *model.DNSRecord) error {
			switch r.Type {
			case "A":
				if ip := net.ParseIP(r.Content); ip == nil || ip.To4() == nil {
					return httpx.InvalidField("content", "an IPv4 address is required")
				}
			case "AAAA":
				if ip := net.ParseIP(r.Content); ip == nil || ip.To4() != nil {
					return httpx.InvalidField("content", "an IPv6 address is required")
				}
			}
			if r.HealthLinked && model.Deref(r.ServerID) == "" {
				return httpx.InvalidField("server_id", "health-linked records need the server they point to")
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, r *model.DNSRecord, old *model.DNSRecord) error {
			return m.push(c.Context(), tx, r)
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, r *model.DNSRecord) error {
			if r.ProviderRecordID == "" {
				return nil
			}
			p, z, err := m.providerFor(c.Context(), tx, r.DomainID)
			if err != nil || p == nil {
				return err
			}
			if err := p.DeleteRecord(c.Context(), z, r.ProviderRecordID); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
				return httpx.BadRequest("provider refused deletion: " + err.Error())
			}
			return nil
		},
	})
	a := d.Admin
	a.POST("/dns-providers/:id/test", auth.Perm("dns:write"), httpx.Handler(m.test))
	a.GET("/dns-providers/:id/zones", auth.Perm("dns:read"), httpx.Handler(m.zones))
	a.GET("/dns-providers/kinds", auth.Perm("dns:read"), func(c *gin.Context) {
		out := map[string]any{}
		for _, k := range provider.Kinds() {
			out[k] = provider.CredentialFields(k)
		}
		httpx.OK(c, out)
	})
	a.POST("/domains/:id/sync", auth.Perm("domains:write"), httpx.Handler(m.sync))
	if d.Bus != nil {
		d.Bus.Handle("server.status", m.onServerStatus)
		d.Bus.Handle("resource.domains", func(ev events.Event) {
			rc, ok := ev.Data.(events.ResourceChange)
			if !ok || (rc.Op != "create" && rc.Op != "update") {
				return
			}
			after, ok := rc.After.(*model.Domain)
			if !ok || after == nil || !after.AutoSync || model.Deref(after.ProviderID) == "" {
				return
			}
			needSync := rc.Op == "create"
			if before, ok := rc.Before.(*model.Domain); ok && before != nil {
				if !before.AutoSync || before.Name != after.Name || model.Deref(before.ProviderID) != model.Deref(after.ProviderID) {
					needSync = true
				}
			}
			if needSync {
				select {
				case m.trigger <- after.ID:
				default:
				}
			}
		})
	}
	if d.Background != nil {
		d.Background(m.autoSyncLoop)
	}
}

func zoneAllowed(p *model.DNSProvider, zone string) bool {
	if len(p.AllowedZones.V) == 0 {
		return true
	}
	for _, z := range p.AllowedZones.V {
		if strings.EqualFold(strings.TrimSuffix(z, "."), zone) {
			return true
		}
	}
	return false
}

func (m *module) providerFor(ctx context.Context, db *gorm.DB, domainID string) (provider.Provider, provider.Zone, error) {
	var dm model.Domain
	if err := db.Where("id = ?", domainID).Take(&dm).Error; err != nil {
		return nil, provider.Zone{}, err
	}
	pid := model.Deref(dm.ProviderID)
	if pid == "" {
		return nil, provider.Zone{}, nil
	}
	var dp model.DNSProvider
	if err := db.Where("id = ?", pid).Take(&dp).Error; err != nil {
		return nil, provider.Zone{}, err
	}
	if !zoneAllowed(&dp, dm.Name) {
		return nil, provider.Zone{}, fmt.Errorf("zone %s is not authorised for provider %s", dm.Name, dp.Name)
	}
	makeProv := m.newProvider
	if makeProv == nil {
		makeProv = func(kind string, creds map[string]string) (provider.Provider, error) {
			return provider.New(kind, creds, provider.Options{})
		}
	}
	p, err := makeProv(dp.Kind, dp.Credentials.V)
	if err != nil {
		return nil, provider.Zone{}, err
	}
	z := provider.Zone{ID: dm.ZoneID, Name: dm.Name}
	if z.ID == "" {
		fz, err := p.FindZone(ctx, dm.Name)
		if err != nil {
			return nil, z, err
		}
		z = fz
		db.Model(&dm).Update("zone_id", z.ID)
	}
	return p, z, nil
}

func fqdn(name, zone string) string {
	if name == "@" || name == "" {
		return zone
	}
	if strings.HasSuffix(name, "."+zone) || name == zone {
		return name
	}
	return name + "." + zone
}

// push creates/updates the record at the provider.
func (m *module) push(ctx context.Context, tx *gorm.DB, r *model.DNSRecord) error {
	p, z, err := m.providerFor(ctx, tx, r.DomainID)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	if p == nil {
		return tx.Model(r).Update("status", "local").Error
	}
	rec := provider.Record{ID: r.ProviderRecordID, Name: fqdn(r.Name, z.Name), Type: r.Type, Content: r.Content, TTL: r.TTL, Proxied: r.Proxied}
	var out provider.Record
	if r.ProviderRecordID != "" {
		out, err = p.UpdateRecord(ctx, z, rec)
	} else {
		out, err = p.CreateRecord(ctx, z, rec)
	}
	now := time.Now().UTC()
	if err != nil {
		tx.Model(r).Updates(map[string]any{"status": "error", "error": err.Error()})
		return httpx.BadRequest("DNS provider: " + err.Error())
	}
	audit.Record(ctx, tx, audit.Entry{Action: "dns-records.sync", ResourceType: "dns-records", ResourceID: r.ID, Summary: rec.Name + " " + r.Type + " " + r.Content})
	return tx.Model(r).Updates(map[string]any{"provider_record_id": out.ID, "status": "synced", "error": "", "last_sync_at": now}).Error
}

func (m *module) test(c *gin.Context) error {
	var dp model.DNSProvider
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&dp).Error; err != nil {
		return err
	}
	makeProv := m.newProvider
	if makeProv == nil {
		makeProv = func(kind string, creds map[string]string) (provider.Provider, error) {
			return provider.New(kind, creds, provider.Options{})
		}
	}
	p, err := makeProv(dp.Kind, dp.Credentials.V)
	if err == nil {
		err = p.Verify(c.Request.Context())
	}
	if err != nil {
		httpx.OK(c, gin.H{"ok": false, "error": err.Error()})
		return nil
	}
	httpx.OK(c, gin.H{"ok": true})
	return nil
}

func (m *module) zones(c *gin.Context) error {
	var dp model.DNSProvider
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&dp).Error; err != nil {
		return err
	}
	makeProv := m.newProvider
	if makeProv == nil {
		makeProv = func(kind string, creds map[string]string) (provider.Provider, error) {
			return provider.New(kind, creds, provider.Options{})
		}
	}
	p, err := makeProv(dp.Kind, dp.Credentials.V)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	zs, err := p.ListZones(c.Request.Context())
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	var out []provider.Zone
	for _, z := range zs {
		if zoneAllowed(&dp, z.Name) {
			out = append(out, z)
		}
	}
	httpx.OK(c, out)
	return nil
}

// syncDomain imports provider records into the local table (A/AAAA/CNAME/TXT).
func (m *module) syncDomain(ctx context.Context, dm *model.Domain) (int, int, error) {
	p, z, err := m.providerFor(ctx, m.d.DB, dm.ID)
	if err != nil {
		return 0, 0, err
	}
	if p == nil {
		return 0, 0, fmt.Errorf("domain has no DNS provider")
	}
	recs, err := p.ListRecords(ctx, z, "", "")
	if err != nil {
		return 0, 0, err
	}
	created, updated := 0, 0
	now := time.Now().UTC()
	for _, r := range recs {
		name := strings.TrimSuffix(strings.TrimSuffix(r.Name, z.Name), ".")
		if name == "" {
			name = "@"
		}
		var row model.DNSRecord
		err := m.d.DB.Where("domain_id = ? AND provider_record_id = ?", dm.ID, r.ID).Take(&row).Error
		if model.IsNotFound(err) {
			row = model.DNSRecord{DomainID: dm.ID, Name: name, Type: r.Type, Content: r.Content, TTL: r.TTL, Proxied: r.Proxied,
				ProviderRecordID: r.ID, Source: "provider", Status: "synced", LastSyncAt: &now}
			m.d.DB.Create(&row)
			created++
		} else if err == nil {
			m.d.DB.Model(&row).Updates(map[string]any{"name": name, "type": r.Type, "content": r.Content, "ttl": r.TTL, "proxied": r.Proxied, "last_sync_at": now, "status": "synced"})
			updated++
		}
	}
	return created, updated, nil
}

// sync imports provider records into the local table (A/AAAA/CNAME/TXT).
func (m *module) sync(c *gin.Context) error {
	var dm model.Domain
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&dm).Error; err != nil {
		return err
	}
	created, updated, err := m.syncDomain(c.Request.Context(), &dm)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "domains.sync", ResourceType: "domains", ResourceID: dm.ID, Summary: fmt.Sprintf("%s：新增 %d，更新 %d", dm.Name, created, updated)})
	httpx.OK(c, gin.H{"created": created, "updated": updated})
	return nil
}

func (m *module) syncAutoDomains(ctx context.Context) {
	var doms []model.Domain
	m.d.DB.Where("auto_sync = ? AND provider_id IS NOT NULL AND provider_id <> ''", true).Find(&doms)
	for i := range doms {
		if ctx.Err() != nil {
			return
		}
		if _, _, err := m.syncDomain(ctx, &doms[i]); err != nil {
			slog.Warn("domain auto-sync failed", "domain", doms[i].Name, "err", err)
		}
	}
}

func (m *module) autoSyncLoop(ctx context.Context) {
	m.syncAutoDomains(ctx)
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.trigger:
			var dm model.Domain
			if err := m.d.DB.Where("id = ? AND auto_sync = ?", id, true).Take(&dm).Error; err == nil && model.Deref(dm.ProviderID) != "" {
				if _, _, err := m.syncDomain(ctx, &dm); err != nil {
					slog.Warn("domain initial auto-sync failed", "domain", dm.Name, "err", err)
				}
			}
		case <-t.C:
			m.syncAutoDomains(ctx)
		}
	}
}

// onServerStatus withdraws / restores health-linked records.
func (m *module) onServerStatus(ev events.Event) {
	data, ok := ev.Data.(map[string]any)
	if !ok {
		return
	}
	sid, _ := data["server_id"].(string)
	status, _ := data["status"].(string)
	if sid == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var recs []model.DNSRecord
		m.d.DB.Where("server_id = ? AND health_linked = ?", sid, true).Find(&recs)
		for i := range recs {
			r := &recs[i]
			p, z, err := m.providerFor(ctx, m.d.DB, r.DomainID)
			if err != nil || p == nil {
				continue
			}
			switch {
			case status == model.ServerOffline && r.Status != "withdrawn" && r.ProviderRecordID != "":
				// never withdraw the last record of a name: an empty answer is worse than a dead target
				var others int64
				m.d.DB.Model(&model.DNSRecord{}).Where("domain_id = ? AND name = ? AND type = ? AND id <> ? AND status = ?", r.DomainID, r.Name, r.Type, r.ID, "synced").Count(&others)
				if others == 0 {
					continue
				}
				if err := p.DeleteRecord(ctx, z, r.ProviderRecordID); err != nil {
					slog.Warn("withdraw DNS record failed", "record", r.ID, "err", err)
					continue
				}
				m.d.DB.Model(r).Updates(map[string]any{"status": "withdrawn", "provider_record_id": ""})
				m.d.Bus.Publish("alert.dns_withdrawn", map[string]any{"record_id": r.ID, "server_id": sid})
			case status == model.ServerOnline && r.Status == "withdrawn":
				out, err := p.CreateRecord(ctx, z, provider.Record{Name: fqdn(r.Name, z.Name), Type: r.Type, Content: r.Content, TTL: r.TTL, Proxied: r.Proxied})
				if err != nil {
					slog.Warn("restore DNS record failed", "record", r.ID, "err", err)
					continue
				}
				m.d.DB.Model(r).Updates(map[string]any{"status": "synced", "provider_record_id": out.ID, "last_sync_at": time.Now().UTC()})
			}
		}
	}()
}
