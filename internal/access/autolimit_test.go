package access

import (
	"testing"

	"mahiru/internal/model"
)

// 流量统计方式: the direction a plan does not count is free; node and plan
// ratios still apply to the counted one.
func TestTrafficModes(t *testing.T) {
	n := &model.Node{BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 2, RatioDownDen: 1}
	u := &model.User{RatioNum: 1, RatioDen: 1}
	ent := func(mode string) *model.UserEntitlement {
		return &model.UserEntitlement{
			TrafficLimit: 1000,
			Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 1, TrafficMode: mode}),
		}
	}
	for mode, want := range map[string][2]int64{"": {100, 2000}, "both": {100, 2000}, "up": {100, 0}, "down": {0, 2000}} {
		up, down := BillingRatios(n, u, ent(mode))
		if got := [2]int64{up.Apply(100), down.Apply(1000)}; got != want {
			t.Errorf("mode %q: billed %v, want %v", mode, got, want)
		}
	}
	// One-way billing modes return -1 for the agent's combined raw (up+down) budget
	// so free-direction traffic never triggers a false local lockout; when Remaining
	// hits 0 the budget is 0, and two-way billing uses the worst direction ratio.
	gUp := &Grant{Entitlements: []*model.UserEntitlement{ent("up")}, Remaining: 1000}
	if b := Budget(gUp, n, u, 1<<40); b != -1 {
		t.Fatalf("upload-only budget %d, want -1", b)
	}
	gBoth := &Grant{Entitlements: []*model.UserEntitlement{ent("both")}, Remaining: 1000}
	if b := Budget(gBoth, n, u, 1<<40); b != 500 {
		t.Fatalf("both-direction budget %d, want 500 raw bytes", b)
	}
}

// A user's 自动限速 rules: their first plan that has some, else the site's
// defaults; users without a plan get none.
func TestAutoLimitRules(t *testing.T) {
	site := []model.AutoLimitRule{{Trigger: "sustained", ThresholdBps: 100, LimitBps: 10, DurationSec: 30, LimitSec: 60}}
	own := []model.AutoLimitRule{{Trigger: "burst", ThresholdBps: 50, LimitBps: 5, WindowSec: 60, Count: 3, LimitSec: 60}}
	plain := &model.UserEntitlement{}
	withRules := &model.UserEntitlement{Snapshot: model.J(model.PlanSnapshot{AutoLimits: own})}
	if got := AutoLimits(nil, site); got != nil {
		t.Fatalf("no plan: %v", got)
	}
	if got := AutoLimits([]*model.UserEntitlement{plain}, site); len(got) != 1 || got[0].Trigger != "sustained" {
		t.Fatalf("site default: %v", got)
	}
	if got := AutoLimits([]*model.UserEntitlement{plain, withRules}, site); len(got) != 1 || got[0].Trigger != "burst" {
		t.Fatalf("the plan's own rules replace the default: %v", got)
	}
	if f, _ := ValidAutoLimits(append(own, site...)); f != "" {
		t.Fatalf("valid rules rejected at %s", f)
	}
	for _, bad := range []model.AutoLimitRule{
		{Trigger: "x", ThresholdBps: 100, LimitBps: 10, DurationSec: 30, LimitSec: 60},
		{Trigger: "sustained", ThresholdBps: 100, LimitBps: 100, DurationSec: 30, LimitSec: 60},
		{Trigger: "sustained", ThresholdBps: 100, LimitBps: 10, DurationSec: 2, LimitSec: 60},
		{Trigger: "burst", ThresholdBps: 100, LimitBps: 10, WindowSec: 60, LimitSec: 60},
		{Trigger: "burst", ThresholdBps: 100, LimitBps: 10, WindowSec: 60, Count: 2},
	} {
		if f, _ := ValidAutoLimits([]model.AutoLimitRule{bad}); f == "" {
			t.Errorf("accepted %+v", bad)
		}
	}
}
