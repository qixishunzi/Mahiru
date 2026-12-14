// Package update shows versions and performs rolling agent upgrades. Xray is
// built into the agent (Mahiru fork), so upgrading the agent upgrades Xray.
// Agent downloads are verified with the checksum of the binary served by this
// panel.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/server"
	"mahiru/internal/version"
	"mahiru/pkg/id"
)

type module struct {
	d *deps.Deps
}

// Register mounts endpoints.
func Register(d *deps.Deps) {
	m := &module{d: d}
	a := d.Admin
	a.GET("/updates", auth.Perm("updates:read"), httpx.Handler(m.status))
	a.POST("/updates/agents", auth.Perm("updates:write"), httpx.Handler(m.upgradeAgents))
	a.DELETE("/updates/agents/rollout", auth.Perm("updates:write"), httpx.Handler(m.cancelRollout))
	a.GET("/updates/panel", auth.Perm("updates:read"), httpx.Handler(m.panelStatus))
	a.POST("/updates/panel", auth.Perm("updates:write"), httpx.Handler(m.panelUpdate))
	if d.Background != nil { // tests build the module without the panel's loops
		d.Background(m.watchRollouts)
	}
}

const agentUpgradeKind = agentproto.TaskAgentUpgrade

func (m *module) status(c *gin.Context) error {
	out := gin.H{"panel": gin.H{"current": version.Version, "commit": version.Commit, "built": version.BuildDate}}
	var servers []model.Server
	m.d.DB.Select("id", "name", "status", "agent_version", "capabilities").Order("name").Find(&servers)
	var rows []gin.H
	for _, s := range servers {
		r := gin.H{"server_id": s.ID, "name": s.Name, "status": s.Status, "agent_version": s.AgentVersion}
		for k, v := range s.Capabilities.V.Cores {
			r[k] = v.Version
		}
		rows = append(rows, r)
	}
	out["servers"] = rows
	out["rollout"] = m.loadRollout()
	out["agent_binaries"] = m.agentBinaries()
	out["agent_bundle"] = version.AgentBundle(m.d.Cfg.Agent.BinaryDir)
	httpx.OK(c, out)
	return nil
}

func (m *module) agentBinaries() map[string]string {
	out := map[string]string{}
	for _, arch := range []string{"amd64", "arm64"} {
		p := filepath.Join(m.d.Cfg.Agent.BinaryDir, "mahiru-agent-linux-"+arch)
		if f, err := os.Open(p); err == nil {
			h := sha256.New()
			io.Copy(h, f)
			f.Close()
			out[arch] = hex.EncodeToString(h.Sum(nil))
		}
	}
	return out
}

type upgradeInput struct {
	ServerIDs []string `json:"server_ids"`
	Kind      string   `json:"kind"`
	Version   string   `json:"version"`
	Parallel  int      `json:"parallel"` // servers upgraded at the same time (default 1 = rolling)
	Pin       bool     `json:"pin"`      // lock instances of this kind to the version
}

// rolling creates tasks so that at most `parallel` servers upgrade at once:
// task i depends on task i-parallel.
func (m *module) rolling(ctx context.Context, ids []string, parallel int, mk func(sid string) (string, map[string]any, error), by string) ([]*model.AgentTask, error) {
	if parallel <= 0 {
		parallel = 1
	}
	var tasks []*model.AgentTask
	for i, sid := range ids {
		kind, params, err := mk(sid)
		if err != nil {
			return tasks, err
		}
		var dep []string
		if i >= parallel {
			dep = []string{tasks[i-parallel].ID}
		}
		t, err := server.CreateTask(ctx, m.d, sid, kind, params, 900, 2, dep, by)
		if err != nil {
			return tasks, err
		}
		tasks = append(tasks, t)
	}
	return tasks, nil
}

