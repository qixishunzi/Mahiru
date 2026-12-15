// Package server manages servers, server groups, core instances, addresses,
// agent registration and structured agent tasks.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/agenthub"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/cascade"
	"mahiru/internal/core"
	"mahiru/internal/crud"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/quota"
	"mahiru/internal/tlspin"
	"mahiru/internal/version"
	"mahiru/pkg/redact"
)

type module struct{ d *deps.Deps }

// Register mounts server endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	// a deleted server's agent uninstalls itself (its nodes, inbounds and
	// credential are already gone with the server)
	d.Bus.Handle("resource.servers", func(ev events.Event) {
		if ch, ok := ev.Data.(events.ResourceChange); ok && ch.Op == "delete" && d.Hub != nil {
			d.Hub.Retire(ch.ID)
		}
	})
	d.Bus.Handle("task.done", func(ev events.Event) {
		if data, ok := ev.Data.(map[string]any); ok {
			if tid, _ := data["task_id"].(string); tid != "" {
				d.DB.Model(&model.AgentTask{}).Where("id = ? AND message = ?", tid, "started").Update("message", "")
			}
		}
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.ServerGroup]{
		Name: "server-groups", Perm: "servers",
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true},
			{Name: "description", Type: crud.TString, List: true},
			{Name: "sort", Type: crud.TInt, List: true, Sort: true},
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var ss []model.Server
			if err := db.Where("group_id = ?", id).Limit(50).Find(&ss).Error; err != nil {
				return nil, err
			}
			var out []httpx.Reference
			for _, s := range ss {
				out = append(out, httpx.Reference{Type: "servers", ID: s.ID, Name: s.Name})
			}
			return out, nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.Server]{
		Name: "servers", Perm: "servers", DefaultSort: "created_at desc",
		// node_count saves the server cards one request each; agent_latest is
		// the version POST /updates/agents installs (the panel's own agent
		// binary for the server's architecture, "" when the panel has none)
		Present: func(c *crud.Ctx, s *model.Server) any {
			var n int64
			c.DB.Model(&model.Node{}).Where("server_id = ?", s.ID).Count(&n)
			return presentServer(s, n, d.Cfg.Agent.BinaryDir)
		},
		PresentMany: func(c *crud.Ctx, items []model.Server) []any {
			return presentServers(c.DB, items, d.Cfg.Agent.BinaryDir)
		},
		Fields: []crud.Field{
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true, Sort: true, Group: "basic"},
			{Name: "group_id", Type: crud.TRef, Ref: "server-groups", List: true, Filter: true, Group: "basic"},
			{Name: "tags", Type: crud.TTags, List: true, Filter: true, Group: "basic"},
			{Name: "roles", Type: crud.TTags, Group: "basic"},
			{Name: "region", Type: crud.TString, List: true, Filter: true, Search: true, Group: "basic"},
			{Name: "country_code", Type: crud.TString, Group: "basic"},
			{Name: "remark", Type: crud.TText, Group: "basic"},
			{Name: "status", Type: crud.TEnum, Enum: []string{"pending", "online", "offline", "error"}, List: true, Filter: true, ReadOnly: true},
			{Name: "maintenance", Type: crud.TBool, List: true, Filter: true, Group: "basic"},
			{Name: "traffic_monitor", Type: crud.TBool, Filter: true, Group: "basic"},
			{Name: "comm_address", Type: crud.TString, Group: "network"},
			{Name: "public_ipv4", Type: crud.TString, List: true, Search: true, Group: "network"},
			{Name: "public_ipv6", Type: crud.TString, Search: true, Group: "network"},
			{Name: "port_range_start", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(65535), Group: "network"},
			{Name: "port_range_end", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(65535), Group: "network"},
			{Name: "bandwidth_mbps", Type: crud.TInt, Min: crud.I64(0), Group: "billing"},
			{Name: "monthly_quota_bytes", Type: crud.TBytes, Min: crud.I64(0), Group: "billing"},
			{Name: "quota_reset_day", Type: crud.TInt, Min: crud.I64(1), Max: crud.I64(28), Group: "billing"},
			{Name: "quota_mode", Type: crud.TEnum, Enum: quota.Modes, Group: "billing"},
			// editable: what the provider shows; the difference to the measured
			// usage is kept as this cycle's correction
			{Name: "quota_used_bytes", Type: crud.TBytes, Min: crud.I64(0), List: true, Group: "billing"},
			{Name: "quota_adjust_bytes", Type: crud.TBytes, ReadOnly: true},
			{Name: "expire_at", Type: crud.TTime, List: true, Sort: true, Group: "billing"},
			{Name: "renew_note", Type: crud.TString, Group: "billing"},
			{Name: "offline_grace_sec", Type: crud.TInt, Min: crud.I64(0), Group: "network"},
			{Name: "agent_version", Type: crud.TString, List: true, ReadOnly: true},
			{Name: "hostname", Type: crud.TString, ReadOnly: true},
			{Name: "os", Type: crud.TString, ReadOnly: true},
			{Name: "kernel", Type: crud.TString, ReadOnly: true},
			{Name: "arch", Type: crud.TString, ReadOnly: true},
			{Name: "cpu_model", Type: crud.TString, ReadOnly: true},
			{Name: "cpu_cores", Type: crud.TInt, ReadOnly: true},
			{Name: "mem_total", Type: crud.TBytes, ReadOnly: true},
			{Name: "disk_total", Type: crud.TBytes, ReadOnly: true},
			{Name: "last_heartbeat_at", Type: crud.TTime, List: true, ReadOnly: true, Sort: true},
			{Name: "connected_via", Type: crud.TString, ReadOnly: true},
			{Name: "desired_revision", Type: crud.TInt, ReadOnly: true},
			{Name: "applied_revision", Type: crud.TInt, ReadOnly: true},
			{Name: "last_apply_error", Type: crud.TText, ReadOnly: true},
			{Name: "capabilities", Type: crud.TJSON, ReadOnly: true, Hidden: true},
			{Name: "last_metrics", Type: crud.TJSON, ReadOnly: true, Hidden: true},
		},
		Defaults: func(c *crud.Ctx, s *model.Server) {
			s.Status, s.PortRangeStart, s.PortRangeEnd, s.QuotaResetDay, s.QuotaMode = model.ServerPending, 20000, 40000, 1, quota.ModeBoth
		},
		Validate: func(c *crud.Ctx, s *model.Server, old *model.Server) error {
			if s.PortRangeStart > 0 && s.PortRangeEnd > 0 && s.PortRangeStart > s.PortRangeEnd {
				return httpx.InvalidField("port_range_end", "must be >= port_range_start")
			}
			if s.QuotaMode == "" {
				s.QuotaMode = quota.ModeBoth
			}
			// a used figure typed in (the provider's) becomes this cycle's correction
			if old != nil && s.QuotaUsedBytes != old.QuotaUsedBytes {
				quota.Correct(c.DB, s, s.QuotaUsedBytes, time.Now())
			}
			// recording where users connect is a separate, explicit permission
			was := old != nil && old.TrafficMonitor
			if s.TrafficMonitor != was && !c.P.Has("traffic:monitor") {
				return httpx.Forbidden("switching traffic monitoring needs the traffic:monitor permission")
			}
			return nil
		},
		AfterSave: func(c *crud.Ctx, tx *gorm.DB, s *model.Server, old *model.Server) error {
			// counting rule or reset day changed: this cycle's usage again
			if old != nil && (old.QuotaMode != s.QuotaMode || old.QuotaResetDay != s.QuotaResetDay) && s.QuotaUsedBytes == old.QuotaUsedBytes {
				if err := quota.Refresh(tx, s.ID, time.Now()); err != nil {
					return err
				}
			}
			if (old != nil && old.TrafficMonitor) != s.TrafficMonitor {
				state := "关闭"
				if s.TrafficMonitor {
					state = "开启"
				}
				audit.Record(c.Context(), tx, audit.Entry{Action: "servers.traffic_monitor", ResourceType: "servers", ResourceID: s.ID,
					Summary: state + "流量监听：" + s.Name})
				d.Desired.Invalidate(s.ID)
			}
			// other servers reach this one (landing links, chains, routed
			// exits) at its address: they need new configurations too
			if old != nil && (old.CommAddress != s.CommAddress || old.PublicIPv4 != s.PublicIPv4 || old.PublicIPv6 != s.PublicIPv6) {
				d.Desired.InvalidateAll()
			}
			return nil
		},
		// its nodes, inbounds and standalone forward rules are deleted with it;
		// only what other servers build on them blocks
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			return cascade.ServerBlockersErr(db, id)
		},
		BeforeDelete: func(c *crud.Ctx, tx *gorm.DB, s *model.Server) error {
			others, err := cascade.DeleteServerContents(tx, s.ID)
			if err != nil {
				return err
			}
			d.Desired.Invalidate(others...)
			for _, t := range []any{&model.CoreInstance{}, &model.ServerInterface{}, &model.ServerAddress{}, &model.AgentCredential{},
				&model.RegistrationToken{}, &model.ConfigRevision{}, &model.WireGuardInterface{}} {
				if err := tx.Where("server_id = ?", s.ID).Delete(t).Error; err != nil {
					return err
				}
			}
			tx.Where("server_id = ?", s.ID).Delete(&model.ServerMetric{})
			return tx.Model(&model.AgentTask{}).Where("server_id = ? AND status IN ?", s.ID, []string{model.TaskQueued, model.TaskDispatched}).
				Update("status", model.TaskCancelled).Error
		},
		Batch: map[string]func(c *crud.Ctx, ids []string, payload json.RawMessage) (any, error){
			"maintenance_on": func(c *crud.Ctx, ids []string, _ json.RawMessage) (any, error) { return m.setMaintenance(c, ids, true) },
			"maintenance_off": func(c *crud.Ctx, ids []string, _ json.RawMessage) (any, error) {
				return m.setMaintenance(c, ids, false)
			},
			"resync": func(c *crud.Ctx, ids []string, _ json.RawMessage) (any, error) {
				d.Desired.Invalidate(ids...)
				return gin.H{"scheduled": len(ids)}, nil
			},
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.CoreInstance]{
		Name: "core-instances", Perm: "cores",
		Fields: []crud.Field{
			{Name: "server_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true, Immutable: true},
			{Name: "name", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "kind", Type: crud.TEnum, Enum: []string{"xray"}, Required: true, List: true, Filter: true, Immutable: true},
			{Name: "log_level", Type: crud.TEnum, Enum: []string{"debug", "info", "warning", "error", "none"}},
			{Name: "enabled", Type: crud.TBool, List: true, Filter: true},
			{Name: "status", Type: crud.TString, ReadOnly: true, List: true},
			{Name: "remark", Type: crud.TText},
		},
		Defaults: func(c *crud.Ctx, ci *model.CoreInstance) { ci.Kind, ci.Enabled, ci.LogLevel = "xray", true, "warning" },
		Validate: func(c *crud.Ctx, ci *model.CoreInstance, old *model.CoreInstance) error {
			// each agent embeds exactly one Xray
			var n int64
			q := c.DB.Model(&model.CoreInstance{}).Where("server_id = ?", ci.ServerID)
			if old != nil {
				q = q.Where("id <> ?", old.ID)
			}
			q.Count(&n)
			if n > 0 {
				return httpx.InvalidField("server_id", "this server already has its Xray instance")
			}
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var ibs []model.Inbound
			if err := db.Where("core_instance_id = ?", id).Limit(50).Find(&ibs).Error; err != nil {
				return nil, err
			}
			var out []httpx.Reference
			for _, x := range ibs {
				out = append(out, httpx.Reference{Type: "inbounds", ID: x.ID, Name: x.Name})
			}
			return out, nil
		},
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.ServerAddress]{
		Name: "server-addresses", Perm: "servers",
		Fields: []crud.Field{
			{Name: "server_id", Type: crud.TRef, Ref: "servers", Required: true, List: true, Filter: true, Immutable: true},
			{Name: "interface", Type: crud.TString, List: true},
			{Name: "address", Type: crud.TString, Required: true, List: true, Search: true},
			{Name: "family", Type: crud.TInt, List: true, Filter: true},
			{Name: "scope", Type: crud.TEnum, Enum: []string{"public", "private"}, List: true, Filter: true},
			{Name: "label", Type: crud.TString, List: true},
			{Name: "egress", Type: crud.TBool, List: true},
			{Name: "source", Type: crud.TString, List: true, ReadOnly: true, Filter: true},
		},
		Defaults: func(c *crud.Ctx, a *model.ServerAddress) { a.Source = "manual" },
	})
	crud.Register(d.Admin, d.CRUD(), &crud.Resource[model.AgentTask]{
		Name: "tasks", Perm: "tasks", ReadOnly: true,
		Present: func(c *crud.Ctx, t *model.AgentTask) any {
			return sanitizeTaskMessage(t)
		},
		Fields: []crud.Field{
			{Name: "server_id", Type: crud.TRef, Ref: "servers", List: true, Filter: true},
			{Name: "kind", Type: crud.TString, List: true, Filter: true, Search: true},
			{Name: "status", Type: crud.TEnum, Enum: []string{"queued", "dispatched", "running", "succeeded", "failed", "cancelled", "timeout"}, List: true, Filter: true},
			{Name: "progress", Type: crud.TInt, List: true},
			{Name: "message", Type: crud.TText, List: true},
			{Name: "error", Type: crud.TText},
			{Name: "result", Type: crud.TJSON},
			{Name: "params", Type: crud.TJSON},
			{Name: "attempts", Type: crud.TInt},
			{Name: "created_by", Type: crud.TString},
			{Name: "started_at", Type: crud.TTime, List: true, Sort: true},
			{Name: "finished_at", Type: crud.TTime, List: true, Sort: true},
		},
	})
	a := d.Admin
	a.POST("/servers/:id/registration-token", auth.Perm("servers:write"), httpx.Handler(m.registrationToken))
	a.POST("/servers/:id/rotate-credential", auth.Perm("servers:write"), httpx.Handler(m.rotateCredential))
	a.POST("/servers/:id/revoke-credential", auth.Perm("servers:write"), httpx.Handler(m.revokeCredential))
	a.POST("/servers/:id/resync", auth.Perm("servers:write"), httpx.Handler(m.resync))
	a.GET("/servers/:id/metrics", auth.Perm("servers:read"), httpx.Handler(m.metrics))
	a.GET("/servers/:id/state", auth.Perm("servers:read"), httpx.Handler(m.state))
	a.GET("/servers/:id/revisions", auth.Perm("servers:read"), httpx.Handler(m.revisions))
	a.POST("/servers/:id/revisions/:rev/rollback", auth.Perm("servers:write"), httpx.Handler(m.rollback))
	a.GET("/servers/:id/interfaces", auth.Perm("servers:read"), httpx.Handler(m.interfaces))
	a.GET("/servers/:id/bundle-preview", auth.Perm("servers:read"), httpx.Handler(m.bundlePreview))
	a.GET("/servers/:id/xray", auth.Perm("servers:read"), httpx.Handler(m.xraySettings))
	a.PUT("/servers/:id/xray", auth.Perm("servers:write"), httpx.Handler(m.saveXray))
	a.GET("/servers/:id/logs", auth.Perm("logs:read"), httpx.Handler(m.logs))
	a.POST("/servers/:id/tasks", auth.Perm("servers:exec_task"), httpx.Handler(m.createTask))
	a.POST("/tasks/:id/cancel", auth.Perm("tasks:write"), httpx.Handler(m.cancelTask))
	a.GET("/tasks/:id/events", auth.Perm("tasks:read"), m.taskEvents)
}

