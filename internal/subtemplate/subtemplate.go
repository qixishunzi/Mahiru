// Package subtemplate checks and maintains the config file template choices
// that subscriptions make by format (template_ids).
package subtemplate

import (
	"fmt"

	"gorm.io/gorm"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

// ValidChoice checks a format → template id map for a subscription: each
// template exists and is a config file template of that format. A template
// a user uploaded may only serve that user's subscriptions (ownerUserID);
// other templates must be offered to users unless an administrator chooses.
func ValidChoice(db *gorm.DB, choice map[string]string, ownerUserID string, admin bool) error {
	for f, id := range choice {
		if !validFormat(f) {
			return httpx.InvalidField("template_ids", "unknown template format "+f)
		}
		if id == "" {
			continue
		}
		var t model.SubscriptionTemplate
		if err := db.Where("id = ?", id).Take(&t).Error; err != nil {
			return httpx.InvalidField("template_ids", "no template "+id)
		}
		if t.Kind != model.TemplateFile || t.Format != f {
			return httpx.InvalidField("template_ids", fmt.Sprintf("%s is not a %s template", t.Name, f))
		}
		own := t.OwnerUserID != nil
		switch {
		case own && *t.OwnerUserID != ownerUserID:
			return httpx.InvalidField("template_ids", t.Name+" belongs to another user")
		case !own && !admin && !t.UserVisible:
			return httpx.InvalidField("template_ids", "no template "+id)
		}
	}
	return nil
}

func validFormat(f string) bool {
	for _, v := range format.FileFormats {
		if v == f {
			return true
		}
	}
	return false
}

// Refs lists the plans and subscriptions that chose a template.
func Refs(db *gorm.DB, id string) ([]httpx.Reference, error) {
	var out []httpx.Reference
	var plans []model.Plan
	db.Select("id", "name", "template_id").Find(&plans)
	for _, p := range plans {
		if model.Deref(p.TemplateID) == id {
			out = append(out, httpx.Reference{Type: "plans", ID: p.ID, Name: p.Name})
		}
	}
	var subs []model.Subscription
	db.Select("id", "name", "owner_kind", "template_id", "template_ids").Where("owner_kind <> ?", "user").Find(&subs)
	for _, s := range subs {
		if model.Deref(s.TemplateID) == id || chose(s.TemplateIDs.V, id) {
			out = append(out, httpx.Reference{Type: "subscriptions", ID: s.ID, Name: s.Name})
		}
	}
	// users' own choices do not block a deletion: they fall back to the default
	return out, nil
}

func chose(m map[string]string, id string) bool {
	for _, v := range m {
		if v == id {
			return true
		}
	}
	return false
}

// Forget removes a deleted template from every user subscription's choice.
func Forget(tx *gorm.DB, id string) error {
	var subs []model.Subscription
	if err := tx.Select("id", "template_ids").Where("owner_kind = ?", "user").Find(&subs).Error; err != nil {
		return err
	}
	for _, s := range subs {
		if !chose(s.TemplateIDs.V, id) {
			continue
		}
		next := map[string]string{}
		for f, v := range s.TemplateIDs.V {
			if v != id {
				next[f] = v
			}
		}
		if err := tx.Model(&model.Subscription{}).Where("id = ?", s.ID).Update("template_ids", model.J(next)).Error; err != nil {
			return err
		}
	}
	return tx.Model(&model.Subscription{}).Where("template_id = ? AND owner_kind = ?", id, "user").Update("template_id", nil).Error
}
