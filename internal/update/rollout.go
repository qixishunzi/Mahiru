package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"mahiru/internal/model"
	"mahiru/internal/server"
)

// Agent upgrades go one server first: once it is back with the new binary
// (its checksum, reported when it connects), Xray running, and it has stayed
// online for a while, every other server upgrades at once. If the first one
// fails or does not come back, the others are left alone. The rollout is
// kept in the settings table, so a panel restart picks it up again.

const (
	rolloutKey = "agent_rollout"
	// the first server must stay healthy this long before the others start
	rolloutSettle = 5 * time.Second
	// and come back within this long after its upgrade task finished
	rolloutVerifyTimeout = 5 * time.Minute
	// maximum lifetime of an active rollout before auto-aborting
	rolloutMaxTimeout = 30 * time.Minute
)

// Rollout states.
const (
	RolloutFirst     = "first"     // the first server is upgrading
	RolloutVerifying = "verifying" // waiting for it to come back healthy
	RolloutRest      = "rest"      // the other servers are upgrading
	RolloutDone      = "done"
	RolloutFailed    = "failed"
)

// Rollout is an agent upgrade across servers.
type Rollout struct {
	ID         string            `json:"id"`
	First      string            `json:"first"` // server id
	FirstName  string            `json:"first_name"`
	FirstTask  string            `json:"first_task"`
	Rest       []string          `json:"rest"`
	RestTasks  []string          `json:"rest_tasks,omitempty"`
	Sums       map[string]string `json:"sums"` // arch -> sha256 of the binary handed out
	State      string            `json:"state"`
	Error      string            `json:"error,omitempty"`
	Failed     int               `json:"failed,omitempty"` // other servers whose upgrade failed
	Started    time.Time         `json:"started"`
	VerifyFrom *time.Time        `json:"verify_from,omitempty"`
	Healthy    *time.Time        `json:"healthy_since,omitempty"`
	Finished   *time.Time        `json:"finished,omitempty"`
	By         string            `json:"by"`
	// the task each remaining server gets (built when the rollout started)
	Params map[string]map[string]any `json:"params"`
}

// Active reports whether the rollout is still going.
func (r *Rollout) Active() bool {
	return r != nil && (r.State == RolloutFirst || r.State == RolloutVerifying || r.State == RolloutRest)
}

func (m *module) loadRollout() *Rollout {
	var raw json.RawMessage
	if err := m.d.Settings.Get(rolloutKey, &raw); err != nil || len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var r Rollout
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		return nil
	}
	return &r
}

func (m *module) saveRollout(r *Rollout) {
	if err := m.d.Settings.Set(rolloutKey, r); err != nil {
		slog.Warn("saving the agent rollout failed", "err", err)
	}
	m.d.Bus.Publish("updates.rollout", r)
}

// watchRollouts moves the rollout on every second while active.
func (m *module) watchRollouts(ctx context.Context) {
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if r := m.loadRollout(); r.Active() {
			m.step(ctx, r, time.Now().UTC())
		}
	}
}

