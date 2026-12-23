package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// Both tests replay an older send's outcome after another send has already changed the stored row. The older send
// holds a snapshot of the subscription from when it began, so the outcome must be counted against the stored count.

func TestRecordWebPushSendResult_StaleSnapshotAfterResetCountsOneFailure(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "u1", Endpoint: "https://push.example.net/interleave-reset", P256dh: "x", LegacyAuth: "y", FailureCount: webpushMaxConsecutiveFailures - 1}
	require.NoError(t, db.Create(&sub).Error)

	svc := NewNotificationService(db, nil)
	// The older send began at 9 failures (its snapshot). A test send then passes and resets the stored count to 0.
	stale := sub
	svc.recordWebPushSendResult("Web Push test", sub, nil)

	// The older send now fails. Its snapshot says 9, but the stored count is 0, so this is the first failure.
	svc.recordWebPushSendResult("Web Push", stale, errors.New("provider returned status 500"))

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error, "a device that just passed is not pruned by an older send")
	assert.Equal(t, 1, reloaded.FailureCount)
}

func TestRecordWebPushSendResult_StoredCountAtLimitPrunesEvenWhenSnapshotIsLow(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "u1", Endpoint: "https://push.example.net/interleave-up", P256dh: "x", LegacyAuth: "y", FailureCount: webpushMaxConsecutiveFailures - 1}
	require.NoError(t, db.Create(&sub).Error)

	svc := NewNotificationService(db, nil)
	// The older send began before another send counted failure 9, so its snapshot says 0.
	stale := sub
	stale.FailureCount = 0

	// The stored count is 9, so this failure is the tenth and the row is pruned.
	svc.recordWebPushSendResult("Web Push", stale, errors.New("provider returned status 500"))

	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("id = ?", sub.ID).Count(&count).Error)
	assert.Zero(t, count, "the stored count decides the prune, not the snapshot")
}
