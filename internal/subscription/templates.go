package subscription

import "mahiru/internal/model"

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
		// every service group also lists the nodes, so one can be picked per service
		{Name: "🎮 游戏服务", Type: "select", Proxies: []string{"DIRECT", sel}, IncludeAll: true},
		{Name: "💬 即时通信", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "🌐 社交平台", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "Ⓜ️ Microsoft", Type: "select", Proxies: []string{"DIRECT", sel}, IncludeAll: true},
		{Name: "🍎 Apple", Type: "select", Proxies: []string{"DIRECT", sel}, IncludeAll: true},
		{Name: "🔍 Google", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
		{Name: "🛑 广告拦截", Type: "select", Proxies: []string{"REJECT", "DIRECT"}},
		{Name: "🐟 漏网之鱼", Type: "select", Proxies: []string{sel, "DIRECT"}, IncludeAll: true},
	}
}

func builtinRules() []string {
	ai := "🤖 AI 服务"
	return []string{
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
		"GEOSITE,category-ai-!cn," + ai,
		"GEOSITE,netflix,📺 流媒体",
		"GEOSITE,youtube,📺 流媒体",
		"GEOSITE,disney,📺 流媒体",
		"GEOSITE,hbo,📺 流媒体",
		"GEOSITE,tiktok,📺 流媒体",
		"GEOSITE,primevideo,📺 流媒体",
		"GEOSITE,hulu,📺 流媒体",
		"GEOSITE,apple-tvplus,📺 流媒体",
		"GEOSITE,spotify,📺 流媒体",
		"GEOSITE,twitch,📺 流媒体",
		"GEOSITE,steam,🎮 游戏服务",
		"GEOSITE,telegram,💬 即时通信",
		"GEOSITE,discord,💬 即时通信",
		"GEOSITE,twitter,🌐 社交平台",
		"GEOSITE,facebook,🌐 社交平台",
		"GEOSITE,instagram,🌐 社交平台",
		"GEOSITE,microsoft,Ⓜ️ Microsoft",
		"GEOSITE,apple,🍎 Apple",
		"GEOSITE,google,🔍 Google",
		"GEOSITE,cn,DIRECT",
		"GEOIP,CN,DIRECT",
		"MATCH,🐟 漏网之鱼",
	}
}

func builtinDNS() map[string]any {
	return map[string]any{
		"enable":        true,
		"ipv6":          false,
		"enhanced-mode": "fake-ip",
		"fake-ip-range": "198.18.0.1/16",
		"fake-ip-filter": []any{"*.lan", "+.local", "+.msftconnecttest.com", "+.msftncsi.com", "time.*.com", "ntp.*.com",
			"+.stun.*.*", "+.stun.*.*.*", "localhost.ptlogin2.qq.com"},
		"default-nameserver":      []any{"223.5.5.5", "119.29.29.29"},
		"nameserver":              []any{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		"proxy-server-nameserver": []any{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		"nameserver-policy": map[string]any{
			"geosite:cn,private":      []any{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
			"geosite:geolocation-!cn": []any{"https://1.1.1.1/dns-query", "https://dns.google/dns-query"},
		},
	}
}
