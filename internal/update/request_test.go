package update

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
)

// The updater request names a panel version, or "agent" for the latest agent
// program alone (installed again when it is already current).
func TestUpdateRequest(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	m := &module{d: &deps.Deps{DB: db, Cfg: config.Panel{DataDir: dir}}}
	ud := filepath.Join(dir, "update")
	state := filepath.Clean(dir) + "-update"
	t.Cleanup(func() { os.RemoveAll(state) })
	os.MkdirAll(state, 0o755)
	os.MkdirAll(ud, 0o750)

	post := func(body string) error {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/updates/panel", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		return m.panelUpdate(c)
	}
	request := func() string {
		b, _ := os.ReadFile(filepath.Join(ud, "request"))
		os.Remove(filepath.Join(ud, "request"))
		os.Remove(filepath.Join(ud, "status"))
		return strings.TrimSpace(string(b))
	}

	if err := post(`{}`); err == nil {
		t.Fatal("no updater installed: refused")
	}
	os.WriteFile(filepath.Join(state, ".enabled"), nil, 0o640)
	for _, c := range []struct{ body, want string }{
		{`{}`, "latest"},
		{`{"version":"v1.2.3"}`, "v1.2.3"},
		{`{"target":"agent"}`, "agent"},
		{`{"target":"agent","version":"v9.9.9"}`, "agent"},
		{`{"reinstall":true}`, "reinstall"},
		{`{"target":"panel","reinstall":true,"version":"v1.2.3"}`, "v1.2.3"},
	} {
		if err := post(c.body); err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		if got := request(); got != c.want {
			t.Fatalf("%s: request %q, want %q", c.body, got, c.want)
		}
	}
	for _, body := range []string{`{"version":"agent"}`, `{"version":"v1; reboot"}`, `{"target":"xray"}`} {
		if err := post(body); err == nil {
			t.Fatalf("%s must be refused", body)
		}
	}
}
