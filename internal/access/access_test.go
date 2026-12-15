package access

import (
	"math"
	"testing"

	"mahiru/internal/model"
)

func TestBudgetNonBillingNodeIsUnlimited(t *testing.T) {
	n := &model.Node{BillingPoint: false, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	u := &model.User{RatioNum: 1, RatioDen: 1}
	e := &model.UserEntitlement{
		TrafficLimit: 10 << 30,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 1}),
	}
	g := &Grant{Entitlements: []*model.UserEntitlement{e}, Remaining: 10 << 30}
	if got := Budget(g, n, u, 0); got != -1 {
		t.Fatalf("non-billing node Budget = %d, want -1", got)
	}
}

func TestBudgetOneWayAndZeroRatios(t *testing.T) {
	u := &model.User{RatioNum: 1, RatioDen: 1}
	billingNode := &model.Node{BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}

	mkEnt := func(limit int64, mode string) *model.UserEntitlement {
		return &model.UserEntitlement{
			TrafficLimit: limit,
			Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 1, TrafficMode: mode}),
		}
	}

	// Remaining <= 0 must always return 0 on a billing node (even for one-way plans).
	for _, mode := range []string{model.TrafficBoth, model.TrafficUp, model.TrafficDown} {
		g := &Grant{Entitlements: []*model.UserEntitlement{mkEnt(1000, mode)}, Remaining: 0}
		if got := Budget(g, billingNode, u, 0); got != 0 {
			t.Fatalf("mode %q with Remaining=0: Budget = %d, want 0", mode, got)
		}
	}

	// One-way TrafficMode ("up" or "down") returns -1 while Remaining > 0.
	for _, mode := range []string{model.TrafficUp, model.TrafficDown} {
		e := mkEnt(1000, mode)
		g := &Grant{Entitlements: []*model.UserEntitlement{e}, Remaining: 1000}
		if got := Budget(g, billingNode, u, 0); got != -1 {
			t.Fatalf("TrafficMode %q: Budget = %d, want -1", mode, got)
		}
	}

	// Zero ratio on both directions -> -1.
	freeNode := &model.Node{BillingPoint: true, RatioUpNum: 0, RatioUpDen: 1, RatioDownNum: 0, RatioDownDen: 1}
	eBoth := mkEnt(1000, model.TrafficBoth)
	gBoth := &Grant{Entitlements: []*model.UserEntitlement{eBoth}, Remaining: 1000}
	if got := Budget(gBoth, freeNode, u, 0); got != -1 {
		t.Fatalf("0/0 node ratio: Budget = %d, want -1", got)
	}

	// Node with only one direction billed (RatioUpNum == 0 or RatioDownNum == 0) -> -1.
	downOnlyNode := &model.Node{BillingPoint: true, RatioUpNum: 0, RatioUpDen: 1, RatioDownNum: 2, RatioDownDen: 1}
	upOnlyNode := &model.Node{BillingPoint: true, RatioUpNum: 2, RatioUpDen: 1, RatioDownNum: 0, RatioDownDen: 1}
	if got := Budget(gBoth, downOnlyNode, u, 0); got != -1 {
		t.Fatalf("RatioUpNum=0 node: Budget = %d, want -1", got)
	}
	if got := Budget(gBoth, upOnlyNode, u, 0); got != -1 {
		t.Fatalf("RatioDownNum=0 node: Budget = %d, want -1", got)
	}
}

func TestBudgetMultiEntitlementRatiosAndOverflow(t *testing.T) {
	n := &model.Node{BillingPoint: true, RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	u := &model.User{RatioNum: 1, RatioDen: 1}

	// Entitlement 1: 1000 remaining at 2x ratio -> 500 raw bytes.
	// Entitlement 2: 1000 remaining at 0.5x ratio -> 2000 raw bytes.
	// Combined raw capacity = 2500 (not 2000 / 2 = 1000).
	e1 := &model.UserEntitlement{
		TrafficLimit: 1000,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 2, RatioDen: 1}),
	}
	e2 := &model.UserEntitlement{
		TrafficLimit: 1000,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 2}),
	}
	g := &Grant{Entitlements: []*model.UserEntitlement{e1, e2}, Remaining: 2000}
	if got := Budget(g, n, u, 0); got != 2500 {
		t.Fatalf("multi-entitlement Budget = %d, want 2500", got)
	}
	if got := Budget(g, n, u, 1200); got != 1200 {
		t.Fatalf("multi-entitlement capped Budget = %d, want 1200", got)
	}

	// If any usable covering entitlement is one-way or unlimited, return -1.
	eOneWay := &model.UserEntitlement{
		TrafficLimit: 500,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 1, TrafficMode: model.TrafficDown}),
	}
	gMixed := &Grant{Entitlements: []*model.UserEntitlement{e1, eOneWay}, Remaining: 1500}
	if got := Budget(gMixed, n, u, 0); got != -1 {
		t.Fatalf("multi-entitlement with one-way = %d, want -1", got)
	}

	eUnlim := &model.UserEntitlement{Unlimited: true}
	gUnlim := &Grant{Entitlements: []*model.UserEntitlement{e1, eUnlim}, Remaining: 1000}
	if got := Budget(gUnlim, n, u, 0); got != -1 {
		t.Fatalf("multi-entitlement with unlimited = %d, want -1", got)
	}

	// Exhausted one-way entitlement must not make remaining normal entitlement unlimited.
	eExhaustedOneWay := &model.UserEntitlement{
		TrafficLimit: 500,
		UsedDown:     500,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 1, TrafficMode: model.TrafficDown}),
	}
	gAfterExhaust := &Grant{Entitlements: []*model.UserEntitlement{eExhaustedOneWay, e1}, Remaining: 1000}
	if got := Budget(gAfterExhaust, n, u, 0); got != 500 {
		t.Fatalf("exhausted one-way + active 2x entitlement = %d, want 500", got)
	}

	// Overflow safety: summing two huge raw capacities caps at math.MaxInt64 without wrapping.
	eHuge1 := &model.UserEntitlement{
		TrafficLimit: math.MaxInt64 / 2,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 4}),
	}
	eHuge2 := &model.UserEntitlement{
		TrafficLimit: math.MaxInt64 / 2,
		Snapshot:     model.J(model.PlanSnapshot{RatioNum: 1, RatioDen: 4}),
	}
	gHuge := &Grant{Entitlements: []*model.UserEntitlement{eHuge1, eHuge2}, Remaining: math.MaxInt64 - 1}
	if got := Budget(gHuge, n, u, 0); got != math.MaxInt64 {
		t.Fatalf("overflow-capped Budget = %d, want MaxInt64 (%d)", got, int64(math.MaxInt64))
	}
}
