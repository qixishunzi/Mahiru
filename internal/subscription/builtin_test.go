package subscription

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

func builtinNodes() []format.Node {
	tr := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "trojan", Server: server, Port: 443, Password: "pw-example-1",
			TLS: model.SecuritySpec{Type: "tls", SNI: server}, UDP: true}}
	}
	ss := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "shadowsocks", Server: server, Port: 8388,
			Method: "aes-128-gcm", Password: "pw-example-2", UDP: true}}
	}
	return []format.Node{
		tr("🇭🇰 香港 01", "hk.example.net"), tr("🇯🇵 日本 01", "jp.example.net"),
		ss("🇺🇸 美国 01", "us.example.net"), ss("🇸🇬 新加坡 01", "sg.example.net"),
	}
}

// Every bundled template renders for every client of its format, with the
// nodes in it.
func TestBuiltinTemplatesRender(t *testing.T) {
	list, err := builtinTemplates()
	if err != nil || len(list) == 0 {
		t.Fatalf("manifest: %v", err)
	}
	for _, b := range list {
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err != nil {
			t.Fatalf("%s: %v", b.Key, err)
		}
		if got := format.DetectFileFormat(body); got != b.Format {
			t.Errorf("%s: detected as %q, manifest says %q", b.Key, got, b.Format)
		}
		for _, ff := range FileFormatInfo() {
			if ff.Format != b.Format {
				continue
			}
			for _, client := range ff.Clients {
				out, err := format.GenerateFile(client, body, builtinNodes(), format.Options{})
				if err != nil {
					t.Errorf("%s for %s: %v", b.Key, client, err)
					continue
				}
				text := string(out.Body)
				hits := 0
				for _, n := range builtinNodes() {
					// YAML writes the flag emoji escaped
					_, plain, _ := strings.Cut(n.Name, " ")
					if strings.Contains(text, plain) {
						hits++
					}
				}
				if hits == 0 {
					t.Errorf("%s for %s: no node in the output", b.Key, client)
				}
				if strings.Contains(text, "your-service-provider") || strings.Contains(text, "{all}") ||
					strings.Contains(text, "include-all:") || strings.Contains(text, "__PROXY_NODES__") {
					t.Errorf("%s for %s: template syntax left in the output", b.Key, client)
				}
				if len(out.Warnings) > 0 {
					t.Logf("%s for %s: %v", b.Key, client, out.Warnings)
				}
			}
		}
	}
}

// The default template gets the lines added to builtinRules next to their
// neighbours; an administrator's own lines stay.
func TestMergeRules(t *testing.T) {
	have := []string{"GEOSITE,private,DIRECT", "DOMAIN-SUFFIX,mine.com,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,telegram,IM", "MATCH,Final"}
	want := []string{"GEOSITE,private,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,dazn,TV", "GEOSITE,telegram,IM", "IP-CIDR,91.108.4.0/22,IM,no-resolve", "MATCH,Final"}
	got, changed := mergeRules(have, want)
	exp := []string{"GEOSITE,private,DIRECT", "DOMAIN-SUFFIX,mine.com,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,dazn,TV", "GEOSITE,telegram,IM",
		"IP-CIDR,91.108.4.0/22,IM,no-resolve", "MATCH,Final"}
	if !changed || strings.Join(got, "|") != strings.Join(exp, "|") {
		t.Fatalf("merged:\n%v", got)
	}
	if _, changed := mergeRules(got, want); changed {
		t.Fatal("second merge must change nothing")
	}
	// the shipped rules: everything is placed before MATCH
	full, _ := mergeRules([]string{"GEOSITE,private,DIRECT", "MATCH,🐟 漏网之鱼"}, builtinRules())
	if full[len(full)-1] != "MATCH,🐟 漏网之鱼" || len(full) != len(builtinRules()) {
		t.Fatalf("builtin merge: %d lines, last %q", len(full), full[len(full)-1])
	}
}

