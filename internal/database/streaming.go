package database

import (
	"slices"

	"gorm.io/gorm"

	"mahiru/internal/model"
)

// The quick rules' site lists (web/src/components/servers/ServerRoutingPanel.vue,
// AI and STREAMING).
var (
	aiSites        = []string{"openai", "anthropic", "google-gemini", "xai", "perplexity", "category-ai-!cn"}
	streamingSites = []string{
		"netflix", "disney", "hbo", "youtube", "tiktok", "primevideo", "hulu", "apple-tvplus", "discoveryplus", "dazn",
		"spotify", "twitch", "bbc", "abema", "niconico", "bahamut", "viu", "tvb", "mytvsuper", "kktv", "litv",
	}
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
