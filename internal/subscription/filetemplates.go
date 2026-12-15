package subscription

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
	"mahiru/internal/subtemplate"
	"mahiru/pkg/safehttp"
)

// Config file templates (模板管理): complete client profiles the nodes are
// written into (see format.GenerateFile). Administrators keep them in the
// template list, offer some to users (user_visible) and pick a default per
// format; each subscription chooses one per format (template_ids). Users
// create subscriptions with the template they want among the offered ones
// and may upload their own, which only their own subscriptions use.

// planTemplates is the template of the plan behind a subscription.
type planTemplates struct {
	ID string // from the entitlement's snapshot
}

// FileFormat describes a config file template format.
type FileFormat struct {
	Format  string   `json:"format"`
	Name    string   `json:"name"`
	Ext     string   `json:"ext"`
	Clients []string `json:"clients"`
}

// FileFormatInfo lists the template formats and the clients that read them.
func FileFormatInfo() []FileFormat {
	names := map[string][2]string{
		format.FileClash: {"Clash / Mihomo", "yaml"}, format.FileSingBox: {"sing-box", "json"},
		format.FileSurge: {"Surge", "conf"}, format.FileLoon: {"Loon", "lcf"}, format.FileQuanX: {"Quantumult X", "qx"},
	}
	var out []FileFormat
	for _, f := range format.FileFormats {
		ff := FileFormat{Format: f, Name: names[f][0], Ext: names[f][1]}
		for _, c := range format.Clients {
			if format.FileFormatOf(c.ID) == f {
				ff.Clients = append(ff.Clients, c.ID)
			}
		}
		out = append(out, ff)
	}
	return out
}

func validFileFormat(f string) bool {
	for _, v := range format.FileFormats {
		if v == f {
			return true
		}
	}
	return false
}

