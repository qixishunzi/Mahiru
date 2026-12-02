package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mahiru/internal/config"
	"mahiru/internal/panel"
)

// TestSetupWizard: a fresh panel can only be set up with the setup link's
// token, the token goes with the first administrator, and that
// administrator can sign in right away.
func TestSetupWizard(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	p := startPanel(t, dir, port)
	defer p.stop()
	base := "http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1"
	jar, _ := cookiejar.New(nil)
	cl := &http.Client{Jar: jar}
	post := func(path string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", base+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out) // error bodies are checked by status
		return resp.StatusCode, out
	}

	raw, err := os.ReadFile(panel.SetupTokenPath(dir))
	if err != nil {
		t.Fatalf("no setup token on a fresh panel: %v", err)
	}
	tok := strings.TrimSpace(string(raw))

	if code, _ := post("/setup/check", map[string]string{"token": "wrong"}); code != 403 {
		t.Fatalf("check with a wrong token: %d", code)
	}
	code, out := post("/setup/check", map[string]string{"token": tok})
	if code != 200 || out["data"].(map[string]any)["database"] != "sqlite" {
		t.Fatalf("check: %d %v", code, out)
	}
	// staying on SQLite needs no restart
	if code, out := post("/setup/database", map[string]any{"token": tok, "driver": "sqlite"}); code != 200 || out["data"].(map[string]any)["restart"] != false {
		t.Fatalf("database sqlite: %d %v", code, out)
	}
	// PostgreSQL that is not there is refused before anything is written
	if code, _ := post("/setup/database", map[string]any{"token": tok, "driver": "postgres", "host": "127.0.0.1", "port": freePort(t), "user": "u", "password": "secretpw", "name": "db"}); code != 400 {
		t.Fatalf("unreachable postgres: %d", code)
	}
	if _, ok, _ := config.ReadDatabaseFile(dir); ok {
		t.Fatal("database.json written for a database that could not be reached")
	}

	admin := map[string]string{"admin_username": "owner", "admin_password": "Very-Long-Pass-123", "site_name": "Test"}
	if code, _ := post("/setup", admin); code != 403 {
		t.Fatalf("setup without the token: %d", code)
	}
	admin["token"] = tok
	if code, out := post("/setup", admin); code != 201 {
		t.Fatalf("setup: %d %v", code, out)
	}
	if _, err := os.Stat(panel.SetupTokenPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup token still there: %v", err)
	}
	if code, _ := post("/setup", admin); code != 403 {
		t.Fatalf("second setup: %d", code)
	}
	if code, _ := post("/setup/check", map[string]string{"token": tok}); code != 403 {
		t.Fatalf("check after setup: %d", code)
	}
	if code, out := post("/auth/login", map[string]string{"username": "owner", "password": "Very-Long-Pass-123"}); code != 200 {
		t.Fatalf("login after setup: %d %v", code, out)
	}
}

// TestDatabaseFileOverride: the wizard's database.json picks the database
// unless MAHIRU_DB_* is set.
func TestDatabaseFileOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAHIRU_DATA_DIR", dir)
	t.Setenv("MAHIRU_DB_DRIVER", "")
	t.Setenv("MAHIRU_DB_DSN", "")
	if err := config.WriteDatabaseFile(dir, config.DatabaseFile{Driver: "postgres", DSN: "postgres://u:p@db:5432/m"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(dir, "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Driver != "postgres" || cfg.Database.DSN != "postgres://u:p@db:5432/m" {
		t.Fatalf("database.json ignored: %+v", cfg.Database)
	}
	t.Setenv("MAHIRU_DB_DRIVER", "sqlite")
	cfg, err = config.Load(filepath.Join(dir, "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Driver != "sqlite" || cfg.Database.DSN != filepath.Join(dir, "mahiru.db") {
		t.Fatalf("environment should win: %+v", cfg.Database)
	}
}
