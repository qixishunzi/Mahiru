// Package external manages unmanaged nodes imported from share links or
// third-party subscriptions. Stable keys keep node ids (and every route,
// outbound or chain referencing them) intact across synchronisations.
package external

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
	"mahiru/pkg/safehttp"
	"mahiru/pkg/secret"
)

type module struct {
	d    *deps.Deps
	http *safehttp.Client
}

// Register mounts endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d, http: safehttp.New(safehttp.Options{MaxBodyBytes: 8 << 20, Timeout: 30 * time.Second, MaxRedirects: 3, UserAgent: "clash.meta"})}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.ExternalSubscription]{
		Name: "external-subscriptions", Perm: "external",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "url", Type: crud.TSecret, Required: true},
			{Name: "interval_min", Type: crud.TInt, Min: crud.I64(10), Max: crud.I64(10080), List: true},
			{Name: "user_agent", Type: crud.TString},
			{Name: "filter", Type: crud.TJSON},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "last_sync_at", Type: crud.TTime, List: true, ReadOnly: true},
			{Name: "last_status", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "last_error", Type: crud.TText, ReadOnly: true},
			{Name: "node_count", Type: crud.TInt, List: true, ReadOnly: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, s *model.ExternalSubscription) { s.Enabled, s.IntervalMin = true, 360 },
		Validate: func(c *crud.Ctx, s *model.ExternalSubscription, old *model.ExternalSubscription) error {
			u := s.URL.Plain()
			if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
				return httpx.InvalidField("url", "must be an http(s) URL")
			}
			if s.Filter.V.NameRegex != "" {
				if _, err := regexp.Compile(s.Filter.V.NameRegex); err != nil {
					return httpx.InvalidField("filter.name_regex", "invalid regex")
				}
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, s *model.ExternalSubscription) error {
			// nodes still referenced by outbounds / nodes are kept (marked missing), others removed
			var nodes []model.ExternalNode
			tx.Where("subscription_id = ?", s.ID).Find(&nodes)
			for _, n := range nodes {
				if referenced(tx, n.ID) {
					tx.Model(&n).Updates(map[string]any{"subscription_id": nil, "missing": true})
				} else {
					tx.Delete(&n)
				}
			}
			return nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.ExternalNode]{
		Name: "external-nodes", Perm: "external", NoCreate: true,
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "subscription_id", Type: crud.TRef, Ref: "external-subscriptions", List: true, Filter: true, ReadOnly: true},
			{Name: "protocol", Type: crud.TString, List: true, Filter: true, ReadOnly: true},
			{Name: "server", Type: crud.TString, List: true, Search: true, ReadOnly: true},
			{Name: "port", Type: crud.TInt, List: true, ReadOnly: true},
			{Name: "region", Type: crud.TString, List: true, Filter: true},
			{Name: "country_code", Type: crud.TString, Filter: true},
			{Name: "tags", Type: crud.TTags},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "missing", Type: crud.TBool, List: true, Filter: true, ReadOnly: true},
			{Name: "latency_ms", Type: crud.TInt, List: true, ReadOnly: true},
			{Name: "owner_user_id", Type: crud.TRef, Ref: "users", Filter: true, ReadOnly: true},
		},
		Present: func(c *crud.Ctx, n *model.ExternalNode) any {
			cp := *n
			spec := cp.Spec.V
			if spec.Password != "" {
				spec.Password = secret.Masked
			}
			if spec.UUID != "" {
				spec.UUID = secret.Masked
			}
			cp.Spec = secret.JSON[model.ProxySpec]{V: spec}
			return &cp
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var out []httpx.Reference
			var outs []model.Outbound
			db.Where("external_node_id = ?", id).Limit(20).Find(&outs)
			for _, o := range outs {
				out = append(out, httpx.Reference{Type: "outbounds", ID: o.ID, Name: o.Name})
			}
			var nodes []model.Node
			db.Where("external_node_id = ?", id).Limit(20).Find(&nodes)
			for _, n := range nodes {
				out = append(out, httpx.Reference{Type: "nodes", ID: n.ID, Name: n.Name})
			}
			return out, nil
		},
	})
	a := d.Admin
	a.POST("/external-subscriptions/:id/sync", auth.Perm("external:write"), httpx.Handler(m.syncHandler))
	a.POST("/external-nodes/import", auth.Perm("external:write"), httpx.Handler(m.importText))
	a.POST("/external-nodes/:id/as-outbound", auth.Perm("outbounds:write"), httpx.Handler(m.asOutbound))
	a.POST("/external-nodes/:id/as-node", auth.Perm("nodes:write"), httpx.Handler(m.asNode))
	a.POST("/outbounds/import", auth.Perm("outbounds:write"), httpx.Handler(m.importOutbounds))
	d.Background(m.loop)
}

