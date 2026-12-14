package ruleset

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
	"mahiru/internal/crud"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func TestRuleSetMetaInlineContentAndYAML(t *testing.T) {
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

	// 1) Verify /meta exposes content WITHOUT Hidden: true and WITHOUT List: true
	foundContent := false
	for _, m := range crud.Metas() {
		if m.Name != "rule-sets" {
			continue
		}
		for _, f := range m.Fields {
			if f.Name == "content" {
				foundContent = true
				if f.Hidden {
					t.Fatal("rule-sets content field must NOT have Hidden: true")
				}
				if f.List {
					t.Fatal("rule-sets content field must NOT have List: true")
				}
			}
		}
	}
	if !foundContent {
		t.Fatal("content field missing from rule-sets meta")
	}

	// 2) Create inline YAML ruleset via POST /rule-sets
	yamlContent := "payload:\n  - '+.openai.com'\n  - 'DOMAIN,claude.ai'\n"
	body, _ := json.Marshal(map[string]any{
		"name":    "ai-yaml",
		"kind":    "domain",
		"source":  "inline",
		"format":  "yaml",
		"content": yamlContent,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/rule-sets", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatalf("create inline yaml ruleset failed: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Data model.RuleSet `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.Entries != 2 || created.Data.Content != yamlContent {
		t.Fatalf("unexpected created ruleset: %+v", created.Data)
	}

	// 3) List omits content, GET /:id includes content
	wl := httptest.NewRecorder()
	r.ServeHTTP(wl, httptest.NewRequest(http.MethodGet, "/api/v1/admin/rule-sets", nil))
	var listResp struct {
		Data []model.RuleSet `json:"data"`
	}
	_ = json.Unmarshal(wl.Body.Bytes(), &listResp)
	if len(listResp.Data) != 1 || listResp.Data[0].Content != "" {
		t.Fatalf("list should omit large content field, got %+v", listResp.Data)
	}

	wg := httptest.NewRecorder()
	r.ServeHTTP(wg, httptest.NewRequest(http.MethodGet, "/api/v1/admin/rule-sets/"+created.Data.ID, nil))
	var getResp struct {
		Data model.RuleSet `json:"data"`
	}
	_ = json.Unmarshal(wg.Body.Bytes(), &getResp)
	if getResp.Data.Content != yamlContent {
		t.Fatalf("get /:id must return full content, got %q", getResp.Data.Content)
	}

	// 4) References uses CAST(match AS TEXT) LIKE
	pol := model.RoutingPolicy{Name: "p", Scope: model.ScopeGlobal}
	db.Create(&pol)
	db.Create(&model.RoutingRule{PolicyID: pol.ID, Name: "r1", Match: model.J(model.RouteMatch{RuleSets: []string{created.Data.ID}})})
	wr := httptest.NewRecorder()
	r.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, "/api/v1/admin/rule-sets/"+created.Data.ID+"/references", nil))
	if wr.Code != http.StatusOK || !bytes.Contains(wr.Body.Bytes(), []byte("r1")) {
		t.Fatalf("references failed: %d %s", wr.Code, wr.Body.String())
	}
}
