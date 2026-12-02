package database

import (
	"errors"
	"path/filepath"
	"testing"

	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func TestKeyCheck(t *testing.T) {
	k1, k2 := make([]byte, 32), make([]byte, 32)
	k2[0] = 1
	use := func(k []byte) {
		kr, _ := secret.NewKeyring(1, map[int][]byte{1: k})
		secret.SetDefault(kr)
	}
	use(k1)
	dir := t.TempDir()
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	// a database from before the check, with a secret written under k1
	if err := db.Create(&model.Inbound{Name: "a", Tag: "in-a", Protocol: "vless", Port: 1, RealityPrivateKey: secret.String("priv")}).Error; err != nil {
		t.Fatal(err)
	}
	use(k2)
	if err := KeyCheck(db, k2); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("an unreadable secret must be caught before the fingerprint is recorded: %v", err)
	}
	use(k1)
	if err := KeyCheck(db, k1); err != nil {
		t.Fatal(err)
	}
	if err := KeyCheck(db, k1); err != nil {
		t.Fatal(err)
	}
	if err := KeyCheck(db, k2); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("a different key must be refused: %v", err)
	}
}
