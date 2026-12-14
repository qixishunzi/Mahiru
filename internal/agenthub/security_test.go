package agenthub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/auth"
	"mahiru/internal/geodata"
	"mahiru/internal/model"
)

func TestAuthenticateUniformErrorAndRateLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := helloHub(t)
	h.failLim = newAuthFailLimiter(12, 4)

	srv := model.Server{Name: "s1", Status: model.ServerOnline}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	goodCred := "good-cred-123456"
	ac := model.AgentCredential{ServerID: srv.ID, TokenHash: auth.HashToken(goodCred)}
	if err := h.DB.Create(&ac).Error; err != nil {
		t.Fatal(err)
	}

	revSrv := model.Server{Name: "s2", Status: model.ServerOffline}
	if err := h.DB.Create(&revSrv).Error; err != nil {
		t.Fatal(err)
	}
	revAt := time.Now().UTC()
	if err := h.DB.Create(&model.AgentCredential{
		ServerID:  revSrv.ID,
		TokenHash: auth.HashToken("revoked-cred"),
		RevokedAt: &revAt,
	}).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	h.Register(r)
	h.MountRegistration(r, RegisterOptions{
		PanelURL:  func() string { return "https://panel.example.com" },
		BinaryDir: t.TempDir(),
		Geo:       geodata.New(t.TempDir(), ""),
	})

	hit := func(method, path, ip, hdr string, body []byte) (int, string) {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = ip + ":12345"
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp.Error.Message
	}

	// Uniform generic error for unknown server, wrong cred, and revoked cred (no enumeration oracle).
	c1, m1 := hit(http.MethodGet, "/api/agent/v1/ping", "198.51.100.1", "Mahiru-Agent srv_unknown:abc", nil)
	c2, m2 := hit(http.MethodGet, "/api/agent/v1/ping", "198.51.100.2", "Mahiru-Agent "+srv.ID+":wrong", nil)
	c3, m3 := hit(http.MethodGet, "/api/agent/v1/ping", "198.51.100.3", "Mahiru-Agent "+revSrv.ID+":revoked-cred", nil)
	if c1 != 401 || c2 != 401 || c3 != 401 {
		t.Fatalf("codes = %d, %d, %d, want 401", c1, c2, c3)
	}
	if m1 != "invalid agent credentials" || m1 != m2 || m2 != m3 {
		t.Fatalf("messages differ or unexpected: %q / %q / %q", m1, m2, m3)
	}

	// Legitimate authenticated hits do NOT consume failure tokens even at high volume.
	for i := 0; i < 30; i++ {
		code, _ := hit(http.MethodGet, "/api/agent/v1/ping", "203.0.113.10", "Mahiru-Agent "+srv.ID+":"+goodCred, nil)
		if code != 200 {
			t.Fatalf("authenticated ping %d got status %d, want 200", i, code)
		}
	}

	// Flooding invalid/unauthenticated requests across endpoints triggers 429 Too Many Requests.
	paths := []struct{ m, p string }{
		{http.MethodGet, "/api/agent/v1/ping"},
		{http.MethodGet, "/api/agent/v1/ws"},
		{http.MethodPost, "/api/agent/v1/poll"},
		{http.MethodGet, "/api/agent/v1/geodata/geoip.dat"},
	}
	got429 := false
	for i := 0; i < 10; i++ {
		ep := paths[i%len(paths)]
		code, _ := hit(ep.m, ep.p, "198.51.100.99", "Mahiru-Agent srv_unknown:bad", []byte("[]"))
		if code == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("expected 429 Too Many Requests after flooding failed auth")
	}
}

func TestPollReplaceAndConcurrentSendNoPanic(t *testing.T) {
	h := helloHub(t)
	srv := model.Server{Name: "poll-srv", Status: model.ServerOnline}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	// Concurrent senders while poll sessions are repeatedly attached/replaced.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_ = h.Send(srv.ID, agentproto.TypeAccess, map[string]any{"n": i})
			}
		}()
	}
	for a := 0; a < 2; a++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				s := h.attach(srv.ID, "poll", nil)
				s.touch()
				_ = s.seenAt()
				h.reply(s, agentproto.TypeAck, "1", agentproto.Ack{Ref: "b"})
			}
		}()
	}
	wg.Wait()
}

