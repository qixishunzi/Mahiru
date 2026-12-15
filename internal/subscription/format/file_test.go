package format

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func fileNodes(t *testing.T) []Node {
	t.Helper()
	named := func(key, name string) Node {
		n := variantByKey(t, key)
		n.Name = name
		return n
	}
	return []Node{
		named("trojan-tls", "🇭🇰 香港 01"),
		named("vless-reality-vision", "🇯🇵 日本 01"),
		named("ss-aead", "🇺🇸 美国 SS"),
		named("vmess-ws", "香港 测试"),
	}
}

func members(t *testing.T, doc map[string]any, key, name string) []string {
	t.Helper()
	g := findNamed(doc[key], "name", name)
	if g == nil {
		g = findNamed(doc[key], "tag", name)
	}
	if g == nil {
		return nil
	}
	field := "proxies"
	if key == "outbounds" {
		field = "outbounds"
	}
	var out []string
	list, _ := g[field].([]any)
	for _, m := range list {
		out = append(out, m.(string))
	}
	return out
}

const mihomoTemplate = `
hkFilter: 'HK|香港'
base: &base
  type: select
  include-all: true
mixed-port: 7890
proxies: null
proxy-groups:
  - name: 🚀 手动选择
    type: select
    proxies: [♻️ 自动选择, __PROXY_NODES__, DIRECT]
  - name: ♻️ 自动选择
    type: url-test
    include-all: true
    exclude-filter: 测试|TEST
    url: https://cp.cloudflare.com/generate_204
    interval: 300
  - name: 🇭🇰 香港
    <<: *base
    filter: hkFilter
  - name: 🇸🇬 新加坡
    <<: *base
    filter: '(?i)SG|新加坡'
  - name: 只要 VLESS
    type: select
    include-all: true
    include-type: vless
  - name: 不要 SS
    type: select
    include-all: true
    exclude-type: ss
    exclude-filter: '^(?!.*(香港|日本)).*$'
  - name: 🌄 落地
    type: select
    include-all: true
    filter: 日本
    dialer-proxy-group: 🇭🇰 香港
  - name: 🐟 漏网之鱼
    type: select
    proxies: [🚀 手动选择, 🇸🇬 新加坡, DIRECT]
rules:
  - GEOIP,CN,DIRECT
  - DOMAIN-SUFFIX,example.sg,🇸🇬 新加坡
  - DOMAIN-SUFFIX,gone.example,不存在
  - MATCH,🐟 漏网之鱼
`