func (m *module) setMaintenance(c *crud.Ctx, ids []string, on bool) (any, error) {
	res := c.DB.Model(&model.Server{}).Where("id IN ?", ids).Update("maintenance", on)
	audit.Record(c.Context(), c.DB, audit.Entry{Action: "servers.maintenance", ResourceType: "servers", Summary: fmt.Sprintf("%s维护模式：%d 台服务器", map[bool]string{true: "开启", false: "关闭"}[on], len(ids))})
	m.d.Bus.Publish("resource.servers", map[string]any{"ids": ids})
	return gin.H{"updated": res.RowsAffected}, res.Error
}

func (m *module) server(c *gin.Context) (*model.Server, error) {
	var s model.Server
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (m *module) agentURL() string {
	site := m.d.Settings.Site()
	if site.AgentURL != "" {
		return site.AgentURL
	}
	return site.PublicURL
}

func (m *module) registrationToken(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	panel := m.agentURL()
	if panel == "" {
		return httpx.BadRequest("set the panel public URL or agent URL in system settings first")
	}
	p := auth.FromGin(c)
	tok, exp, err := m.d.Hub.CreateRegistrationToken(s.ID, p.ID, m.d.Cfg.Agent.RegistrationTTL)
	if err != nil {
		return err
	}
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "servers.registration_token", ResourceType: "servers", ResourceID: s.ID, Summary: s.Name})
	// run as root; no sudo: minimal images (Debian 13 cloud, containers) do not ship it
	base := strings.TrimSuffix(panel, "/")
	// downloaded to a private temp file and run with sh: Alpine has no bash
	// (the script installs it) and may lack curl (installed here with apk)
	cmd := installCommand(base, tok, "")
	// a panel serving a self-signed certificate is trusted by its key pin,
	// both by curl here and by the agent afterwards
	// (only when that address really presents it: behind a CDN or a proxy
	// with a public certificate, agents see that certificate instead)
	if strings.HasPrefix(base, "https://") && m.d.Cfg.TLS.CertFile != "" {
		if pin := tlspin.CachedSelfSignedPin(m.d.Cfg.TLS.CertFile); pin != "" && tlspin.ServedPin(base) == pin {
			cmd = installCommand(base, tok, pin)
		}
	}
	httpx.OK(c, gin.H{"token": tok, "expires_at": exp, "install_command": cmd})
	return nil
}

