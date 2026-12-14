package dns

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/dns/provider"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

type stubProvider struct {
	zone    provider.Zone
	records []provider.Record
}

func (s *stubProvider) Kind() string                 { return provider.KindCloudflare }
func (s *stubProvider) Verify(context.Context) error { return nil }
func (s *stubProvider) ListZones(context.Context) ([]provider.Zone, error) {
	return []provider.Zone{s.zone}, nil
}
func (s *stubProvider) FindZone(context.Context, string) (provider.Zone, error) {
	return s.zone, nil
}
func (s *stubProvider) ListRecords(context.Context, provider.Zone, string, string) ([]provider.Record, error) {
	return s.records, nil
}
func (s *stubProvider) CreateRecord(_ context.Context, _ provider.Zone, r provider.Record) (provider.Record, error) {
	r.ID = "rec-created"
	return r, nil
}
func (s *stubProvider) UpdateRecord(_ context.Context, _ provider.Zone, r provider.Record) (provider.Record, error) {
	return r, nil
}
func (s *stubProvider) DeleteRecord(context.Context, provider.Zone, string) error { return nil }

func TestDomainZoneIDResetAndAutoSync(t *testing.T) {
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
		Root:       r,
		Public:     r.Group("/api/v1"),
		Admin:      admin,
		User:       r.Group("/api/v1/user"),
		Background: func(func(context.Context)) {},
	}
	Register(d)

	dp1 := model.DNSProvider{Name: "cf-1", Kind: provider.KindCloudflare, Credentials: secret.JSON[map[string]string]{V: map[string]string{"api_token": "tok1"}}}
	dp2 := model.DNSProvider{Name: "cf-2", Kind: provider.KindCloudflare, Credentials: secret.JSON[map[string]string]{V: map[string]string{"api_token": "tok2"}}}
	db.Create(&dp1)
	db.Create(&dp2)

	dm := model.Domain{Name: "alpha.example.com", ProviderID: &dp1.ID, ZoneID: "stale-zone-1"}
	db.Create(&dm)

	// 1) Changing Domain.Name resets ZoneID to ""
	patchName, _ := json.Marshal(map[string]any{"name": "beta.example.com"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/domains/"+dm.ID, bytes.NewReader(patchName))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("patch domain name failed: %d %s", w.Code, w.Body.String())
	}
	var got model.Domain
	db.Where("id = ?", dm.ID).Take(&got)
	if got.ZoneID != "" {
		t.Fatalf("expected ZoneID reset on Name change, got %q", got.ZoneID)
	}

	// 2) Changing Domain.ProviderID also resets ZoneID to ""
	db.Model(&dm).Update("zone_id", "stale-zone-2")
	patchProv, _ := json.Marshal(map[string]any{"provider_id": dp2.ID})
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/domains/"+dm.ID, bytes.NewReader(patchProv))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("patch domain provider_id failed: %d %s", w2.Code, w2.Body.String())
	}
	db.Where("id = ?", dm.ID).Take(&got)
	if got.ZoneID != "" {
		t.Fatalf("expected ZoneID reset on ProviderID change, got %q", got.ZoneID)
	}

	// 3) AutoSync imports provider records and populates new ZoneID
	db.Model(&dm).Update("auto_sync", true)
	m := &module{
		d: d,
		newProvider: func(string, map[string]string) (provider.Provider, error) {
			return &stubProvider{
				zone: provider.Zone{ID: "resolved-zone-99", Name: "beta.example.com"},
				records: []provider.Record{
					{ID: "p-rec-1", Name: "edge.beta.example.com", Type: "A", Content: "198.51.100.88", TTL: 120},
				},
			}, nil
		},
	}
	m.syncAutoDomains(context.Background())

	db.Where("id = ?", dm.ID).Take(&got)
	if got.ZoneID != "resolved-zone-99" {
		t.Fatalf("expected auto-sync to resolve ZoneID 'resolved-zone-99', got %q", got.ZoneID)
	}
	var recs []model.DNSRecord
	db.Where("domain_id = ?", dm.ID).Find(&recs)
	if len(recs) != 1 || recs[0].Name != "edge" || recs[0].Content != "198.51.100.88" {
		t.Fatalf("expected auto-sync to import record, got %+v", recs)
	}
}
