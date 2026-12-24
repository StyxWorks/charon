package services

import (
	"fmt"
	"strconv"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// DeleteWebPushSubscriptionsForUser removes every Web Push subscription owned by userID. The user deletion calls it
// inside its own transaction, so the subscriptions and the user go together.
func DeleteWebPushSubscriptionsForUser(tx *gorm.DB, userID uint) error {
	owner := strconv.FormatUint(uint64(userID), 10)
	if err := tx.Where("user_id = ?", owner).Delete(&models.WebPushSubscription{}).Error; err != nil {
		return fmt.Errorf("delete web push subscriptions of user: %w", err)
	}
	return nil
}

// PruneOrphanedWebPushSubscriptions deletes the Web Push subscriptions whose owner no longer exists, and returns how
// many rows it removed. It runs at start-up. It removes nothing when a table is missing, when the users table is
// empty (an unmigrated or emptied database must not cost any subscriptions), or when reading the users fails.
func PruneOrphanedWebPushSubscriptions(db *gorm.DB) (int64, error) {
	migrator := db.Migrator()
	if !migrator.HasTable(&models.User{}) || !migrator.HasTable(&models.WebPushSubscription{}) {
		return 0, nil
	}

	var users int64
	if err := db.Model(&models.User{}).Count(&users).Error; err != nil {
		return 0, fmt.Errorf("count users for web push cleanup: %w", err)
	}
	if users == 0 {
		return 0, nil
	}

	existingOwners := db.Model(&models.User{}).Select("CAST(id AS TEXT)")
	res := db.Where("user_id NOT IN (?)", existingOwners).Delete(&models.WebPushSubscription{})
	if res.Error != nil {
		return 0, fmt.Errorf("delete orphaned web push subscriptions: %w", res.Error)
	}
	return res.RowsAffected, nil
}
