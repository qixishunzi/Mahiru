package forward

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/qixishunzi/Mahiru-Agent/agentproto"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/topology"
)

func setupForwardRouter(t *testing.T) (*module, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := relayDB(t)
	r := gin.New()
	admin := r.Group("/api/v1/admin")
	admin.Use(func(c *gin.Context) {
		c.Set("mahiru.principal", auth.SystemPrincipal)
		c.Next()
	})
	st := settings.New(db)
	d := &deps.Deps{
		DB:         db,
		Bus:        events.New(),
		Settings:   st,
		Desired:    desired.New(db, st),
		Root:       r,
		Public:     r.Group("/api/v1"),
		Admin:      admin,
		User:       r.Group("/api/v1/user"),
		Background: func(func(context.Context)) {},
	}
	Register(d)
	return &module{d: d}, r
}

func TestChainBeforeDeleteBlocksReferencedNode(t *testing.T) {
	m, r := setupForwardRouter(t)
	db := m.d.DB

	ch := model.ForwardChain{Name: "hk-chain", Mode: "port_forward", Status: model.ChainActive, Version: 1, DeployedVersion: 1}
	db.Create(&ch)
	chainNode := model.Node{Name: "ChainEntry", Type: model.NodeRelay, ChainID: &ch.ID, Enabled: true}
	db.Create(&chainNode)
	dependent := model.Node{Name: "DependentRelay", Type: model.NodeRelay, TargetNodeID: &chainNode.ID, Enabled: true}
	db.Create(&dependent)

	// Deleting the chain while `dependent` points to `chainNode` must return 409 Conflict
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/forward-chains/"+ch.ID, nil))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when chain node is referenced, got %d: %s", w.Code, w.Body.String())
	}
	var count int64
	db.Model(&model.Node{}).Where("id = ?", chainNode.ID).Count(&count)
	if count != 1 {
		t.Fatal("referenced chain node must not be deleted on conflict")
	}

	// Remove dependent node; deletion must now succeed
	db.Delete(&dependent)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodDelete, "/api/v1/admin/forward-chains/"+ch.ID, nil))
	if w2.Code != http.StatusNoContent && w2.Code != http.StatusOK {
		t.Fatalf("expected delete success after removing reference, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestRedeployPortAllocationNoSelfCollision(t *testing.T) {
	m, _ := setupForwardRouter(t)
	db := m.d.DB

	entrySrv := model.Server{Name: "entry", PublicIPv4: "198.51.100.1", PortRangeStart: 25000, PortRangeEnd: 25010, Status: model.ServerOnline}
	exitSrv := model.Server{Name: "exit", PublicIPv4: "198.51.100.2", PortRangeStart: 25000, PortRangeEnd: 25010, Status: model.ServerOnline}
	db.Create(&entrySrv)
	db.Create(&exitSrv)

	graph := model.ChainGraph{
		Nodes: []model.ChainNode{
			{ID: "n_in", Kind: "entry", Members: []model.ChainMember{{ServerID: entrySrv.ID}}}, // ListenPort: 0 (auto)
			{ID: "n_out", Kind: "exit", Exit: &model.ChainExit{Type: "address", Address: "198.51.100.2", Port: 443}},
		},
		Edges: []model.ChainEdge{{ID: "e1", From: "n_in", To: "n_out", Protocol: "tcp"}},
	}
	ch := model.ForwardChain{
		Name: "redeploy-chain", Mode: "port_forward", Status: model.ChainActive,
		Version: 2, DeployedVersion: 1, Graph: model.J(graph),
	}
	db.Create(&ch)

	// Simulate active ListenPort 25000 from version 1
	activeRule := model.ForwardRule{
		ServerID: entrySrv.ID, Name: "v1-entry", Protocol: "tcp", ListenPort: 25000, PortCount: 1,
		Targets: model.J([]model.ForwardTarget{{Kind: "address", Address: "198.51.100.2", Port: 443}}),
		Enabled: true, ChainID: &ch.ID, ChainVersion: 1, EdgeKey: topology.EdgeKey(ch.ID, "n_in", entrySrv.ID), Managed: "chain",
	}
	db.Create(&activeRule)

	env, err := m.env(context.Background(), &ch, auth.SystemPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := topology.Compile(ch.Graph.V, env, m.allocator(context.Background(), env))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Rules) != 1 || plan.Rules[0].ListenPort == 25000 {
		t.Fatalf("redeploy collided with its own active ListenPort 25000: %+v", plan.Rules)
	}
}

func TestConcurrentOnStateReportNoLostUpdates(t *testing.T) {
	m, _ := setupForwardRouter(t)
	db := m.d.DB

	ch := model.ForwardChain{
		Name: "concurrent-chain", Mode: "port_forward", Status: model.ChainDeploying, Version: 1,
		Graph: model.J(model.ChainGraph{Options: model.ChainOptions{DrainSec: 3600}}),
	}
	db.Create(&ch)

	stages := []model.DeployStage{
		{ServerID: "srv_1", Status: "pending", ToRevision: 5},
		{ServerID: "srv_2", Status: "pending", ToRevision: 5},
		{ServerID: "srv_3", Status: "pending", ToRevision: 5},
		{ServerID: "srv_4", Status: "pending", ToRevision: 5},
	}
	dep := model.Deployment{Kind: "chain", RefID: ch.ID, Version: 1, Status: model.ChainDeploying, Phase: "build_new", Stages: model.J(stages)}
	db.Create(&dep)

	var wg sync.WaitGroup
	for _, st := range stages {
		wg.Add(1)
		go func(sid string) {
			defer wg.Done()
			m.onStateReport(events.Event{
				Topic: "deploy.report",
				Data:  map[string]any{"server_id": sid, "revision": int64(5), "status": agentproto.StatusApplied},
			})
		}(st.ServerID)
	}
	wg.Wait()

	var gotDep model.Deployment
	db.Where("id = ?", dep.ID).Take(&gotDep)
	for _, st := range gotDep.Stages.V {
		if st.Status != "applied" {
			t.Fatalf("lost stage update under concurrency: %+v", gotDep.Stages.V)
		}
	}
	var gotChain model.ForwardChain
	db.Where("id = ?", ch.ID).Take(&gotChain)
	if gotChain.Status != model.ChainActive || gotChain.DeployedVersion != 1 {
		t.Fatalf("expected chain to reach active v1, got status=%q deployed=%d", gotChain.Status, gotChain.DeployedVersion)
	}
}
