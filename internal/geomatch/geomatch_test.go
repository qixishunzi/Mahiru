package geomatch

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// With real databases (MAHIRU_GEODATA_DIR), lookups answer like Xray.
func TestRealDatabases(t *testing.T) {
	dir := os.Getenv("MAHIRU_GEODATA_DIR")
	if dir == "" {
		t.Skip("MAHIRU_GEODATA_DIR not set")
	}
	m := New(dir)
	for _, c := range []struct {
		code, domain string
		want         bool
	}{{"openai", "chatgpt.com", true}, {"openai", "api.openai.com", true}, {"anthropic", "claude.ai", true},
		{"netflix", "www.netflix.com", true}, {"openai", "www.bing.com", false}} {
		got, err := m.Site(c.code, c.domain)
		if err != nil || got != c.want {
			t.Errorf("geosite:%s %s = %v %v, want %v", c.code, c.domain, got, err, c.want)
		}
	}
	if ok, err := m.IP("private", netip.MustParseAddr("192.168.1.1")); err != nil || !ok {
		t.Errorf("geoip:private 192.168.1.1 = %v %v", ok, err)
	}
	if ok, _ := m.IP("cn", netip.MustParseAddr("1.1.1.1")); ok {
		t.Error("1.1.1.1 is not cn")
	}
}

// Without databases the answer is an error, never a guess.
func TestMissingDatabases(t *testing.T) {
	m := New(filepath.Join(t.TempDir(), "none"))
	if _, err := m.Site("openai", "chatgpt.com"); err == nil {
		t.Fatal("missing geosite.dat must be reported")
	}
}
