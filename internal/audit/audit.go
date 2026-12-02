// Package audit records administrative actions with redacted diffs.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"sort"

	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/model"
	"mahiru/pkg/redact"
)

// Entry describes an audited action.
type Entry struct {
	Action       string
	ResourceType string
	ResourceID   string
	Summary      string
	Before       any
	After        any
	Err          error
	RequestID    string
}

// Record writes an audit log row. It never fails the caller; errors are logged.
func Record(ctx context.Context, db *gorm.DB, e Entry) {
	p := auth.FromContext(ctx)
	if p == nil {
		p = auth.SystemPrincipal
	}
	row := model.AuditLog{
		ActorKind: p.Kind, ActorID: p.ID, ActorName: p.Name, Action: e.Action,
		ResourceType: e.ResourceType, ResourceID: e.ResourceID, Summary: trunc(e.Summary, 512),
		Diff: model.J(Diff(e.Before, e.After)), Result: "ok", IP: p.IP, RequestID: e.RequestID,
	}
	if p.TokenID != "" {
		row.ActorKind = auth.KindAPIToken
	}
	if e.Err != nil {
		row.Result = "failed"
		row.Error = trunc(redact.String(e.Err.Error()), 512)
	}
	if err := db.WithContext(context.WithoutCancel(ctx)).Create(&row).Error; err != nil {
		slog.Error("audit write failed", "err", err, "action", e.Action)
	}
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Diff returns {"field": {"from": x, "to": y}} for changed top-level JSON
// fields, with sensitive fields masked.
func Diff(before, after any) map[string]any {
	b := toMap(before)
	a := toMap(after)
	out := map[string]any{}
	keys := map[string]bool{}
	for k := range b {
		keys[k] = true
	}
	for k := range a {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		if k == "updated_at" || k == "created_at" {
			continue
		}
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		bv, av := b[k], a[k]
		if reflect.DeepEqual(bv, av) {
			continue
		}
		if redact.IsSensitiveKey(k) {
			out[k] = map[string]any{"changed": true}
			continue
		}
		out[k] = map[string]any{"from": redact.Value(bv), "to": redact.Value(av)}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func toMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}
