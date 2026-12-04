package format

import (
	"net/url"
	"slices"
	"strings"
)

// Clients without geo databases (Surge, Loon, Stash, Quantumult X) drop
// GEOSITE rules, and sing-box needs a rule set for every GEOSITE / GEOIP
// rule: the default template's ads, streaming, Telegram, Google, China and
// other site rules then never matched there and that traffic fell through
// to the final group. With Options.GeoRules set, such rules become rule
// sets the panel serves from its own geosite.dat / geoip.dat
// (GeoRules + "geosite-<code>.<ext>").

// geoRuleExt is the list format each client reads ("" = reads geo codes itself).
func geoRuleExt(gen string) (ext, format string) {
	switch gen {
	case genSurge, genLoon:
		return "list", "text"
	case genStash:
		return "yaml", "yaml"
	case genQuanX:
		return "qx", "qx"
	case genSingBox:
		return "json", "source"
	}
	return "", ""
}

// isCountry reports whether a GEOIP code is a country (the clients' own
// databases have those).
func isCountry(code string) bool {
	if len(code) != 2 {
		return false
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// expandGeo rewrites GEOSITE / GEOIP rules the client cannot read into
// RULE-SET rules on the panel's lists and adds their providers.
func (g *gen) expandGeo() {
	ext, format := geoRuleExt(g.c.Generator)
	if g.opt.GeoRules == "" || ext == "" {
		return
	}
	base := strings.TrimSuffix(g.opt.GeoRules, "/") + "/"
	rules := make([]string, 0, len(g.opt.Rules))
	providers := slices.Clip(g.opt.RuleProviders)
	have := map[string]bool{}
	for _, p := range providers {
		have[strings.ToLower(strings.TrimSpace(p.Name))] = true
	}
	for _, line := range g.opt.Rules {
		r, err := parseRule(strings.TrimSpace(line))
		if err != nil || (r.typ != "GEOSITE" && r.typ != "GEOIP") {
			rules = append(rules, line)
			continue
		}
		code := strings.ToLower(r.payload)
		// countries: Surge, Loon, Stash and Quantumult X have them; sing-box has none
		if r.typ == "GEOIP" && (code == "lan" || (isCountry(code) && g.c.Generator != genSingBox)) {
			rules = append(rules, line)
			continue
		}
		name := strings.ToLower(r.typ) + "-" + code
		if !have[name] {
			behavior := "classical"
			if r.typ == "GEOIP" && g.c.Generator == genSingBox {
				behavior = "ipcidr" // sing-box resolves names for it, as Clash does for GEOIP
			}
			providers = append(providers, RuleProvider{Name: name, Behavior: behavior, Format: format,
				URL: base + url.PathEscape(name) + "." + ext, IntervalSec: 86400})
			have[name] = true
		}
		nl := "RULE-SET," + name + "," + r.target
		if r.noResolve {
			nl += ",no-resolve"
		}
		rules = append(rules, nl)
	}
	g.opt.Rules, g.opt.RuleProviders = rules, providers
}
