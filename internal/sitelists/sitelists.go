// Package sitelists holds the site lists of the quick routing rules (服务器 →
// Xray → 分流规则 → 快速添加) and the default subscription rules, so the
// migrations, the routing analysis and the templates agree. The web UI has
// the same lists (web/src/components/servers/ServerRoutingPanel.vue).
package sitelists

// AI is the geosite lists of AI 分流.
var AI = []string{"openai", "anthropic", "google-gemini", "xai", "perplexity", "category-ai-!cn"}

// BingDirect covers the search and Rewards endpoints that must keep the
// user's normal egress. It is intentionally separate from AIExtra, which
// carries Copilot endpoints used by the AI quick rule.
var BingDirect = []string{"bing.com", "bing.net", "bingapis.com"}

// Streaming is the geosite lists of 流媒体分流.
var Streaming = []string{
	"netflix", "disney", "hbo", "youtube", "tiktok", "primevideo", "hulu", "apple-tvplus", "discoveryplus", "dazn",
	"spotify", "twitch", "bbc", "abema", "niconico", "bahamut", "viu", "tvb", "mytvsuper", "kktv", "litv",
}

// Sites the services use that their geosite lists miss (checked against
// Loyalsoldier's geosite.dat): Claude's artifact site, ChatGPT's feature
// flags, Copilot in Bing / Edge, Gemini Live, Prime Video's region API,
// TikTok's media hosts, YouTube's player checks.
var (
	AIExtra = []string{"claude.site", "featuregates.org", "statsigapi.net", "sydney.bing.com", "edgeservices.bing.com",
		"assistant-s3-pa.googleapis.com", "character.ai", "suno.com"}
	TikTokExtra    = []string{"ibytedtos.com", "ibyteimg.com", "byteoversea.net"}
	StreamingExtra = append([]string{"atv-ps.amazon.com", "atv-ps-eu.amazon.com", "atv-ps-fe.amazon.com", "atv-ext.amazon.com",
		"atv-ext-eu.amazon.com", "atv-ext-fe.amazon.com", "aiv-delivery.net", "pv-cdn.net", "jnn-pa.googleapis.com"}, TikTokExtra...)
)

// Wider lists geosite lists that hold another list's sites: google has
// Gemini's and YouTube's, meta has meta.ai (in category-ai-!cn), the speed
// tests have fast.com (Netflix). A rule on the narrower list placed below
// one on the wider list loses those sites to it.
var Wider = map[string][]string{
	"google":             {"google-gemini", "youtube", "category-ai-!cn"},
	"meta":               {"category-ai-!cn"},
	"category-speedtest": {"netflix"},
}

// TelegramCIDRs are Telegram's address ranges (geoip:telegram): its apps
// connect to them directly, without names, so a site rule never sees them.
var TelegramCIDRs = []string{
	"91.105.192.0/23", "91.108.4.0/22", "91.108.8.0/21", "91.108.16.0/21", "91.108.56.0/22", "95.161.64.0/20",
	"149.154.160.0/20", "185.76.151.0/24", "2001:67c:4e8::/48", "2001:b28:f23c::/47", "2001:b28:f23f::/48", "2a0a:f280::/32",
}