func referenced(db *gorm.DB, id string) bool {
	var n int64
	db.Model(&model.Outbound{}).Where("external_node_id = ?", id).Count(&n)
	if n > 0 {
		return true
	}
	db.Model(&model.Node{}).Where("external_node_id = ?", id).Count(&n)
	if n > 0 {
		return true
	}
	db.Model(&model.ForwardChain{}).Where("graph LIKE ?", "%\""+id+"\"%").Count(&n)
	return n > 0
}

// upsert stores parsed nodes; returns created/updated/missing counts.
func upsert(db *gorm.DB, subID *string, owner *string, nodes []format.Node, filter model.GroupFilter) (int, int, int, error) {
	var re *regexp.Regexp
	if filter.NameRegex != "" {
		re, _ = regexp.Compile(filter.NameRegex)
	}
	seen := map[string]bool{}
	created, updated := 0, 0
	for _, n := range nodes {
		if re != nil && !re.MatchString(n.Name) {
			continue
		}
		if len(filter.Protocols) > 0 && !containsFold(filter.Protocols, n.Spec.Protocol) {
			continue
		}
		key := format.StableKey(n.Spec)
		if seen[key] {
			continue // de-duplicate within the source
		}
		seen[key] = true
		cc := n.CountryCode
		if cc == "" {
			cc = guessCountry(n.Name)
		}
		var row model.ExternalNode
		q := db.Where("stable_key = ?", key)
		if subID != nil {
			q = q.Where("subscription_id = ?", *subID)
		} else {
			q = q.Where("subscription_id IS NULL")
		}
		err := q.Take(&row).Error
		if model.IsNotFound(err) {
			row = model.ExternalNode{SubscriptionID: subID, StableKey: key, Name: n.Name, Protocol: n.Spec.Protocol, Server: n.Spec.Server,
				Port: n.Spec.Port, Region: n.Region, CountryCode: cc, Tags: model.J(n.Tags), Enabled: true, OwnerUserID: owner}
			row.Spec.V = n.Spec
			if err := db.Create(&row).Error; err != nil {
				return created, updated, 0, err
			}
			created++
			continue
		} else if err != nil {
			return created, updated, 0, err
		}
		upd := map[string]any{"name": n.Name, "spec": secret.JSON[model.ProxySpec]{V: n.Spec}, "missing": false, "protocol": n.Spec.Protocol,
			"server": n.Spec.Server, "port": n.Spec.Port}
		if row.CountryCode == "" {
			upd["country_code"] = cc
		}
		db.Model(&row).Updates(upd)
		updated++
	}
	missing := 0
	if subID != nil {
		var all []model.ExternalNode
		db.Where("subscription_id = ? AND missing = ?", *subID, false).Find(&all)
		for _, r := range all {
			if !seen[r.StableKey] {
				// gone upstream: keep (references stay valid) but mark and disable
				db.Model(&r).Updates(map[string]any{"missing": true, "enabled": false})
				missing++
			}
		}
	}
	return created, updated, missing, nil
}

