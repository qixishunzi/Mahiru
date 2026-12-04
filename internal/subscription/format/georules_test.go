package format

import (
	"strings"
	"testing"
)

// Clients without geo databases get GEOSITE / non-country GEOIP rules as the
// panel's lists instead of dropping them; mihomo keeps them as they are.
func TestGeoRulesAsLists(t *testing.T) {
	opt := Options{
		Groups: []Group{{Name: "AI", Type: "select", Proxies: []string{"DIRECT"}}},
		Rules: []string{"GEOSITE,category-ai-!cn,AI", "GEOIP,private,DIRECT,no-resolve", "GEOIP,CN,DIRECT", "GEOSITE,openai,AI",
			"GEOSITE,openai,DIRECT", "MATCH,AI"},
		GeoRules: "https://sub.example.com/rules/",
	}
	node := []Node{variantByKey(t, "trojan-tls")}
	surge := string(mustGenerate(t, "surge", node, opt).Body)
	for _, want := range []string{
		"RULE-SET,https://sub.example.com/rules/geosite-category-ai-%21cn.list,AI\n",
		"RULE-SET,https://sub.example.com/rules/geoip-private.list,DIRECT,no-resolve\n",
		"GEOIP,CN,DIRECT\n",
		"RULE-SET,https://sub.example.com/rules/geosite-openai.list,DIRECT\n",
	} {
		if !strings.Contains(surge, want) {
			t.Errorf("surge lacks %q:\n%s", want, surge)
		}
	}
	loon := string(mustGenerate(t, "loon", node, opt).Body)
	if !strings.Contains(loon, "https://sub.example.com/rules/geosite-openai.list, policy=AI, tag=geosite-openai, enabled=true") {
		t.Errorf("loon remote rule missing:\n%s", loon)
	}
	stash := string(mustGenerate(t, "stash", node, opt).Body)
	if !strings.Contains(stash, "https://sub.example.com/rules/geosite-openai.yaml") || !strings.Contains(stash, "RULE-SET,geosite-openai,AI") {
		t.Errorf("stash provider missing:\n%s", stash)
	}
	qx := string(mustGenerate(t, "quanx", node, opt).Body)
	if !strings.Contains(qx, "[filter_remote]\nhttps://sub.example.com/rules/geosite-category-ai-%21cn.qx, tag=geosite-category-ai-!cn, force-policy=AI,") ||
		!strings.Contains(qx, "geoip, CN, direct") {
		t.Errorf("quantumult x filter_remote missing:\n%s", qx)
	}
	sb := string(mustGenerate(t, "singbox", node, opt).Body)
	for _, want := range []string{`"url": "https://sub.example.com/rules/geoip-cn.json"`, `"format": "source"`, `"tag": "geosite-openai"`} {
		if !strings.Contains(sb, want) {
			t.Errorf("sing-box lacks %s:\n%s", want, sb)
		}
	}
	mihomo := string(mustGenerate(t, "mihomo", node, opt).Body)
	if !strings.Contains(mihomo, "GEOSITE,category-ai-!cn,AI") || strings.Contains(mihomo, "/rules/geosite") {
		t.Errorf("mihomo must keep GEOSITE:\n%s", mihomo)
	}
	// without the panel's address nothing changes (the rules are dropped as before)
	opt.GeoRules = ""
	out := mustGenerate(t, "surge", node, opt)
	if strings.Contains(string(out.Body), "RULE-SET") || !hasWarning(out, "GEOSITE rules are not supported") {
		t.Errorf("no GeoRules: %q\n%s", out.Warnings, out.Body)
	}
}