// installCommand is the one-line agent install command (pin: the panel's
// self-signed key pin, "" for a certificate curl trusts).
func installCommand(base, token, pin string) string {
	get := "curl -fsSL " + base + "/install-agent.sh"
	args := " --panel " + base + " --token " + token
	if pin != "" {
		get = "curl -fsSLk --pinnedpubkey '" + pin + "' " + base + "/install-agent.sh"
		args += " --pin '" + pin + "'"
	}
	return `command -v curl >/dev/null || apk add -q curl; f="$(mktemp)" && ` + get + ` -o "$f" && sh "$f"` + args + `; rm -f "$f"`
}

func (m *module) rotateCredential(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	err = m.d.Hub.RotateCredential(s.ID)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "servers.rotate_credential", ResourceType: "servers", ResourceID: s.ID, Summary: s.Name, Err: err})
	if err == agenthub.ErrOffline {
		return httpx.Conflict("the agent is offline; credentials can only be rotated while it is connected (or revoke and re-register)")
	}
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) revokeCredential(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	err = m.d.Hub.RevokeCredential(s.ID)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "servers.revoke_credential", ResourceType: "servers", ResourceID: s.ID, Summary: s.Name, Err: err})
	if err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

func (m *module) resync(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	rev, changed, err := m.d.Desired.Rebuild(c.Request.Context(), s.ID, "手动重新同步")
	if err != nil {
		return httpx.Wrap(422, "compile_failed", redact.String(err.Error()), err)
	}
	if !changed {
		// force re-delivery of the current revision; Latest overlays fresh Access
		// with a strictly monotonic Version so it never clobbers fresher state.
		if b, err := m.d.Desired.Latest(s.ID); err == nil && b != nil {
			m.d.Hub.PushDesired(s.ID, b)
		}
	}
	httpx.OK(c, gin.H{"revision": rev, "changed": changed})
	return nil
}