// An install seeded with the earlier rules gets the new lines once.
func TestSyncDefaultTemplateRules(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	old := []string{"GEOSITE,private,DIRECT", "GEOSITE,telegram,💬 即时通信", "DOMAIN-SUFFIX,mine.example,DIRECT", "MATCH,🐟 漏网之鱼"}
	tpl := model.SubscriptionTemplate{Name: "默认分流模板", Kind: model.TemplateRules, Client: "any", Scope: "global", Rules: model.J(old)}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	s.syncDefaultTemplateRules()
	var got model.SubscriptionTemplate
	db.Take(&got, "id = ?", tpl.ID)
	joined := strings.Join(got.Rules.V, "\n")
	for _, want := range []string{"GEOSITE,dazn,📺 流媒体", "DOMAIN-SUFFIX,claude.site,🤖 AI 服务", "IP-CIDR,91.108.4.0/22,💬 即时通信,no-resolve",
		"DOMAIN-SUFFIX,mine.example,DIRECT"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q", want)
		}
	}
	// once: a line the administrator removes afterwards does not come back
	db.Model(&got).Update("rules", model.J(old))
	s.syncDefaultTemplateRules()
	db.Take(&got, "id = ?", tpl.ID)
	if len(got.Rules.V) != len(old) {
		t.Fatalf("synced twice: %d lines", len(got.Rules.V))
	}
}

