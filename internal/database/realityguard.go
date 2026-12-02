package database

import (
	"gorm.io/gorm"

	"mahiru/internal/model"
)

// realityGuardOn switches the REALITY guard on for every REALITY inbound
// that does not say otherwise, and stores it explicitly so the node dialog
// shows the switch as it is.
func realityGuardOn(tx *gorm.DB) error {
	var ibs []model.Inbound
	if err := tx.Select("id", "security").Find(&ibs).Error; err != nil {
		return err
	}
	for _, ib := range ibs {
		sec := ib.Security.V
		if sec.Type != "reality" || sec.Reality == nil || sec.Reality.Guard != nil {
			continue
		}
		on := true
		sec.Reality.Guard = &on
		if err := tx.Model(&model.Inbound{}).Where("id = ?", ib.ID).Update("security", model.J(sec)).Error; err != nil {
			return err
		}
	}
	return nil
}
