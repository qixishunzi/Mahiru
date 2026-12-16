package user

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/plan"
	"mahiru/internal/settings"
)

// Adding a node (and/or per-node limits) to a plan reaches the plan's current
// users; their quota and other assigned terms are left alone.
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

	speed := int64(50_000_000)
	conns := 10
	p.NodeIDs = model.J([]string{"nod_a", "nod_b"})
	p.NodeGroupIDs = model.J([]string{"ngr_x"})
	p.NodeLimits = model.J(map[string]model.NodeLimitOverride{
		"nod_b": {SpeedBps: &speed, ConnLimit: &conns},
	})
	p.TrafficBytes = 99
	if err := syncPlanNodes(db, &p); err != nil {
		t.Fatal(err)
	}
	var got model.UserEntitlement
	db.Where("id = ?", e.ID).Take(&got)
	s := got.Snapshot.V
	if !slices.Equal(s.NodeIDs, []string{"nod_a", "nod_b"}) || !slices.Equal(s.NodeGroupIDs, []string{"ngr_x"}) {
		t.Fatalf("nodes not synced: %+v", s)
	}
	lim, ok := s.NodeLimits["nod_b"]
	if !ok || lim.SpeedBps == nil || *lim.SpeedBps != speed || lim.ConnLimit == nil || *lim.ConnLimit != conns {
		t.Fatalf("node_limits not synced: %+v", s.NodeLimits)
	}
	if s.TrafficBytes != 5 || s.Name != "P" {
		t.Fatalf("other terms must stay as assigned: %+v", s)
	}
}

// Updating only node_limits on a plan (via CRUD PATCH) also triggers
// syncPlanNodes so existing entitlements immediately pick up the new caps.
func TestPlanAfterSaveSyncsNodeLimitsOnlyChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testDB(t)
	r := gin.New()
	adm := r.Group("/api/v1/admin", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{Kind: auth.KindAdmin, ID: "adm_1", Name: "root", Perms: auth.NewPermSet([]string{"*"})})
		c.Next()
	})
	d := &deps.Deps{
		DB:         db,
		Bus:        events.New(),
		Settings:   settings.New(db),
		Admin:      adm,
		Background: func(func(context.Context)) {},
	}
	Register(d)

	u := model.User{Username: "bob", Status: model.StatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	p := model.Plan{
		Name: "SpeedPlan", Type: model.PlanUnlimited, Unlimited: true, Permanent: true,
		Status: model.StatusActive, RatioNum: 1, RatioDen: 1, Version: 1,
		NodeIDs: model.J([]string{"nod_1"}), TrafficBytes: 100,
	}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	e, err := plan.Assign(db, u.ID, &p, plan.AssignInput{})
	if err != nil {
		t.Fatal(err)
	}

	// Patch only node_limits without changing node_ids or node_group_ids.
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/plans/"+p.ID,
		strings.NewReader(`{"node_limits":{"nod_1":{"speed_bps":123456,"conn_limit":7}}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH plan node_limits: %d %s", w.Code, w.Body.String())
	}

	var got model.UserEntitlement
	db.Where("id = ?", e.ID).Take(&got)
	lim, ok := got.Snapshot.V.NodeLimits["nod_1"]
	if !ok || lim.SpeedBps == nil || *lim.SpeedBps != 123456 || lim.ConnLimit == nil || *lim.ConnLimit != 7 {
		t.Fatalf("node_limits not propagated on AfterSave: %+v", got.Snapshot.V.NodeLimits)
	}

	// Clearing node_limits also propagates.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/plans/"+p.ID,
		strings.NewReader(`{"node_limits":{}}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH plan clear node_limits: %d %s", w.Code, w.Body.String())
	}
	db.Where("id = ?", e.ID).Take(&got)
	if len(got.Snapshot.V.NodeLimits) != 0 {
		t.Fatalf("expected cleared node_limits, got %+v", got.Snapshot.V.NodeLimits)
	}
}
