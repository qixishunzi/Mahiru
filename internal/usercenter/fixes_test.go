package usercenter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/subscription"
	"mahiru/pkg/secret"
)

func newUserCenterTestEnv(t *testing.T) (*deps.Deps, *subscription.Service, *gin.Engine, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	u := &model.User{Username: "alice", Status: model.StatusActive}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	bus := events.New()
	st := settings.New(db)
	site := st.Site()
	site.PublicURL = "https://panel.example"
	_ = st.SetSite(site)

	r := gin.New()
	userGroup := r.Group("/api/v1/user", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{Kind: auth.KindUser, ID: u.ID, Name: u.Username, SessionID: "ses_u1"})
		c.Next()
	})
	d := &deps.Deps{
		Cfg:        cfg,
		DB:         db,
		Bus:        bus,
		Auth:       auth.NewService(db, time.Hour, time.Hour),
		Settings:   st,
		Hub:        agenthub.New(db, bus),
		Desired:    desired.New(db, st),
		Admin:      r.Group("/api/v1/admin"),
		User:       userGroup,
		Public:     r.Group("/api/v1"),
		Root:       r,
		Background: func(func(ctx context.Context)) {},
	}
	sub := subscription.Register(d)
	Register(d, sub)
	return d, sub, r, u
}

func TestResetSubscriptionScopesToSingleSubscription(t *testing.T) {
	_, subSvc, r, u := newUserCenterTestEnv(t)

	sub1, err := subSvc.EnsureUserSubscription(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub2, err := subSvc.CreateUserSubscription(u.ID, "laptop", nil)
	if err != nil {
		t.Fatal(err)
	}
	tok1Before, err := subSvc.ActiveToken(sub1.ID)
	if err != nil {
		t.Fatal(err)
	}
	tok2Before, err := subSvc.ActiveToken(sub2.ID)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/subscriptions/"+sub1.ID+"/reset", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("reset sub1: %d %s", w.Code, w.Body.String())
	}

	tok1After, err := subSvc.ActiveToken(sub1.ID)
	if err != nil {
		t.Fatal(err)
	}
	tok2After, err := subSvc.ActiveToken(sub2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tok1After.ID == tok1Before.ID || tok1After.Token.Plain() == tok1Before.Token.Plain() {
		t.Fatal("sub1 token was not rotated")
	}
	if tok2After.ID != tok2Before.ID || tok2After.Token.Plain() != tok2Before.Token.Plain() {
		t.Fatalf("sub2 token was wrongly revoked when resetting sub1: before=%s after=%s", tok2Before.ID, tok2After.ID)
	}
}

func TestDeleteExitCleansUpAutoCreatedOutbound(t *testing.T) {
	d, _, r, u := newUserCenterTestEnv(t)

	ent := model.UserEntitlement{
		UserID:    u.ID,
		PlanID:    "pln_1",
		Status:    model.EntActive,
		Unlimited: true,
		StartsAt:  time.Now().UTC().Add(-time.Hour),
		Snapshot: model.J(model.PlanSnapshot{
			Name: "Pro",
			Permissions: model.PlanPermissions{
				DedicatedExit:       true,
				SelfRouteNodeQuota:  2,
				ExternalImportQuota: 5,
			},
		}),
	}
	if err := d.DB.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	en := model.ExternalNode{
		StableKey:   "ext1:" + u.ID,
		Name:        "MyExit",
		Protocol:    "socks",
		Server:      "203.0.113.10",
		Port:        1080,
		Enabled:     true,
		OwnerUserID: &u.ID,
	}
	en.Spec.V = model.ProxySpec{Protocol: "socks", Server: "203.0.113.10", Port: 1080}
	if err := d.DB.Create(&en).Error; err != nil {
		t.Fatal(err)
	}

	// Create exit binding (which auto-creates an OutboundExternal row)
	body := `{"name":"exit1","external_node_id":"` + en.ID + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/exit-bindings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("createExit: %d %s", w.Code, w.Body.String())
	}

	var binding model.UserExitBinding
	if err := d.DB.Where("subject_id = ?", u.ID).Take(&binding).Error; err != nil {
		t.Fatal(err)
	}
	var outCount int64
	d.DB.Model(&model.Outbound{}).Where("external_node_id = ?", en.ID).Count(&outCount)
	if outCount != 1 {
		t.Fatalf("expected 1 auto-created outbound, got %d", outCount)
	}

	// Delete exit binding -> auto-created outbound must also be deleted
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/user/exit-bindings/"+binding.ID, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("deleteExit: %d %s", w.Code, w.Body.String())
	}
	d.DB.Model(&model.Outbound{}).Where("external_node_id = ?", en.ID).Count(&outCount)
	if outCount != 0 {
		t.Fatalf("orphaned auto-created outbound remained: %d", outCount)
	}

	// Now deleting the ExternalNode must succeed (not 409 Conflict!)
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/user/external-nodes/"+en.ID, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		var resp map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		t.Fatalf("deleteExternal after deleteExit failed: %d %v", w.Code, resp)
	}

	// Also verify uexit-* tagged outbounds are cleaned up
	en2 := model.ExternalNode{
		StableKey:   "ext2:" + u.ID,
		Name:        "MyExit2",
		Protocol:    "socks",
		Server:      "203.0.113.11",
		Port:        1080,
		Enabled:     true,
		OwnerUserID: &u.ID,
	}
	if err := d.DB.Create(&en2).Error; err != nil {
		t.Fatal(err)
	}
	uexitOut := model.Outbound{Name: "uexit", Tag: "uexit-test1", Kind: model.OutboundExternal, ExternalNodeID: &en2.ID, Enabled: true}
	if err := d.DB.Create(&uexitOut).Error; err != nil {
		t.Fatal(err)
	}
	b2 := model.UserExitBinding{SubjectKind: "user", SubjectID: u.ID, Name: "b2", ExitKind: "outbound", ExitRefID: uexitOut.ID, Scope: "all", Enabled: true, CreatedByUser: true}
	if err := d.DB.Create(&b2).Error; err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/user/exit-bindings/"+b2.ID, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("deleteExit uexit-*: %d %s", w.Code, w.Body.String())
	}
	d.DB.Model(&model.Outbound{}).Where("id = ?", uexitOut.ID).Count(&outCount)
	if outCount != 0 {
		t.Fatal("uexit-* outbound was not deleted")
	}
}
