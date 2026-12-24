package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// failWebPushSubscriptionDeletes makes every delete of a subscription row fail, and returns the error it reports.
func failWebPushSubscriptionDeletes(t *testing.T, db *gorm.DB) error {
	t.Helper()
	failure := errors.New("forced subscription delete failure")
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:fail_webpush_subscription_delete", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "WebPushSubscription" {
			_ = tx.AddError(failure)
		}
	}))
	return failure
}

func countWebPushSubscriptionsForOwner(t *testing.T, db *gorm.DB, owner string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", owner).Count(&count).Error)
	return count
}

func TestDeleteWebPushSubscriptionsForUser_RemovesOnlyTheOwnersRows(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientUser(t, db, 1, models.RoleUser, true)
	seedRecipientUser(t, db, 2, models.RoleUser, true)
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/owner-a")
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/owner-b")
	seedRecipientSubscription(t, db, "p", "2", "https://push.example.net/other")

	require.NoError(t, DeleteWebPushSubscriptionsForUser(db, 1))

	assert.Zero(t, countWebPushSubscriptionsForOwner(t, db, "1"))
	assert.Equal(t, int64(1), countWebPushSubscriptionsForOwner(t, db, "2"))
}

func TestDeleteWebPushSubscriptionsForUser_WrapsDeleteError(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientUser(t, db, 1, models.RoleUser, true)
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/kept")
	failure := failWebPushSubscriptionDeletes(t, db)

	err := DeleteWebPushSubscriptionsForUser(db, 1)

	require.Error(t, err)
	assert.ErrorIs(t, err, failure)
	assert.Contains(t, err.Error(), "delete web push subscriptions of user")
	assert.Equal(t, int64(1), countWebPushSubscriptionsForOwner(t, db, "1"))
}

func TestPruneOrphanedWebPushSubscriptions_DeleteErrorIsReturned(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientUser(t, db, 1, models.RoleUser, true)
	seedRecipientSubscription(t, db, "p", "42", "https://push.example.net/orphan-delete-fails")
	failure := failWebPushSubscriptionDeletes(t, db)

	removed, err := PruneOrphanedWebPushSubscriptions(db)

	require.Error(t, err)
	assert.ErrorIs(t, err, failure)
	assert.Zero(t, removed)
	assert.Equal(t, int64(1), countWebPushSubscriptionsForOwner(t, db, "42"))
}