func TestBuiltinTemplatesWithoutHongKong(t *testing.T) {
	// Only US and JP nodes — no HK/SG/TW nodes at all.
	nodes := []format.Node{builtinNodes()[1], builtinNodes()[2]}
	checkClash := func(file string, mustNotStartWithDirect []string) {
		t.Helper()
		body, err := builtinFS.ReadFile("builtin/" + file)
		if err != nil {
			t.Fatal(err)
		}
		out, err := format.GenerateFile("mihomo", body, nodes, format.Options{})
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var doc struct {
			TUN struct {
				Enable bool `yaml:"enable"`
			} `yaml:"tun"`
			DNS struct {
				RespectRules     bool     `yaml:"respect-rules"`
				FakeIPFilter     []string `yaml:"fake-ip-filter"`
				DirectNameserver []string `yaml:"direct-nameserver"`
				Fallback         []string `yaml:"fallback"`
			} `yaml:"dns"`
			Sniffer struct {
				Enable              bool `yaml:"enable"`
				OverrideDestination bool `yaml:"override-destination"`
			} `yaml:"sniffer"`
			ProxyGroups []struct {
				Name    string   `yaml:"name"`
				Proxies []string `yaml:"proxies"`
			} `yaml:"proxy-groups"`
			Rules []string `yaml:"rules"`
		}
		if err := yaml.Unmarshal(out.Body, &doc); err != nil {
			t.Fatalf("%s invalid yaml: %v", file, err)
		}
		if doc.TUN.Enable {
			t.Errorf("%s: tun.enable must default to false", file)
		}
		if !doc.DNS.RespectRules || len(doc.DNS.DirectNameserver) == 0 || len(doc.DNS.Fallback) == 0 {
			t.Errorf("%s: dns missing respect-rules/direct-nameserver/fallback: %+v", file, doc.DNS)
		}
		byName := map[string][]string{}
		for _, g := range doc.ProxyGroups {
			byName[g.Name] = g.Proxies
		}
		for _, name := range mustNotStartWithDirect {
			ps := byName[name]
			if len(ps) == 0 {
				t.Errorf("%s: group %q missing", file, name)
				continue
			}
			if ps[0] == "DIRECT" || ps[0] == "HongKong" || ps[0] == "香港节点" {
				t.Errorf("%s: group %q defaults to %q (proxies=%v)", file, name, ps[0], ps)
			}
		}
		if file == "mihomo-regions.yaml" {
			for _, f := range doc.DNS.FakeIPFilter {
				if f == "*" {
					t.Errorf("mihomo-regions.yaml: dns.fake-ip-filter must not contain '*' (disables fake-ip)")
				}
			}
			cBingIdx, rejectIdx := -1, -1
			for i, r := range doc.Rules {
				if r == "DOMAIN,c.bing.com,Microsoft" {
					cBingIdx = i
				}
				if strings.HasPrefix(r, "RULE-SET,Reject,") && rejectIdx < 0 {
					rejectIdx = i
				}
			}
			if cBingIdx < 0 || rejectIdx < 0 || cBingIdx > rejectIdx {
				t.Errorf("mihomo-regions.yaml: c.bing.com (%d) must precede Reject (%d)", cBingIdx, rejectIdx)
			}
		} else if !doc.Sniffer.Enable || !doc.Sniffer.OverrideDestination {
			t.Errorf("%s: sniffer should be enabled with override-destination", file)
		}
	}
	checkClash("mihomo-regions.yaml", []string{"Manual", "Global", "Microsoft", "Final"})
	checkClash("mihomo-full-fakeip.yaml", []string{"选择代理", "微软服务", "Final"})
	checkClash("mihomo-full-redirhost.yaml", []string{"选择代理", "微软服务", "Final"})

	// sing-box bundled template: c.bing.com exception above Reject in both dns and route.
	sbRaw, err := builtinFS.ReadFile("builtin/singbox.json")
	if err != nil {
		t.Fatal(err)
	}
	sbOut, err := format.GenerateFile("singbox", sbRaw, nodes, format.Options{})
	if err != nil {
		t.Fatalf("singbox.json: %v", err)
	}
	var sbDoc struct {
		DNS struct {
			Rules []map[string]any `json:"rules"`
		} `json:"dns"`
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbOut.Body, &sbDoc); err != nil {
		t.Fatalf("singbox.json invalid json: %v", err)
	}
	checkCBingBeforeReject := func(section string, rules []map[string]any, wantField, wantVal string) {
		t.Helper()
		cIdx, rIdx := -1, -1
		for i, r := range rules {
			if doms, ok := r["domain"].([]any); ok {
				for _, d := range doms {
					if d == "c.bing.com" {
						cIdx = i
						if got, _ := r[wantField].(string); got != wantVal {
							t.Errorf("singbox %s c.bing.com %s = %q, want %q", section, wantField, got, wantVal)
						}
					}
				}
			}
			if sets, ok := r["rule_set"].([]any); ok && rIdx < 0 {
				for _, s := range sets {
					if s == "Reject" {
						rIdx = i
					}
				}
			}
		}
		if cIdx < 0 || rIdx < 0 || cIdx > rIdx {
			t.Errorf("singbox %s: c.bing.com (%d) must precede Reject (%d)", section, cIdx, rIdx)
		}
	}
	checkCBingBeforeReject("dns.rules", sbDoc.DNS.Rules, "server", "fakeip")
	checkCBingBeforeReject("route.rules", sbDoc.Route.Rules, "outbound", "Proxy")

	// sing-box bundled template: domestic ali-doh/tx-doh DNS rules must precede the
	// catch-all query_type:["A","AAAA"] -> fakeip rule so they are not dead code.
	catchAllFakeIPIdx := -1
	aliEvalIdx, txEvalIdx, chinaIPRespIdx, chinaDomIdx := -1, -1, -1, -1
	for i, r := range sbDoc.DNS.Rules {
		if srv, _ := r["server"].(string); srv == "fakeip" {
			if _, hasDomain := r["domain"]; !hasDomain {
				if _, hasRS := r["rule_set"]; !hasRS {
					if _, hasMode := r["clash_mode"]; !hasMode {
						if qt, ok := r["query_type"].([]any); ok && len(qt) > 0 && catchAllFakeIPIdx < 0 {
							catchAllFakeIPIdx = i
						}
					}
				}
			}
		}
		if act, _ := r["action"].(string); act == "evaluate" {
			if srv, _ := r["server"].(string); srv == "ali-doh" {
				aliEvalIdx = i
			}
			if srv, _ := r["server"].(string); srv == "tx-doh" {
				txEvalIdx = i
			}
		}
		if sets, ok := r["rule_set"].([]any); ok {
			for _, s := range sets {
				if s == "ChinaDomain" && r["server"] == "ali-doh" {
					chinaDomIdx = i
				}
				if s == "ChinaIP" && r["action"] == "respond" {
					chinaIPRespIdx = i
				}
			}
		}
	}
	if catchAllFakeIPIdx < 0 || aliEvalIdx < 0 || txEvalIdx < 0 || chinaDomIdx < 0 || chinaIPRespIdx < 0 {
		t.Fatalf("singbox dns.rules missing expected domestic/fakeip rules: catchAll=%d ali=%d tx=%d chinaDom=%d chinaIP=%d",
			catchAllFakeIPIdx, aliEvalIdx, txEvalIdx, chinaDomIdx, chinaIPRespIdx)
	}
	if chinaDomIdx >= catchAllFakeIPIdx || aliEvalIdx >= catchAllFakeIPIdx || txEvalIdx >= catchAllFakeIPIdx || chinaIPRespIdx >= catchAllFakeIPIdx {
		t.Errorf("singbox dns.rules domestic rules (chinaDom=%d ali=%d tx=%d chinaIP=%d) must precede catch-all fakeip (%d)",
			chinaDomIdx, aliEvalIdx, txEvalIdx, chinaIPRespIdx, catchAllFakeIPIdx)
	}
}