func (m *module) upgradeAgents(c *gin.Context) error {
	var in upgradeInput
	if err := httpx.Bind(c, &in); err != nil {
		return err
	}
	bins := m.agentBinaries()
	if len(bins) == 0 {
		return httpx.BadRequest("no agent binaries in the panel's agent binary directory")
	}
	site := m.d.Settings.Site()
	base := strings.TrimSuffix(firstNon(site.AgentURL, site.PublicURL), "/")
	if base == "" {
		return httpx.BadRequest("configure the panel public URL first")
	}
	in.ServerIDs = dedupServerIDs(in.ServerIDs)
	if len(in.ServerIDs) == 0 {
		return httpx.InvalidField("server_ids", "at least one server is required")
	}
	mk := func(sid string) (string, map[string]any, error) {
		var s model.Server
		if err := m.d.DB.Select("id", "arch").Where("id = ?", sid).Take(&s).Error; err != nil {
			return "", nil, httpx.InvalidField("server_ids", "server not found")
		}
		arch := s.Arch
		if arch == "" {
			arch = "amd64"
		}
		sum, ok := bins[arch]
		if !ok {
			return "", nil, httpx.BadRequest("no agent binary for " + arch)
		}
		return agentproto.TaskAgentUpgrade, map[string]any{"url": base + "/api/agent/v1/download/mahiru-agent-linux-" + arch, "sha256": sum, "version": version.AgentBundle(m.d.Cfg.Agent.BinaryDir)}, nil
	}
	// every server is checked before any task exists: a bad id must not
	// leave the upgrade started on the servers before it
	params := map[string]map[string]any{}
	for _, sid := range in.ServerIDs {
		_, p, err := mk(sid)
		if err != nil {
			audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "updates.agents", ResourceType: "servers", Summary: fmt.Sprintf("%d 台服务器", len(in.ServerIDs)), Err: err})
			return err
		}
		params[sid] = p
	}
	if r := m.loadRollout(); r.Active() {
		m.step(c.Request.Context(), r, time.Now().UTC())
		if r = m.loadRollout(); r.Active() {
			return httpx.Conflict(errRolloutActive.Error())
		}
	}
	if len(in.ServerIDs) > 1 && in.Parallel == 0 {
		return m.startRollout(c, in.ServerIDs, params, bins)
	}
	tasks, err := m.rolling(c.Request.Context(), in.ServerIDs, in.Parallel, mk, auth.FromGin(c).ID)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "updates.agents", ResourceType: "servers", Summary: fmt.Sprintf("%d 台服务器", len(in.ServerIDs)), Err: err})
	if err != nil {
		return err
	}
	httpx.Created(c, tasks)
	return nil
}

// startRollout upgrades one server (an online one, in the given order) and
// leaves the others to the rollout once it is back healthy.
func (m *module) startRollout(c *gin.Context, ids []string, params map[string]map[string]any, sums map[string]string) error {
	first := ids[0]
	var online []string
	m.d.DB.Model(&model.Server{}).Where("id IN ? AND status = ?", ids, model.ServerOnline).Pluck("id", &online)
	for _, sid := range ids {
		if slices.Contains(online, sid) {
			first = sid
			break
		}
	}
	by := auth.FromGin(c).ID
	t, err := server.CreateTask(c.Request.Context(), m.d, first, agentUpgradeKind, params[first], 900, 2, nil, by)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "updates.agents", ResourceType: "servers",
		Summary: fmt.Sprintf("%d 台服务器，先升级 1 台", len(ids)), Err: err})
	if err != nil {
		return err
	}
	var name string
	m.d.DB.Model(&model.Server{}).Where("id = ?", first).Pluck("name", &name)
	r := &Rollout{ID: id.New("rol"), First: first, FirstName: name, FirstTask: t.ID, Sums: sums, State: RolloutFirst,
		Started: time.Now().UTC(), By: by, Params: map[string]map[string]any{}}
	for _, sid := range ids {
		if sid != first {
			r.Rest = append(r.Rest, sid)
			r.Params[sid] = params[sid]
		}
	}
	m.saveRollout(r)
	httpx.Created(c, gin.H{"tasks": []*model.AgentTask{t}, "rollout": r})
	return nil
}

func dedupServerIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (m *module) cancelRollout(c *gin.Context) error {
	r := m.loadRollout()
	if !r.Active() {
		return httpx.NotFound("active rollout")
	}
	now := time.Now().UTC()
	var taskIDs []string
	if r.FirstTask != "" {
		taskIDs = append(taskIDs, r.FirstTask)
	}
	taskIDs = append(taskIDs, r.RestTasks...)
	if len(taskIDs) > 0 {
		m.d.DB.Model(&model.AgentTask{}).
			Where("id IN ? AND status IN ?", taskIDs, []string{model.TaskQueued, model.TaskDispatched, model.TaskRunning}).
			Updates(map[string]any{"status": model.TaskCancelled, "error": "cancelled by administrator", "finished_at": now})
	}
	r.State, r.Error, r.Finished = RolloutFailed, "cancelled by administrator", &now
	m.saveRollout(r)
	audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "updates.agents.cancel", ResourceType: "servers", ResourceID: r.ID, Summary: "取消 Agent 滚动升级"})
	httpx.OK(c, r)
	return nil
}

func firstNon(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
