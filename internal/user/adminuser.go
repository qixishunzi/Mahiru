package user

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"mahiru/internal/model"
)

// An administrator is also a user (管理员也是用户): each one has a linked user
// account (users.admin_id) that their own subscriptions connect with. It may
// use every public node without limits, has no password (no user-center
// login), and its traffic is counted, ranked and monitored like anyone's.

// EnsureAdminUser returns the user account linked to an administrator,
// creating it on first use (named after the administrator; a suffix is added
// when a user already has that name). created reports a new account.
func EnsureAdminUser(db *gorm.DB, adminID string) (u *model.User, created bool, err error) {
	var cur model.User
	err = db.Where("admin_id = ?", adminID).Take(&cur).Error
	if err == nil {
		return &cur, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	var a model.Admin
	if err := db.Select("id", "username", "avatar_version").Where("id = ?", adminID).Take(&a).Error; err != nil {
		return nil, false, err
	}
	name := a.Username
	for i := 2; ; i++ {
		var n int64
		db.Model(&model.User{}).Where("username = ?", name).Count(&n)
		if n == 0 {
			break
		}
		name = fmt.Sprintf("%s-%d", a.Username, i)
		if i > 50 {
			return nil, false, errors.New("no free username for the administrator's user account")
		}
	}
	nu := model.User{Username: name, Status: model.StatusActive, AdminID: model.Ptr(adminID), AvatarVersion: a.AvatarVersion, RatioNum: 1, RatioDen: 1}
	if err := db.Create(&nu).Error; err != nil {
		// a concurrent request created it first
		if db.Where("admin_id = ?", adminID).Take(&cur).Error == nil {
			return &cur, false, nil
		}
		return nil, false, err
	}
	return &nu, true, nil
}

// EnsureAdminUsers links a user account to every administrator (startup);
// it reports whether any was created.
func EnsureAdminUsers(db *gorm.DB) (bool, error) {
	var ids []string
	if err := db.Model(&model.Admin{}).Pluck("id", &ids).Error; err != nil {
		return false, err
	}
	any := false
	for _, id := range ids {
		_, created, err := EnsureAdminUser(db, id)
		if err != nil {
			return any, err
		}
		any = any || created
	}
	return any, nil
}
