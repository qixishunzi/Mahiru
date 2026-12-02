package agenthub

import (
	"path/filepath"
	"testing"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/database"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func helloHub(t *testing.T) *Hub {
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
			_ = s.Close() // test teardown
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return &Hub{DB: db, Bus: events.New(), sessions: map[string]*session{}}
}

// A server with only private addresses on its interfaces (NAT) gets the
// address its agent connects from; interface addresses still win.
func TestHelloPublicAddress(t *testing.T) {
	h := helloHub(t)
	cases := []struct {
		name, connIP, ifAddr, wantV4, wantV6 string
	}{
		{"nat", "203.0.113.7", "10.0.0.5/24", "203.0.113.7", ""},
		{"interface wins", "203.0.113.7", "198.51.100.9/24", "198.51.100.9", ""},
		{"v6 only interface, v4 from connection", "203.0.113.7", "2001:db8::1/64", "203.0.113.7", "2001:db8::1"},
		{"carrier nat ignored", "100.64.1.2", "10.0.0.5/24", "", ""},
		{"loopback ignored", "127.0.0.1", "10.0.0.5/24", "", ""},
	}
	for _, c := range cases {
		srv := model.Server{Name: c.name, Status: model.ServerOffline}
		if err := h.DB.Create(&srv).Error; err != nil {
			t.Fatal(err)
		}
		s := h.attach(srv.ID, "ws", nil)
		h.setHost(s, "panel.example.com", c.connIP)
		h.onHello(s, agentproto.Hello{Host: agentproto.HostInfo{Interfaces: []agentproto.Interface{{Name: "eth0", Addresses: []string{c.ifAddr}}}}})
		var got model.Server
		h.DB.Where("id = ?", srv.ID).Take(&got)
		if got.PublicIPv4 != c.wantV4 || got.PublicIPv6 != c.wantV6 {
			t.Errorf("%s: got %q / %q, want %q / %q", c.name, got.PublicIPv4, got.PublicIPv6, c.wantV4, c.wantV6)
		}
	}
}
