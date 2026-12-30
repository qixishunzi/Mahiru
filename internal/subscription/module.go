// Package subscription delivers client subscriptions: token handling,
// user-agent detection, node selection by entitlement, template resolution,
// client-side chains, caching with invalidation and rate limiting. All format
// conversion is implemented in-process (internal/subscription/format).
package subscription

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"text/template/parse"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/access"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/clock"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/node"
	"mahiru/internal/nodespec"
	"mahiru/internal/protocol"
	"mahiru/internal/routing"
	"mahiru/internal/subscription/format"
	"mahiru/internal/subtemplate"
	"mahiru/internal/user"
	"mahiru/pkg/id"
	"mahiru/pkg/ratelimit"
	"mahiru/pkg/secret"
)

// Service generates subscriptions.
type Service struct {
	d       *deps.Deps
	limiter *ratelimit.Keyed
	gen     atomic.Int64 // bumped on any change that affects subscriptions
	mu      sync.Mutex
	cache   map[string]cached
}

type cached struct {
	out *format.Output
	gen int64
	at  time.Time
}

// Register mounts subscription endpoints and returns the service.
func Register(d *deps.Deps) *Service {
	s := &Service{d: d, limiter: ratelimit.NewKeyed(float64(max(d.Settings.Site().SubRatePerMin, 10)), 10), cache: map[string]cached{}}
	node.ShareURI = func(name string, spec model.ProxySpec) (string, error) {
		if spec.Protocol == "socks" {
			// A proxy address can be pasted into clients that reject URL fragments.
			// Subscription lists still use the node name.
			name = ""
		}
		return format.ToURI(format.Node{Name: name, Spec: spec})
	}
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Subscription]{
		Name: "subscriptions", Perm: "subscriptions",
		Fields: []crud.Field{
			{Name: "owner_kind", Type: crud.TEnum, Enum: []string{"user", "admin"}, Required: true, List: true, Filter: true, Immutable: true},
			{Name: "owner_id", Type: crud.TString, Required: true, List: true, Filter: true, Immutable: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "template_id", Type: crud.TRef, Ref: "subscription-templates"},
			{Name: "template_ids", Type: crud.TJSON, List: true},
			{Name: "entitlement_ids", Type: crud.TTags},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true, Default: true},
			{Name: "custom_domain", Type: crud.TString},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, sub *model.Subscription) { sub.Enabled = true },
		Validate: func(c *crud.Ctx, sub *model.Subscription, old *model.Subscription) error {
			var n int64
			if sub.OwnerKind == "user" {
				c.DB.Model(&model.User{}).Where("id = ?", sub.OwnerID).Count(&n)
			} else {
				c.DB.Model(&model.Admin{}).Where("id = ?", sub.OwnerID).Count(&n)
			}
			if n == 0 {
				return httpx.InvalidField("owner_id", "owner not found")
			}
			if sub.CustomDomain != "" && !regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d+)?$`).MatchString(sub.CustomDomain) {
				return httpx.InvalidField("custom_domain", "host[:port] only")
			}
			owner := ""
			if sub.OwnerKind == "user" {
				owner = sub.OwnerID // the user's own templates may serve it
			}
			choice := cleanChoice(sub.TemplateIDs.V)
			if err := subtemplate.ValidChoice(c.DB, choice, owner, true); err != nil {
				return err
			}
			sub.TemplateIDs = model.J(choice)
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, sub *model.Subscription, old *model.Subscription) error {
			if old == nil {
				_, err := issueToken(tx, sub.ID)
				return err
			}
			return nil
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, sub *model.Subscription) error {
			if err := tx.Where("subscription_id = ?", sub.ID).Delete(&model.SubscriptionTemplate{}).Error; err != nil {
				return err // its own config
			}
			return tx.Where("subscription_id = ?", sub.ID).Delete(&model.SubscriptionToken{}).Error
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.SubscriptionTemplate]{
		Name: "subscription-templates", Perm: "sub_templates",
		// a subscription's own config is edited from the subscription
		Scope: func(_ *crud.Ctx, q *gorm.DB) *gorm.DB { return q.Where("subscription_id IS NULL") },
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: []string{model.TemplateRules, model.TemplateFile}, List: true, Filter: true},
			{Name: "format", Type: crud.TEnum, Enum: append([]string{""}, format.FileFormats...), List: true, Filter: true},
			{Name: "user_visible", Type: crud.TBool, List: true, Filter: true},
			{Name: "builtin", Type: crud.TString, ReadOnly: true, List: true},
			{Name: "source_url", Type: crud.TString},
			{Name: "owner_user_id", Type: crud.TString, ReadOnly: true, List: true, Filter: true},
			{Name: "client", Type: crud.TEnum, Enum: clientIDs(), List: true, Filter: true},
			{Name: "scope", Type: crud.TEnum, Enum: []string{"global", "client", "plan", "user"}, List: true, Filter: true},
			{Name: "scope_id", Type: crud.TString, List: true},
			{Name: "parent_id", Type: crud.TRef, Ref: "subscription-templates"},
			{Name: "groups", Type: crud.TJSON},
			{Name: "rules", Type: crud.TTags},
			{Name: "rule_sets", Type: crud.TRefs, Ref: "rule-sets"},
			{Name: "dns", Type: crud.TJSON},
			{Name: "override", Type: crud.TCode},
			{Name: "content", Type: crud.TCode},
			{Name: "version", Type: crud.TInt, ReadOnly: true, List: true},
			{Name: "is_default", Type: crud.TBool, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, t *model.SubscriptionTemplate) {
			t.Client, t.Scope, t.Kind = "any", "global", model.TemplateRules
		},
		Validate: func(c *crud.Ctx, t *model.SubscriptionTemplate, old *model.SubscriptionTemplate) error {
			if old != nil {
				t.OwnerUserID, t.Builtin = old.OwnerUserID, old.Builtin
			} else {
				t.OwnerUserID = nil
			}
			if t.Kind == "" {
				t.Kind = model.TemplateRules
			}
			if t.Kind == model.TemplateFile {
				return validFileTemplate(t, old)
			}
			t.Format = ""
			if t.Content != "" {
				if _, err := newTemplate(t.Content); err != nil {
					return httpx.InvalidField("content", err.Error())
				}
			}
			for _, r := range t.Rules.V {
				if strings.Count(r, ",") < 1 {
					return httpx.InvalidField("rules", "rule lines look like TYPE,VALUE,TARGET or MATCH,TARGET: "+r)
				}
			}
			if pid := model.Deref(t.ParentID); pid != "" && pid == t.ID {
				return httpx.InvalidField("parent_id", "a template cannot inherit from itself")
			}
			if old != nil {
				t.Version = old.Version + 1
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, t *model.SubscriptionTemplate, old *model.SubscriptionTemplate) error {
			if t.IsDefault {
				if err := oneDefault(tx, t); err != nil {
					return err
				}
			}
			raw, _ := json.Marshal(t)
			var data map[string]any
			json.Unmarshal(raw, &data)
			return tx.Create(&model.ResourceVersion{ResourceType: "subscription-templates", ResourceID: t.ID, Version: t.Version, Data: model.J(data)}).Error
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) { return templateRefs(db, id) },
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, t *model.SubscriptionTemplate) error {
			return forgetTemplate(tx, t.ID)
		},
	})
	a := d.Admin
	a.GET("/subscriptions/:id/tokens", auth.Perm("subscriptions:read"), httpx.Handler(s.tokens))
	a.POST("/subscriptions/:id/tokens", auth.Perm("subscriptions:write"), httpx.Handler(s.rotate))
	a.GET("/my-subscriptions", auth.Perm("subscriptions:read"), httpx.Handler(s.mine))
	gc, pc, dc, gg, pg := s.ConfigHandlers(s.subByID)
	a.GET("/subscriptions/:id/config", auth.Perm("subscriptions:read"), gc)
	a.PUT("/subscriptions/:id/config", auth.Perm("subscriptions:write"), pc)
	a.DELETE("/subscriptions/:id/config", auth.Perm("subscriptions:write"), dc)
	a.GET("/subscriptions/:id/groups", auth.Perm("subscriptions:read"), gg)
	a.PUT("/subscriptions/:id/groups", auth.Perm("subscriptions:write"), pg)
	a.GET("/subscriptions/:id/preview", auth.Perm("subscriptions:read"), httpx.Handler(s.preview))
	a.POST("/subscription-templates/:id/render", auth.Perm("sub_templates:read"), httpx.Handler(s.renderTest))
	a.POST("/subscription-templates/preview", auth.Perm("sub_templates:read"), httpx.Handler(s.previewFile))
	a.POST("/subscription-templates/fetch", auth.Perm("sub_templates:write"), httpx.Handler(s.fetchTemplate))
	a.GET("/subscription-templates/formats", func(c *gin.Context) { httpx.OK(c, FileFormatInfo()) })
	a.GET("/capabilities/clients", func(c *gin.Context) { httpx.OK(c, format.Clients) })
	prefix := d.Cfg.Subscription.PathPrefix
	d.Root.GET(prefix+"/:token", s.serve)
	d.Root.GET("/s/:code", s.serveShort)
	// deploy.chain: a deployed chain creates or moves its relay nodes
	for _, t := range []string{"access.changed", "resource.", "subscription.", "settings.", "deploy.chain"} {
		d.Bus.Handle(t, func(events.Event) { s.gen.Add(1) })
	}
	d.Bus.Handle("subscription.reset", func(ev events.Event) {
		m, _ := ev.Data.(map[string]any)
		uid, _ := m["user_id"].(string)
		if uid != "" {
			if err := s.ResetUser(uid); err != nil {
				slog.Error("reset subscription failed", "user", uid, "err", err)
			}
		}
	})
	// every user gets the default subscription right away, so an
	// administrator can hand out the link before the user ever logs in
	d.Bus.Handle(EventUserCreated, func(ev events.Event) {
		m, _ := ev.Data.(map[string]any)
		if uid, _ := m["user_id"].(string); uid != "" {
			if _, err := s.EnsureUserSubscription(uid); err != nil {
				slog.Error("default subscription", "user", uid, "err", err)
			}
		}
	})
	go s.backfillUserSubscriptions()
	s.seedDefaultTemplate()
	s.syncDefaultTemplateRules()
	s.seedBuiltinTemplates()
	return s
}

// EventUserCreated mirrors user.EventUserCreated (subscription cannot import user).
const EventUserCreated = "user.created"

// backfillUserSubscriptions creates the default subscription of users that
// have none (users created before subscriptions were made eagerly).
func (s *Service) backfillUserSubscriptions() {
	var ids []string
	err := s.d.DB.Model(&model.User{}).Where("id NOT IN (?)",
		s.d.DB.Model(&model.Subscription{}).Select("owner_id").Where("owner_kind = ?", "user")).Pluck("id", &ids).Error
	if err != nil {
		slog.Error("subscription backfill", "err", err)
		return
	}
	for _, id := range ids {
		if _, err := s.EnsureUserSubscription(id); err != nil {
			slog.Error("subscription backfill", "user", id, "err", err)
		}
	}
}

func clientIDs() []string {
	out := []string{"any"}
	for _, c := range format.Clients {
		out = append(out, c.ID)
	}
	return out
}

func (s *Service) seedDefaultTemplate() {
	var n int64
	s.d.DB.Model(&model.SubscriptionTemplate{}).Count(&n)
	if n > 0 {
		return
	}
	t := model.SubscriptionTemplate{Name: "默认分流模板", Client: "any", Scope: "global", IsDefault: true, Version: 1,
		Groups: model.J(builtinGroups()), Rules: model.J(builtinRules()), DNS: model.J(builtinDNS()),
		Remark: "国内直连 / 海外代理 / AI / 流媒体 / 游戏 / 即时通信 / 社交 / Microsoft / Apple / Google / 广告拦截 / 局域网 / 兜底"}
	if err := s.d.DB.Create(&t).Error; err != nil {
		slog.Error("seed default template failed", "err", err)
	}
}

// ---------------------------------------------------------------------------
// Tokens
// ---------------------------------------------------------------------------

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func issueToken(tx *gorm.DB, subID string) (*model.SubscriptionToken, error) {
	now := time.Now().UTC()
	tx.Model(&model.SubscriptionToken{}).Where("subscription_id = ? AND revoked_at IS NULL", subID).Update("revoked_at", now)
	plain := id.Token(24)
	code := id.Token(10)[:16]
	t := &model.SubscriptionToken{SubscriptionID: subID, TokenHash: hashToken(plain), Token: secret.String(plain), ShortCode: &code}
	return t, tx.Create(t).Error
}

// EnsureUserSubscription returns the user's default subscription (created on demand).
func (s *Service) EnsureUserSubscription(userID string) (*model.Subscription, error) {
	var sub model.Subscription
	err := s.d.DB.Where("owner_kind = ? AND owner_id = ?", "user", userID).Order("created_at").Take(&sub).Error
	if err == nil {
		return &sub, nil
	}
	if !model.IsNotFound(err) {
		return nil, err
	}
	sub = model.Subscription{OwnerKind: "user", OwnerID: userID, Name: "default", Enabled: true}
	err = s.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&sub).Error; err != nil {
			return err
		}
		_, err := issueToken(tx, sub.ID)
		return err
	})
	return &sub, err
}

// ActiveToken returns the active token of a subscription.
func (s *Service) ActiveToken(subID string) (*model.SubscriptionToken, error) {
	var t model.SubscriptionToken
	err := s.d.DB.Where("subscription_id = ? AND revoked_at IS NULL", subID).Order("created_at desc").Take(&t).Error
	if model.IsNotFound(err) {
		return issueToken(s.d.DB, subID)
	}
	return &t, err
}

// URLs returns the subscription URLs of a token.
func (s *Service) URLs(sub *model.Subscription, t *model.SubscriptionToken) map[string]string {
	base := strings.TrimSuffix(s.baseURL(sub), "/")
	u := base + s.d.Cfg.Subscription.PathPrefix + "/" + t.Token.Plain()
	out := map[string]string{"auto": u}
	for _, c := range format.Clients {
		out[c.ID] = u + "?format=" + url.QueryEscape(c.ID)
	}
	if t.ShortCode != nil {
		out["short"] = base + "/s/" + *t.ShortCode
	}
	return out
}

func (s *Service) baseURL(sub *model.Subscription) string {
	site := s.d.Settings.Site()
	if sub != nil && sub.CustomDomain != "" {
		return "https://" + sub.CustomDomain
	}
	if site.SubscriptionURL != "" {
		return site.SubscriptionURL
	}
	return site.PublicURL
}

// ResetUser rotates every subscription token of a user.
func (s *Service) ResetUser(userID string) error {
	var subs []model.Subscription
	s.d.DB.Where("owner_kind = ? AND owner_id = ?", "user", userID).Find(&subs)
	for _, sub := range subs {
		if _, err := issueToken(s.d.DB, sub.ID); err != nil {
			return err
		}
	}
	s.gen.Add(1)
	return nil
}

// canSeeCredentials: a subscription's links and rendered profile carry proxy
// credentials; an administrator's own are theirs, anyone else's need
// users:credentials.
func canSeeCredentials(c *gin.Context, sub *model.Subscription) error {
	p := auth.FromGin(c)
	if sub.OwnerKind == "admin" && p != nil && sub.OwnerID == p.ID {
		return nil
	}
	if !p.Has("users:credentials") {
		return httpx.Forbidden("users:credentials is required to see subscription links and profiles")
	}
	return nil
}

func (s *Service) tokens(c *gin.Context) error {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ?", c.Param("id")).Take(&sub).Error; err != nil {
		return err
	}
	if err := canSeeCredentials(c, &sub); err != nil {
		return err
	}
	var rows []model.SubscriptionToken
	s.d.DB.Where("subscription_id = ?", sub.ID).Order("created_at desc").Limit(20).Find(&rows)
	type row struct {
		model.SubscriptionToken
		URLs map[string]string `json:"urls,omitempty"`
	}
	out := make([]row, len(rows))
	for i, t := range rows {
		out[i] = row{SubscriptionToken: t}
		if t.RevokedAt == nil {
			out[i].URLs = s.URLs(&sub, &rows[i])
		}
	}
	httpx.OK(c, out)
	return nil
}

func (s *Service) rotate(c *gin.Context) error {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ?", c.Param("id")).Take(&sub).Error; err != nil {
		return err
	}
	t, err := issueToken(s.d.DB, sub.ID)
	audit.Record(c.Request.Context(), s.d.DB, audit.Entry{Action: "subscriptions.rotate", ResourceType: "subscriptions", ResourceID: sub.ID, Err: err})
	if err != nil {
		return err
	}
	s.gen.Add(1)
	u := s.URLs(&sub, t)
	httpx.Created(c, gin.H{"token": t.Token.Plain(), "url": u["auto"], "short_url": u["short"], "urls": u})
	return nil
}

// mine lists the signed-in administrator's own subscriptions with their
// links (the 订阅 page); users' subscriptions are managed per user.
func (s *Service) mine(c *gin.Context) error {
	me := auth.FromGin(c).ID
	var subs []model.Subscription
	s.d.DB.Where("owner_kind = ? AND owner_id = ?", "admin", me).Order("created_at").Find(&subs)
	out := make([]gin.H, 0, len(subs))
	for i := range subs {
		t, err := s.ActiveToken(subs[i].ID)
		if err != nil {
			return err
		}
		u := s.URLs(&subs[i], t)
		choice := subs[i].TemplateIDs.V
		if choice == nil {
			choice = map[string]string{}
		}
		out = append(out, gin.H{"id": subs[i].ID, "name": subs[i].Name, "profile_name": s.ProfileName(&subs[i]), "own_config": s.HasOwnConfig(subs[i].ID), "url": u["auto"], "urls": u, "short_url": u["short"],
			"clients": format.Clients, "template_ids": choice, "enabled": subs[i].Enabled, "created_at": subs[i].CreatedAt})
	}
	httpx.OK(c, out)
	return nil
}

// ---------------------------------------------------------------------------
// Serving
// ---------------------------------------------------------------------------

func (s *Service) serveShort(c *gin.Context) {
	if !shortLimiter.Allow(c.ClientIP()) {
		c.Status(http.StatusTooManyRequests)
		return
	}
	var t model.SubscriptionToken
	if err := s.d.DB.Where("short_code = ? AND revoked_at IS NULL", c.Param("code")).Take(&t).Error; err != nil {
		c.Status(404)
		return
	}
	s.serveToken(c, &t)
}

func (s *Service) serve(c *gin.Context) {
	tok := c.Param("token")
	var t model.SubscriptionToken
	if len(tok) < 16 || s.d.DB.Where("token_hash = ?", hashToken(tok)).Take(&t).Error != nil {
		c.Status(404)
		return
	}
	s.serveToken(c, &t)
}

func (s *Service) serveToken(c *gin.Context, t *model.SubscriptionToken) {
	now := time.Now().UTC()
	if t.RevokedAt != nil || (t.ExpiresAt != nil && now.After(*t.ExpiresAt)) {
		c.String(410, "subscription token revoked")
		return
	}
	if !s.limiter.Allow("sub:"+t.ID) || !s.limiter.Allow("ip:"+c.ClientIP()) {
		c.String(429, "too many requests")
		return
	}
	var sub model.Subscription
	if err := s.d.DB.Where("id = ?", t.SubscriptionID).Take(&sub).Error; err != nil || !sub.Enabled {
		c.Status(404)
		return
	}
	client := c.Query("format")
	if client == "" {
		client = format.Detect(c.GetHeader("User-Agent"))
	}
	if _, ok := format.LookupClient(client); !ok {
		c.String(400, "unknown format")
		return
	}
	if t.LastAccessAt == nil || now.Sub(*t.LastAccessAt) > time.Minute {
		s.d.DB.Model(t).Updates(map[string]any{"last_access_at": now, "access_count": gorm.Expr("access_count + 1"),
			"last_ua": trunc(c.GetHeader("User-Agent"), 255), "last_ip": c.ClientIP()})
		// Telegram 订阅获取通知 (at most once a minute per link, like the record above)
		s.d.Bus.Publish("subscription.fetch", map[string]any{"subscription_id": sub.ID, "owner_kind": sub.OwnerKind, "owner_id": sub.OwnerID,
			"name": sub.Name, "client": client, "ip": c.ClientIP()})
	}
	out, err := s.Render(&sub, client, t)
	if err != nil {
		slog.Warn("subscription render failed", "subscription", sub.ID, "client", client, "err", err)
		c.String(503, "subscription temporarily unavailable")
		return
	}
	for k, v := range out.Headers {
		c.Header(k, v)
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, out.ContentType, out.Body)
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ProfileName is what a client calls the imported profile: the owner's
// username and the subscription's name ("alice-家里"), the site name for
// plan subscriptions.
func (s *Service) ProfileName(sub *model.Subscription) string {
	var owner string
	switch sub.OwnerKind {
	case "user":
		var u model.User
		if s.d.DB.Select("username").Where("id = ?", sub.OwnerID).Take(&u).Error == nil {
			owner = u.Username
		}
	case "admin":
		var a model.Admin
		if s.d.DB.Select("username").Where("id = ?", sub.OwnerID).Take(&a).Error == nil {
			owner = a.Username
		}
	}
	name := strings.TrimSpace(sub.Name)
	switch {
	case owner != "" && name != "":
		return owner + "-" + name
	case owner != "":
		return owner
	case name != "":
		return name
	}
	return s.d.Settings.Site().Name
}

// Render builds the document of sub for client (cached when t != nil).
// Tokenless renders (t == nil, such as admin previews) always render fresh
// and never read or write s.cache so they cannot poison cached documents
// (e.g. Surge #!MANAGED-CONFIG headers) or flush other users' cached entries.
func (s *Service) Render(sub *model.Subscription, client string, t *model.SubscriptionToken) (*format.Output, error) {
	var key string
	gen := s.gen.Load()
	ttl := s.d.Cfg.Subscription.CacheTTL
	if t != nil {
		key = sub.ID + "|" + client + "|" + t.ID
		s.mu.Lock()
		if c, ok := s.cache[key]; ok && c.gen == gen && time.Since(c.at) < ttl {
			s.mu.Unlock()
			return c.out, nil
		}
		s.mu.Unlock()
	}
	nodes, info, tplPlan, err := s.collect(sub)
	if err != nil {
		return nil, err
	}
	opt, tpl, err := s.options(sub, client, tplPlan, nodes)
	if err != nil {
		return nil, err
	}
	opt.Userinfo = info
	opt.ProfileName = s.ProfileName(sub)
	opt.UpdateIntervalHours = 12
	if t != nil {
		opt.ManagedURL = s.URLs(sub, t)["auto"]
	}
	out, err := s.generate(client, nodes, opt, tpl)
	if err != nil {
		return nil, err
	}
	if t != nil {
		s.mu.Lock()
		if len(s.cache) > 5000 {
			s.cache = map[string]cached{}
		}
		s.cache[key] = cached{out: out, gen: gen, at: time.Now()}
		s.mu.Unlock()
	}
	return out, nil
}

// monthUsage is the traffic a user's account moved since the start of this
// month (the panel's calendar), as measured (raw, before ratios): what an account without a
// plan reports in Subscription-Userinfo.
func monthUsage(db *gorm.DB, uid string, now time.Time) (up, down int64) {
	from := clock.MonthStart(now)
	var r struct{ Up, Down int64 }
	db.Model(&model.TrafficLedger{}).Select("COALESCE(SUM(raw_up),0) AS up, COALESCE(SUM(raw_down),0) AS down").
		Where("user_id = ? AND kind = ? AND at >= ?", uid, model.LedgerUsage, from).Scan(&r)
	return r.Up, r.Down
}

// collect gathers the nodes a subscription may contain.
func (s *Service) collect(sub *model.Subscription) ([]format.Node, *format.Userinfo, planTemplates, error) {
	db := s.d.DB
	now := time.Now().UTC()
	snap, err := access.Load(db, now)
	if err != nil {
		return nil, nil, planTemplates{}, err
	}
	var selected []*model.Node
	info := &format.Userinfo{}
	var tplPlan planTemplates
	var cred func(n *model.Node) (nodespec.Cred, error)
	switch sub.OwnerKind {
	case "user":
		u := snap.Users[sub.OwnerID]
		if u == nil {
			return nil, info, planTemplates{}, nil // disabled / banned user: empty subscription
		}
		grants := snap.UserNodes(u.ID)
		allowed := map[string]bool{}
		for _, e := range sub.EntitlementIDs.V {
			allowed[e] = true
		}
		var latest *time.Time
		permanent, unlimited := false, false
		seenEnt := map[string]bool{}
		for nid, g := range grants {
			keep := len(allowed) == 0
			for _, e := range g.Entitlements {
				if allowed[e.ID] {
					keep = true
				}
				if !seenEnt[e.ID] && (len(allowed) == 0 || allowed[e.ID]) {
					seenEnt[e.ID] = true
					info.Upload += e.UsedUp
					info.Download += e.UsedDown
					if e.Unlimited {
						unlimited = true
					} else {
						info.Total += e.TrafficLimit
					}
					if e.ExpiresAt == nil {
						permanent = true
					} else if latest == nil || e.ExpiresAt.After(*latest) {
						latest = e.ExpiresAt
					}
					if tplPlan.ID == "" && e.Snapshot.V.TemplateID != "" {
						tplPlan.ID = e.Snapshot.V.TemplateID
					}
				}
			}
			if keep {
				selected = append(selected, snap.Nodes[nid])
			}
		}
		if len(seenEnt) == 0 && u.AdminID != nil {
			// an administrator's account: no plan, so its real usage this month, unlimited, never expiring
			info.Upload, info.Download = monthUsage(db, u.ID, now)
			permanent, unlimited = true, true
		}
		if unlimited {
			info.Total = format.UnlimitedTotal
		}
		switch {
		case permanent:
			never := format.NeverExpires
			info.Expire = &never
		case latest != nil:
			info.Expire = latest
		}
		cred = func(n *model.Node) (nodespec.Cred, error) {
			uc, err := node.EnsureCredential(db, u.ID, n.ID)
			if err != nil {
				return nodespec.Cred{}, err
			}
			return nodespec.Cred{Identity: uc.Identity, UUID: uc.UUID.Plain(), Secret: uc.Secret.Plain()}, nil
		}
	case "admin":
		// the administrator's own user account (an administrator is also a user)
		au, created, err := user.EnsureAdminUser(db, sub.OwnerID)
		if err != nil {
			return nil, info, planTemplates{}, err
		}
		if created && s.d.Desired != nil {
			s.d.Desired.InvalidateAll() // the servers learn the new account
		}
		info.Upload, info.Download = monthUsage(db, au.ID, now)
		info.Total = format.UnlimitedTotal
		never := format.NeverExpires
		info.Expire = &never
		// every node, external ones included (an administrator's link has them all)
		for _, n := range snap.Nodes {
			if n.Enabled && n.OwnerUserID == nil {
				selected = append(selected, n)
			}
		}
		cred = func(n *model.Node) (nodespec.Cred, error) {
			uc, err := node.EnsureCredential(db, au.ID, n.ID)
			if err != nil {
				return nodespec.Cred{}, err
			}
			return nodespec.Cred{Identity: uc.Identity, UUID: uc.UUID.Plain(), Secret: uc.Secret.Plain()}, nil
		}
	default:
		return nil, info, planTemplates{}, fmt.Errorf("unsupported owner kind %q", sub.OwnerKind)
	}
	sort.Slice(selected, func(i, j int) bool {
		if selected[i].Sort != selected[j].Sort {
			return selected[i].Sort < selected[j].Sort
		}
		return selected[i].Name < selected[j].Name
	})
	servers := map[string]*model.Server{}
	inbounds := map[string]*model.Inbound{}
	loadServer := func(id string) *model.Server {
		if s, ok := servers[id]; ok {
			return s
		}
		var sv model.Server
		if db.Where("id = ?", id).Take(&sv).Error != nil {
			servers[id] = nil
			return nil
		}
		servers[id] = &sv
		return &sv
	}
	loadInbound := func(id string) *model.Inbound {
		if ib, ok := inbounds[id]; ok {
			return ib
		}
		var ib model.Inbound
		if db.Where("id = ?", id).Take(&ib).Error != nil {
			inbounds[id] = nil
			return nil
		}
		inbounds[id] = &ib
		return &ib
	}
	var out []format.Node
	names := map[string]string{}     // node id -> rendered direct name
	chainHops := map[string]string{} // "prevName|nodeID" -> rendered chained hop name
	usedNames := map[string]bool{}   // tracks emitted names to keep multi-hop relay names unique
	build := func(n *model.Node) (*format.Node, error) {
		en := n.Enabled
		if n.Type == model.NodeExternal {
			var ext model.ExternalNode
			if err := db.Where("id = ?", model.Deref(n.ExternalNodeID)).Take(&ext).Error; err != nil || !ext.Enabled {
				return nil, fmt.Errorf("external node unavailable")
			}
			cc := firstNon(n.CountryCode, ext.CountryCode)
			return &format.Node{ID: n.ID, Name: withFlag(n.Name, cc), Spec: ext.Spec.V, Region: n.Region, CountryCode: cc,
				Tags: n.Tags.V, ServerID: model.Deref(n.ServerID), Type: n.Type, Enabled: &en, Health: n.Health}, nil
		}
		ibID := snap.ResolveInbound(n)
		ib := loadInbound(ibID)
		if ib == nil || !ib.Enabled {
			return nil, fmt.Errorf("inbound unavailable")
		}
		srvID := firstNon(model.Deref(n.ServerID), ib.ServerID)
		srv := loadServer(srvID)
		c, err := cred(n)
		if err != nil {
			return nil, err
		}
		spec, err := nodespec.Build(nodespec.Input{Node: n, Inbound: ib, Server: srv, Cred: c})
		if err != nil {
			return nil, err
		}
		cc := n.CountryCode
		if cc == "" && srv != nil {
			cc = srv.CountryCode
		}
		return &format.Node{ID: n.ID, Name: withFlag(n.Name, cc), Spec: spec, Region: n.Region, CountryCode: cc,
			Tags: n.Tags.V, ServerID: srvID, Type: n.Type, Enabled: &en, Health: n.Health}, nil
	}
	// an administrator's link has hidden nodes too (their account may use them)
	hidden := func(n *model.Node) bool { return !n.Visible && sub.OwnerKind != "admin" }
	for _, n := range selected {
		if hidden(n) || n.Maintenance || !n.Enabled {
			continue
		}
		if n.Type == model.NodeClientChain {
			continue // handled below
		}
		fn, err := build(n)
		if err != nil {
			continue
		}
		names[n.ID] = fn.Name
		usedNames[fn.Name] = true
		out = append(out, *fn)
	}
	// client side chains: the landing node is dialed through ALL front proxies in order
	for _, n := range selected {
		if n.Type != model.NodeClientChain || hidden(n) || n.Maintenance || !n.Enabled {
			continue
		}
		if len(n.ClientChain.V) == 0 {
			continue
		}
		target := snap.Nodes[model.Deref(n.TargetNodeID)]
		if target == nil || target.Maintenance || !target.Enabled {
			continue
		}
		landing := *target
		landing.Name = n.Name
		if n.Region != "" {
			landing.Region = n.Region
		}
		if n.CountryCode != "" {
			landing.CountryCode = n.CountryCode
		}
		fn, err := build(&landing)
		if err != nil {
			continue
		}
		var staged []format.Node
		stagedDirect := map[string]string{}
		stagedHops := map[string]string{}
		stagedUsed := map[string]bool{}
		prevName := ""
		chainOK := true
		for i, fid := range n.ClientChain.V {
			fnode := snap.Nodes[fid]
			if fnode == nil || fnode.Maintenance || !fnode.Enabled {
				chainOK = false
				break
			}
			if i == 0 {
				if name, ok := names[fid]; ok {
					prevName = name
					continue
				}
				if name, ok := stagedDirect[fid]; ok {
					prevName = name
					continue
				}
				f, err := build(fnode)
				if err != nil {
					chainOK = false
					break
				}
				baseName := "↪ " + f.Name
				hopName := baseName
				for seq := 2; usedNames[hopName] || stagedUsed[hopName]; seq++ {
					hopName = fmt.Sprintf("%s #%d", baseName, seq)
				}
				f.Name = hopName
				staged = append(staged, *f)
				stagedDirect[fid] = hopName
				stagedUsed[hopName] = true
				prevName = hopName
				continue
			}
			hopKey := prevName + "|" + fid
			if name, ok := chainHops[hopKey]; ok {
				prevName = name
				continue
			}
			if name, ok := stagedHops[hopKey]; ok {
				prevName = name
				continue
			}
			f, err := build(fnode)
			if err != nil {
				chainOK = false
				break
			}
			baseName := "↪ " + f.Name
			hopName := baseName
			for seq := 2; usedNames[hopName] || stagedUsed[hopName]; seq++ {
				hopName = fmt.Sprintf("%s #%d", baseName, seq)
			}
			f.Name = hopName
			f.Dialer = prevName
			staged = append(staged, *f)
			stagedHops[hopKey] = hopName
			stagedUsed[hopName] = true
			prevName = hopName
		}
		if !chainOK || prevName == "" {
			continue
		}
		for k, v := range stagedDirect {
			names[k] = v
		}
		for k, v := range stagedHops {
			chainHops[k] = v
		}
		for k := range stagedUsed {
			usedNames[k] = true
		}
		out = append(out, staged...)
		fn.Dialer = prevName
		fn.ID = n.ID
		fn.Type = n.Type
		if len(n.Tags.V) > 0 {
			fn.Tags = n.Tags.V
		}
		en := n.Enabled
		fn.Enabled = &en
		if n.Health != "" {
			fn.Health = n.Health
		}
		usedNames[fn.Name] = true
		out = append(out, *fn)
	}
	if sub.OwnerKind == "admin" {
		out = append(out, adminExternals(db, selected)...)
	}
	return out, info, tplPlan, nil
}

// adminExternals are the external nodes (imported links and external
// subscriptions, not users' own) that no node wraps yet: an administrator's
// subscription has every node, these included.
func adminExternals(db *gorm.DB, selected []*model.Node) []format.Node {
	wrapped := map[string]bool{}
	for _, n := range selected {
		if id := model.Deref(n.ExternalNodeID); id != "" {
			wrapped[id] = true
		}
	}
	var ens []model.ExternalNode
	db.Where("enabled = ? AND missing = ? AND owner_user_id IS NULL", true, false).Order("name").Find(&ens)
	var out []format.Node
	for i := range ens {
		en := &ens[i]
		if wrapped[en.ID] {
			continue
		}
		enabled := en.Enabled
		out = append(out, format.Node{ID: en.ID, Name: withFlag(en.Name, en.CountryCode), Spec: en.Spec.V,
			Region: en.Region, CountryCode: en.CountryCode, Tags: en.Tags.V, Type: model.NodeExternal, Enabled: &enabled})
	}
	return out
}

func firstNon(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// EnsureProbe returns the probe credential of a node (admin subscriptions and
// real proxy tests; isolated from user credentials).
//
// created is true when the credential did not exist yet: the server where the
// node terminates only accepts it after its desired state is rebuilt, which
// the caller must trigger.
func EnsureProbe(db *gorm.DB, nodeID string) (lc *model.LinkCredential, created bool, err error) {
	var c model.LinkCredential
	err = db.Where("owner_kind = ? AND owner_id = ?", "probe", nodeID).Take(&c).Error
	if err == nil {
		return &c, false, nil
	}
	c = model.LinkCredential{OwnerKind: "probe", OwnerID: nodeID, Identity: "pending", UUID: secret.String(protocol.NewUUID()), Secret: secret.String(protocol.NewSecret())}
	if err := db.Create(&c).Error; err != nil {
		return nil, false, err
	}
	c.Identity = access.LinkIdentity(c.ID)
	return &c, true, db.Model(&c).Update("identity", c.Identity).Error
}

// resolveTemplate picks the most specific template that fits the client:
// the subscription's choice for the client's format > the subscription's
// template > the user's > the plan's > the client's > the default config
// file template of the format > the default template.
func (s *Service) resolveTemplate(sub *model.Subscription, client string, planTpl planTemplates) *model.SubscriptionTemplate {
	db := s.d.DB
	ff := format.FileFormatOf(client)
	if ff == format.FileClash {
		if t := s.ownConfig(sub); t != nil {
			return t // 编辑配置: the subscription's own config comes first
		}
	}
	fits := func(t *model.SubscriptionTemplate) bool {
		if t.OwnerUserID != nil && (sub.OwnerKind != "user" || *t.OwnerUserID != sub.OwnerID) {
			return false // someone else's own template
		}
		if t.Kind == model.TemplateFile {
			return ff != "" && t.Format == ff
		}
		return t.Client == "" || t.Client == "any" || t.Client == client
	}
	try := func(q *gorm.DB) *model.SubscriptionTemplate {
		var list []model.SubscriptionTemplate
		q.Order("updated_at desc").Limit(20).Find(&list)
		for i := range list {
			if fits(&list[i]) {
				return &list[i]
			}
		}
		return nil
	}
	byID := func(id string) *model.SubscriptionTemplate {
		if id == "" {
			return nil
		}
		return try(db.Where("id = ?", id))
	}
	if ff != "" {
		if t := byID(sub.TemplateIDs.V[ff]); t != nil {
			return t
		}
	}
	if t := byID(model.Deref(sub.TemplateID)); t != nil {
		return t
	}
	if sub.OwnerKind == "user" {
		if t := try(db.Where("scope = ? AND scope_id = ? AND owner_user_id IS NULL", "user", sub.OwnerID)); t != nil {
			return t
		}
	}
	if t := byID(planTpl.ID); t != nil {
		return t
	}
	if t := try(db.Where("scope = ? AND client = ? AND owner_user_id IS NULL", "client", client)); t != nil {
		return t
	}
	if ff != "" {
		if t := try(db.Where("is_default = ? AND kind = ? AND format = ? AND owner_user_id IS NULL", true, model.TemplateFile, ff)); t != nil {
			return t
		}
	}
	if t := try(db.Where("is_default = ? AND owner_user_id IS NULL", true)); t != nil {
		return t
	}
	return try(db.Where("scope = ? AND owner_user_id IS NULL AND (kind = ? OR kind = '' OR kind IS NULL)", "global", model.TemplateRules))
}

// flatten applies template inheritance (parent first, child overrides non-empty fields).
func (s *Service) flatten(t *model.SubscriptionTemplate) model.SubscriptionTemplate {
	chain := []*model.SubscriptionTemplate{t}
	seen := map[string]bool{t.ID: true}
	cur := t
	for i := 0; i < 8; i++ {
		pid := model.Deref(cur.ParentID)
		if pid == "" || seen[pid] {
			break
		}
		var p model.SubscriptionTemplate
		if s.d.DB.Where("id = ?", pid).Take(&p).Error != nil {
			break
		}
		seen[pid] = true
		chain = append(chain, &p)
		cur = &p
	}
	var out model.SubscriptionTemplate
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		if len(c.Groups.V) > 0 {
			out.Groups = c.Groups
		}
		if len(c.Rules.V) > 0 {
			out.Rules = c.Rules
		}
		if len(c.RuleSets.V) > 0 {
			out.RuleSets = c.RuleSets
		}
		if len(c.DNS.V) > 0 {
			out.DNS = c.DNS
		}
		if c.Override != "" {
			out.Override = c.Override
		}
		if c.Content != "" {
			out.Content = c.Content
		}
	}
	return out
}

// usedTemplate is what a subscription is rendered with.
type usedTemplate struct {
	kind    string // rules | file
	content string // file: the profile; rules: optional full-content template
}

func (s *Service) options(sub *model.Subscription, client string, planTpl planTemplates, nodes []format.Node) (format.Options, usedTemplate, error) {
	var opt format.Options
	t := s.resolveTemplate(sub, client, planTpl)
	if t == nil {
		return opt, usedTemplate{}, nil
	}
	if t.Kind == model.TemplateFile {
		return opt, usedTemplate{kind: model.TemplateFile, content: t.Content}, nil
	}
	ft := s.flatten(t)
	all := make([]string, 0, len(nodes))
	for _, n := range nodes {
		all = append(all, n.Name)
	}
	for _, g := range ft.Groups.V {
		fg := format.Group{Name: g.Name, Type: g.Type, URL: g.URL, IntervalSec: g.IntervalSec, Tolerance: g.Tolerance, Strategy: g.Strategy, Hidden: g.Hidden, Icon: g.Icon}
		fg.Proxies = append(fg.Proxies, g.Proxies...)
		if g.IncludeAll {
			fg.Proxies = append(fg.Proxies, all...)
		} else if !filterEmpty(g.Filter) {
			fg.Proxies = append(fg.Proxies, matchNodes(g.Filter, nodes)...)
		}
		if (fg.Type == "url-test" || fg.Type == "fallback") && fg.URL == "" {
			fg.URL = "https://www.gstatic.com/generate_204"
		}
		opt.Groups = append(opt.Groups, fg)
	}
	opt.Rules = ft.Rules.V
	// clients that cannot read geo codes get GEOSITE / GEOIP as the panel's lists
	if base := strings.TrimSuffix(s.baseURL(sub), "/"); base != "" {
		opt.GeoRules = base + "/rules/"
	}
	if len(ft.RuleSets.V) > 0 {
		var sets []model.RuleSet
		s.d.DB.Where("id IN ? AND enabled = ?", ft.RuleSets.V, true).Find(&sets)
		base := strings.TrimSuffix(s.baseURL(sub), "/")
		for _, rs := range sets {
			u := rs.ClientURL
			if u == "" {
				u = base + "/rules/" + url.PathEscape(rs.Name)
			}
			behavior := "classical"
			opt.RuleProviders = append(opt.RuleProviders, format.RuleProvider{Name: rs.Name, Behavior: behavior, URL: u, Format: "text", IntervalSec: 86400})
		}
	}
	opt.DNS = ft.DNS.V
	if ft.Override != "" {
		opt.Override = []byte(ft.Override)
	}
	_ = routing.RuleSetTag
	return opt, usedTemplate{kind: model.TemplateRules, content: ft.Content}, nil
}

// generate renders the subscription with its template.
func (s *Service) generate(client string, nodes []format.Node, opt format.Options, tpl usedTemplate) (*format.Output, error) {
	switch {
	case tpl.kind == model.TemplateFile:
		return format.GenerateFile(client, []byte(tpl.content), nodes, opt)
	case tpl.content != "":
		return s.renderContent(tpl.content, client, nodes, opt)
	}
	return format.Generate(client, nodes, opt)
}

func filterEmpty(f model.GroupFilter) bool {
	return f.NameRegex == "" && len(f.Regions) == 0 && len(f.Protocols) == 0 && len(f.Tags) == 0 &&
		len(f.ServerIDs) == 0 && len(f.Types) == 0 && f.Enabled == nil && f.Healthy == nil
}

func matchNodes(f model.GroupFilter, nodes []format.Node) []string {
	var re *regexp.Regexp
	if f.NameRegex != "" {
		var err error
		re, err = regexp.Compile(f.NameRegex)
		if err != nil {
			return nil
		}
	}
	var out []string
	for _, n := range nodes {
		if re != nil && !re.MatchString(n.Name) {
			continue
		}
		if len(f.Regions) > 0 && !containsFold(f.Regions, n.Region) && !containsFold(f.Regions, n.CountryCode) {
			continue
		}
		if len(f.Protocols) > 0 && !containsFold(f.Protocols, n.Spec.Protocol) {
			continue
		}
		if len(f.Tags) > 0 {
			hit := false
			for _, t := range n.Tags {
				if containsFold(f.Tags, t) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		if len(f.ServerIDs) > 0 && !containsFold(f.ServerIDs, n.ServerID) {
			continue
		}
		if len(f.Types) > 0 && !containsFold(f.Types, n.Spec.Protocol) && (n.Type == "" || !containsFold(f.Types, n.Type)) {
			continue
		}
		if f.Enabled != nil {
			enabled := n.Enabled == nil || *n.Enabled
			if enabled != *f.Enabled {
				continue
			}
		}
		if f.Healthy != nil {
			healthy := strings.EqualFold(n.Health, "healthy")
			if healthy != *f.Healthy {
				continue
			}
		}
		out = append(out, n.Name)
	}
	return out
}

func containsFold(l []string, s string) bool {
	for _, v := range l {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Full-content templates (text/template, sandboxed function set)
// ---------------------------------------------------------------------------

func newTemplate(src string) (*template.Template, error) {
	t, err := parseTemplate(src)
	if err != nil {
		return nil, err
	}
	for _, tt := range t.Templates() {
		if tt.Tree != nil {
			if err := checkTemplateNode(tt.Tree.Root); err != nil {
				return nil, err
			}
		}
	}
	return t, nil
}

// checkTemplateNode refuses ranges over numbers and large numbers: a range
// over an integer runs that many times and cannot be stopped.
func checkTemplateNode(n parse.Node) error {
	switch t := n.(type) {
	case *parse.ListNode:
		if t == nil {
			return nil
		}
		for _, c := range t.Nodes {
			if err := checkTemplateNode(c); err != nil {
				return err
			}
		}
	case *parse.RangeNode:
		if t.Pipe != nil {
			for _, cmd := range t.Pipe.Cmds {
				for _, a := range cmd.Args {
					if _, ok := a.(*parse.NumberNode); ok {
						return errors.New("range over a number is not allowed")
					}
				}
			}
		}
		if err := checkTemplateNode(t.Pipe); err != nil {
			return err
		}
		if err := checkTemplateNode(t.List); err != nil {
			return err
		}
		return checkTemplateNode(t.ElseList)
	case *parse.IfNode:
		if err := checkTemplateNode(t.Pipe); err != nil {
			return err
		}
		if err := checkTemplateNode(t.List); err != nil {
			return err
		}
		return checkTemplateNode(t.ElseList)
	case *parse.WithNode:
		if err := checkTemplateNode(t.Pipe); err != nil {
			return err
		}
		if err := checkTemplateNode(t.List); err != nil {
			return err
		}
		return checkTemplateNode(t.ElseList)
	case *parse.ActionNode:
		return checkTemplateNode(t.Pipe)
	case *parse.PipeNode:
		if t == nil {
			return nil
		}
		for _, cmd := range t.Cmds {
			for _, a := range cmd.Args {
				if err := checkTemplateNode(a); err != nil {
					return err
				}
			}
		}
	case *parse.NumberNode:
		if t.IsInt && (t.Int64 > 10000 || t.Int64 < -10000) || t.IsUint && t.Uint64 > 10000 {
			return errors.New("numbers above 10000 are not allowed in templates")
		}
	}
	return nil
}

func parseTemplate(src string) (*template.Template, error) {
	return template.New("sub").Option("missingkey=zero").Funcs(template.FuncMap{
		"json": func(v any) (string, error) { b, err := json.Marshal(v); return string(b), err },
		"join": strings.Join,
		"flag": format.Flag,
		"quote": func(s string) string {
			b, _ := json.Marshal(s)
			return string(b)
		},
	}).Parse(src)
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.Len()+len(p) > l.max {
		return 0, fmt.Errorf("template output exceeds %d bytes", l.max)
	}
	return l.Buffer.Write(p)
}

// renderContent renders a full-content template. The output must still be a
// valid document for the client; for URI/base64 clients the generator is used.
func (s *Service) renderContent(src, client string, nodes []format.Node, opt format.Options) (*format.Output, error) {
	base, err := format.Generate(client, nodes, opt)
	if err != nil {
		return nil, err
	}
	t, err := newTemplate(src)
	if err != nil {
		return nil, err
	}
	var buf limitedBuffer
	buf.max = 4 << 20
	data := map[string]any{"Nodes": nodes, "Groups": opt.Groups, "Rules": opt.Rules, "Client": client, "Generated": string(base.Body), "Userinfo": opt.Userinfo}
	done := make(chan error, 1)
	go func() { done <- t.Execute(&buf, data) }()
	select {
	case err := <-done:
		if err != nil {
			return nil, err
		}
	case <-time.After(3 * time.Second):
		return nil, fmt.Errorf("template execution timed out")
	}
	cl, _ := format.LookupClient(client)
	body := buf.Bytes()
	switch cl.Format {
	case "json":
		if !json.Valid(body) {
			return nil, fmt.Errorf("template output is not valid JSON")
		}
	}
	base.Body = body
	return base, nil
}

func (s *Service) preview(c *gin.Context) error {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ?", c.Param("id")).Take(&sub).Error; err != nil {
		return err
	}
	if err := canSeeCredentials(c, &sub); err != nil {
		return err
	}
	client := c.DefaultQuery("format", "mihomo")
	if _, ok := format.LookupClient(client); !ok {
		return httpx.InvalidField("format", "unknown client")
	}
	out, err := s.Render(&sub, client, nil)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	audit.Record(c.Request.Context(), s.d.DB, audit.Entry{Action: "subscriptions.preview", ResourceType: "subscriptions", ResourceID: sub.ID, Summary: client})
	httpx.OK(c, gin.H{"content_type": out.ContentType, "body": string(out.Body), "filtered": out.Filtered, "warnings": out.Warnings, "headers": out.Headers})
	return nil
}

func (s *Service) renderTest(c *gin.Context) error {
	var in struct {
		Format string `json:"format"`
		UserID string `json:"user_id"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.Format == "" {
		in.Format = "mihomo"
	}
	sub := &model.Subscription{OwnerKind: "admin", OwnerID: auth.FromGin(c).ID, TemplateID: model.Ptr(c.Param("id")), Enabled: true}
	if in.UserID != "" {
		sub.OwnerKind, sub.OwnerID = "user", in.UserID
		if err := canSeeCredentials(c, sub); err != nil {
			return err
		}
	}
	nodes, info, _, err := s.collect(sub)
	if err != nil {
		return err
	}
	opt, tpl, err := s.options(sub, in.Format, planTemplates{}, nodes)
	if err != nil {
		return err
	}
	opt.Userinfo = info
	out, err := s.generate(in.Format, nodes, opt, tpl)
	if err != nil {
		return httpx.BadRequest(err.Error())
	}
	httpx.OK(c, gin.H{"body": string(out.Body), "filtered": out.Filtered, "warnings": out.Warnings})
	return nil
}

// shortLimiter throttles short-link lookups per client, misses included, so
// codes cannot be guessed at speed.
var shortLimiter = ratelimit.NewKeyed(60, 30)

// withFlag puts the country's flag emoji in front of a node name ("🇭🇰 HK
// 45 …"), unless the name already starts with a flag or the country is
// unknown.
func withFlag(name, cc string) string {
	cc = strings.ToUpper(strings.TrimSpace(cc))
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return name
	}
	if r, _ := utf8.DecodeRuneInString(name); r >= 0x1F1E6 && r <= 0x1F1FF {
		return name
	}
	return string([]rune{rune(0x1F1E6 + int(cc[0]-'A')), rune(0x1F1E6 + int(cc[1]-'A'))}) + " " + name
}
