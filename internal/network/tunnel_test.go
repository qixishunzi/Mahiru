package network

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func tunnelDB(t *testing.T) *gorm.DB {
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

// The target (behind NAT, no address) dials the entry, which listens: one
// tunnel per pair, reused, each pair on its own subnet.
func TestEnsureTunnel(t *testing.T) {
	db := tunnelDB(t)
	mk := func(name, ip string) model.Server {
		s := model.Server{Name: name, PublicIPv4: ip, PortRangeStart: 20000, PortRangeEnd: 20100}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	entry, home, home2 := mk("entry", "203.0.113.1"), mk("home", ""), mk("home2", "")
	l, err := EnsureTunnel(db, entry.ID, home.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := EnsureTunnel(db, home.ID, entry.ID)
	if err != nil || again.ID != l.ID {
		t.Fatalf("the pair's tunnel must be reused: %v %v", again, err)
	}
	var peers []model.WireGuardPeer
	db.Find(&peers)
	var dial *model.WireGuardPeer
	for i := range peers {
		if peers[i].Endpoint != "" {
			dial = &peers[i]
		}
	}
	if len(peers) != 2 || dial == nil || dial.KeepaliveSec != 25 || model.Deref(dial.PeerServerID) != entry.ID {
		t.Fatalf("the home side must dial the entry with keepalive: %+v", peers)
	}
	l2, err := EnsureTunnel(db, entry.ID, home2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if l2.Subnet == l.Subnet || l.AddressB == "" || l2.AddressB == "" {
		t.Fatalf("subnets must differ: %s %s", l.Subnet, l2.Subnet)
	}
	if _, err := EnsureTunnel(db, home.ID, home2.ID); err == nil {
		t.Fatal("an entry without a public address cannot accept a tunnel")
	}
}