func containsFold(l []string, s string) bool {
	for _, v := range l {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

var countryHints = map[string][]string{
	"HK": {"香港", "Hong Kong", "HK"}, "TW": {"台湾", "Taiwan", "TW"}, "JP": {"日本", "Japan", "JP", "Tokyo", "东京"},
	"SG": {"新加坡", "Singapore", "SG"}, "US": {"美国", "United States", "USA", "US", "Los Angeles"}, "KR": {"韩国", "Korea", "KR", "Seoul"},
	"GB": {"英国", "United Kingdom", "UK", "London"}, "DE": {"德国", "Germany", "DE", "Frankfurt"}, "FR": {"法国", "France"},
	"NL": {"荷兰", "Netherlands"}, "CA": {"加拿大", "Canada"}, "AU": {"澳大利亚", "Australia"}, "RU": {"俄罗斯", "Russia"}, "IN": {"印度", "India"},
}

// guessCountry infers a country code from a node name (regional indicator
// flags first, then names).
func guessCountry(name string) string {
	rs := []rune(name)
	for i := 0; i+1 < len(rs); i++ {
		if rs[i] >= 0x1F1E6 && rs[i] <= 0x1F1FF && rs[i+1] >= 0x1F1E6 && rs[i+1] <= 0x1F1FF {
			return string([]rune{rune('A' + rs[i] - 0x1F1E6), rune('A' + rs[i+1] - 0x1F1E6)})
		}
	}
	for cc, hints := range countryHints {
		for _, h := range hints {
			if len(h) <= 2 {
				if regexp.MustCompile(`(^|[^A-Za-z])` + h + `([^A-Za-z]|$)`).MatchString(name) {
					return cc
				}
			} else if strings.Contains(strings.ToLower(name), strings.ToLower(h)) {
				return cc
			}
		}
	}
	return ""
}

// Sync fetches and stores one external subscription.
func (m *module) Sync(ctx context.Context, s *model.ExternalSubscription) (int, int, int, error) {
	ua := s.UserAgent
	if ua == "" {
		ua = "clash.meta"
	}
	body, _, status, err := m.http.Get(ctx, s.URL.Plain(), map[string]string{"User-Agent": ua})
	now := time.Now().UTC()
	fail := func(e error) (int, int, int, error) {
		m.d.DB.Model(s).Updates(map[string]any{"last_sync_at": now, "last_status": "failed", "last_error": truncate(e.Error(), 500)})
		return 0, 0, 0, e
	}
	if err != nil {
		return fail(err)
	}
	if status != 200 {
		return fail(fmt.Errorf("HTTP %d", status))
	}
	nodes, errs := format.ParseSubscription(body)
	if len(nodes) == 0 {
		msg := "no nodes in subscription"
		if len(errs) > 0 {
			msg += ": " + errs[0].Error()
		}
		return fail(fmt.Errorf("%s", msg))
	}
	c, u, miss, err := upsert(m.d.DB, &s.ID, s.OwnerUserID, nodes, s.Filter.V)
	if err != nil {
		return fail(err)
	}
	var count int64
	m.d.DB.Model(&model.ExternalNode{}).Where("subscription_id = ? AND missing = ?", s.ID, false).Count(&count)
	m.d.DB.Model(s).Updates(map[string]any{"last_sync_at": now, "last_status": "ok", "last_error": "", "node_count": count})
	if c+u+miss > 0 {
		m.d.Desired.InvalidateAll()
		// subscriptions (an administrator's has every external node) render again
		m.d.Bus.Publish("resource.external-nodes", map[string]any{"subscription_id": s.ID})
	}
	return c, u, miss, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (m *module) syncHandler(c *gin.Context) error {
	var s model.ExternalSubscription
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&s).Error; err != nil {
		return err
	}
	cr, up, miss, err := m.Sync(c.Request.Context(), &s)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "external-subscriptions.sync", ResourceType: "external-subscriptions", ResourceID: s.ID,
		Summary: fmt.Sprintf("新增 %d，更新 %d，缺失 %d", cr, up, miss), Err: err})
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	httpx.OK(c, gin.H{"created": cr, "updated": up, "missing": miss})
	return nil
}

