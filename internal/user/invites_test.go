package user

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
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
	return db
}

func invite(t *testing.T, db *gorm.DB, tok string, expires time.Time) {
	t.Helper()
	if err := db.Create(&model.UserInvite{TokenHash: HashInviteToken(tok), Token: secret.String(tok), ExpiresAt: expires}).Error; err != nil {
		t.Fatal(err)
	}
}

func notFound(err error) bool {
	var he *httpx.Error
	return errors.As(err, &he) && he.Status == 404
}

func TestInviteCreatesOneUser(t *testing.T) {
	db := testDB(t)
	invite(t, db, "tok-ok", time.Now().Add(time.Hour))
	invite(t, db, "tok-old", time.Now().Add(-time.Minute))

	if _, err := FindInvite(db, "tok-ok", time.Now()); err != nil {
		t.Fatalf("valid invite: %v", err)
	}
	if _, err := AcceptInvite(db, "tok-old", "late", "", "Passw0rd!long"); !notFound(err) {
		t.Fatalf("expired invite: %v", err)
	}
	if _, err := AcceptInvite(db, "nope", "x-user", "", "Passw0rd!long"); !notFound(err) {
		t.Fatalf("unknown invite: %v", err)
	}
	// a rejected sign-up (bad user name) leaves the invite usable
	if _, err := AcceptInvite(db, "tok-ok", "a b", "", "Passw0rd!long"); err == nil || notFound(err) {
		t.Fatalf("bad user name: %v", err)
	}
	u, err := AcceptInvite(db, "tok-ok", "alice2", "alice2@example.com", "Passw0rd!long")
	if err != nil || u.Username != "alice2" {
		t.Fatalf("accept: %v %+v", err, u)
	}
	var iv model.UserInvite
	db.Where("token_hash = ?", HashInviteToken("tok-ok")).Take(&iv)
	if iv.UsedAt == nil || iv.UserID == nil || *iv.UserID != u.ID {
		t.Fatalf("invite not used up: %+v", iv)
	}
	if _, err := AcceptInvite(db, "tok-ok", "bob2", "", "Passw0rd!long"); !notFound(err) {
		t.Fatalf("second use: %v", err)
	}
	var n int64
	db.Model(&model.User{}).Count(&n)
	if n != 1 {
		t.Fatalf("%d users created", n)
	}
}
