package usercenter

import (
	"context"
	"encoding/json"
	"errors"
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
	"mahiru/internal/user"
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

func TestPasswordChangeTransactionAndAudit(t *testing.T) {
	d, _, r, u := newUserCenterTestEnv(t)
	oldHash, err := auth.HashPassword("Old-Pass-123!")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DB.Model(u).Update("password_hash", oldHash).Error; err != nil {
		t.Fatal(err)
	}
	exp := time.Now().UTC().Add(time.Hour)
	keepSess := model.Session{
		Base:        model.Base{ID: "ses_u1"},
		SubjectKind: auth.KindUser,
		SubjectID:   u.ID,
		TokenHash:   "h1",
		CSRFToken:   "c1",
		ExpiresAt:   exp,
		LastSeenAt:  time.Now().UTC(),
	}
	otherSess := model.Session{
		Base:        model.Base{ID: "ses_u2"},
		SubjectKind: auth.KindUser,
		SubjectID:   u.ID,
		TokenHash:   "h2",
		CSRFToken:   "c2",
		ExpiresAt:   exp,
		LastSeenAt:  time.Now().UTC(),
	}
	for _, s := range []*model.Session{&keepSess, &otherSess} {
		if err := d.DB.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}

	body := `{"current_password":"Old-Pass-123!","new_password":"New-Pass-456!"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/password", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("password change: %d %s", w.Code, w.Body.String())
	}

	var updated model.User
	d.DB.Where("id = ?", u.ID).Take(&updated)
	if _, err := auth.VerifyPassword(updated.PasswordHash, "New-Pass-456!"); err != nil {
		t.Fatalf("new password does not verify: %v", err)
	}
	var keepCnt, otherCnt int64
	d.DB.Model(&model.Session{}).Where("id = ?", "ses_u1").Count(&keepCnt)
	d.DB.Model(&model.Session{}).Where("id = ?", "ses_u2").Count(&otherCnt)
	if keepCnt != 1 || otherCnt != 0 {
		t.Fatalf("session revocation mismatch: keep=%d other=%d", keepCnt, otherCnt)
	}
	var auditRow model.AuditLog
	if err := d.DB.Where("action = ? AND resource_id = ?", "user.password_change", u.ID).Take(&auditRow).Error; err != nil {
		t.Fatalf("missing user.password_change audit log: %v", err)
	}
	if auditRow.Result != "ok" || auditRow.ResourceType != "users" {
		t.Fatalf("unexpected audit row: %+v", auditRow)
	}
}

func TestUserLoginReturnsTrafficMonitor(t *testing.T) {
	d, _, r, u := newUserCenterTestEnv(t)
	pwHash, err := auth.HashPassword("User-Pass-123!")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DB.Model(u).Update("password_hash", pwHash).Error; err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "mon-srv", Status: model.ServerOnline, TrafficMonitor: true}
	if err := d.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{ServerID: srv.ID, Name: "ib1", Tag: "ib1", Protocol: "trojan", Port: 443, Enabled: true}
	if err := d.DB.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	nod := model.Node{Name: "n1", ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true}
	if err := d.DB.Create(&nod).Error; err != nil {
		t.Fatal(err)
	}
	ent := model.UserEntitlement{
		UserID:    u.ID,
		PlanID:    "pln_mon",
		Status:    model.EntActive,
		Unlimited: true,
		StartsAt:  time.Now().UTC().Add(-time.Hour),
		Snapshot:  model.J(model.PlanSnapshot{Name: "Mon", NodeIDs: []string{nod.ID}}),
	}
	if err := d.DB.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	site := d.Settings.Site()
	site.MonitorNotice = true
	if err := d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}

	login := func() (int, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/auth/login", strings.NewReader(`{"username":"alice","password":"User-Pass-123!"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp struct {
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp.Data
	}

	code, data := login()
	if code != http.StatusOK {
		t.Fatalf("user login: %d %v", code, data)
	}
	if mon, ok := data["traffic_monitor"].(bool); !ok || !mon {
		t.Fatalf("expected traffic_monitor=true on user login, got %v", data["traffic_monitor"])
	}

	site.MonitorNotice = false
	if err := d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
	code, data = login()
	if code != http.StatusOK {
		t.Fatalf("user login notice off: %d %v", code, data)
	}
	if mon, ok := data["traffic_monitor"].(bool); !ok || mon {
		t.Fatalf("expected traffic_monitor=false when notice off, got %v", data["traffic_monitor"])
	}
}

func TestAcceptInviteIssuesSessionDirectly(t *testing.T) {
	d, subSvc, r, _ := newUserCenterTestEnv(t)

	// Simulate Turnstile captcha always failing on /login: invite registration must still log the user in directly.
	d.Auth.Captcha = func(ctx context.Context, token, ip string) error {
		return errors.New("turnstile required")
	}

	createInvite := func(tok string) {
		t.Helper()
		iv := model.UserInvite{
			TokenHash: user.HashInviteToken(tok),
			Token:     secret.String(tok),
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		}
		if err := d.DB.Create(&iv).Error; err != nil {
			t.Fatal(err)
		}
	}

	createInvite("inv-tok-1")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/auth/invites/inv-tok-1",
		strings.NewReader(`{"username":"invited1","email":"inv1@example.com","password":"Invite-Pass-123!"}`))
	req.Host = "panel.example"
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("acceptInvite: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			ID             string         `json:"id"`
			Username       string         `json:"username"`
			User           map[string]any `json:"user"`
			CSRFToken      string         `json:"csrf_token"`
			TrafficMonitor *bool          `json:"traffic_monitor"`
			LoggedIn       bool           `json:"logged_in"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.ID == "" || resp.Data.Username != "invited1" || resp.Data.User == nil || resp.Data.CSRFToken == "" || resp.Data.TrafficMonitor == nil || !resp.Data.LoggedIn {
		t.Fatalf("unexpected invite response: %+v (%s)", resp.Data, w.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == auth.UserCookie {
			sessionCookie = ck
			break
		}
	}
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected %s cookie on acceptInvite", auth.UserCookie)
	}

	// Verify the issued cookie actually authenticates RequireUser().
	authRouter := gin.New()
	dAuth := *d
	dAuth.Public = authRouter.Group("/api/v1")
	dAuth.User = authRouter.Group("/api/v1/user", d.Auth.RequireUser())
	Register(&dAuth, subSvc)
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/user/me", nil)
	meReq.AddCookie(sessionCookie)
	meW := httptest.NewRecorder()
	authRouter.ServeHTTP(meW, meReq)
	if meW.Code != http.StatusOK {
		t.Fatalf("GET /user/me with invite session cookie failed: %d %s", meW.Code, meW.Body.String())
	}

	// When user login is blocked on the panel host, panel host does NOT set cookie, while subscription portal host DOES.
	site := d.Settings.Site()
	site.PublicURL = "https://panel.example"
	site.SubscriptionURL = "https://sub.example"
	site.UserPortalOnSubscription = true
	site.BlockUserLoginOnPanel = true
	if err := d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}

	createInvite("inv-tok-panel")
	reqPanel := httptest.NewRequest(http.MethodPost, "/api/v1/user/auth/invites/inv-tok-panel",
		strings.NewReader(`{"username":"invited2","password":"Invite-Pass-123!"}`))
	reqPanel.Host = "panel.example"
	reqPanel.Header.Set("Content-Type", "application/json")
	wPanel := httptest.NewRecorder()
	r.ServeHTTP(wPanel, reqPanel)
	if wPanel.Code != http.StatusCreated {
		t.Fatalf("acceptInvite on panel host: %d %s", wPanel.Code, wPanel.Body.String())
	}
	for _, ck := range wPanel.Result().Cookies() {
		if ck.Name == auth.UserCookie {
			t.Fatalf("must not issue user session cookie on blocked panel host")
		}
	}
	var panelResp struct {
		Data struct {
			LoggedIn bool `json:"logged_in"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wPanel.Body.Bytes(), &panelResp)
	if panelResp.Data.LoggedIn {
		t.Fatalf("expected logged_in=false on blocked panel host")
	}

	createInvite("inv-tok-sub")
	reqSub := httptest.NewRequest(http.MethodPost, "/api/v1/user/auth/invites/inv-tok-sub",
		strings.NewReader(`{"username":"invited3","password":"Invite-Pass-123!"}`))
	reqSub.Host = "sub.example"
	reqSub.Header.Set("Content-Type", "application/json")
	wSub := httptest.NewRecorder()
	r.ServeHTTP(wSub, reqSub)
	if wSub.Code != http.StatusCreated {
		t.Fatalf("acceptInvite on sub host: %d %s", wSub.Code, wSub.Body.String())
	}
	var gotSubCookie bool
	for _, ck := range wSub.Result().Cookies() {
		if ck.Name == auth.UserCookie && ck.Value != "" {
			gotSubCookie = true
		}
	}
	if !gotSubCookie {
		t.Fatalf("expected user session cookie on subscription portal host")
	}
}

func TestReadAnnouncementsSkipsFutureExpiredAndOtherAudience(t *testing.T) {
	d, _, r, u := newUserCenterTestEnv(t)
	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	future := now.Add(2 * time.Hour)
	expired := now.Add(-10 * time.Minute)
	grpID := "grp_mine"
	if err := d.DB.Model(u).Update("group_id", grpID).Error; err != nil {
		t.Fatal(err)
	}
	ent := model.UserEntitlement{
		UserID: u.ID, PlanID: "pln_mine", Status: model.EntActive, Unlimited: true, StartsAt: past,
		Snapshot: model.J(model.PlanSnapshot{Name: "Mine"}),
	}
	if err := d.DB.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	annNow := model.Announcement{Title: "Current", Visible: true, Audience: "all", PublishedAt: &past}
	annFuture := model.Announcement{Title: "Scheduled", Visible: true, Audience: "all", PublishedAt: &future}
	annExpired := model.Announcement{Title: "Expired", Visible: true, Audience: "all", PublishedAt: &past, ExpiresAt: &expired}
	annHidden := model.Announcement{Title: "Hidden", Visible: true, Audience: "all", PublishedAt: &past}
	annMyPlan := model.Announcement{Title: "MyPlan", Visible: true, Audience: "plan", AudienceIDs: model.J([]string{"pln_mine"}), PublishedAt: &past}
	annOtherPlan := model.Announcement{Title: "OtherPlan", Visible: true, Audience: "plan", AudienceIDs: model.J([]string{"pln_other"}), PublishedAt: &past}
	annOtherGroup := model.Announcement{Title: "OtherGroup", Visible: true, Audience: "group", AudienceIDs: model.J([]string{"grp_other"}), PublishedAt: &past}
	for _, a := range []*model.Announcement{&annNow, &annFuture, &annExpired, &annHidden, &annMyPlan, &annOtherPlan, &annOtherGroup} {
		if err := d.DB.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := d.DB.Model(&annHidden).Update("visible", false).Error; err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/announcements/read", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("readAnnouncements: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Read int `json:"read"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.Read != 2 {
		t.Fatalf("read count = %d, want 2 (%s)", resp.Data.Read, w.Body.String())
	}

	var readIDs []string
	d.DB.Model(&model.AnnouncementRead{}).Where("user_id = ?", u.ID).Pluck("announcement_id", &readIDs)
	readSet := map[string]bool{}
	for _, id := range readIDs {
		readSet[id] = true
	}
	if !readSet[annNow.ID] || !readSet[annMyPlan.ID] {
		t.Fatalf("expected annNow and annMyPlan read, got %v", readIDs)
	}
	for name, id := range map[string]string{
		"future":      annFuture.ID,
		"expired":     annExpired.ID,
		"hidden":      annHidden.ID,
		"other_plan":  annOtherPlan.ID,
		"other_group": annOtherGroup.ID,
	} {
		if readSet[id] {
			t.Fatalf("%s announcement (%s) must NOT be marked read", name, id)
		}
	}
}

func TestImportExternalReportsSkippedDuplicates(t *testing.T) {
	d, _, r, u := newUserCenterTestEnv(t)
	ent := model.UserEntitlement{
		UserID:    u.ID,
		PlanID:    "pln_ext",
		Status:    model.EntActive,
		Unlimited: true,
		StartsAt:  time.Now().UTC().Add(-time.Hour),
		Snapshot: model.J(model.PlanSnapshot{
			Name:        "Ext",
			Permissions: model.PlanPermissions{ExternalImportQuota: 3},
		}),
	}
	if err := d.DB.Create(&ent).Error; err != nil {
		t.Fatal(err)
	}

	post := func(text string) (int, int, int) {
		raw, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/external-nodes", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp struct {
			Data struct {
				Created int `json:"created"`
				Skipped int `json:"skipped"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp.Data.Created, resp.Data.Skipped
	}

	n1 := "trojan://pass1@1.1.1.1:443#Node1"
	n2 := "trojan://pass2@2.2.2.2:443#Node2"
	n3 := "trojan://pass3@3.3.3.3:443#Node3"
	n4 := "trojan://pass4@4.4.4.4:443#Node4"

	// 1. In-batch duplicate: 2 new + 1 duplicate -> created=2, skipped=1.
	code, created, skipped := post(n1 + "\n" + n2 + "\n" + n1)
	if code != http.StatusCreated || created != 2 || skipped != 1 {
		t.Fatalf("first import: code=%d created=%d skipped=%d, want 201/2/1", code, created, skipped)
	}

	// 2. Re-importing existing nodes + 1 new node (quota=3, used=2 -> 1 slot left) -> created=1, skipped=2.
	code, created, skipped = post(n1 + "\n" + n2 + "\n" + n3)
	if code != http.StatusCreated || created != 1 || skipped != 2 {
		t.Fatalf("second import: code=%d created=%d skipped=%d, want 201/1/2", code, created, skipped)
	}

	// 3. Re-importing only duplicates when quota is full -> created=0, skipped=1.
	code, created, skipped = post(n1)
	if code != http.StatusCreated || created != 0 || skipped != 1 {
		t.Fatalf("duplicate-only import: code=%d created=%d skipped=%d, want 201/0/1", code, created, skipped)
	}

	// 4. New node when quota is full -> 403 Forbidden.
	code, _, _ = post(n4)
	if code != http.StatusForbidden {
		t.Fatalf("over-quota import: code=%d, want 403", code)
	}
}
