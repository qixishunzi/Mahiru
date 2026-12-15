package update

import (
	"context"
	"testing"
	"time"

	"mahiru/internal/model"
)

// The other servers start only after the first one is back with the new
// binary, Xray running, for the settle time; a failed first upgrade stops it.
func TestRolloutSteps(t *testing.T) {
	a := newTestApp(t)
	m := &module{d: a.d}
	db := a.d.DB
	ctx := context.Background()
	first := model.Server{Name: "hk", Arch: "amd64", Status: model.ServerOnline, AgentSHA256: "old"}
	other := model.Server{Name: "us", Arch: "amd64"}
	db.Create(&first)
	db.Create(&other)
	task := model.AgentTask{ServerID: first.ID, Kind: agentUpgradeKind, Status: model.TaskRunning}
	db.Create(&task)
	now := time.Now().UTC()
	r := &Rollout{ID: "rol_1", First: first.ID, FirstName: "hk", FirstTask: task.ID, Rest: []string{other.ID}, State: RolloutFirst,
		Sums: map[string]string{"amd64": "new"}, Started: now, By: "adm_root",
		Params: map[string]map[string]any{other.ID: {"url": "https://p/x", "sha256": "new", "version": "v1"}}}
	m.saveRollout(r)
	step := func(at time.Time) *Rollout {
		t.Helper()
		m.step(ctx, m.loadRollout(), at)
		return m.loadRollout()
	}
	if got := step(now); got.State != RolloutFirst {
		t.Fatalf("still upgrading: %s", got.State)
	}
	fin := now.Add(time.Second)
	db.Model(&task).Updates(map[string]any{"status": model.TaskSucceeded, "finished_at": fin})
	if got := step(now.Add(2 * time.Second)); got.State != RolloutVerifying {
		t.Fatalf("verifying: %s", got.State)
	}
	// the agent reported success before restarting: still the old binary
	if got := step(now.Add(10 * time.Second)); got.Healthy != nil {
		t.Fatal("old binary is not healthy")
	}
	hb := fin.Add(5 * time.Second)
	db.Model(&first).Updates(map[string]any{"agent_sha256": "new", "last_heartbeat_at": hb,
		"last_metrics": model.J(map[string]any{"cores": []any{map[string]any{"running": true}}})})
	if got := step(now.Add(20 * time.Second)); got.Healthy == nil || got.State != RolloutVerifying {
		t.Fatalf("healthy, settling: %+v", got)
	}
	if rolloutSettle != 5*time.Second {
		t.Fatalf("expected 5s rollout settle time, got %v", rolloutSettle)
	}
	var n int64
	// 4s into settling (< 5s): remaining servers still wait
	if got := step(now.Add(20*time.Second + 4*time.Second)); got.State != RolloutVerifying {
		t.Fatalf("expected still settling at 4s, got %+v", got)
	}
	db.Model(&model.AgentTask{}).Where("server_id = ?", other.ID).Count(&n)
	if n != 0 {
		t.Fatal("the others wait for the settle time")
	}
	got := step(now.Add(20*time.Second + rolloutSettle))
	db.Model(&model.AgentTask{}).Where("server_id = ?", other.ID).Count(&n)
	if got.State != RolloutRest || n != 1 || len(got.RestTasks) != 1 {
		t.Fatalf("the others start: %+v (%d tasks)", got, n)
	}
	db.Model(&model.AgentTask{}).Where("id = ?", got.RestTasks[0]).Update("status", model.TaskFailed)
	if got := step(now.Add(time.Minute)); got.State != RolloutDone || got.Failed != 1 {
		t.Fatalf("done with one failure: %+v", got)
	}

	// a failed first upgrade: the others never start
	task2 := model.AgentTask{ServerID: first.ID, Kind: agentUpgradeKind, Status: model.TaskFailed, Error: "checksum mismatch"}
	db.Create(&task2)
	r2 := *r
	r2.ID, r2.FirstTask, r2.State, r2.RestTasks, r2.Healthy, r2.VerifyFrom = "rol_2", task2.ID, RolloutFirst, nil, nil, nil
	m.saveRollout(&r2)
	before := n
	if got := step(now.Add(2 * time.Minute)); got.State != RolloutFailed || got.Error == "" {
		t.Fatalf("failed: %+v", got)
	}
	db.Model(&model.AgentTask{}).Where("server_id = ?", other.ID).Count(&n)
	if n != before {
		t.Fatal("no task for the others after a failure")
	}

	// back on time or not at all
	task3 := model.AgentTask{ServerID: first.ID, Kind: agentUpgradeKind, Status: model.TaskSucceeded}
	db.Create(&task3)
	db.Model(&first).Update("status", "offline")
	r3 := r2
	r3.ID, r3.FirstTask, r3.State = "rol_3", task3.ID, RolloutVerifying
	v := now
	r3.VerifyFrom = &v
	m.saveRollout(&r3)
	if got := step(now.Add(rolloutVerifyTimeout + time.Second)); got.State != RolloutFailed {
		t.Fatalf("timed out: %+v", got)
	}

	// RolloutRest with empty RestTasks marks failed instead of done
	r4 := r2
	r4.ID, r4.State, r4.Rest, r4.RestTasks, r4.Started = "rol_4", RolloutRest, []string{other.ID}, nil, now
	m.saveRollout(&r4)
	if got := step(now.Add(time.Minute)); got.State != RolloutFailed {
		t.Fatalf("empty RestTasks should fail, got %+v", got)
	}

	// RolloutRest whose tasks were deleted from DB marks failed instead of wedging forever
	r5 := r2
	r5.ID, r5.State, r5.Rest, r5.RestTasks, r5.Started = "rol_5", RolloutRest, []string{other.ID}, []string{"tsk_deleted_from_db"}, now
	m.saveRollout(&r5)
	if got := step(now.Add(time.Minute)); got.State != RolloutFailed {
		t.Fatalf("missing RestTasks in DB should fail, got %+v", got)
	}

	// Stuck rollout exceeding rolloutMaxTimeout auto-aborts
	task6 := model.AgentTask{ServerID: first.ID, Kind: agentUpgradeKind, Status: model.TaskRunning}
	db.Create(&task6)
	r6 := r2
	r6.ID, r6.FirstTask, r6.State, r6.Started = "rol_6", task6.ID, RolloutFirst, now
	m.saveRollout(&r6)
	if got := step(now.Add(rolloutMaxTimeout + time.Second)); got.State != RolloutFailed {
		t.Fatalf("rollout exceeding max timeout should fail, got %+v", got)
	}
}