func TestDefaultTemplateBingAndDNS(t *testing.T) {
	nodes := builtinNodes()
	allNames := make([]string, len(nodes))
	for i, n := range nodes {
		allNames[i] = n.Name
	}
	var groups []format.Group
	for _, g := range builtinGroups() {
		fg := format.Group{Name: g.Name, Type: g.Type, URL: g.URL, IntervalSec: g.IntervalSec, Tolerance: g.Tolerance}
		fg.Proxies = append(fg.Proxies, g.Proxies...)
		if g.IncludeAll {
			fg.Proxies = append(fg.Proxies, allNames...)
		}
		groups = append(groups, fg)
	}
	opt := format.Options{
		Groups:   groups,
		Rules:    builtinRules(),
		DNS:      builtinDNS(),
		GeoRules: "https://panel.example.com/rules/",
	}

	// Render for every major client without error.
	for _, client := range []string{"mihomo", "clash-verge", "clash", "stash", "singbox", "surge", "loon", "quanx"} {
		out, err := format.Generate(client, nodes, opt)
		if err != nil {
			t.Fatalf("%s: %v", client, err)
		}
		if len(out.Body) == 0 {
			t.Fatalf("%s: empty body", client)
		}
	}

	// Mihomo: DNS, sniffer, rule order, and Game proxy defaults.
	mihomoOut, _ := format.Generate("mihomo", nodes, opt)
	var mDoc struct {
		DNS struct {
			RespectRules     bool     `yaml:"respect-rules"`
			DirectNameserver []string `yaml:"direct-nameserver"`
			Fallback         []string `yaml:"fallback"`
		} `yaml:"dns"`
		Sniffer struct {
			Enable              bool `yaml:"enable"`
			OverrideDestination bool `yaml:"override-destination"`
		} `yaml:"sniffer"`
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mihomoOut.Body, &mDoc); err != nil {
		t.Fatalf("mihomo yaml: %v", err)
	}
	if !mDoc.DNS.RespectRules || len(mDoc.DNS.DirectNameserver) == 0 || len(mDoc.DNS.Fallback) == 0 {
		t.Fatalf("mihomo dns incomplete: %+v", mDoc.DNS)
	}
	if !mDoc.Sniffer.Enable || !mDoc.Sniffer.OverrideDestination {
		t.Fatalf("mihomo sniffer not enabled: %+v", mDoc.Sniffer)
	}
	bingGroupFound := false
	for _, g := range mDoc.ProxyGroups {
		if g.Name == "🎁 必应 / Rewards" {
			bingGroupFound = true
			joined := strings.Join(g.Proxies, "\n")
			for _, want := range append([]string{"🚀 节点选择", "DIRECT", "REJECT"}, allNames...) {
				if !strings.Contains(joined, want) {
					t.Errorf("Bing group missing %q: %v", want, g.Proxies)
				}
			}
		}
		if g.Name == "Ⓜ️ Microsoft" {
			t.Error("Mihomo output still contains the redundant Microsoft group")
		}
		if g.Name == "🎮 游戏服务" && (len(g.Proxies) == 0 || g.Proxies[0] != "🚀 节点选择") {
			t.Errorf("%s first proxy = %v, want 🚀 节点选择", g.Name, g.Proxies)
		}
	}
	if !bingGroupFound {
		t.Error("Mihomo output is missing the Bing / Rewards group")
	}
	ruleIdx := func(rule string) int {
		for i, r := range mDoc.Rules {
			if r == rule {
				return i
			}
		}
		return -1
	}
	assertBefore := func(a, b string) {
		t.Helper()
		ia, ib := ruleIdx(a), ruleIdx(b)
		if ia < 0 || ib < 0 || ia >= ib {
			t.Errorf("want %q (%d) before %q (%d)", a, ia, b, ib)
		}
	}
	assertBefore("GEOSITE,bing,🎁 必应 / Rewards", "GEOSITE,microsoft@cn,DIRECT")
	assertBefore("GEOSITE,microsoft@cn,DIRECT", "GEOSITE,microsoft,🚀 节点选择")
	assertBefore("GEOSITE,github,🚀 节点选择", "GEOSITE,microsoft,🚀 节点选择")
	assertBefore("GEOSITE,steam@cn,DIRECT", "GEOSITE,steam,🎮 游戏服务")
	assertBefore("GEOSITE,apple@cn,DIRECT", "GEOSITE,apple,🍎 Apple")

	// Legacy Clash: no geosite: entries leaked into dns.nameserver-policy or dns.fake-ip-filter.
	clashOut, _ := format.Generate("clash", nodes, opt)
	var cDoc struct {
		DNS struct {
			FakeIPFilter     []string       `yaml:"fake-ip-filter"`
			NameserverPolicy map[string]any `yaml:"nameserver-policy"`
		} `yaml:"dns"`
	}
	if err := yaml.Unmarshal(clashOut.Body, &cDoc); err != nil {
		t.Fatalf("clash yaml: %v", err)
	}
	for _, f := range cDoc.DNS.FakeIPFilter {
		if strings.HasPrefix(strings.ToLower(f), "geosite:") {
			t.Errorf("legacy clash dns.fake-ip-filter kept geosite entry %q", f)
		}
	}
	for k := range cDoc.DNS.NameserverPolicy {
		if strings.HasPrefix(strings.ToLower(k), "geosite:") {
			t.Errorf("legacy clash dns.nameserver-policy kept geosite key %q", k)
		}
	}

	// sing-box: sniff rule first, domestic vs proxied remote DNS split.
	sbOut, _ := format.Generate("singbox", nodes, opt)
	var sbDoc struct {
		DNS struct {
			Servers []map[string]any `json:"servers"`
			Rules   []map[string]any `json:"rules"`
			Final   string           `json:"final"`
		} `json:"dns"`
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbOut.Body, &sbDoc); err != nil {
		t.Fatalf("singbox json: %v", err)
	}
	if len(sbDoc.Route.Rules) == 0 || sbDoc.Route.Rules[0]["action"] != "sniff" {
		t.Errorf("singbox route.rules[0] = %v, want sniff", sbDoc.Route.Rules)
	}
	if sbDoc.DNS.Final != "remote-1" {
		t.Errorf("singbox dns.final = %q, want remote-1", sbDoc.DNS.Final)
	}
	hasProxiedRemote := false
	for _, srv := range sbDoc.DNS.Servers {
		if srv["tag"] == "remote-1" && srv["detour"] == "🚀 节点选择" {
			hasProxiedRemote = true
		}
	}
	if !hasProxiedRemote {
		t.Errorf("singbox missing remote-1 DNS server with detour 🚀 节点选择: %+v", sbDoc.DNS.Servers)
	}
	if len(sbDoc.DNS.Rules) == 0 || sbDoc.DNS.Rules[0]["server"] != "dns-1" {
		t.Errorf("singbox dns.rules = %+v, want domestic rule targeting dns-1", sbDoc.DNS.Rules)
	}
}

