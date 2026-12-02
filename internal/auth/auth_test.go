package auth

import (
	"strings"
	"testing"
)

func TestArgon2idHashAndVerify(t *testing.T) {
	h, err := HashPassword("Correct-Horse-9")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected PHC string %s", h)
	}
	if rehash, err := VerifyPassword(h, "Correct-Horse-9"); err != nil || rehash {
		t.Fatalf("verify failed: %v rehash=%v", err, rehash)
	}
	if _, err := VerifyPassword(h, "wrong"); err != ErrMismatch {
		t.Fatalf("expected mismatch, got %v", err)
	}
	weak, _ := hashWith("pw", Argon2Params{Memory: 8 * 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16})
	if rehash, err := VerifyPassword(weak, "pw"); err != nil || !rehash {
		t.Fatal("weaker parameters must request a rehash")
	}
	if _, err := VerifyPassword("$2a$10$bcrypt", "x"); err == nil {
		t.Fatal("non argon2id hashes must be rejected")
	}
}

func TestPasswordPolicy(t *testing.T) {
	for pw, ok := range map[string]bool{"short1A!": false, "alllowercaseletters": false, "Lowercase123": true, "lower-case-12": true, "UPPER_lower": true} {
		if (ValidatePasswordPolicy(pw) == nil) != ok {
			t.Errorf("policy for %q: want ok=%v", pw, ok)
		}
	}
}

func TestPermSet(t *testing.T) {
	p := NewPermSet([]string{"servers:write", "users:read", "nodes:*"})
	cases := map[string]bool{"servers:read": true, "servers:write": true, "users:read": true, "users:write": false,
		"nodes:write": true, "plans:read": false, "servers:exec_task": false}
	for perm, want := range cases {
		if p.Has(perm) != want {
			t.Errorf("%s: want %v", perm, want)
		}
	}
	if !NewPermSet([]string{"*"}).Has("anything:write") {
		t.Error("wildcard must grant everything")
	}
	scoped := p.Intersect([]string{"servers:read", "users:write", "nodes:*"})
	if !scoped.Has("servers:read") || scoped.Has("servers:write") || scoped.Has("users:write") || !scoped.Has("nodes:write") {
		t.Errorf("token scopes must never exceed the owner's permissions: %v", scoped.List())
	}
}

func TestRecoveryCodes(t *testing.T) {
	plain, hashes := NewRecoveryCodes(10)
	if len(plain) != 10 || len(hashes) != 10 {
		t.Fatal("expected 10 codes")
	}
	seen := map[string]bool{}
	for i, c := range plain {
		if len(c) != 14 || seen[c] {
			t.Fatalf("bad or duplicate code %q", c)
		}
		seen[c] = true
		if hashRecovery(strings.ToUpper(c)) != hashes[i] {
			t.Fatal("recovery codes must be case-insensitive")
		}
	}
}

func TestTOTPReplayRejected(t *testing.T) {
	s := NewService(nil, 0, 0)
	key, err := s.NewTOTP("alice")
	if err != nil {
		t.Fatal(err)
	}
	code := currentCode(t, key.Secret())
	if !s.VerifyTOTPCode("adm_1", key.Secret(), code) {
		t.Fatal("valid code rejected")
	}
	if s.VerifyTOTPCode("adm_1", key.Secret(), code) {
		t.Fatal("replayed code accepted")
	}
	if s.VerifyTOTPCode("adm_1", key.Secret(), "000000") && code != "000000" {
		t.Fatal("wrong code accepted")
	}
}
