package access

import (
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/model"
)

func ent(up int64, conns int, override *int64) *model.UserEntitlement {
	e := &model.UserEntitlement{Snapshot: model.J(model.PlanSnapshot{SpeedUpBps: up, SpeedDownBps: up, ConnLimit: conns})}
	if override != nil {
		e.Overrides = model.J(model.EntitlementOverrides{SpeedUpBps: override})
	}
	return e
}

func TestEffectiveLimit(t *testing.T) {
	u := &model.User{}
	// most permissive of the plans
	got := EffectiveLimit(u, []*model.UserEntitlement{ent(10_000_000, 3, nil), ent(50_000_000, 5, nil)})
	if got != (agentproto.UserLimit{UpBps: 50_000_000, DownBps: 50_000_000, MaxConns: 5}) {
		t.Fatalf("got %+v", got)
	}
	// an unlimited plan makes the user unlimited
	if got := EffectiveLimit(u, []*model.UserEntitlement{ent(10_000_000, 3, nil), ent(0, 0, nil)}); got != (agentproto.UserLimit{}) {
		t.Fatalf("unlimited plan must win, got %+v", got)
	}
	// entitlement override beats its snapshot
	v := int64(1_000_000)
	if got := EffectiveLimit(u, []*model.UserEntitlement{ent(10_000_000, 0, &v)}); got.UpBps != 1_000_000 || got.DownBps != 10_000_000 {
		t.Fatalf("override ignored: %+v", got)
	}
	// user-level value wins over everything
	u.SpeedDownBps, u.DeviceLimit = 2_000_000, 2
	if got := EffectiveLimit(u, []*model.UserEntitlement{ent(0, 0, nil)}); got.DownBps != 2_000_000 || got.MaxIPs != 2 || got.UpBps != 0 {
		t.Fatalf("user level must win: %+v", got)
	}
}

func TestEffectiveNodeLimitChain(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }
	in := func(v int) *int { return &v }
	plan := ent(100_000_000, 200, nil) // 100 Mbps, 200 connections
	plan.Snapshot.V.NodeLimits = map[string]model.NodeLimitOverride{"hk": {SpeedBps: i64(30_000_000)}, "jp": {ConnLimit: in(0)}}
	ents := []*model.UserEntitlement{plan}
	u := &model.User{}

	// plan general: same as the user's general limit, no quota of its own
	if l, differs := EffectiveNodeLimit(u, ents, ents, "us"); differs || l.DownBps != 100_000_000 || l.MaxConns != 200 {
		t.Fatalf("us: %+v %v", l, differs)
	}
	// plan per node
	if l, differs := EffectiveNodeLimit(u, ents, ents, "hk"); !differs || l.DownBps != 30_000_000 || l.UpBps != 30_000_000 || l.MaxConns != 200 {
		t.Fatalf("hk: %+v %v", l, differs)
	}
	// 0 on the node = explicitly unlimited
	if l, differs := EffectiveNodeLimit(u, ents, ents, "jp"); !differs || l.MaxConns != 0 || l.DownBps != 100_000_000 {
		t.Fatalf("jp: %+v %v", l, differs)
	}
	// the user's general value beats the plan's node value
	u.SpeedDownBps = 50_000_000
	if l, _ := EffectiveNodeLimit(u, ents, ents, "hk"); l.DownBps != 50_000_000 || l.UpBps != 30_000_000 {
		t.Fatalf("user general: %+v", l)
	}
	// the user's own node value beats everything
	u.NodeLimits = model.J(map[string]model.NodeLimitOverride{"hk": {SpeedBps: i64(0), ConnLimit: in(10)}})
	if l, differs := EffectiveNodeLimit(u, ents, ents, "hk"); !differs || l.DownBps != 0 || l.UpBps != 0 || l.MaxConns != 10 {
		t.Fatalf("user node: %+v %v", l, differs)
	}
}