func TestSyncDefaultTemplateUpgradesGroupsAndDNS(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	oldGroups := []model.ProxyGroupSpec{
		{Name: "🚀 节点选择", Type: "select", Proxies: []string{"♻️ 自动选择", "DIRECT"}, IncludeAll: true},
		{Name: "🎮 游戏服务", Type: "select", Proxies: []string{"DIRECT", "🚀 节点选择"}, IncludeAll: true},
		{Name: "Ⓜ️ Microsoft", Type: "select", Proxies: []string{"DIRECT", "🚀 节点选择"}, IncludeAll: true},
		{Name: "🍎 Apple", Type: "select", Proxies: []string{"DIRECT", "🚀 节点选择"}, IncludeAll: true},
		{Name: "自定义分组", Type: "select", Proxies: []string{"DIRECT"}, IncludeAll: false},
	}
	oldDNS := map[string]any{
		"enable":             true,
		"enhanced-mode":      "fake-ip",
		"default-nameserver": []any{"223.5.5.5", "119.29.29.29"},
		"nameserver":         []any{"https://dns.alidns.com/dns-query"},
		"nameserver-policy": map[string]any{
			"geosite:cn,private":      []any{"https://dns.alidns.com/dns-query"},
			"geosite:geolocation-!cn": []any{"https://1.1.1.1/dns-query", "https://dns.google/dns-query"},
		},
	}
	tpl := model.SubscriptionTemplate{
		Name: "默认分流模板", Kind: model.TemplateRules, Client: "any", Scope: "global",
		Groups: model.J(oldGroups),
		Rules:  model.J([]string{"GEOSITE,private,DIRECT", "GEOSITE,microsoft,Ⓜ️ Microsoft", "MATCH,🐟 漏网之鱼"}),
		DNS:    model.J(oldDNS),
	}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	s.syncDefaultTemplateRules()

	var got model.SubscriptionTemplate
	db.Take(&got, "id = ?", tpl.ID)
	for _, g := range got.Groups.V {
		switch g.Name {
		case "🎁 必应 / Rewards":
			if len(g.Proxies) != 3 || g.Proxies[0] != "🚀 节点选择" || g.Proxies[1] != "DIRECT" || g.Proxies[2] != "REJECT" || !g.IncludeAll {
				t.Errorf("Bing group not added correctly: %+v", g)
			}
		case "🎮 游戏服务":
			if len(g.Proxies) < 2 || g.Proxies[0] != "🚀 节点选择" || g.Proxies[1] != "DIRECT" {
				t.Errorf("%s not upgraded: %v", g.Name, g.Proxies)
			}
		case "Ⓜ️ Microsoft":
			t.Error("default Microsoft group should be removed")
		case "🍎 Apple":
			if len(g.Proxies) < 2 || g.Proxies[0] != "DIRECT" {
				t.Errorf("Apple changed unexpectedly: %v", g.Proxies)
			}
		case "自定义分组":
			if len(g.Proxies) != 1 || g.Proxies[0] != "DIRECT" {
				t.Errorf("custom group changed: %v", g.Proxies)
			}
		}
	}
	if got.DNS.V["respect-rules"] != true {
		t.Errorf("DNS respect-rules not upgraded: %+v", got.DNS.V)
	}
	if _, ok := got.DNS.V["direct-nameserver"]; !ok {
		t.Errorf("DNS direct-nameserver missing: %+v", got.DNS.V)
	}
	joined := strings.Join(got.Rules.V, "\n")
	for _, want := range []string{"GEOSITE,bing,🎁 必应 / Rewards", "GEOSITE,github,🚀 节点选择", "GEOSITE,microsoft,🚀 节点选择", "GEOSITE,steam@cn,DIRECT"} {
		if !strings.Contains(joined, want) {
			t.Errorf("upgraded rules missing %q", want)
		}
	}
	if strings.Contains(joined, "GEOSITE,microsoft,Ⓜ️ Microsoft") {
		t.Error("old Microsoft rule target should be removed")
	}

	// Custom DNS (without the old seeded geosite:geolocation-!cn policy) must not be overwritten.
	customDNS := map[string]any{"enable": true, "nameserver": []any{"10.0.0.1"}}
	if _, changed := upgradeDefaultDNS(customDNS); changed {
		t.Fatal("custom DNS must not be overwritten")
	}
}