func TestRotateCredentialRollbackAndDoubleClickProtection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := helloHub(t)
	r := gin.New()
	h.Register(r)

	srv := model.Server{Name: "rot-srv", Status: model.ServerOnline}
	if err := h.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	origCred := "original-working-cred"
	now := time.Now().UTC().Add(-3 * time.Hour)
	ac := model.AgentCredential{
		ServerID:   srv.ID,
		TokenHash:  auth.HashToken(origCred),
		LastUsedAt: &now,
	}
	if err := h.DB.Create(&ac).Error; err != nil {
		t.Fatal(err)
	}

	pingWith := func(cred string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/agent/v1/ping", nil)
		req.RemoteAddr = "203.0.113.50:4000"
		req.Header.Set("Authorization", "Mahiru-Agent "+srv.ID+":"+cred)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	// 1. Fill send queue so h.Send fails -> RotateCredential must roll back DB!
	s := h.attach(srv.ID, "poll", nil)
	for i := 0; i < cap(s.out); i++ {
		_ = s.enqueue(agentproto.Envelope{ID: "fill"})
	}
	if err := h.RotateCredential(srv.ID); err == nil {
		t.Fatal("expected RotateCredential to fail when send queue is full")
	}
	var afterFail model.AgentCredential
	h.DB.Where("server_id = ?", srv.ID).Take(&afterFail)
	if afterFail.TokenHash != auth.HashToken(origCred) || afterFail.PrevTokenHash != "" || afterFail.RotatedAt != nil {
		t.Fatalf("failed rotation was not rolled back: %+v", afterFail)
	}

	// Drain queue so rotations succeed.
	s = h.attach(srv.ID, "ws", nil)

	// 2. Rotate twice rapidly before the agent ever authenticates with the first rotated cred.
	if err := h.RotateCredential(srv.ID); err != nil {
		t.Fatalf("first rotate: %v", err)
	}
	if err := h.RotateCredential(srv.ID); err != nil {
		t.Fatalf("second rotate: %v", err)
	}
	var env1, env2 agentproto.Envelope
	env1 = <-s.out
	env2 = <-s.out
	var rot1, rot2 agentproto.CredentialRotate
	_ = env1.Decode(&rot1)
	_ = env2.Decode(&rot2)

	// Original working credential MUST still work (was not overwritten by unconfirmed rot1!).
	if code := pingWith(origCred); code != 200 {
		t.Fatalf("original credential rejected after double rotate: %d", code)
	}
	// Even 2 hours after rotation (before rot2 is confirmed), origCred stays valid (24h unconfirmed TTL).
	twoHoursAgo := time.Now().UTC().Add(-2 * time.Hour)
	h.DB.Model(&model.AgentCredential{}).Where("server_id = ?", srv.ID).Update("rotated_at", twoHoursAgo)
	if code := pingWith(origCred); code != 200 {
		t.Fatalf("original credential rejected at 2h before new cred confirmed: %d", code)
	}

	// Once agent authenticates with rot2, LastUsedAt is updated immediately.
	if code := pingWith(rot2.NewCredential); code != 200 {
		t.Fatalf("new rotated credential rejected: %d", code)
	}
	var confirmed model.AgentCredential
	h.DB.Where("server_id = ?", srv.ID).Take(&confirmed)
	if confirmed.LastUsedAt == nil || confirmed.LastUsedAt.Before(*confirmed.RotatedAt) {
		t.Fatalf("LastUsedAt not updated on new credential confirmation: %+v", confirmed)
	}
	// Within 10m grace after confirmation, origCred still works; after 10m grace expires, origCred is rejected.
	if code := pingWith(origCred); code != 200 {
		t.Fatalf("original credential rejected during post-confirm grace: %d", code)
	}
	elevenMinAgo := time.Now().UTC().Add(-11 * time.Minute)
	twelveMinAgo := time.Now().UTC().Add(-12 * time.Minute)
	h.DB.Model(&model.AgentCredential{}).Where("server_id = ?", srv.ID).Updates(map[string]any{
		"rotated_at":   twelveMinAgo,
		"last_used_at": elevenMinAgo,
	})
	if code := pingWith(origCred); code != 401 {
		t.Fatalf("expired previous credential accepted after grace window: %d", code)
	}
}
