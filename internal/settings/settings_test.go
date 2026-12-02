package settings

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	kr, err := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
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
	return db
}

type acmeAccount struct {
	Email string `json:"email"`
	Key   string `json:"key"`
}

func storedValue(t *testing.T, db *gorm.DB, key string) any {
	t.Helper()
	var row model.SystemSetting
	if err := db.Where("key = ?", key).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Value.V
}

func TestACMEAccountsEncrypted(t *testing.T) {
	db := testDB(t)
	s := New(db)
	in := map[string]acmeAccount{"a@example.com|": {Email: "a@example.com", Key: "-----BEGIN EC PRIVATE KEY-----\nabc\n-----END EC PRIVATE KEY-----\n"}}
	if err := s.Set("acme_accounts", in); err != nil {
		t.Fatal(err)
	}
	v, ok := storedValue(t, db, "acme_accounts").(string)
	if !ok || !secret.IsEncrypted(v) || strings.Contains(v, "PRIVATE KEY") {
		t.Fatalf("acme_accounts stored unencrypted: %v", v)
	}
	var out map[string]acmeAccount
	if err := New(db).Get("acme_accounts", &out); err != nil {
		t.Fatal(err)
	}
	if out["a@example.com|"].Key != in["a@example.com|"].Key {
		t.Fatalf("round trip: %+v", out)
	}
}

func TestPlainSecretSettingLoadsAndIsResealed(t *testing.T) {
	db := testDB(t)
	// written by an older version, before acme_accounts was a secret key
	plain := map[string]any{"a@example.com|": map[string]any{"email": "a@example.com", "key": "PRIVATE KEY DATA"}}
	if err := db.Create(&model.SystemSetting{Key: "acme_accounts", Value: model.J[any](plain), UpdatedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	var out map[string]acmeAccount
	if err := New(db).Get("acme_accounts", &out); err != nil {
		t.Fatal(err)
	}
	if out["a@example.com|"].Key != "PRIVATE KEY DATA" {
		t.Fatalf("plain value not loaded: %+v", out)
	}
	v, ok := storedValue(t, db, "acme_accounts").(string)
	if !ok || !secret.IsEncrypted(v) {
		t.Fatalf("plain value not encrypted after load: %v", storedValue(t, db, "acme_accounts"))
	}
	out = nil
	if err := New(db).Get("acme_accounts", &out); err != nil {
		t.Fatal(err)
	}
	if out["a@example.com|"].Key != "PRIVATE KEY DATA" {
		t.Fatalf("resealed value not readable: %+v", out)
	}
}
