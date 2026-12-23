package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
)

// switchOffProviderType stores a false switch for providerType's flag, as PUT /feature-flags does.
func switchOffProviderType(t *testing.T, svc *NotificationService, flagKey string) {
	t.Helper()
	require.NoError(t, svc.DB.Create(&models.Setting{Key: flagKey, Value: "false"}).Error)
}

func TestCheckProviderTypeSwitch_OnAndUnknownAndDiscordPass(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)

	// Enabled by default, a type without a switch, and an unknown type are not refused by the switch.
	assert.NoError(t, svc.CheckProviderTypeSwitch("email"))
	assert.NoError(t, svc.CheckProviderTypeSwitch("discord"))
	assert.NoError(t, svc.CheckProviderTypeSwitch("generic"))
}

func TestCheckProviderTypeSwitch_OffRefusesWithFixedMessage(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)
	switchOffProviderType(t, svc, FlagAppriseServiceEnabled)

	err := svc.CheckProviderTypeSwitch(" Apprise ")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProviderTypeDisabled)
	assert.Equal(t,
		`Test not sent: notifications to apprise are switched off. Switch them on with the feature flag API: PUT /api/v1/feature-flags with {"feature.notifications.service.apprise.enabled": true}.`,
		err.Error())
}

func TestTestProvider_SwitchedOffTypeSendsNothing(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)
	switchOffProviderType(t, svc, FlagWebhookServiceEnabled)

	// The URL is a literal loopback address, so no DNS lookup can happen whichever way the test goes.
	provider := models.NotificationProvider{
		Name: "Off webhook",
		Type: "webhook",
		URL:  "http://127.0.0.1:9/hook",
	}
	err := svc.TestProvider(provider)
	assert.ErrorIs(t, err, ErrProviderTypeDisabled)
}

func TestTestProvider_SwitchedOffWebPushRefusedBeforeChecks(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)
	switchOffProviderType(t, svc, FlagWebPushServiceEnabled)

	// No URL and no token: the switch is checked before the destination and credential checks.
	err := svc.TestProvider(models.NotificationProvider{Name: "Off push", Type: "webpush"})
	assert.ErrorIs(t, err, ErrProviderTypeDisabled)
}

func TestTestEmailProvider_SwitchedOffRefusedBeforeMailCheck(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)
	switchOffProviderType(t, svc, FlagEmailServiceEnabled)

	// mailService is nil: without the switch check first, the call would fail as "not configured".
	err := svc.TestEmailProvider(models.NotificationProvider{Name: "Off email", Type: "email", URL: "user@example.com"})
	assert.ErrorIs(t, err, ErrProviderTypeDisabled)
}
