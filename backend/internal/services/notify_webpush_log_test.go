package services

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// A failed Web Push send logs the provider's name next to the subscription ID (E3.11). The endpoint and the key
// material of the subscription are never logged.
func TestRecordWebPushSendResult_FailureLogNamesTheProvider(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p-push", Name: "Desk Push", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	const endpoint = "https://push.example.net/secret-endpoint-token"
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "u1", Endpoint: endpoint, P256dh: "p256dh-key-value", LegacyAuth: "auth-key-value"}
	require.NoError(t, db.Create(&sub).Error)

	var logs bytes.Buffer
	logger.Init(true, &logs)
	t.Cleanup(func() { logger.Init(false, io.Discard) })

	svc := NewNotificationService(db, nil)
	svc.recordWebPushSendResult(provider.Name, sub, errors.New("provider returned status 500"))

	output := logs.String()
	assert.Contains(t, output, "Failed to send Web Push notification")
	assert.Contains(t, output, "Desk Push")
	assert.Contains(t, output, sub.ID)
	assert.NotContains(t, output, endpoint)
	assert.NotContains(t, output, "p256dh-key-value")
	assert.NotContains(t, output, "auth-key-value")
}
