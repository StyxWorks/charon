package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUpdateProvider_WriteFailureIsReturnedNotConflict forces the row write of an update to fail. The failure must be
// returned as a wrapped database error, not reported as a concurrent change, and the stored row must stay as it was.
func TestUpdateProvider_WriteFailureIsReturnedNotConflict(t *testing.T) {
	svc, created := createdTokenProvider(t, "gotify")

	require.NoError(t, svc.DB.Exec(`CREATE TRIGGER refuse_provider_update BEFORE UPDATE ON notification_providers
		BEGIN SELECT RAISE(ABORT, 'refused by test'); END`).Error)

	update := updateProviderURL(created, created.URL)
	update.Name = "renamed while the write fails"
	err := svc.UpdateProvider(&update)
	require.Error(t, err)
	assert.ErrorContains(t, err, "update notification provider")
	assert.NotErrorIs(t, err, ErrProviderChanged)

	assert.Equal(t, created.Name, reloadProvider(t, svc, created.ID).Name, "the failed write changes nothing")
}