// validFileTemplate checks a config file template before it is saved.
func validFileTemplate(t, old *model.SubscriptionTemplate) error {
	if !validFileFormat(t.Format) {
		if f := format.DetectFileFormat([]byte(t.Content)); f != "" && t.Format == "" {
			t.Format = f
		} else {
			return httpx.InvalidField("format", "one of "+strings.Join(format.FileFormats, ", "))
		}
	}
	if err := format.ValidateFile(t.Format, []byte(t.Content)); err != nil {
		return httpx.InvalidField("content", err.Error())
	}
	if t.SourceURL != "" && !isHTTPURL(t.SourceURL) {
		return httpx.InvalidField("source_url", "an http(s) URL")
	}
	// the generator's fields do not apply to a complete profile
	t.Groups, t.Rules, t.RuleSets, t.DNS = model.J([]model.ProxyGroupSpec(nil)), model.J([]string(nil)), model.J([]string(nil)), model.J(map[string]any(nil))
	t.Override, t.ParentID, t.Client = "", nil, "any"
	if old != nil {
		t.Version = old.Version + 1
	}
	return nil
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// oneDefault keeps a single default per format (file templates) or among
// the generator templates.
func oneDefault(tx *gorm.DB, t *model.SubscriptionTemplate) error {
	q := tx.Model(&model.SubscriptionTemplate{}).Where("id <> ? AND is_default = ?", t.ID, true)
	if t.Kind == model.TemplateFile {
		q = q.Where("kind = ? AND format = ?", model.TemplateFile, t.Format)
	} else {
		q = q.Where("kind = ? OR kind = '' OR kind IS NULL", model.TemplateRules)
	}
	return q.Update("is_default", false).Error
}

func templateRefs(db *gorm.DB, id string) ([]httpx.Reference, error) { return subtemplate.Refs(db, id) }

func forgetTemplate(tx *gorm.DB, id string) error { return subtemplate.Forget(tx, id) }

// defaultClient is the client a preview of a format renders for.
func defaultClient(ff string) string {
	switch ff {
	case format.FileClash:
		return "mihomo"
	case format.FileSingBox:
		return "singbox"
	}
	return ff
}

// previewFile renders an unsaved config file template with the nodes an
// administrator (or the given user) would get.
func (s *Service) previewFile(c *gin.Context) error {
	var in struct {
		Format  string `json:"format"`
		Client  string `json:"client"`
		Content string `json:"content"`
		UserID  string `json:"user_id"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	sub := &model.Subscription{OwnerKind: "admin", OwnerID: auth.FromGin(c).ID, Enabled: true}
	if in.UserID != "" {
		sub.OwnerKind, sub.OwnerID = "user", in.UserID
		if err := canSeeCredentials(c, sub); err != nil {
			return err
		}
	}
	out, err := s.previewWith(sub, in.Format, in.Client, in.Content)
	if err != nil {
		return err
	}
	httpx.OK(c, out)
	return nil
}

func (s *Service) previewWith(sub *model.Subscription, ff, client, content string) (gin.H, error) {
	if ff == "" {
		ff = format.DetectFileFormat([]byte(content))
	}
	if !validFileFormat(ff) {
		return nil, httpx.InvalidField("format", "one of "+strings.Join(format.FileFormats, ", "))
	}
	if client == "" {
		client = defaultClient(ff)
	}
	if format.FileFormatOf(client) != ff {
		return nil, httpx.InvalidField("client", "the client does not read "+ff+" templates")
	}
	nodes, info, _, err := s.collect(sub)
	if err != nil {
		return nil, err
	}
	out, err := format.GenerateFile(client, []byte(content), nodes, format.Options{Userinfo: info, ProfileName: s.ProfileName(sub)})
	if err != nil {
		return nil, httpx.BadRequest(err.Error())
	}
	return gin.H{"body": string(out.Body), "filtered": out.Filtered, "warnings": out.Warnings, "client": client, "nodes": len(nodes)}, nil
}

var reGitHubBlob = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/blob/(.+)$`)

// fetchTemplate downloads a template from a link (the editor then saves it).
func (s *Service) fetchTemplate(c *gin.Context) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	u := strings.TrimSpace(in.URL)
	if m := reGitHubBlob.FindStringSubmatch(u); m != nil {
		u = "https://raw.githubusercontent.com/" + m[1] + "/" + m[2] + "/" + m[3]
	}
	if !isHTTPURL(u) {
		return httpx.InvalidField("url", "an http(s) URL")
	}
	hc := safehttp.New(safehttp.Options{Timeout: 20 * time.Second, MaxBodyBytes: format.MaxFileTemplate})
	body, _, code, err := hc.Get(c.Request.Context(), u, map[string]string{"User-Agent": "mahiru-template-fetch"})
	audit.Record(c.Request.Context(), s.d.DB, audit.Entry{Action: "sub_templates.fetch", ResourceType: "subscription-templates", Summary: u, Err: err})
	if err != nil {
		return httpx.BadRequest("download failed: " + err.Error())
	}
	if code != 200 {
		return httpx.BadRequest(fmt.Sprintf("download failed: HTTP %d", code))
	}
	name := strings.TrimSuffix(path.Base(strings.SplitN(u, "?", 2)[0]), path.Ext(path.Base(strings.SplitN(u, "?", 2)[0])))
	httpx.OK(c, gin.H{"content": string(body), "format": format.DetectFileFormat(body), "url": u, "name": name})
	return nil
}

// ---------------------------------------------------------------------------
// Bundled templates
// ---------------------------------------------------------------------------

//go:embed builtin
var builtinFS embed.FS

type builtinTemplate struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Format string `json:"format"`
	File   string `json:"file"`
	Remark string `json:"remark"`
}

func builtinTemplates() ([]builtinTemplate, error) {
	raw, err := builtinFS.ReadFile("builtin/manifest.json")
	if err != nil {
		return nil, err
	}
	var list []builtinTemplate
	return list, json.Unmarshal(raw, &list)
}

const (
	builtinSeededKey           = "subscription.builtin_templates"
	builtinTemplatesVersionKey = "subscription.builtin_templates_version"
	// builtinTemplatesVersion counts updates to bundled templates that should
	// refresh untouched rows in existing installs.
	builtinTemplatesVersion = 3
)

// builtinV1Hashes are the LF-normalised SHA-256 digests of the original v1
// bundled templates. Checking these in addition to version == 1 ensures a
// template whose metadata (e.g. is_default or user_visible) was toggled
// without editing its content still receives bundled bugfixes.
var builtinV1Hashes = map[string]string{
	"repcz-mihomo-regions":        "3d26fd05a8479c71bcf9fef0ff8ca25a8e1758c55177a39a038fdf5ca00bcb6e",
	"powerfullz-mihomo-redirhost": "26e50b02bab06ecedb05c467b8d5b613cda396e50c326436933f25594c02c771",
	"powerfullz-mihomo-fakeip":    "70340a31a7a9bd16787e2dbfaf4641e759e6e51eb137e9253b571b614e7b935d",
	"repcz-singbox":               "1a2a5e1f812371b2f2af580a8b1da2febe2e92d9bce742a212e28a0b7fb33319",
	"repcz-surge":                 "f7ffb9db33e54cd548e7234bf40bf6a7191ac528691339dd81447b2746279351",
	"repcz-loon":                  "6401375011cdc38a4890df4c35b9b4647c125676e6b934a7f7073ae9f33306b4",
	"repcz-quanx":                 "2efc0aa80c6903306cf03295e2890b41736bd9f579d910d1a8c5e61967db8716",
}