func (m *module) importText(c *gin.Context) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	nodes, errs := format.ParseSubscription([]byte(in.Text))
	if len(nodes) == 0 {
		msg := "no nodes recognised"
		if len(errs) > 0 {
			msg += ": " + errs[0].Error()
		}
		return httpx.BadRequest(msg)
	}
	cr, up, _, err := upsert(m.d.DB, nil, nil, nodes, model.GroupFilter{})
	if cr+up > 0 {
		m.d.Bus.Publish("resource.external-nodes", map[string]any{"imported": cr + up})
	}
	var emsg []string
	for _, e := range errs {
		emsg = append(emsg, e.Error())
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "external-nodes.import", ResourceType: "external-nodes", Summary: fmt.Sprintf("新增 %d，更新 %d", cr, up), Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, gin.H{"created": cr, "updated": up, "errors": emsg})
	return nil
}

// importOutbounds turns share links into proxy outbounds.
func (m *module) importOutbounds(c *gin.Context) error {
	var in struct {
		Text     string `json:"text"`
		ServerID string `json:"server_id"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	nodes, errs := format.ParseSubscription([]byte(in.Text))
	if len(nodes) == 0 {
		msg := "no nodes recognised"
		if len(errs) > 0 {
			msg += ": " + errs[0].Error()
		}
		return httpx.BadRequest(msg)
	}
	var created []model.Outbound
	for _, n := range nodes {
		o := model.Outbound{Name: n.Name, Tag: "o-" + strings.ToLower(format.StableKey(n.Spec)[:8]), Kind: model.OutboundProxy, Enabled: true}
		if n.Spec.Protocol == "wireguard" {
			o.Kind = model.OutboundWG
		}
		o.Proxy.V = n.Spec
		if in.ServerID != "" {
			o.ServerID = &in.ServerID
		}
		if err := m.d.DB.Create(&o).Error; err == nil {
			created = append(created, o)
		}
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "outbounds.import", ResourceType: "outbounds", Summary: fmt.Sprintf("%d 个出口", len(created))})
	httpx.OK(c, created)
	return nil
}

func (m *module) asOutbound(c *gin.Context) error {
	var en model.ExternalNode
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&en).Error; err != nil {
		return err
	}
	o := model.Outbound{Name: "ext · " + en.Name, Tag: "o-x" + strings.ToLower(en.ID[len(en.ID)-6:]), Kind: model.OutboundExternal, ExternalNodeID: &en.ID, Enabled: true}
	if err := m.d.DB.Create(&o).Error; err != nil {
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "outbounds.from_external", ResourceType: "outbounds", ResourceID: o.ID, Summary: o.Name})
	httpx.Created(c, o)
	return nil
}

// asNode offers an external node to users (unmetered: traffic never passes a managed server).
func (m *module) asNode(c *gin.Context) error {
	var en model.ExternalNode
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&en).Error; err != nil {
		return err
	}
	n := model.Node{Name: en.Name, Type: model.NodeExternal, ExternalNodeID: &en.ID, Region: en.Region, CountryCode: en.CountryCode, Enabled: true,
		Visible: true, BillingPoint: false, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1, Health: "unknown",
		Remark: "外部节点：流量和状态无法测量"}
	if err := m.d.DB.Create(&n).Error; err != nil {
		return err
	}
	// billing_point defaults to true in the schema: write the explicit false
	m.d.DB.Model(&n).Update("billing_point", false)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "nodes.from_external", ResourceType: "nodes", ResourceID: n.ID, Summary: n.Name})
	httpx.Created(c, n)
	return nil
}

func (m *module) loop(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var subs []model.ExternalSubscription
		m.d.DB.Where("enabled = ?", true).Find(&subs)
		now := time.Now().UTC()
		for i := range subs {
			s := &subs[i]
			iv := time.Duration(max(s.IntervalMin, 10)) * time.Minute
			if s.LastSyncAt != nil && now.Sub(*s.LastSyncAt) < iv {
				continue
			}
			if _, _, _, err := m.Sync(ctx, s); err != nil {
				slog.Warn("external subscription sync failed", "subscription", s.Name, "err", err)
			}
		}
	}
}