// step advances r as far as the servers' state allows.
func (m *module) step(ctx context.Context, r *Rollout, now time.Time) {
	if r == nil || !r.Active() {
		return
	}
	fail := func(msg string) {
		r.State, r.Error, r.Finished = RolloutFailed, msg, &now
		m.saveRollout(r)
	}
	if !r.Started.IsZero() && now.Sub(r.Started) > rolloutMaxTimeout {
		fail("agent rollout timed out")
		return
	}
	switch r.State {
	case RolloutFirst:
		var t model.AgentTask
		if err := m.d.DB.Select("id", "status", "error", "finished_at").Where("id = ?", r.FirstTask).Take(&t).Error; err != nil {
			fail("the first server's upgrade task is gone")
			return
		}
		switch t.Status {
		case model.TaskSucceeded:
			from := now
			if t.FinishedAt != nil {
				from = *t.FinishedAt
			}
			r.State, r.VerifyFrom = RolloutVerifying, &from
			m.saveRollout(r)
		case model.TaskFailed, model.TaskTimeout, model.TaskCancelled:
			fail(fmt.Sprintf("%s: upgrade %s %s", r.FirstName, t.Status, t.Error))
		}
	case RolloutVerifying:
		ok, why := m.healthy(r, r.First)
		switch {
		case ok && r.Healthy == nil:
			r.Healthy = &now
			m.saveRollout(r)
		case ok && now.Sub(*r.Healthy) >= rolloutSettle:
			if len(r.Rest) == 0 {
				r.State, r.Finished = RolloutDone, &now
				m.saveRollout(r)
				return
			}
			r.State = RolloutRest
			for _, sid := range r.Rest {
				t, err := server.CreateTask(ctx, m.d, sid, agentUpgradeKind, r.Params[sid], 900, 2, nil, r.By)
				if err != nil {
					r.Failed++
					continue
				}
				r.RestTasks = append(r.RestTasks, t.ID)
			}
			if len(r.RestTasks) == 0 {
				fail("failed to create upgrade tasks for remaining servers")
				return
			}
			m.saveRollout(r)
		case !ok && r.Healthy != nil:
			r.Healthy = nil
			m.saveRollout(r)
		}
		if r.State == RolloutVerifying && r.VerifyFrom != nil && now.Sub(*r.VerifyFrom) > rolloutVerifyTimeout {
			fail(fmt.Sprintf("%s did not come back healthy after the upgrade: %s", r.FirstName, why))
		}
	case RolloutRest:
		if len(r.RestTasks) == 0 {
			fail("no upgrade tasks exist for remaining servers")
			return
		}
		var tasks []model.AgentTask
		m.d.DB.Select("id", "status").Where("id IN ?", r.RestTasks).Find(&tasks)
		if len(tasks) == 0 {
			fail("the remaining servers' upgrade tasks are gone")
			return
		}
		// Any missing DB task row counts as finished + failed so the rollout cannot wedge.
		missing := len(r.RestTasks) - len(tasks)
		done, failed := missing, missing
		for _, t := range tasks {
			switch t.Status {
			case model.TaskSucceeded:
				done++
			case model.TaskFailed, model.TaskTimeout, model.TaskCancelled:
				done++
				failed++
			}
		}
		if done == len(r.RestTasks) {
			r.State, r.Finished = RolloutDone, &now
			r.Failed += failed
			m.saveRollout(r)
		}
	}
}

// healthy tells whether a server runs the new agent: online, reconnected
// after its upgrade with the binary the panel handed out, Xray running.
func (m *module) healthy(r *Rollout, sid string) (bool, string) {
	var s model.Server
	if err := m.d.DB.Select("id", "status", "arch", "agent_sha256", "last_heartbeat_at", "last_metrics").Where("id = ?", sid).Take(&s).Error; err != nil {
		return false, "server not found"
	}
	arch := s.Arch
	if arch == "" {
		arch = "amd64"
	}
	switch {
	case s.Status != model.ServerOnline:
		return false, "offline"
	case r.Sums[arch] != "" && s.AgentSHA256 != r.Sums[arch]:
		return false, "still running the previous agent"
	case s.LastHeartbeatAt == nil || (r.VerifyFrom != nil && !s.LastHeartbeatAt.After(*r.VerifyFrom)):
		return false, "no heartbeat since the upgrade"
	}
	cores, _ := s.LastMetrics.V["cores"].([]any)
	for _, c := range cores {
		if cm, _ := c.(map[string]any); cm != nil {
			if running, _ := cm["running"].(bool); !running {
				msg, _ := cm["error"].(string)
				return false, "Xray is not running " + msg
			}
		}
	}
	return true, ""
}

var errRolloutActive = errors.New("an agent upgrade is still in progress")