func TestClashFileTemplate(t *testing.T) {
	out, err := GenerateFile("mihomo", []byte(mihomoTemplate), fileNodes(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeYAML(t, out.Body)
	if _, ok := doc["hkFilter"]; ok {
		t.Error("the filter variable must not reach the client")
	}
	if _, ok := doc["base"]; ok {
		t.Error("anchor-only blocks must not reach the client")
	}
	if n := len(doc["proxies"].([]any)); n != 4 {
		t.Fatalf("%d proxies, want 4", n)
	}
	check := func(group string, want ...string) {
		t.Helper()
		got := members(t, doc, "proxy-groups", group)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: %v, want %v", group, got, want)
		}
	}
	check("🚀 手动选择", "♻️ 自动选择", "🇭🇰 香港 01", "🇯🇵 日本 01", "🇺🇸 美国 SS", "香港 测试", "DIRECT")
	check("♻️ 自动选择", "🇭🇰 香港 01", "🇯🇵 日本 01", "🇺🇸 美国 SS")
	check("🇭🇰 香港", "🇭🇰 香港 01", "香港 测试")
	check("只要 VLESS", "🇯🇵 日本 01")
	// look-ahead pattern (Mihomo syntax): keep only 香港 / 日本, then drop SS
	check("不要 SS", "🇭🇰 香港 01", "🇯🇵 日本 01", "香港 测试")
	check("🌄 落地", "🇯🇵 日本 01")
	// no Singapore node: the group is referenced by a rule, so it stays as DIRECT
	check("🇸🇬 新加坡", "DIRECT")
	g := findNamed(doc["proxy-groups"], "name", "🇭🇰 香港")
	for _, k := range []string{"include-all", "filter", "type"} {
		if _, ok := g[k]; ok != (k == "type") {
			t.Errorf("group key %s present=%v", k, ok)
		}
	}
	jp := findNamed(doc["proxies"], "name", "🇯🇵 日本 01")
	if jp["dialer-proxy"] != "🇭🇰 香港" {
		t.Errorf("dialer-proxy-group: %v", jp["dialer-proxy"])
	}
	rules := doc["rules"].([]any)
	if len(rules) != 3 {
		t.Errorf("the rule to a missing policy must be dropped: %v", rules)
	}
	if len(out.Warnings) == 0 {
		t.Error("dropping a rule is worth a warning")
	}
}

func TestClashFileTemplateUnreferencedEmptyGroupGoesAway(t *testing.T) {
	tpl := `
proxy-groups:
  - {name: 选择, type: select, proxies: [🇸🇬 新加坡, DIRECT]}
  - {name: 🇸🇬 新加坡, type: url-test, include-all: true, filter: SG}
rules:
  - MATCH,选择
`
	out, err := GenerateFile("stash", []byte(tpl), fileNodes(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeYAML(t, out.Body)
	if findNamed(doc["proxy-groups"], "name", "🇸🇬 新加坡") != nil {
		t.Fatal("an empty group no rule uses must be removed")
	}
	if got := members(t, doc, "proxy-groups", "选择"); strings.Join(got, ",") != "DIRECT" {
		t.Fatalf("references to the removed group must go too: %v", got)
	}
}

func TestClashFileTemplateDegradedGroupRemovedFromParents(t *testing.T) {
	tpl := `
proxy-groups:
  - {name: Manual, type: select, proxies: [HongKong, United States, DIRECT], include-all: true}
  - {name: Microsoft, type: select, proxies: [Manual, HongKong, United States, DIRECT]}
  - {name: HongKong, type: url-test, include-all: true, filter: 'HK|香港'}
  - {name: United States, type: url-test, include-all: true, filter: 'US|美国'}
rules:
  - DOMAIN-SUFFIX,apple.example,HongKong
  - DOMAIN-SUFFIX,bing.com,Microsoft
  - MATCH,Manual
`
	// Only a US node: HongKong is empty yet referenced by a rule, so it must
	// stay as DIRECT for that rule while being removed from Manual / Microsoft
	// so they never pick DIRECT by default.
	nodes := []Node{renamed(t, "ss-aead", "🇺🇸 美国 01")}
	out, err := GenerateFile("mihomo", []byte(tpl), nodes, Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeYAML(t, out.Body)
	if got := members(t, doc, "proxy-groups", "HongKong"); strings.Join(got, ",") != "DIRECT" {
		t.Fatalf("degraded HongKong = %v, want [DIRECT]", got)
	}
	if got := members(t, doc, "proxy-groups", "Manual"); len(got) == 0 || got[0] != "United States" {
		t.Fatalf("Manual must skip degraded HongKong and default to United States, got %v", got)
	}
	if got := members(t, doc, "proxy-groups", "Microsoft"); strings.Contains(strings.Join(got, ","), "HongKong") {
		t.Fatalf("Microsoft must not list degraded HongKong, got %v", got)
	}
}

func TestClashFileTemplateRejectsAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 9; i++ {
		b.WriteString("a" + string(rune('0'+i)) + ": &a" + string(rune('0'+i)) + " [")
		for j := 0; j < 10; j++ {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString("*a" + string(rune('0'+i-1)))
		}
		b.WriteString("]\n")
	}
	if err := ValidateFile(FileClash, []byte(b.String())); err == nil {
		t.Fatal("an alias bomb must be refused")
	}
}

const singBoxTemplate = `{
  "log": {"level": "info"},
  "dns": {"servers": [{"tag": "remote", "address": "https://1.1.1.1/dns-query", "detour": "🚀 节点选择"}]},
  "outbounds": [
    {"type": "selector", "tag": "🚀 节点选择", "outbounds": ["🇭🇰 香港", "🇸🇬 新加坡", "{all}", "direct"]},
    {"type": "urltest", "tag": "🇭🇰 香港", "outbounds": ["{all}"],
     "filter": [{"action": "include", "keywords": ["🇭🇰|香港"]}, {"action": "exclude", "keywords": ["测试"]}]},
    {"type": "urltest", "tag": "🇸🇬 新加坡", "outbounds": ["{all}"], "filter": [{"action": "include", "keywords": ["SG"]}]},
    {"type": "direct", "tag": "direct"}
  ],
  "route": {"rules": [{"rule_set": "x", "outbound": "missing"}, {"domain_suffix": ["example.org"], "outbound": "🇭🇰 香港"}], "final": "🚀 节点选择"}
}`

func TestSingBoxFileTemplate(t *testing.T) {
	out, err := GenerateFile("singbox", []byte(singBoxTemplate), fileNodes(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeJSON(t, out.Body)
	if got := members(t, doc, "outbounds", "🇭🇰 香港"); strings.Join(got, "|") != "🇭🇰 香港 01" {
		t.Errorf("filtered group: %v", got)
	}
	if got := members(t, doc, "outbounds", "🇸🇬 新加坡"); strings.Join(got, "|") != "direct" {
		t.Errorf("a group without nodes falls back to direct: %v", got)
	}
	sel := members(t, doc, "outbounds", "🚀 节点选择")
	if len(sel) != 7 { // 2 groups + 4 nodes + direct
		t.Errorf("selector: %v", sel)
	}
	if g := findNamed(doc["outbounds"], "tag", "🇭🇰 香港"); g["filter"] != nil {
		t.Error("filter must not reach the client")
	}
	rules := dig(doc, "route.rules").([]any)
	if len(rules) != 1 {
		t.Errorf("the rule to a missing outbound must be dropped: %v", rules)
	}
}

func TestConfFileTemplates(t *testing.T) {
	surge := "[General]\nloglevel = notify\n\n[Proxy]\n# mine\nDIRECT = direct\nold = ss, 1.2.3.4, 1, encrypt-method=aes-128-gcm, password=x\n\n[Proxy Group]\nAll = select, include-all-proxies=1\n\n[Rule]\nFINAL,All\n"
	out, err := GenerateFile("surge", []byte(surge), fileNodes(t), Options{ManagedURL: "https://sub.example.com/s/abc"})
	if err != nil {
		t.Fatal(err)
	}
	body := string(out.Body)
	if strings.Contains(body, "old = ss") {
		t.Error("node lines of the template must be replaced")
	}
	for _, want := range []string{"# mine", "DIRECT = direct", "🇭🇰 香港 01 = trojan", "All = select, include-all-proxies=1", "#!MANAGED-CONFIG https://sub.example.com/s/abc"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	qx := "[general]\nserver_check_url=http://www.qualcomm.cn/generate_204\n\n[policy]\nstatic=All, server-tag-regex=.*, img-url=x\n\n[filter_local]\nfinal, All\n"
	out, err = GenerateFile("quanx", []byte(qx), fileNodes(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	body = string(out.Body)
	for _, s := range quanXSections {
		if !strings.Contains(body, "["+s+"]") {
			t.Errorf("Quantumult X needs [%s]", s)
		}
	}
	if !strings.Contains(body, "tag=🇭🇰 香港 01") {
		t.Errorf("nodes go to [server_local]:\n%s", body)
	}
}

func TestDetectFileFormat(t *testing.T) {
	for want, src := range map[string]string{
		FileClash:   mihomoTemplate,
		FileSingBox: singBoxTemplate,
		FileSurge:   "[General]\n[Proxy Group]\n",
		FileLoon:    "[General]\n[Remote Filter]\n",
		FileQuanX:   "[general]\n[server_local]\n",
	} {
		if got := DetectFileFormat([]byte(src)); got != want {
			t.Errorf("detect %s: got %q", want, got)
		}
	}
	if FileFormatOf("clash-verge") != FileClash || FileFormatOf("v2rayn") != "" {
		t.Error("FileFormatOf")
	}
}

// A small template must not expand into a huge document through aliases.
func TestFileTemplateAliasAmplification(t *testing.T) {
	big := strings.Repeat("x", 100_000)
	var b strings.Builder
	b.WriteString("s: &s " + big + "\nl: &l [")
	for i := 0; i < 100; i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("*s")
	}
	b.WriteString("]\nproxy-groups: []\nrules: [*l, *l, *l, *l, *l, *l, *l, *l, *l, *l]\n")
	if err := ValidateFile(FileClash, []byte(b.String())); err == nil {
		t.Fatal("alias amplification must be refused")
	}
}

// Filters are bounded: many patterns and costly look-arounds end the render
// with an error instead of taking the CPU.
func TestFileTemplateFilterLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("proxy-groups:\n")
	for i := 0; i < 300; i++ {
		b.WriteString("  - {name: g" + strconv.Itoa(i) + ", type: select, include-all: true, filter: 'x" + strconv.Itoa(i) + "'}\n")
	}
	if _, err := GenerateFile("mihomo", []byte(b.String()), fileNodes(t), Options{}); err == nil || !strings.Contains(err.Error(), "patterns") {
		t.Fatalf("too many patterns: %v", err)
	}
	b.Reset()
	b.WriteString("proxy-groups:\n")
	for i := 0; i < 40; i++ {
		b.WriteString("  - {name: g" + strconv.Itoa(i) + ", type: select, include-all: true, filter: '^(?!.*a" + strconv.Itoa(i) + ").*$'}\n")
	}
	if _, err := GenerateFile("mihomo", []byte(b.String()), fileNodes(t), Options{}); err == nil || !strings.Contains(err.Error(), "look-around") {
		t.Fatalf("too many look-arounds: %v", err)
	}
	// a catastrophic pattern is cut by the match timeout and the render budget
	slow := "(?=(a+)+$)(a+)+b"
	b.Reset()
	b.WriteString("proxy-groups:\n")
	for i := 0; i < 30; i++ {
		b.WriteString("  - {name: g" + strconv.Itoa(i) + ", type: select, include-all: true, filter: '" + slow + strconv.Itoa(i) + "'}\n")
	}
	nodes := fileNodes(t)
	for i := range nodes {
		nodes[i].Name = strings.Repeat("a", 40) + strconv.Itoa(i)
	}
	start := time.Now()
	_, _ = GenerateFile("mihomo", []byte(b.String()), nodes, Options{})
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("render took %v", d)
	}
}