func TestAddBingRewardsGroupKeepsExistingGroups(t *testing.T) {
	have := []model.ProxyGroupSpec{{Name: "🎁 必应 / Rewards", Type: "select", Proxies: []string{"DIRECT"}}}
	got, changed := addBingRewardsGroup(have)
	if changed {
		t.Fatal("existing Bing group should not be changed")
	}
	if len(got) != 1 || got[0].Name != have[0].Name || len(got[0].Proxies) != 1 || got[0].Proxies[0] != "DIRECT" {
		t.Fatalf("existing groups were lost: %+v", got)
	}
}

func TestRemoveDefaultMicrosoftGroupPreservesCustomGroups(t *testing.T) {
	have := []model.ProxyGroupSpec{
		{Name: "Ⓜ️ Microsoft", Type: "select", Proxies: []string{"🚀 节点选择", "DIRECT"}, IncludeAll: true},
		{Name: "自定义 Microsoft", Type: "select", Proxies: []string{"Ⓜ️ Microsoft"}, IncludeAll: false},
		{Name: "Ⓜ️ Microsoft", Type: "select", Proxies: []string{"自定义节点"}, IncludeAll: true},
	}
	got, changed := removeDefaultMicrosoftGroup(have)
	if !changed || len(got) != 2 {
		t.Fatalf("default Microsoft group was not removed: changed=%v groups=%+v", changed, got)
	}
	if got[0].Name != "自定义 Microsoft" || got[1].Name != "Ⓜ️ Microsoft" {
		t.Fatalf("custom groups were changed: %+v", got)
	}
}

