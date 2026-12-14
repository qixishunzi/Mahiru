package outbound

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
	"mahiru/pkg/secret"
)

func setupOutboundTest(t *testing.T) (*gorm.DB, *gin.Engine) {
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
	d := &deps.Deps{
		DB:         db,
		Bus:        events.New(),
		Settings:   settings.New(db),
		Desired:    desired.New(db, settings.New(db)),
		Root:       r,
		Public:     r.Group("/api/v1"),
		Admin:      admin,
		User:       r.Group("/api/v1/user"),
		Background: func(func(context.Context)) {},
	}
	Register(d)
	return db, r
}

func TestPresentMasksAllSecretsAndBeforeSaveRestoresThem(t *testing.T) {
	db, r := setupOutboundTest(t)

	// 1) WireGuard outbound with PrivateKey and PresharedKey
	wgSpec := model.ProxySpec{
		Protocol: "wireguard",
		Server:   "198.51.100.10",
		Port:     51820,
		WireGuard: &model.WireGuardSpec{
			PrivateKey:    "wg-private-secret",
			PeerPublicKey: "wg-peer-public",
			PresharedKey:  "wg-psk-secret",
			Address:       []string{"10.7.0.2/32"},
		},
	}
	body, _ := json.Marshal(map[string]any{
		"name":  "wg-exit",
		"kind":  "wireguard",
		"proxy": wgSpec,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/outbounds", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("create wg outbound status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "wg-private-secret") || strings.Contains(w.Body.String(), "wg-psk-secret") {
		t.Fatalf("Present leaked WireGuard secrets even for admin with *: %s", w.Body.String())
	}
	var created struct {
		Data model.Outbound `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	id := created.Data.ID

	// Submit masked values back via PATCH; secrets in DB must be preserved
	maskedProxy := created.Data.Proxy.V
	patchBody, _ := json.Marshal(map[string]any{
		"name":  "wg-exit-renamed",
		"proxy": maskedProxy,
	})
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/outbounds/"+id, bytes.NewReader(patchBody))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("patch wg outbound status %d: %s", w2.Code, w2.Body.String())
	}
	var saved model.Outbound
	if err := db.Where("id = ?", id).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Proxy.V.WireGuard == nil || saved.Proxy.V.WireGuard.PrivateKey != "wg-private-secret" ||
		saved.Proxy.V.WireGuard.PresharedKey != "wg-psk-secret" {
		t.Fatalf("BeforeSave lost WireGuard secrets: %+v", saved.Proxy.V.WireGuard)
	}

	// 2) Unit test MaskProxySpec + RestoreMaskedProxySpec on ShadowTLS, ObfsPassword, Password, UUID
	orig := model.ProxySpec{
		Protocol:     "hysteria2",
		Server:       "198.51.100.11",
		Port:         443,
		Password:     "hy-pass",
		UUID:         "11111111-1111-4111-8111-111111111111",
		ObfsPassword: "hy-obfs-pass",
		ShadowTLS:    &model.ShadowTLSSpec{Password: "stls-pass", Handshake: "example.com"},
	}
	masked := MaskProxySpec(orig)
	if masked.Password != secret.Masked || masked.UUID != secret.Masked || masked.ObfsPassword != secret.Masked ||
		masked.ShadowTLS.Password != secret.Masked {
		t.Fatalf("MaskProxySpec missed secret: %+v", masked)
	}
	// Also test "********" 8-star mask restoration
	masked.ObfsPassword = "********"
	RestoreMaskedProxySpec(&masked, orig)
	if masked.Password != "hy-pass" || masked.UUID != orig.UUID || masked.ObfsPassword != "hy-obfs-pass" ||
		masked.ShadowTLS.Password != "stls-pass" {
		t.Fatalf("RestoreMaskedProxySpec failed: %+v", masked)
	}
}

func TestReferencesJSONBLikeAndDBError(t *testing.T) {
	db, _ := setupOutboundTest(t)
	ob := model.Outbound{Name: "leaf", Kind: model.OutboundDirect}
	db.Create(&ob)
	grp := model.Outbound{Name: "grp", Kind: model.OutboundGroup, Members: model.J([]string{ob.ID})}
	db.Create(&grp)
	pol := model.RoutingPolicy{Name: "pol", Scope: model.ScopeGlobal, DefaultAction: model.J(model.RouteAction{Type: "outbound", OutboundID: ob.ID})}
	db.Create(&pol)
	dnp := model.DNSPolicy{Name: "dns", Scope: "global", Servers: model.J([]model.DNSServerSpec{{Tag: "g", Address: "https://8.8.8.8/dns-query", DetourID: ob.ID}})}
	db.Create(&dnp)

	refs, err := References(db, ob.ID)
	if err != nil || len(refs) != 3 {
		t.Fatalf("References = %+v, err = %v (want 3 refs)", refs, err)
	}
	sqlDB, _ := db.DB()
	_ = sqlDB.Close()
	if _, err := References(db, ob.ID); err == nil {
		t.Fatal("expected error when DB is closed, got nil")
	}
}
