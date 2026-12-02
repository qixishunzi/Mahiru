package inbound

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func candidatesDB(t *testing.T) *gorm.DB {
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

// Candidates: typed-in domains first, then the panel's own domain, DNS records
// on this server, other DNS records and certificate domains; no wildcards,
// IP addresses or self-signed names, no duplicates.
func TestRealityCandidates(t *testing.T) {
	db := candidatesDB(t)
	srv, other := "srv_this", "srv_other"
	dom := model.Domain{Name: "example.com"}
	db.Create(&dom)
	db.Create(&model.DNSRecord{DomainID: dom.ID, Name: "other", Type: "A", ServerID: &other})
	db.Create(&model.DNSRecord{DomainID: dom.ID, Name: "us", Type: "A", ServerID: &srv})
	db.Create(&model.DNSRecord{DomainID: dom.ID, Name: "_acme", Type: "TXT"})
	db.Create(&model.Certificate{Name: "c", Source: "acme", Domains: model.J([]string{"*.example.com", "blog.example.com", "us.example.com"})})
	db.Create(&model.Certificate{Name: "s", Source: "self_signed", Domains: model.J([]string{"self.example.com"})})

	got, src := realityCandidates(db, srv, "https://panel.example.com:8443", []string{"My.Site.dev", "1.2.3.4"})
	want := []string{"my.site.dev", "panel.example.com", "us.example.com", "other.example.com", "blog.example.com"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if src["my.site.dev"] != "custom" || src["panel.example.com"] != "panel" || src["us.example.com"] != "server" || src["blog.example.com"] != "certificate" {
		t.Fatalf("sources %v", src)
	}
	if got, _ := realityCandidates(db, srv, "https://203.0.113.9:8443", nil); got[0] != "us.example.com" {
		t.Fatalf("an IP panel address is not a candidate: %v", got)
	}
}