func rangeDur(s string) time.Duration {
	switch s {
	case "6h":
		return 6 * time.Hour
	case "24h":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	}
	return time.Hour
}

func (m *module) metrics(c *gin.Context) error {
	since := time.Now().UTC().Add(-rangeDur(c.DefaultQuery("range", "1h")))
	var rows []model.ServerMetric
	q := m.d.DB.Where("server_id = ? AND ts >= ?", c.Param("id"), since).Order("ts")
	if rangeDur(c.Query("range")) > 24*time.Hour {
		q = q.Where("bucket <> ?", "raw")
	}
	if err := q.Limit(5000).Find(&rows).Error; err != nil {
		return err
	}
	httpx.OK(c, rows)
	return nil
}

func (m *module) state(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	online, via := m.d.Hub.Online(s.ID)
	httpx.OK(c, gin.H{"desired_revision": s.DesiredRevision, "desired_digest": s.DesiredDigest, "applied_revision": s.AppliedRevision,
		"applied_digest": s.AppliedDigest, "in_sync": s.DesiredDigest != "" && s.DesiredDigest == s.AppliedDigest,
		"last_apply_error": s.LastApplyError, "online": online, "connected_via": via, "last_heartbeat_at": s.LastHeartbeatAt})
	return nil
}

func (m *module) revisions(c *gin.Context) error {
	var rows []model.ConfigRevision
	if err := m.d.DB.Where("server_id = ?", c.Param("id")).Order("revision desc").Limit(50).Find(&rows).Error; err != nil {
		return err
	}
	httpx.OK(c, rows)
	return nil
}

