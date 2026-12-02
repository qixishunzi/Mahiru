package database

import (
	"encoding/json"

	"gorm.io/gorm"

	"mahiru/internal/model"
)

// trafficRetain30 raises "流量保留（天）" from the old default of 7 days to
// 30 (the daily statistics and per-IP traffic keep a month); a value someone
// chose stays.
func trafficRetain30(tx *gorm.DB) error {
	var row model.SystemSetting
	if err := tx.Where(&model.SystemSetting{Key: "site"}).Take(&row).Error; err != nil {
		return nil // no site settings yet: the new default applies
	}
	raw, err := json.Marshal(row.Value.V)
	if err != nil {
		return err
	}
	var site map[string]any
	if err := json.Unmarshal(raw, &site); err != nil || site == nil {
		return nil
	}
	if d, ok := site["traffic_retain_days"].(float64); !ok || d != 7 {
		return nil
	}
	site["traffic_retain_days"] = 30
	return tx.Model(&model.SystemSetting{}).Where(&model.SystemSetting{Key: "site"}).Update("value", model.JSON[any]{V: site}).Error
}