func TestSyncBuiltinTemplatesUpdatesUneditedOnly(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	list, err := builtinTemplates()
	if err != nil {
		t.Fatal(err)
	}
	seeded := make([]string, 0, len(list))
	for _, b := range list {
		seeded = append(seeded, b.Key)
	}
	if err := s.d.Settings.Set(builtinSeededKey, seeded); err != nil {
		t.Fatal(err)
	}
	// 1) version == 1 stale bundled row -> should refresh.
	v1Row := model.SubscriptionTemplate{
		Name: "regions", Kind: model.TemplateFile, Format: format.FileClash, Client: "any", Scope: "global",
		Builtin: "repcz-mihomo-regions", Content: tinyClash, Version: 1,
	}
	// 2) version == 2 edited content -> must stay untouched.
	customContent := tinyClash + "# admin customisation\n"
	customRow := model.SubscriptionTemplate{
		Name: "fakeip-custom", Kind: model.TemplateFile, Format: format.FileClash, Client: "any", Scope: "global",
		Builtin: "powerfullz-mihomo-fakeip", Content: customContent, Version: 2,
	}
	// 3) version == 2 whose content matches a v1 hash (metadata-only toggle, e.g. is_default) -> should refresh.
	// Temporarily register a synthetic v1 hash for repcz-surge so the test is self-contained.
	origSurgeHash := builtinV1Hashes["repcz-surge"]
	v1SurgeContent := "[General]\n[Proxy]\n[Proxy Group]\nProxy = select, DIRECT\n[Rule]\nFINAL,Proxy\n"
	builtinV1Hashes["repcz-surge"] = hashNormalized(v1SurgeContent)
	t.Cleanup(func() { builtinV1Hashes["repcz-surge"] = origSurgeHash })
	metaToggledRow := model.SubscriptionTemplate{
		Name: "surge-default", Kind: model.TemplateFile, Format: format.FileSurge, Client: "any", Scope: "global",
		Builtin: "repcz-surge", Content: v1SurgeContent, IsDefault: true, Version: 2,
	}
	for _, row := range []*model.SubscriptionTemplate{&v1Row, &customRow, &metaToggledRow} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	s.seedBuiltinTemplates()

	var gotV1, gotCustom, gotMeta model.SubscriptionTemplate
	db.Take(&gotV1, "id = ?", v1Row.ID)
	db.Take(&gotCustom, "id = ?", customRow.ID)
	db.Take(&gotMeta, "id = ?", metaToggledRow.ID)

	wantRegions, _ := builtinFS.ReadFile("builtin/mihomo-regions.yaml")
	if gotV1.Content != string(wantRegions) {
		t.Errorf("version==1 bundled template was not refreshed")
	}
	if gotCustom.Content != customContent {
		t.Errorf("customised version==2 bundled template was overwritten")
	}
	wantSurge, _ := builtinFS.ReadFile("builtin/surge.conf")
	if gotMeta.Content != string(wantSurge) {
		t.Errorf("metadata-only toggled bundled template (matching v1 hash) was not refreshed")
	}
}