func (m *module) rollback(c *gin.Context) error {
	rev, err := strconv.ParseInt(c.Param("rev"), 10, 64)
	if err != nil {
		return httpx.BadRequest("invalid revision")
	}
	r, err := m.d.Desired.Rollback(c.Request.Context(), c.Param("id"), rev)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "servers.rollback", ResourceType: "servers", ResourceID: c.Param("id"),
		Summary: fmt.Sprintf("回滚到版本 %d", rev), Err: err})
	if err != nil {
		return err
	}
	httpx.OK(c, r)
	return nil
}

func (m *module) interfaces(c *gin.Context) error {
	var rows []model.ServerInterface
	if err := m.d.DB.Where("server_id = ?", c.Param("id")).Order("name").Find(&rows).Error; err != nil {
		return err
	}
	httpx.OK(c, rows)
	return nil
}

// bundlePreview compiles the desired state without storing it, with secrets masked.
func (m *module) bundlePreview(c *gin.Context) error {
	b, warnings, err := m.d.Desired.Build(c.Request.Context(), c.Param("id"))
	if err != nil {
		return httpx.Wrap(422, "compile_failed", redact.String(err.Error()), err)
	}
	raw, _ := json.Marshal(b)
	var v map[string]any
	json.Unmarshal(raw, &v)
	// configs are JSON strings inside cores: mask credentials inside them too
	httpx.OK(c, gin.H{"bundle": desired.Redact(v), "warnings": warnings})
	return nil
}

func (m *module) logs(c *gin.Context) error {
	httpx.OK(c, gin.H{"lines": m.d.Hub.Logs(c.Param("id"))})
	return nil
}

type taskInput struct {
	Kind        string         `json:"kind"`
	Params      map[string]any `json:"params"`
	TimeoutSec  int            `json:"timeout_sec"`
	MaxAttempts int            `json:"max_attempts"`
	DependsOn   []string       `json:"depends_on"`
}

func (m *module) createTask(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	var in taskInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	t, err := CreateTask(c.Request.Context(), m.d, s.ID, in.Kind, in.Params, in.TimeoutSec, in.MaxAttempts, in.DependsOn, auth.FromGin(c).ID)
	if err != nil {
		return err
	}
	httpx.Created(c, t)
	return nil
}

