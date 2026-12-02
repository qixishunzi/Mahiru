package auth

import (
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/database"
	"mahiru/internal/model"
)

// The shared login: an administrator whose password matches comes first,
// then users; failures look the same.
func TestSharedLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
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
	ah, _ := HashPassword("admin-pass-123")
	uh, _ := HashPassword("user-pass-123")
	db.Create(&model.Admin{Username: "sam", PasswordHash: ah, Status: model.StatusActive})
	db.Create(&model.User{Username: "sam", PasswordHash: uh, Status: model.StatusActive, RatioNum: 1, RatioDen: 1})
	db.Create(&model.User{Username: "ann", PasswordHash: uh, Status: model.StatusActive, RatioNum: 1, RatioDen: 1})
	s := NewService(db, time.Hour, time.Hour)
	login := func(name, pw string, admins, users bool) (*model.Admin, *model.User, error) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/api/v1/auth/login", nil)
		c.Request.Header.Set("Content-Type", "application/json")
		a, u, _, _, err := s.Login(c, LoginInput{Username: name, Password: pw}, admins, users)
		return a, u, err
	}
	if a, _, err := login("sam", "admin-pass-123", true, true); err != nil || a == nil {
		t.Fatalf("admin password signs in the administrator: %v", err)
	}
	if _, u, err := login("Sam", "user-pass-123", true, true); err != nil || u == nil || u.Username != "sam" {
		t.Fatalf("the user with the same name signs in with the user password: %v", err)
	}
	if _, u, err := login("ann", "user-pass-123", true, true); err != nil || u == nil {
		t.Fatalf("user: %v", err)
	}
	for _, c := range []struct {
		name, pw      string
		admins, users bool
	}{
		{"sam", "admin-pass-123", false, true}, // administrators not allowed at this address
		{"ann", "user-pass-123", true, false},  // users not allowed at this address
		{"ann", "wrong-password", true, true},
		{"nobody", "whatever-123", true, true},
	} {
		if _, _, err := login(c.name, c.pw, c.admins, c.users); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s/%v/%v: got %v, want the wrong-password answer", c.name, c.admins, c.users, err)
		}
	}
}
