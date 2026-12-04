package backup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func TestSecretsEncryptedAtRest(t *testing.T) {
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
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
	m := &module{d: &deps.Deps{DB: db, Settings: settings.New(db)}}
	in := settings.Backup{Keep: 3, Storage: "webdav", Passphrase: "a-long-passphrase",
		WebDAV: map[string]string{"url": "https://dav.example/b", "username": "u", "password": "dav-pass"}}
	if err := m.saveCfg(in); err != nil {
		t.Fatal(err)
	}
	var row model.SystemSetting
	db.Where("key = ?", "backup").Take(&row)
	raw := toJSON(row.Value.V)
	if strings.Contains(raw, "dav-pass") || strings.Contains(raw, "a-long-passphrase") {
		t.Fatalf("secrets stored in plain text: %s", raw)
	}
	got := (&module{d: &deps.Deps{DB: db, Settings: settings.New(db)}}).cfg()
	if got.WebDAV["password"] != "dav-pass" || got.Passphrase != "a-long-passphrase" || got.WebDAV["username"] != "u" {
		t.Fatalf("not read back: %+v", got)
	}
}

func TestWebDAVProbe(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if u, p, _ := r.BasicAuth(); u != "u" || p != "pw" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	b := settings.Backup{Storage: "webdav", WebDAV: map[string]string{"url": srv.URL + "/bk", "username": "u", "password": "pw"}}
	if err := remotePut(context.Background(), nil, b, "probe.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := remoteDelete(context.Background(), b, "probe.txt"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "PUT /bk/probe.txt,DELETE /bk/probe.txt" {
		t.Fatalf("calls %v", calls)
	}
	b.WebDAV["password"] = "wrong"
	if err := remotePut(context.Background(), nil, b, "probe.txt", []byte("x")); err == nil {
		t.Fatal("a refused upload must fail")
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