func isTerminalTaskStatus(status string) bool {
	switch status {
	case model.TaskSucceeded, model.TaskFailed, model.TaskCancelled, model.TaskTimeout:
		return true
	}
	return false
}

func sanitizeTaskMessage(t *model.AgentTask) *model.AgentTask {
	if t != nil && t.Message == "started" && isTerminalTaskStatus(t.Status) {
		cp := *t
		cp.Message = ""
		return &cp
	}
	return t
}

// CreateTask validates, stores and dispatches a structured task.
func CreateTask(ctx context.Context, d *deps.Deps, serverID, kind string, params map[string]any, timeout, attempts int, dependsOn []string, by string) (*model.AgentTask, error) {
	if !agentproto.ValidTaskKind(kind) {
		return nil, httpx.InvalidField("kind", "task kind is not in the whitelist")
	}
	if kind == agentproto.TaskRealityProbe {
		if d.Hub == nil {
			return nil, httpx.BadRequest("server is offline")
		}
		if on, _ := d.Hub.Online(serverID); !on {
			return nil, httpx.BadRequest("server is offline")
		}
	}
	if timeout <= 0 {
		timeout = 600
	}
	if attempts <= 0 {
		attempts = 1
	}
	t := &model.AgentTask{ServerID: serverID, Kind: kind, Params: model.J(params), Status: model.TaskQueued, TimeoutSec: timeout,
		MaxAttempts: attempts, DependsOn: model.J(dependsOn), CreatedBy: by}
	if err := d.DB.Create(t).Error; err != nil {
		return nil, err
	}
	if len(dependsOn) == 0 && d.Hub != nil {
		if err := d.Hub.DispatchTask(t); err == nil {
			t.Status = model.TaskDispatched
		} else if kind == agentproto.TaskRealityProbe {
			d.DB.Delete(t)
			return nil, httpx.BadRequest("server is offline")
		}
	}
	audit.Record(ctx, d.DB, audit.Entry{Action: "tasks.create", ResourceType: "tasks", ResourceID: t.ID, Summary: serverNameOf(d.DB, serverID) + " · " + TaskKindName(kind)})
	if d.Bus != nil {
		d.Bus.Publish("task.progress", map[string]any{"task_id": t.ID, "server_id": serverID, "status": t.Status, "kind": kind})
	}
	return t, nil
}

func (m *module) cancelTask(c *gin.Context) error {
	var t model.AgentTask
	if err := m.d.DB.Where("id = ?", c.Param("id")).Take(&t).Error; err != nil {
		return err
	}
	if isTerminalTaskStatus(t.Status) {
		return httpx.Conflict("task already finished")
	}
	if m.d.Hub != nil {
		_ = m.d.Hub.CancelTask(&t)
	}
	now := time.Now().UTC()
	upd := map[string]any{"status": model.TaskCancelled, "finished_at": now}
	if t.Message == "started" {
		upd["message"] = ""
	}
	m.d.DB.Model(&t).Updates(upd)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "tasks.cancel", ResourceType: "tasks", ResourceID: t.ID})
	httpx.NoContent(c)
	return nil
}

