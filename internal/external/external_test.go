package external

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/subscription/format"
	"mahiru/pkg/secret"
)

func setupExternalTest(t *testing.T) (*gorm.DB, *gin.Engine) {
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
	r := gin.New()
	admin := r.Group("/api/v1/admin")
	admin.Use(func(c *gin.Context) {
		c.Set("mahiru.principal", auth.SystemPrincipal)
		c.Next()
	})
	st := settings.New(db)
	des := desired.New(db, st)
	d := &deps.Deps{
		DB:         db,
		Bus:        events.New(),
		Settings:   st,
		Desired:    des,
		Root:       r,
		Public:     r.Group("/api/v1"),
		Admin:      admin,
		User:       r.Group("/api/v1/user"),
		Background: func(func(context.Context)) {},
	}
	Register(d)
	return db, r
}

func TestExternalMaskingScopedUpsertAndOutboundValidation(t *testing.T) {
	db, r := setupExternalTest(t)

	// 1) Scoped manual upsert (subID == nil) must NOT mix admin (owner == nil) and user (owner != nil) nodes
	nSpec := format.Node{
		Name: "HK-HY2",
		Spec: model.ProxySpec{
			Protocol:     "hysteria2",
			Server:       "198.51.100.20",
			Port:         443,
			Password:     "hy-secret",
			Obfs:         "salamander",
			ObfsPassword: "obfs-secret",
			TLS:          model.SecuritySpec{Type: "tls", SNI: "hk.example.com"},
		},
	}
	u1 := "usr_alice"
	cr1, _, _, err := upsert(db, nil, nil, []format.Node{nSpec}, model.GroupFilter{})
	if err != nil || cr1 != 1 {
		t.Fatalf("admin upsert: cr=%d err=%v", cr1, err)
	}
	cr2, _, _, err := upsert(db, nil, &u1, []format.Node{nSpec}, model.GroupFilter{})
	if err != nil || cr2 != 1 {
		t.Fatalf("user upsert must create separate row instead of overwriting admin row: cr=%d err=%v", cr2, err)
	}
	var total int64
	db.Model(&model.ExternalNode{}).Count(&total)
	if total != 2 {
		t.Fatalf("expected 2 isolated external nodes, got %d", total)
	}

	// 2) Present masks ObfsPassword / Password; PATCH preserves secrets via BeforeSave
	var adminNode model.ExternalNode
	if err := db.Where("owner_user_id IS NULL").Take(&adminNode).Error; err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/external-nodes/"+adminNode.ID, nil))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "obfs-secret") || strings.Contains(w.Body.String(), "hy-secret") {
		t.Fatalf("external Present leaked secrets: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Data model.ExternalNode `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	patchBody, _ := json.Marshal(map[string]any{"name": "HK-HY2-Edited", "spec": got.Data.Spec.V})
	wp := httptest.NewRecorder()
	reqP := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/external-nodes/"+adminNode.ID, bytes.NewReader(patchBody))
	reqP.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wp, reqP)
	if wp.Code != http.StatusOK {
		t.Fatalf("patch external node: %d %s", wp.Code, wp.Body.String())
	}
	db.Where("id = ?", adminNode.ID).Take(&adminNode)
	if adminNode.Spec.V.ObfsPassword != "obfs-secret" || adminNode.Spec.V.Password != "hy-secret" {
		t.Fatalf("BeforeSave lost secrets: %+v", adminNode.Spec.V)
	}

	// 3) asOutbound rejects unknown ServerID, deduplicates Tag, and masks response secrets
	badSrv, _ := json.Marshal(map[string]any{"server_id": "srv_nonexistent", "tag": "ext-hk"})
	wb := httptest.NewRecorder()
	reqB := httptest.NewRequest(http.MethodPost, "/api/v1/admin/external-nodes/"+adminNode.ID+"/as-outbound", bytes.NewReader(badSrv))
	reqB.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wb, reqB)
	if wb.Code == http.StatusCreated || wb.Code == http.StatusOK {
		t.Fatalf("expected unknown server_id to be rejected, got %d", wb.Code)
	}

	for i := 0; i < 2; i++ {
		okBody, _ := json.Marshal(map[string]any{"tag": "ext-hk"})
		wo := httptest.NewRecorder()
		reqO := httptest.NewRequest(http.MethodPost, "/api/v1/admin/external-nodes/"+adminNode.ID+"/as-outbound", bytes.NewReader(okBody))
		reqO.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(wo, reqO)
		if wo.Code != http.StatusCreated {
			t.Fatalf("as-outbound #%d failed: %d %s", i+1, wo.Code, wo.Body.String())
		}
		if strings.Contains(wo.Body.String(), "obfs-secret") {
			t.Fatalf("as-outbound response leaked secret: %s", wo.Body.String())
		}
	}
	var outs []model.Outbound
	db.Order("created_at").Find(&outs)
	if len(outs) != 2 || outs[0].Tag == outs[1].Tag {
		t.Fatalf("expected deduplicated tags across 2 outbounds, got %+v", outs)
	}
}
