package database

import (
	"slices"

	"gorm.io/gorm"

	"mahiru/internal/model"
)

// serviceGroupsListNodes lets the service groups of the seeded default rule
// template (游戏服务, 即时通信, …) list every node too, as 流媒体 and AI 服务
// already did: a client showed those groups with only DIRECT and 节点选择.
// A group is changed only while it is exactly as it was seeded.
func serviceGroupsListNodes(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&model.SubscriptionTemplate{}) {
		return nil
	}
	sel := "🚀 节点选择"
	seeded := map[string][]string{
		"🎮 游戏服务":       {"DIRECT", sel},
		"💬 即时通信":       {sel, "DIRECT"},
		"🌐 社交平台":       {sel, "DIRECT"},
		"Ⓜ️ Microsoft": {"DIRECT", sel},
		"🍎 Apple":      {"DIRECT", sel},
		"🔍 Google":     {sel, "DIRECT"},
		"🐟 漏网之鱼":       {sel, "DIRECT"},
	}
	var tpls []model.SubscriptionTemplate
	if err := tx.Where("name = ?", "默认分流模板").Find(&tpls).Error; err != nil {
		return err
	}
	for i := range tpls {
		groups := tpls[i].Groups.V
		changed := false
		for j := range groups {
			g := &groups[j]
			want, ok := seeded[g.Name]
			if ok && g.Type == "select" && !g.IncludeAll && slices.Equal(g.Proxies, want) {
				g.IncludeAll = true
				changed = true
			}
		}
		if changed {
			if err := tx.Model(&tpls[i]).Update("groups", model.J(groups)).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