// builtinV2Hashes are the LF-normalised SHA-256 digests of v2 bundled
// templates modified in v3, so existing installs refresh unedited v2 rows.
var builtinV2Hashes = map[string]string{
	"repcz-mihomo-regions": "5f8db4450067e9601e40503181b48ce4d5fc4dc73e02f125b772f151839f831e",
	"repcz-singbox":        "9eb6864f7b7d191e982c238da3df620f559477e96220e987c8f1dab0749a4bcc",
}

func isKnownBuiltinHash(key, hash string) bool {
	if h := builtinV1Hashes[key]; h != "" && hash == h {
		return true
	}
	if h := builtinV2Hashes[key]; h != "" && hash == h {
		return true
	}
	return false
}

func hashNormalized(s string) string {
	h := sha256.Sum256([]byte(strings.ReplaceAll(s, "\r\n", "\n")))
	return hex.EncodeToString(h[:])
}

// seedBuiltinTemplates adds the bundled templates once each: a template the
// administrator deleted does not come back. They are offered to users but
// are nobody's default: subscriptions keep what they had until an
// administrator picks a default. Unedited (version == 1) bundled templates
// also receive bugfix refreshes once per builtinTemplatesVersion.
func (s *Service) seedBuiltinTemplates() {
	list, err := builtinTemplates()
	if err != nil {
		slog.Error("bundled templates", "err", err)
		return
	}
	var seeded []string
	_ = s.d.Settings.Get(builtinSeededKey, &seeded) // missing: nothing seeded yet
	done := map[string]bool{}
	for _, k := range seeded {
		done[k] = true
	}
	changed := false
	for _, b := range list {
		if done[b.Key] {
			continue
		}
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err == nil {
			err = format.ValidateFile(b.Format, body)
		}
		if err != nil {
			slog.Error("bundled template", "key", b.Key, "err", err)
			continue
		}
		t := model.SubscriptionTemplate{Name: b.Name, Kind: model.TemplateFile, Format: b.Format, Client: "any", Scope: "global",
			UserVisible: true, Builtin: b.Key, Content: string(body), Remark: b.Remark, Version: 1}
		if err := s.d.DB.Create(&t).Error; err != nil {
			slog.Error("bundled template", "key", b.Key, "err", err)
			continue
		}
		seeded = append(seeded, b.Key)
		changed = true
	}
	if changed {
		if err := s.d.Settings.Set(builtinSeededKey, seeded); err != nil {
			slog.Error("bundled templates", "err", err)
		}
	}
	var curVer int
	_ = s.d.Settings.Get(builtinTemplatesVersionKey, &curVer)
	if curVer >= builtinTemplatesVersion {
		return
	}
	refreshed := false
	for _, b := range list {
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err == nil {
			err = format.ValidateFile(b.Format, body)
		}
		if err != nil {
			slog.Error("bundled template refresh", "key", b.Key, "err", err)
			continue
		}
		var rows []model.SubscriptionTemplate
		if err := s.d.DB.Where("builtin = ? AND owner_user_id IS NULL", b.Key).Find(&rows).Error; err != nil {
			slog.Error("bundled template refresh", "key", b.Key, "err", err)
			return
		}
		next := string(body)
		for _, row := range rows {
			if row.Content == next {
				continue
			}
			if row.Version != 1 && !isKnownBuiltinHash(b.Key, hashNormalized(row.Content)) {
				continue
			}
			if err := s.d.DB.Model(&model.SubscriptionTemplate{}).Where("id = ?", row.ID).Update("content", next).Error; err != nil {
				slog.Error("bundled template refresh", "key", b.Key, "err", err)
				return
			}
			refreshed = true
		}
	}
	if refreshed {
		s.gen.Add(1)
	}
	if err := s.d.Settings.Set(builtinTemplatesVersionKey, builtinTemplatesVersion); err != nil {
		slog.Error("bundled templates version", "err", err)
	}
}