// taskEvents streams progress of one task via SSE.
func (m *module) taskEvents(c *gin.Context) {
	id := c.Param("id")
	ch, cancel := m.d.Bus.Subscribe("task.progress", 64)
	defer cancel()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	var t model.AgentTask
	if m.d.DB.Where("id = ?", id).Take(&t).Error == nil {
		b, _ := json.Marshal(sanitizeTaskMessage(&t))
		fmt.Fprintf(c.Writer, "event: snapshot\ndata: %s\n\n", b)
		c.Writer.Flush()
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	c.Stream(func(w io.Writer) bool {
		select {
		case <-c.Request.Context().Done():
			return false
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			return true
		case ev := <-ch:
			data, ok := ev.Data.(map[string]any)
			if !ok || data["task_id"] != id {
				return true
			}
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: progress\ndata: %s\n\n", b)
			st, _ := data["status"].(string)
			return st != model.TaskSucceeded && st != model.TaskFailed && st != model.TaskCancelled && st != model.TaskTimeout
		}
	})
}

// EnsureXray returns the server's Xray instance, creating it when the server
// has none yet (each agent embeds exactly one Xray).
func EnsureXray(db *gorm.DB, serverID string) (*model.CoreInstance, error) {
	var ci model.CoreInstance
	err := db.Where("server_id = ?", serverID).Order("created_at").Take(&ci).Error
	if err == nil {
		return &ci, nil
	}
	if !model.IsNotFound(err) {
		return nil, err
	}
	ci = model.CoreInstance{ServerID: serverID, Name: "xray", Kind: "xray", LogLevel: "warning", Enabled: true}
	if err := db.Create(&ci).Error; err != nil {
		return nil, err
	}
	return &ci, nil
}

type serverView struct {
	*model.Server
	NodeCount    int64  `json:"node_count"`
	AgentLatest  string `json:"agent_latest"`
	AgentCurrent *bool  `json:"agent_current"`
}

func presentServer(s *model.Server, nodeCount int64, binaryDir string) serverView {
	// agent_current: the agent runs exactly the binary the panel ships
	// (versions alone cannot tell builds of one version apart); null
	// when either checksum is unknown
	var current *bool
	if sum := AgentBinarySum(binaryDir, s.Arch); sum != "" && s.AgentSHA256 != "" {
		v := sum == s.AgentSHA256
		current = &v
	}
	return serverView{
		Server:       s,
		NodeCount:    nodeCount,
		AgentLatest:  agentLatest(binaryDir, s.Arch),
		AgentCurrent: current,
	}
}

func presentServers(db *gorm.DB, items []model.Server, binaryDir string) []any {
	if len(items) == 0 {
		return []any{}
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	var rows []struct {
		ServerID string
		Count    int64
	}
	db.Model(&model.Node{}).
		Where("server_id IN ?", ids).
		Select("server_id, COUNT(*) AS count").
		Group("server_id").
		Scan(&rows)
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.ServerID] = r.Count
	}
	// Deduplicate agent binary sum / version lookups per architecture in this batch.
	archSums := map[string]string{}
	archLatest := map[string]string{}
	out := make([]any, len(items))
	for i := range items {
		s := &items[i]
		arch := s.Arch
		if arch == "" {
			arch = "amd64"
		}
		sum, ok := archSums[arch]
		if !ok {
			sum = AgentBinarySum(binaryDir, arch)
			archSums[arch] = sum
		}
		latest, ok := archLatest[arch]
		if !ok {
			latest = agentLatest(binaryDir, arch)
			archLatest[arch] = latest
		}
		var current *bool
		if sum != "" && s.AgentSHA256 != "" {
			v := sum == s.AgentSHA256
			current = &v
		}
		out[i] = serverView{
			Server:       s,
			NodeCount:    counts[s.ID],
			AgentLatest:  latest,
			AgentCurrent: current,
		}
	}
	return out
}

// agentLatest is the agent version the panel can install on arch ("" when it
// has no agent binary for it).
func agentLatest(dir, arch string) string {
	if arch == "" {
		arch = "amd64"
	}
	if dir == "" {
		return ""
	}
	if st, err := os.Stat(filepath.Join(dir, "mahiru-agent-linux-"+arch)); err != nil || st.IsDir() {
		return ""
	}
	return version.AgentBundle(dir)
}

var binSums struct {
	sync.Mutex
	m map[string]binSum
}

type binSum struct {
	size int64
	mod  time.Time
	sum  string
}

// AgentBinarySum is the SHA-256 of the agent binary the panel ships for an
// architecture ("" when it has none), recomputed only when the file changes.
func AgentBinarySum(dir, arch string) string {
	if arch == "" {
		arch = "amd64"
	}
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "mahiru-agent-linux-"+arch)
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return ""
	}
	binSums.Lock()
	defer binSums.Unlock()
	if c, ok := binSums.m[p]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.sum
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	if binSums.m == nil {
		binSums.m = map[string]binSum{}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	binSums.m[p] = binSum{size: st.Size(), mod: st.ModTime(), sum: sum}
	return sum
}

func serverNameOf(db *gorm.DB, id string) string {
	var s model.Server
	if db.Select("name").Where("id = ?", id).Take(&s).Error == nil && s.Name != "" {
		return s.Name
	}
	return "（已删除）"
}

// taskKindNames are the Chinese names of agent task kinds, for audit summaries.
var taskKindNames = map[string]string{
	"core.install": "安装内核", "core.uninstall": "卸载内核", "core.restart": "重启内核", "core.stop": "停止内核", "core.start": "启动内核", "dns.detect": "检测 DNS",
	"service.reload": "重载服务", "nginx.install": "安装 Nginx", "speedtest.run": "测速", "probe.egress": "出口探测",
	"diag.traceroute": "路由追踪", "diag.mtr": "MTR 诊断", "agent.upgrade": "升级 Agent", "logs.tail": "查看日志",
	"outbound.test": "测试出口", "reality.probe": "检测 REALITY 目标",
}

// TaskKindName names a task kind in Chinese (the code itself when unknown).
func TaskKindName(kind string) string {
	if n, ok := taskKindNames[kind]; ok {
		return n
	}
	return kind
}

