package user

import (
	"slices"
	"testing"

	"mahiru/internal/model"
	"mahiru/internal/plan"
)

// Adding a node to a plan reaches the plan's current users; their quota and
// other assigned terms are left alone.
func TestPlanNodesReachExistingUsers(t *testing.T) {
	db := testDB(t)
	u := model.User{Username: "alice", Status: model.StatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	p := model.Plan{Name: "P", Type: model.PlanUnlimited, Unlimited: true, Permanent: true, Status: model.StatusActive,
		RatioNum: 1, RatioDen: 1, Version: 1, NodeIDs: model.J([]string{"nod_a"}), TrafficBytes: 5}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	e, err := plan.Assign(db, u.ID, &p, plan.AssignInput{})
	if err != nil {
		t.Fatal(err)
	}

	p.NodeIDs, p.NodeGroupIDs, p.TrafficBytes = model.J([]string{"nod_a", "nod_b"}), model.J([]string{"ngr_x"}), 99
	if err := syncPlanNodes(db, &p); err != nil {
		t.Fatal(err)
	}
	var got model.UserEntitlement
	db.Where("id = ?", e.ID).Take(&got)
	s := got.Snapshot.V
	if !slices.Equal(s.NodeIDs, []string{"nod_a", "nod_b"}) || !slices.Equal(s.NodeGroupIDs, []string{"ngr_x"}) {
		t.Fatalf("nodes not synced: %+v", s)
	}
	if s.TrafficBytes != 5 || s.Name != "P" {
		t.Fatalf("other terms must stay as assigned: %+v", s)
	}
}
