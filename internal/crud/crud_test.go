package crud

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/auth"
	"mahiru/internal/database"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func setup(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s, _ := db.DB(); s.Close() })
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{Kind: auth.KindAdmin, ID: "adm_test", Name: "t", Perms: auth.NewPermSet([]string{"*"})})
	})
	Register(g, &Deps{DB: db}, &Resource[model.WireGuardPeer]{
		Name: "peers", Perm: "wireguard",
		Fields: []Field{
			{Name: "interface_id", Type: TString, Required: true, List: true},
			{Name: "name", Type: TString, Required: true, List: true, Search: true},
			{Name: "public_key", Type: TString, Required: true},
			{Name: "preshared_key", Type: TSecret},
			{Name: "keepalive_sec", Type: TInt, ReadOnly: true},
			{Name: "enabled", Type: TBool},
		},
		// hook derives a field that is not part of the patch
		Validate: func(c *Ctx, p *model.WireGuardPeer, old *model.WireGuardPeer) error {
			p.KeepaliveSec = len(p.Name)
			return nil
		},
		References: func(db *gorm.DB, id string) ([]httpx.Reference, error) {
			var p model.WireGuardPeer
			db.Where("id = ?", id).Take(&p)
			if p.Name == "locked" {
				return []httpx.Reference{{Type: "x", ID: "1"}}, nil
			}
			return nil, nil
		},
	})
	return r, db
}

func do(t *testing.T, r *gin.Engine, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestCRUDSemantics(t *testing.T) {
	r, db := setup(t)
	code, out := do(t, r, "POST", "/peers", map[string]any{"interface_id": "wgi_1", "name": "abc", "public_key": "k", "preshared_key": "s3cret", "enabled": false})
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["data"].(map[string]any)["id"].(string)
	var p model.WireGuardPeer
	db.Where("id = ?", id).Take(&p)
	if p.Enabled {
		t.Fatal("explicit false on a default:true column must be stored")
	}
	if p.KeepaliveSec != 3 || p.PresharedKey.Plain() != "s3cret" {
		t.Fatalf("create values wrong: %+v", p)
	}
	if out["data"].(map[string]any)["preshared_key"] != secret.Masked {
		t.Fatal("secret must be masked in output")
	}
	// patch name only: the hook-derived keepalive must be persisted too; masked secret keeps the old value;
	// read-only fields in the body are ignored
	code, out = do(t, r, "PATCH", "/peers/"+id, map[string]any{"name": "abcdef", "preshared_key": secret.Masked, "keepalive_sec": 99})
	if code != 200 {
		t.Fatalf("patch: %d %v", code, out)
	}
	db.Where("id = ?", id).Take(&p)
	if p.Name != "abcdef" || p.KeepaliveSec != 6 {
		t.Fatalf("hook-changed column lost on update: %+v", p)
	}
	if p.PresharedKey.Plain() != "s3cret" {
		t.Fatal("masked secret must not overwrite the stored value")
	}
	if code, _ := do(t, r, "PATCH", "/peers/"+id, map[string]any{"bogus": 1}); code != 400 {
		t.Fatalf("unknown field must be rejected, got %d", code)
	}
	if code, _ := do(t, r, "PATCH", "/peers/"+id, map[string]any{"name": ""}); code != 400 {
		t.Fatalf("required field cleared must be rejected, got %d", code)
	}
	code, out = do(t, r, "GET", "/peers?q=abcd", nil)
	if code != 200 || out["meta"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("search: %d %v", code, out)
	}
	do(t, r, "PATCH", "/peers/"+id, map[string]any{"name": "locked"})
	if code, out := do(t, r, "DELETE", "/peers/"+id, nil); code != 409 || out["error"].(map[string]any)["code"] != "in_use" {
		t.Fatalf("referenced delete must be refused: %d %v", code, out)
	}
	do(t, r, "PATCH", "/peers/"+id, map[string]any{"name": "free"})
	if code, _ := do(t, r, "DELETE", "/peers/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
}

func TestIntegerPrimaryKeySearchAndLoadSafety(t *testing.T) {
	r, db := setup(t)
	g := r.Group("/", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{Kind: auth.KindAdmin, ID: "adm_test", Name: "t", Perms: auth.NewPermSet([]string{"*"})})
	})
	Register(g, &Deps{DB: db}, &Resource[model.SpeedtestResult]{
		Name:        "speedtest-results",
		Perm:        "speedtests",
		DefaultSort: "at desc",
		ReadOnly:    true,
		Fields: []Field{
			{Name: "kind", Type: TString, List: true, Search: true},
			{Name: "target_id", Type: TString, List: true, Search: true},
		},
	})
	res := model.SpeedtestResult{Kind: "tcp_ping", TargetID: "nod_1", OK: true}
	if err := db.Create(&res).Error; err != nil {
		t.Fatal(err)
	}
	// Searching ?q=tcp_ping (contains underscore!) must NOT bind string "tcp_ping" to integer `id = ?`.
	code, out := do(t, r, "GET", "/speedtest-results?q=tcp_ping", nil)
	if code != 200 || out["meta"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("search string with underscore on uint64 PK: %d %v", code, out)
	}
	// Numeric ?q=<id> matches integer PK cleanly.
	code, out = do(t, r, "GET", "/speedtest-results?q=1", nil)
	if code != 200 || out["meta"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("search numeric ID on uint64 PK: %d %v", code, out)
	}
	// Non-numeric /:id returns 404 without sending invalid bigint syntax to SQL.
	if code, _ := do(t, r, "GET", "/speedtest-results/tcp_ping", nil); code != 404 {
		t.Fatalf("GET non-numeric id on uint64 PK: got %d, want 404", code)
	}
	if code, _ := do(t, r, "GET", "/speedtest-results/1", nil); code != 200 {
		t.Fatalf("GET numeric id on uint64 PK: got %d, want 200", code)
	}
}

