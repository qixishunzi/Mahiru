package desired

import (
	"reflect"

	"mahiru/internal/events"
)

// serverScoped resources invalidate only the server they belong to.
// Note: "inbounds" is intentionally NOT serverScoped because entry servers
// reference landing servers' inbounds via OutboundLanding / OutboundNode / ForwardRule.
var serverScoped = map[string]bool{
	"servers": true, "core-instances": true, "forward-rules": true, "wireguard-interfaces": true,
	"nginx-services": true, "server-addresses": true,
}

// ignored resources never affect desired state.
var ignored = map[string]bool{
	"admins": true, "roles": true, "api-tokens": true, "announcements": true, "alert-rules": true, "notification-channels": true,
	"tasks": true, "subscriptions": true, "subscription-templates": true, "speedtest-tasks": true, "server-groups": true,
	"external-subscriptions": true, "domains": true, "dns-records": true, "dns-providers": true, "backups": true,
}

func serverIDOf(v any) string {
	if v == nil {
		return ""
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return ""
	}
	if rv.Type().Name() == "Server" {
		if f := rv.FieldByName("ID"); f.IsValid() {
			return f.String()
		}
	}
	f := rv.FieldByName("ServerID")
	if !f.IsValid() {
		return ""
	}
	if f.Kind() == reflect.Pointer {
		if f.IsNil() {
			return ""
		}
		f = f.Elem()
	}
	if f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

// Watch subscribes the builder to resource changes.
func (b *Builder) Watch(bus *events.Bus) {
	bus.Handle("resource.", func(ev events.Event) {
		ch, ok := ev.Data.(events.ResourceChange)
		if !ok {
			// domain services publish map payloads; rebuild everything to be safe
			if ev.Topic == "resource.users" {
				b.PushAccessNow()
			}
			b.InvalidateAll()
			return
		}
		if ignored[ch.Resource] {
			return
		}
		if serverScoped[ch.Resource] {
			ids := []string{serverIDOf(ch.Before), serverIDOf(ch.After)}
			if ch.Resource == "servers" && ch.Op == "delete" {
				return
			}
			any := false
			for _, id := range ids {
				if id != "" {
					b.Invalidate(id)
					any = true
				}
			}
			if any {
				return
			}
		}
		if ch.Resource == "users" {
			b.PushAccessNow()
		}
		b.InvalidateAll()
	})
	// access changes (entitlements, traffic exhaustion, user status) affect all servers
	bus.Handle("access.changed", func(events.Event) {
		b.PushAccessNow()
		b.InvalidateAll()
	})
	// limited user traffic billed: refresh remaining budgets across servers promptly
	bus.Handle("traffic.billed", func(events.Event) { b.ScheduleAccessRefresh() })
	// site settings feed every server (offline budget, default 自动限速 rules)
	bus.Handle("settings.site", func(events.Event) {
		b.PushAccessNow()
		b.InvalidateAll()
	})
}
