package database

import (
	"slices"
	"sort"

	"gorm.io/gorm"

	"mahiru/internal/model"
	"mahiru/internal/sitelists"
)

// The quick rules' site lists (internal/sitelists).
var (
	aiSites        = sitelists.AI
	streamingSites = sitelists.Streaming
	aiExtra        = sitelists.AIExtra
	tiktokExtra    = sitelists.TikTokExtra
	streamingExtra = sitelists.StreamingExtra
	widerSites     = sitelists.Wider
)

// quickRuleSites gives rules made from the earlier AI 分流 and 流媒体分流
// quick rules the current lists.
func quickRuleSites(tx *gorm.DB) error {
	var rules []model.RoutingRule
	if err := tx.Select("id", "match").Find(&rules).Error; err != nil {
		return err
	}
	upgrades := []struct{ old, now []string }{
		{[]string{"disney", "hbo", "netflix", "youtube"}, streamingSites},
		{[]string{"anthropic", "google-gemini", "openai"}, aiSites},
	}
	for _, r := range rules {
		m := r.Match.V
		got := slices.Clone(m.GeoSite)
		slices.Sort(got)
		for _, u := range upgrades {
			if !slices.Equal(got, u.old) {
				continue
			}
			m.GeoSite = slices.Clone(u.now)
			if err := tx.Model(&model.RoutingRule{}).Where("id = ?", r.ID).Update("match", model.J(m)).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// quickRuleLeaks closes what slipped past the quick rules:
//   - AI / 流媒体 / TikTok rules get the sites their geosite lists miss;
//   - 屏蔽回国 / 屏蔽内网 (geoip only) also match by name (geosite cn /
//     private): clients mostly send names, which IP rules never see;
//   - a rule whose sites partly sit in an earlier, wider rule with another
//     action (AI or 流媒体 below 防止送中, whose google list holds Gemini and
//     YouTube) moves above it.
func quickRuleLeaks(tx *gorm.DB) error {
	var rules []model.RoutingRule
	if err := tx.Find(&rules).Error; err != nil {
		return err
	}
	sorted := func(s []string) []string {
		c := slices.Clone(s)
		slices.Sort(c)
		return c
	}
	extras := []struct{ sites, extra []string }{
		{sorted(aiSites), aiExtra},
		{sorted(streamingSites), streamingExtra},
		{[]string{"tiktok"}, tiktokExtra},
	}
	for i := range rules {
		r := &rules[i]
		m := r.Match.V
		changed := false
		got := sorted(m.GeoSite)
		for _, e := range extras {
			if !slices.Equal(got, e.sites) {
				continue
			}
			for _, d := range e.extra {
				if !slices.Contains(m.DomainSuffix, d) {
					m.DomainSuffix = append(m.DomainSuffix, d)
					changed = true
				}
			}
		}
		if r.Action.V.Type == "block" && len(m.GeoSite) == 0 && len(m.GeoIP) == 1 && len(m.Domain)+len(m.DomainSuffix)+
			len(m.DomainKeyword)+len(m.DomainRegex)+len(m.IPCIDR)+len(m.RuleSets) == 0 {
			if c := m.GeoIP[0]; c == "cn" || c == "private" {
				m.GeoSite = []string{c}
				changed = true
			}
		}
		if changed {
			r.Match = model.J(m)
			if err := tx.Model(&model.RoutingRule{}).Where("id = ?", r.ID).Update("match", r.Match).Error; err != nil {
				return err
			}
		}
	}
	byPolicy := map[string][]model.RoutingRule{}
	for _, r := range rules {
		byPolicy[r.PolicyID] = append(byPolicy[r.PolicyID], r)
	}
	for _, list := range byPolicy {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Priority != list[j].Priority {
				return list[i].Priority < list[j].Priority
			}
			return list[i].ID < list[j].ID
		})
		moved := orderNarrowFirst(list)
		if !moved {
			continue
		}
		for i, r := range list {
			if err := tx.Model(&model.RoutingRule{}).Where("id = ?", r.ID).Update("priority", (i+1)*10).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// widerThan reports whether a's sites hold some of b's: b's are partly
// caught by a when a comes first.
func widerThan(a, b model.RoutingRule) bool {
	ga, gb := a.Match.V.GeoSite, b.Match.V.GeoSite
	for _, w := range ga {
		if slices.Contains(gb, w) {
			continue
		}
		for _, s := range widerSites[w] {
			if slices.Contains(gb, s) {
				return true
			}
		}
	}
	return false
}

// orderNarrowFirst moves each enabled rule above the first earlier enabled
// rule that is wider than it with another action (in place; reports a move).
func orderNarrowFirst(list []model.RoutingRule) bool {
	moved := false
	for j := 1; j < len(list); j++ {
		if !list[j].Enabled {
			continue
		}
		for i := 0; i < j; i++ {
			a, b := list[i], list[j]
			if !a.Enabled || !widerThan(a, b) || sameRouteAction(a.Action.V, b.Action.V) {
				continue
			}
			copy(list[i+1:j+1], list[i:j])
			list[i] = b
			moved = true
			break
		}
	}
	return moved
}

func sameRouteAction(a, b model.RouteAction) bool {
	return a.Type == b.Type && a.OutboundID == b.OutboundID && a.NodeID == b.NodeID && a.ChainID == b.ChainID
}