// xrayView is 服务器 → Xray → 配置: the server's Xray settings and state.
type xrayView struct {
	InstanceID string         `json:"instance_id"` // "" until the server has its Xray
	LogLevel   string         `json:"log_level"`
	Metrics    bool           `json:"metrics"`
	GRPC       bool           `json:"grpc"`
	DNSMode    string         `json:"dns_mode"`
	Overrides  map[string]any `json:"overrides"`
	// Manage: the agent can stop Xray for good, run metrics / gRPC and DNS auto (agent 0.1.1+)
	Manage      bool   `json:"manage"`
	MetricsAddr string `json:"metrics_addr"`
	GRPCAddr    string `json:"grpc_addr"`
	// DNSPolicy: a DNS policy applies to this server (DNS mode then does not)
	DNSPolicy bool `json:"dns_policy"`
	Core      any  `json:"core"` // the agent's last report of Xray (running, version, stopped…)
	DNS       any  `json:"dns"`  // the agent's last check of the server's resolver
}

func (m *module) xrayView(s *model.Server) xrayView {
	v := xrayView{LogLevel: "warning", DNSMode: "auto", Overrides: map[string]any{}, Manage: s.Capabilities.V.XrayManage}
	var ci model.CoreInstance
	if m.d.DB.Where("server_id = ?", s.ID).Order("created_at").Take(&ci).Error == nil {
		v.InstanceID, v.LogLevel, v.Metrics, v.GRPC = ci.ID, ci.LogLevel, ci.Metrics, ci.GRPC
		if ci.DNSMode != "" {
			v.DNSMode = ci.DNSMode
		}
		if ci.Overrides.V != nil {
			v.Overrides = ci.Overrides.V
		}
	}
	port := ci.APIPort
	if port == 0 {
		port = core.XrayAPIPort
	}
	v.MetricsAddr, v.GRPCAddr = fmt.Sprintf("127.0.0.1:%d", core.XrayMetricsPort), fmt.Sprintf("127.0.0.1:%d", port)
	var n int64
	q := m.d.DB.Model(&model.DNSPolicy{}).Where("enabled = ?", true)
	if v.InstanceID != "" {
		q = q.Where("scope = 'global' OR (scope = 'server' AND scope_id = ?) OR (scope = 'core_instance' AND scope_id = ?)", s.ID, v.InstanceID)
	} else {
		q = q.Where("scope = 'global' OR (scope = 'server' AND scope_id = ?)", s.ID)
	}
	q.Count(&n)
	v.DNSPolicy = n > 0
	if lm := s.LastMetrics.V; lm != nil {
		if cs, ok := lm["cores"].([]any); ok && len(cs) > 0 {
			v.Core = cs[0]
		}
		v.DNS = lm["dns"]
	}
	return v
}

func (m *module) xraySettings(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	httpx.OK(c, m.xrayView(s))
	return nil
}

type xrayInput struct {
	LogLevel  *string         `json:"log_level"`
	Metrics   *bool           `json:"metrics"`
	GRPC      *bool           `json:"grpc"`
	DNSMode   *string         `json:"dns_mode"`
	Overrides *map[string]any `json:"overrides"`
}

// saveXray changes the server's Xray settings (only the fields sent),
// creating its Xray instance when it has none yet.
func (m *module) saveXray(c *gin.Context) error {
	s, err := m.server(c)
	if err != nil {
		return err
	}
	var in xrayInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	if in.LogLevel != nil && !slices.Contains([]string{"debug", "info", "warning", "error", "none"}, *in.LogLevel) {
		return httpx.InvalidField("log_level", "must be debug, info, warning, error or none")
	}
	if in.DNSMode != nil && *in.DNSMode != "auto" && *in.DNSMode != "system" {
		return httpx.InvalidField("dns_mode", "must be auto or system")
	}
	if in.Overrides != nil {
		if *in.Overrides == nil {
			*in.Overrides = map[string]any{}
		}
		if err := core.ValidateXrayOverrides(*in.Overrides); err != nil {
			return httpx.InvalidField("overrides", err.Error())
		}
	}
	var ci model.CoreInstance
	err = m.d.DB.Transaction(func(tx *gorm.DB) error {
		if tx.Where("server_id = ?", s.ID).Order("created_at").Take(&ci).Error != nil {
			ci = model.CoreInstance{ServerID: s.ID, Name: "xray", Kind: "xray", LogLevel: "warning", Enabled: true, DNSMode: "auto"}
		}
		if in.LogLevel != nil {
			ci.LogLevel = *in.LogLevel
		}
		if in.Metrics != nil {
			ci.Metrics = *in.Metrics
		}
		if in.GRPC != nil {
			ci.GRPC = *in.GRPC
		}
		if in.DNSMode != nil {
			ci.DNSMode = *in.DNSMode
		}
		if in.Overrides != nil {
			ci.Overrides = model.J(*in.Overrides)
		}
		return tx.Save(&ci).Error
	})
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "servers.xray", ResourceType: "servers", ResourceID: s.ID, Summary: s.Name, Err: err})
	if err != nil {
		return err
	}
	m.d.Desired.Invalidate(s.ID)
	httpx.OK(c, m.xrayView(s))
	return nil
}