// ---------------------------------------------------------------------------
// Users (user center)
// ---------------------------------------------------------------------------

// MaxUserTemplates is how many templates one user may upload.
const MaxUserTemplates = 10

// UserTemplate is a template as users see it.
type UserTemplate struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Format    string    `json:"format"`
	Remark    string    `json:"remark"`
	Mine      bool      `json:"mine"`
	IsDefault bool      `json:"is_default"`
	UpdatedAt time.Time `json:"updated_at"`
	Content   string    `json:"content,omitempty"`
}

func userView(t *model.SubscriptionTemplate, userID string, content bool) UserTemplate {
	v := UserTemplate{ID: t.ID, Name: t.Name, Format: t.Format, Remark: t.Remark, IsDefault: t.IsDefault, UpdatedAt: t.UpdatedAt,
		Mine: t.OwnerUserID != nil && *t.OwnerUserID == userID}
	if content {
		v.Content = t.Content
	}
	return v
}

// UserTemplates lists the templates a user can choose: those offered to
// users and the user's own.
func (s *Service) UserTemplates(userID string) []UserTemplate {
	var list []model.SubscriptionTemplate
	s.d.DB.Select("id", "name", "format", "remark", "owner_user_id", "is_default", "updated_at").
		Where("kind = ? AND subscription_id IS NULL AND ((owner_user_id IS NULL AND user_visible = ?) OR owner_user_id = ?)", model.TemplateFile, true, userID).
		Order("owner_user_id IS NULL DESC, name").Find(&list)
	out := make([]UserTemplate, 0, len(list))
	for i := range list {
		out = append(out, userView(&list[i], userID, false))
	}
	return out
}

func (s *Service) userTemplate(userID, id string) (*model.SubscriptionTemplate, error) {
	var t model.SubscriptionTemplate
	err := s.d.DB.Where("id = ? AND kind = ? AND ((owner_user_id IS NULL AND user_visible = ?) OR owner_user_id = ?)",
		id, model.TemplateFile, true, userID).Take(&t).Error
	if err != nil {
		return nil, httpx.NotFound("template")
	}
	return &t, nil
}

// UserTemplate returns one template a user can see, with its content.
func (s *Service) UserTemplate(userID, id string) (UserTemplate, error) {
	t, err := s.userTemplate(userID, id)
	if err != nil {
		return UserTemplate{}, err
	}
	return userView(t, userID, true), nil
}

// UserTemplateInput is a user's own template.
type UserTemplateInput struct {
	Name    string `json:"name"`
	Format  string `json:"format"`
	Content string `json:"content"`
}

// SaveUserTemplate creates (id "") or updates one of the user's own templates.
func (s *Service) SaveUserTemplate(userID, id string, in UserTemplateInput) (UserTemplate, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 64 {
		return UserTemplate{}, httpx.InvalidField("name", "1–64 characters")
	}
	var t model.SubscriptionTemplate
	if id != "" {
		if err := s.d.DB.Where("id = ? AND owner_user_id = ?", id, userID).Take(&t).Error; err != nil {
			return UserTemplate{}, httpx.NotFound("template")
		}
	} else {
		var n int64
		s.d.DB.Model(&model.SubscriptionTemplate{}).Where("owner_user_id = ? AND subscription_id IS NULL", userID).Count(&n)
		if n >= MaxUserTemplates {
			return UserTemplate{}, httpx.BadRequest(fmt.Sprintf("at most %d templates per user", MaxUserTemplates))
		}
		t = model.SubscriptionTemplate{Kind: model.TemplateFile, Client: "any", Scope: "user", ScopeID: model.Ptr(userID),
			OwnerUserID: model.Ptr(userID), Version: 1}
	}
	old := t
	t.Name, t.Format, t.Content = in.Name, in.Format, in.Content
	var prev *model.SubscriptionTemplate
	if id != "" {
		prev = &old
	}
	if err := validFileTemplate(&t, prev); err != nil {
		return UserTemplate{}, err
	}
	if id != "" && old.Format != t.Format {
		// a format change would leave the subscriptions' choice pointing at
		// the wrong format
		if err := subtemplate.Forget(s.d.DB, t.ID); err != nil {
			return UserTemplate{}, err
		}
	}
	if err := s.d.DB.Save(&t).Error; err != nil {
		return UserTemplate{}, err
	}
	s.gen.Add(1)
	return userView(&t, userID, true), nil
}

