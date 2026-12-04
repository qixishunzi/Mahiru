package geomatch

import (
	"testing"
)

func TestLists(t *testing.T) {
	dir := t.TempDir()
	if err := WriteTestData(dir); err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	sites, err := m.SiteList("openai")
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{{"suffix", "openai.com"}, {"full", "cdn.oaistatic.com"}, {"keyword", "chatgpt"}, {"regex", `^sora\..*$`}, {"suffix", "openai.cn"}}
	if len(sites) != len(want) {
		t.Fatalf("sites %v", sites)
	}
	for i := range want {
		if sites[i] != want[i] {
			t.Fatalf("site %d: %v want %v", i, sites[i], want[i])
		}
	}
	if cn, _ := m.SiteList("openai@cn"); len(cn) != 1 || cn[0].Value != "openai.cn" {
		t.Fatalf("attribute: %v", cn)
	}
	ips, err := m.IPList("telegram")
	if err != nil || len(ips) != 2 || ips[0].String() != "149.154.160.0/20" || ips[1].String() != "2001:67c:4e8::/48" {
		t.Fatalf("ips %v %v", ips, err)
	}
	if _, err := m.SiteList("nope"); err != ErrNoCode {
		t.Fatalf("missing code: %v", err)
	}
	if _, err := New(t.TempDir()).SiteList("cn"); err == nil {
		t.Fatal("no database must fail")
	}
}