func TestPresentManyBatching(t *testing.T) {
	r, db := setup(t)
	g := r.Group("/", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{Kind: auth.KindAdmin, ID: "adm_test", Name: "t", Perms: auth.NewPermSet([]string{"*"})})
	})
	var presentCalls, presentManyCalls int
	Register(g, &Deps{DB: db}, &Resource[model.ServerGroup]{
		Name: "batch-groups", Perm: "servers",
		Fields: []Field{
			{Name: "name", Type: TString, Required: true, List: true},
		},
		Present: func(c *Ctx, obj *model.ServerGroup) any {
			presentCalls++
			return map[string]any{"id": obj.ID, "name": obj.Name, "via": "single"}
		},
		PresentMany: func(c *Ctx, items []model.ServerGroup) []any {
			presentManyCalls++
			out := make([]any, len(items))
			for i := range items {
				out[i] = map[string]any{"id": items[i].ID, "name": items[i].Name, "via": "batch"}
			}
			return out
		},
	})

	// Empty list calls PresentMany once and returns empty JSON array.
	code, out := do(t, r, "GET", "/batch-groups", nil)
	if code != 200 || presentManyCalls != 1 || presentCalls != 0 {
		t.Fatalf("empty list: code=%d many=%d single=%d", code, presentManyCalls, presentCalls)
	}
	if arr, ok := out["data"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("expected empty array, got %#v", out["data"])
	}

	// Create 3 rows (each POST uses single Present).
	var ids []string
	for _, name := range []string{"g1", "g2", "g3"} {
		code, res := do(t, r, "POST", "/batch-groups", map[string]any{"name": name})
		if code != 201 {
			t.Fatalf("create %s: %d %v", name, code, res)
		}
		m := res["data"].(map[string]any)
		if m["via"] != "single" {
			t.Fatalf("POST should use Present, got %v", m)
		}
		ids = append(ids, m["id"].(string))
	}
	if presentCalls != 3 {
		t.Fatalf("expected 3 Present calls on POST, got %d", presentCalls)
	}

	// GET list calls PresentMany ONCE for all 3 items and does NOT call Present.
	code, out = do(t, r, "GET", "/batch-groups", nil)
	if code != 200 {
		t.Fatalf("list: %d %v", code, out)
	}
	if presentManyCalls != 2 || presentCalls != 3 {
		t.Fatalf("list should call PresentMany once (many=%d, single=%d)", presentManyCalls, presentCalls)
	}
	items := out["data"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
	for _, raw := range items {
		if raw.(map[string]any)["via"] != "batch" {
			t.Fatalf("expected batch item, got %v", raw)
		}
	}

	// GET /:id still calls single Present.
	code, out = do(t, r, "GET", "/batch-groups/"+ids[0], nil)
	if code != 200 || presentCalls != 4 || out["data"].(map[string]any)["via"] != "single" {
		t.Fatalf("GET /:id should use Present: code=%d single=%d out=%v", code, presentCalls, out)
	}
}