// DeleteUserTemplate removes one of the user's own templates.
func (s *Service) DeleteUserTemplate(userID, id string) error {
	return s.d.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND owner_user_id = ?", id, userID).Delete(&model.SubscriptionTemplate{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return httpx.NotFound("template")
		}
		s.gen.Add(1)
		return subtemplate.Forget(tx, id)
	})
}

// SetUserSubscriptionTemplates stores a user's template choice by format on
// one of their subscriptions ("" = the default).
func (s *Service) SetUserSubscriptionTemplates(userID, subID string, choice map[string]string) (map[string]string, error) {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ? AND owner_kind = ? AND owner_id = ?", subID, "user", userID).Take(&sub).Error; err != nil {
		return nil, httpx.NotFound("subscription")
	}
	next := cleanChoice(choice)
	if err := subtemplate.ValidChoice(s.d.DB, next, userID, false); err != nil {
		return nil, err
	}
	if err := s.d.DB.Model(&sub).Update("template_ids", model.J(next)).Error; err != nil {
		return nil, err
	}
	s.gen.Add(1)
	return next, nil
}

// cleanChoice drops the formats left on the default.
func cleanChoice(choice map[string]string) map[string]string {
	next := map[string]string{}
	for f, id := range choice {
		if id != "" {
			next[f] = id
		}
	}
	return next
}

// MaxUserSubscriptions is how many subscriptions a user may keep.
const MaxUserSubscriptions = 10

// CreateUserSubscription adds a subscription (its own link) for a user with
// the templates chosen by format.
func (s *Service) CreateUserSubscription(userID, name string, choice map[string]string) (*model.Subscription, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return nil, httpx.InvalidField("name", "1–64 characters")
	}
	choice = cleanChoice(choice)
	if err := subtemplate.ValidChoice(s.d.DB, choice, userID, false); err != nil {
		return nil, err
	}
	var n int64
	s.d.DB.Model(&model.Subscription{}).Where("owner_kind = ? AND owner_id = ?", "user", userID).Count(&n)
	if n >= MaxUserSubscriptions {
		return nil, httpx.BadRequest(fmt.Sprintf("at most %d subscriptions", MaxUserSubscriptions))
	}
	sub := model.Subscription{OwnerKind: "user", OwnerID: userID, Name: name, Enabled: true, TemplateIDs: model.J(choice)}
	err := s.d.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&sub).Error; err != nil {
			return err
		}
		_, err := issueToken(tx, sub.ID)
		return err
	})
	return &sub, err
}

// RenameUserSubscription renames one of a user's subscriptions.
func (s *Service) RenameUserSubscription(userID, subID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return httpx.InvalidField("name", "1–64 characters")
	}
	res := s.d.DB.Model(&model.Subscription{}).Where("id = ? AND owner_kind = ? AND owner_id = ?", subID, "user", userID).Update("name", name)
	if res.Error == nil && res.RowsAffected == 0 {
		return httpx.NotFound("subscription")
	}
	return res.Error
}

// DeleteUserSubscription removes one of a user's subscriptions (its link
// stops working); the last one stays.
func (s *Service) DeleteUserSubscription(userID, subID string) error {
	return s.d.DB.Transaction(func(tx *gorm.DB) error {
		var sub model.Subscription
		if err := tx.Where("id = ? AND owner_kind = ? AND owner_id = ?", subID, "user", userID).Take(&sub).Error; err != nil {
			return httpx.NotFound("subscription")
		}
		var n int64
		tx.Model(&model.Subscription{}).Where("owner_kind = ? AND owner_id = ?", "user", userID).Count(&n)
		if n <= 1 {
			return httpx.BadRequest("the last subscription cannot be deleted")
		}
		if err := tx.Where("subscription_id = ?", sub.ID).Delete(&model.SubscriptionTemplate{}).Error; err != nil {
			return err // its own config
		}
		if err := tx.Where("subscription_id = ?", sub.ID).Delete(&model.SubscriptionToken{}).Error; err != nil {
			return err
		}
		s.gen.Add(1)
		return tx.Delete(&sub).Error
	})
}

// PreviewUserTemplate renders a template with the user's own nodes.
func (s *Service) PreviewUserTemplate(userID, ff, client, content string) (gin.H, error) {
	sub := &model.Subscription{OwnerKind: "user", OwnerID: userID, Enabled: true}
	return s.previewWith(sub, ff, client, content)
}
