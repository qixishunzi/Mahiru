package subscription

import (
	"log/slog"
	"slices"
	"strings"

	"mahiru/internal/model"
	"mahiru/internal/sitelists"
)

// builtinGroups / builtinRules / builtinDNS make up the default template
// seeded on first start. Only rule types and GEOSITE categories that exist in
// the standard v2fly domain-list-community / SagerNet rule sets are used.
func builtinGroups() []model.ProxyGroupSpec {
	sel := "🚀 节点选择"
	return []model.ProxyGroupSpec{
		{Name: sel, Type: "select", Proxies: []string{"♻️ 自动选择", "DIRECT"}, IncludeAll: true},
		{Name: "♻️ 自动选择", Type: "url-test", IncludeAll: true, URL: "https://www.gstatic.com/generate_204", IntervalSec: 300, Tolerance: 50},
		{Name: "🤖 AI 服务", Type: "select", Proxies: []string{sel}, IncludeAll: true},
		{Name: "📺 流媒体", Type: "select", Proxies: []string{sel}, IncludeAll: true},
		// every service group also lists the nodes, so one can be picked per service;
		// Steam store/community and Microsoft overseas services (Bing, OneDrive, etc.)
		// default to proxy while their @cn download CDNs stay DIRECT above them
		{Name: "🎮 游戏服务", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "💬 即时通信", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "🌐 社交平台", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "🎁 必应 / Rewards", Type: "select", Proxies: []string{sel, "DIRECT", "REJECT"}, IncludeAll: true},
		{Name: "🍎 Apple", Type: "select", Proxies: []string{"DIRECT", sel}, IncludeAll: true},
		{Name: "🔍 Google", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "🛑 广告拦截", Type: "select", Proxies: []string{"REJECT", "DIRECT"}},
		{Name: "🐟 漏网之鱼", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
	}
}

func builtinRules() []string {
	sel := "🚀 节点选择"
	ai := "🤖 AI 服务"
	tv := "📺 流媒体"
	im := "💬 即时通信"
	out := []string{
		"GEOSITE,private,DIRECT",
		"GEOIP,private,DIRECT,no-resolve",
		"GEOSITE,category-ads-all,🛑 广告拦截",
		"DOMAIN-SUFFIX,openai.com," + ai,
		"DOMAIN-SUFFIX,chatgpt.com," + ai,
		"DOMAIN-SUFFIX,oaistatic.com," + ai,
		"DOMAIN-SUFFIX,oaiusercontent.com," + ai,
		"DOMAIN-SUFFIX,anthropic.com," + ai,
		"DOMAIN-SUFFIX,claude.ai," + ai,
		"DOMAIN-SUFFIX,gemini.google.com," + ai,
		"DOMAIN-SUFFIX,perplexity.ai," + ai,
	}
	// the AI and streaming lists of the server's quick rules, before the
	// wider Google / Microsoft / Apple / social lists that hold some of them
	for _, c := range sitelists.AI {
		out = append(out, "GEOSITE,"+c+","+ai)
	}
	for _, d := range sitelists.AIExtra {
		out = append(out, "DOMAIN-SUFFIX,"+d+","+ai)
	}
	for _, c := range sitelists.Streaming {
		out = append(out, "GEOSITE,"+c+","+tv)
	}
	for _, d := range sitelists.StreamingExtra {
		out = append(out, "DOMAIN-SUFFIX,"+d+","+tv)
	}
	out = append(out,
		"GEOSITE,steam@cn,DIRECT",
		"GEOSITE,steam,🎮 游戏服务",
		"GEOSITE,telegram,"+im,
	)
	// Telegram's apps connect to its addresses directly, without names
	for _, c := range sitelists.TelegramCIDRs {
		typ := "IP-CIDR"
		if strings.Contains(c, ":") {
			typ = "IP-CIDR6"
		}
		out = append(out, typ+","+c+","+im+",no-resolve")
	}
	return append(out,
		"GEOSITE,discord,"+im,
		"GEOSITE,twitter,🌐 社交平台",
		"GEOSITE,facebook,🌐 社交平台",
		"GEOSITE,instagram,🌐 社交平台",
		"GEOSITE,bing,🎁 必应 / Rewards",
		// GitHub sits inside geosite:microsoft; keep it on the main proxy group
		// instead of letting the wider Microsoft rule catch it.
		"GEOSITE,github,"+sel,
		"GEOSITE,microsoft@cn,DIRECT",
		"GEOSITE,microsoft,"+sel,
		"GEOSITE,apple@cn,DIRECT",
		"GEOSITE,apple,🍎 Apple",
		"GEOSITE,google-play@cn,DIRECT",
		"GEOSITE,google,🔍 Google",
		"GEOSITE,cn,DIRECT",
		"GEOIP,CN,DIRECT",
		"MATCH,🐟 漏网之鱼",
	)
}

func builtinDNS() map[string]any {
	cn := []any{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"}
	foreign := []any{"https://1.1.1.1/dns-query", "https://dns.google/dns-query"}
	return map[string]any{
		"enable":        true,
		"ipv6":          false,
		"respect-rules": true,
		"enhanced-mode": "fake-ip",
		"fake-ip-range": "198.18.0.1/16",
		"fake-ip-filter": []any{
			"+.lan", "+.local", "+.msftconnecttest.com", "+.msftncsi.com",
			"geosite:connectivity-check", "geosite:private",
			"time.*.com", "ntp.*.com", "+.pool.ntp.org",
			"+.stun.*.*", "+.stun.*.*.*", "localhost.ptlogin2.qq.com",
		},
		"default-nameserver":      []any{"223.5.5.5", "119.29.29.29"},
		"proxy-server-nameserver": cn,
		"direct-nameserver":       cn,
		"nameserver":              cn,
		"fallback":                foreign,
		"fallback-filter": map[string]any{
			"geoip":      true,
			"geoip-code": "CN",
			"ipcidr":     []any{"240.0.0.0/4", "0.0.0.0/32"},
		},
		"nameserver-policy": map[string]any{
			"geosite:cn,private":      cn,
			"geosite:geolocation-!cn": foreign,
		},
	}
}

// defaultRulesVersion counts changes to the seeded 默认分流模板 that existing
// installs should get:
//   - 2: AI / streaming lists of the quick rules, extra sites and Telegram CIDRs
//   - 3: Bing / GitHub / @cn split rules, Microsoft & Game groups default to
//     proxy, and DNS respect-rules + direct-nameserver so DIRECT never stalls
//     on blocked overseas DoH servers
//   - 4: Bing / Rewards gets its own client-selectable group
//   - 5: remove the redundant Microsoft group; remaining Microsoft services use
//     the main node selector while Bing / GitHub keep their dedicated rules
const defaultRulesVersion = 5

const defaultRulesKey = "subscription.default_rules_version"

// syncDefaultTemplateRules updates the seeded 默认分流模板 once per
// defaultRulesVersion while keeping any administrator customisations intact.
func (s *Service) syncDefaultTemplateRules() {
	var done int
	_ = s.d.Settings.Get(defaultRulesKey, &done) // missing: never synced
	if done >= defaultRulesVersion {
		return
	}
	var tpls []model.SubscriptionTemplate
	if err := s.d.DB.Where("name = ? AND (kind = ? OR kind = '' OR kind IS NULL)", "默认分流模板", model.TemplateRules).Find(&tpls).Error; err != nil {
		slog.Error("default template rules", "err", err)
		return
	}
	for i := range tpls {
		updates := map[string]any{}
		rules, rulesChanged := upgradeBingRule(tpls[i].Rules.V)
		if upgraded, changed := upgradeMicrosoftRule(rules); changed {
			rules, rulesChanged = upgraded, true
		}
		if merged, changed := mergeRules(rules, builtinRules()); changed {
			rules, rulesChanged = merged, true
		}
		if rulesChanged {
			updates["rules"] = model.J(rules)
		}
		groups, groupsChanged := upgradeDefaultGroups(tpls[i].Groups.V)
		var groupChanged bool
		groups, groupChanged = addBingRewardsGroup(groups)
		if groupChanged {
			groupsChanged = true
		}
		groups, groupChanged = removeDefaultMicrosoftGroup(groups)
		if groupChanged {
			groupsChanged = true
		}
		if groupsChanged {
			updates["groups"] = model.J(groups)
		}
		if dns, changed := upgradeDefaultDNS(tpls[i].DNS.V); changed {
			updates["dns"] = model.J(dns)
		}
		if len(updates) > 0 {
			if err := s.d.DB.Model(&tpls[i]).Updates(updates).Error; err != nil {
				slog.Error("default template rules", "err", err)
				return
			}
			s.gen.Add(1)
		}
	}
	if err := s.d.Settings.Set(defaultRulesKey, defaultRulesVersion); err != nil {
		slog.Error("default template rules", "err", err)
	}
}

func upgradeBingRule(have []string) ([]string, bool) {
	const oldRule = "GEOSITE,bing,Ⓜ️ Microsoft"
	const newRule = "GEOSITE,bing,🎁 必应 / Rewards"
	out := slices.Clone(have)
	changed := false
	for i, line := range out {
		if strings.EqualFold(strings.ReplaceAll(line, " ", ""), strings.ReplaceAll(oldRule, " ", "")) {
			out[i] = newRule
			changed = true
		}
	}
	return out, changed
}

func upgradeMicrosoftRule(have []string) ([]string, bool) {
	const oldRule = "GEOSITE,microsoft,Ⓜ️ Microsoft"
	const newRule = "GEOSITE,microsoft,🚀 节点选择"
	out := slices.Clone(have)
	changed := false
	for i, line := range out {
		if strings.EqualFold(strings.ReplaceAll(line, " ", ""), strings.ReplaceAll(oldRule, " ", "")) {
			out[i] = newRule
			changed = true
		}
	}
	return out, changed
}

func addBingRewardsGroup(have []model.ProxyGroupSpec) ([]model.ProxyGroupSpec, bool) {
	for _, g := range have {
		if g.Name == "🎁 必应 / Rewards" {
			return have, false
		}
	}
	g := model.ProxyGroupSpec{Name: "🎁 必应 / Rewards", Type: "select", Proxies: []string{"🚀 节点选择", "DIRECT", "REJECT"}, IncludeAll: true}
	out := slices.Clone(have)
	for i, existing := range out {
		if existing.Name == "Ⓜ️ Microsoft" {
			out = append(out[:i+1], append([]model.ProxyGroupSpec{g}, out[i+1:]...)...)
			return out, true
		}
	}
	return append(out, g), true
}

func removeDefaultMicrosoftGroup(have []model.ProxyGroupSpec) ([]model.ProxyGroupSpec, bool) {
	oldA := []string{"🚀 节点选择", "DIRECT"}
	oldB := []string{"DIRECT", "🚀 节点选择"}
	out := slices.Clone(have)
	changed := false
	kept := out[:0]
	for _, g := range out {
		if g.Name == "Ⓜ️ Microsoft" && g.Type == "select" && g.IncludeAll &&
			(slices.Equal(g.Proxies, oldA) || slices.Equal(g.Proxies, oldB)) {
			changed = true
			continue
		}
		kept = append(kept, g)
	}
	return kept, changed
}

// upgradeDefaultGroups flips 🎮 游戏服务 from the old seeded [DIRECT,
// 🚀 节点选择] default to [🚀 节点选择, DIRECT] only when still untouched.
func upgradeDefaultGroups(have []model.ProxyGroupSpec) ([]model.ProxyGroupSpec, bool) {
	sel := "🚀 节点选择"
	oldDefault := []string{"DIRECT", sel}
	out := slices.Clone(have)
	changed := false
	for i := range out {
		if out[i].Name == "🎮 游戏服务" &&
			out[i].Type == "select" && slices.Equal(out[i].Proxies, oldDefault) {
			out[i].Proxies = []string{sel, "DIRECT"}
			changed = true
		}
	}
	return out, changed
}

// upgradeDefaultDNS upgrades the old seeded DNS map (which queried 1.1.1.1 and
// dns.google directly without respect-rules or direct-nameserver) to the fixed
// builtinDNS while leaving heavily customised DNS blocks untouched.
func upgradeDefaultDNS(have map[string]any) (map[string]any, bool) {
	if len(have) == 0 {
		return nil, false
	}
	if _, ok := have["respect-rules"]; ok {
		return nil, false
	}
	if _, ok := have["direct-nameserver"]; ok {
		return nil, false
	}
	pol, ok := have["nameserver-policy"].(map[string]any)
	if !ok {
		return nil, false
	}
	if _, hasNotCN := pol["geosite:geolocation-!cn"]; !hasNotCN {
		return nil, false
	}
	return builtinDNS(), true
}

// mergeRules inserts the lines of want missing from have, each after the
// nearest earlier line of want that have has (at the top when none).
func mergeRules(have, want []string) ([]string, bool) {
	norm := func(l string) string { return strings.ToLower(strings.ReplaceAll(l, " ", "")) }
	out := append([]string(nil), have...)
	index := func(l string) int {
		for i, x := range out {
			if norm(x) == norm(l) {
				return i
			}
		}
		return -1
	}
	changed := false
	for i, l := range want {
		if index(l) >= 0 {
			continue
		}
		at := 0
		for k := i - 1; k >= 0; k-- {
			if j := index(want[k]); j >= 0 {
				at = j + 1
				break
			}
		}
		out = append(out[:at], append([]string{l}, out[at:]...)...)
		changed = true
	}
	return out, changed
}
