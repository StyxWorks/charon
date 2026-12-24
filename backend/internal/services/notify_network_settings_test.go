package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestNotificationNetworkSettings_MissingRowIsOff(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	s := NewNotificationService(db, nil)

	got, err := s.NotificationNetworkSettings()

	require.NoError(t, err)
	assert.False(t, got.AllowPrivateDestinations)
}

func TestNotificationNetworkSettings_ReadErrorIsReturned(t *testing.T) {
	db := setupNotificationTestDB(t) // no settings table, so the read fails
	s := NewNotificationService(db, nil)

	_, err := s.NotificationNetworkSettings()

	require.Error(t, err)
	assert.ErrorContains(t, err, "read notification network settings")
}

func TestNotificationNetworkSettings_ReadsStoredValue(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, s, "true")

	got, err := s.NotificationNetworkSettings()

	require.NoError(t, err)
	assert.True(t, got.AllowPrivateDestinations)
}

func TestUpdateNotificationNetworkSettings_WritesAndReportsChange(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	s := NewNotificationService(db, nil)

	changed, err := s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})
	require.NoError(t, err)
	assert.True(t, changed)

	var row models.Setting
	require.NoError(t, db.Where("key = ?", NotificationAllowPrivateDestinationsKey).First(&row).Error)
	assert.Equal(t, "true", row.Value)
	assert.Equal(t, "bool", row.Type)
	assert.Equal(t, "notifications", row.Category)
	assert.False(t, row.UpdatedAt.IsZero())
	assert.True(t, s.privateDestinationsAllowed(), "dispatch reads the same row the endpoint writes")

	changed, err = s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: false})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, s.privateDestinationsAllowed())
}

func TestUpdateNotificationNetworkSettings_SameValueReportsNoChange(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	s := NewNotificationService(db, nil)

	changed, err := s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: false})
	require.NoError(t, err)
	assert.False(t, changed, "a missing row already means off")

	storePrivateDestinationsSetting(t, s, "true")
	changed, err = s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestUpdateNotificationNetworkSettings_ReadErrorIsReturned(t *testing.T) {
	db := setupNotificationTestDB(t) // no settings table
	s := NewNotificationService(db, nil)

	changed, err := s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})

	require.Error(t, err)
	assert.False(t, changed)
}

func TestUpdateNotificationNetworkSettings_WriteErrorIsReturned(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	s := NewNotificationService(db, nil)
	// A check constraint that rejects the write passes the read (no row) and fails the upsert.
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_network_setting BEFORE INSERT ON settings
		WHEN NEW.key = 'notifications.allow_private_destinations'
		BEGIN SELECT RAISE(ABORT, 'write refused'); END;`).Error)

	changed, err := s.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})

	require.Error(t, err)
	assert.ErrorContains(t, err, "save notification network settings")
	assert.False(t, changed)
}

func TestParseFeatureFlag(t *testing.T) {
	for _, on := range []string{"true", " TRUE ", "1", "yes", "Yes"} {
		assert.True(t, parseFeatureFlag(on), on)
	}
	for _, off := range []string{"", "false", "0", "no", "on-ish"} {
		assert.False(t, parseFeatureFlag(off), off)
	}
}
