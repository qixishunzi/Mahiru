package ruleset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahiru/internal/geomatch"
)

func TestParseGeoName(t *testing.T) {
	for name, want := range map[string]string{
		"geosite-category-ai-!cn.list": "geosite category-ai-!cn list",
		"geoip-private.json":           "geoip private json",
		"GEOSITE-OpenAI.YAML":          "geosite openai yaml",
	} {
		k, c, e, ok := parseGeoName(name)
		if !ok || k+" "+c+" "+e != want {
			t.Errorf("%s: %s %s %s %v", name, k, c, e, ok)
		}
	}
	for _, bad := range []string{"geosite-openai.txt", "geosite.list", "foo-openai.list", "geosite-a/b.list", "openai"} {
		if _, _, _, ok := parseGeoName(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestRenderGeoLists(t *testing.T) {
	dir := t.TempDir()
	writeGeo(t, dir)
	l := &geoLists{matcher: geomatch.New(dir), cache: map[string]geoBody{}}
	get := func(kind, code, ext string) string {
		t.Helper()
		b, err := l.render(kind, code, ext)
		if err != nil {
			t.Fatal(err)
		}
		return string(b.plain)
	}
	// regular expressions are left out: these clients have no such list entry
	if s := get("geosite", "openai", "list"); s != "DOMAIN-SUFFIX,openai.com\nDOMAIN,cdn.oaistatic.com\nDOMAIN-KEYWORD,chatgpt\nDOMAIN-SUFFIX,openai.cn\n" {
		t.Errorf("surge list:\n%s", s)
	}
	if s := get("geosite", "openai", "yaml"); !strings.HasPrefix(s, "payload:\n  - DOMAIN-SUFFIX,openai.com\n") {
		t.Errorf("stash list:\n%s", s)
	}
	if s := get("geosite", "openai", "qx"); !strings.HasPrefix(s, "host-suffix, openai.com, proxy\nhost, cdn.oaistatic.com, proxy\n") {
		t.Errorf("quantumult x list:\n%s", s)
	}
	if s := get("geosite", "openai", "json"); !strings.Contains(s, `"domain_suffix":["openai.com","openai.cn"]`) || !strings.Contains(s, `"domain_regex":["^sora\\..*$"]`) || !strings.Contains(s, `"version":2`) {
		t.Errorf("sing-box rule set:\n%s", s)
	}
	if s := get("geoip", "telegram", "list"); s != "IP-CIDR,149.154.160.0/20,no-resolve\nIP-CIDR6,2001:67c:4e8::/48,no-resolve\n" {
		t.Errorf("ip list:\n%s", s)
	}
	if _, err := l.render("geosite", "nope", "list"); err != geomatch.ErrNoCode {
		t.Errorf("missing code: %v", err)
	}
}

// writeGeo copies the geomatch test databases (built there from Xray's types).
func writeGeo(t *testing.T, dir string) {
	t.Helper()
	if err := geomatch.WriteTestData(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "geosite.dat")); err != nil {
		t.Fatal(err)
	}
}
