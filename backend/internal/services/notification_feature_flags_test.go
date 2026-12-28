package services

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
)

func TestNotificationFeatureFlagDefaults_MatchProviderCatalogue(t *testing.T) {
	want := make(map[string]bool)
	for _, providerType := range SupportedNotificationProviderTypes() {
		spec, ok := lookupProviderType(providerType)
		require.True(t, ok)
		want[spec.FlagKey] = spec.DefaultEnabled
	}

	got := NotificationFeatureFlagDefaults()

	assert.Equal(t, want, got, "every provider type is listed with the default sending uses")
}

func TestNotificationFeatureFlagDefaults_OmitsKeysNothingReads(t *testing.T) {
	defaults := NotificationFeatureFlagDefaults()

	assert.NotContains(t, defaults, "feature.notifications.service.discord.enabled", "the old, ignored Discord key must not come back")
	assert.NotContains(t, defaults, "feature.notifications.engine.notify_v1.enabled", "notify_v1 is not a switch")
	require.Contains(t, defaults, FlagGotifyServiceEnabled)
	assert.True(t, defaults[FlagGotifyServiceEnabled], "gotify sends unless switched off")
}

// TestNotificationFeatureFlagDefaults_PinsKeysAndDefaults spells out the key of every type that is on by default. A
// stored switch is found by its key, so a changed key would silently drop an admin's choice. Every other type is off and
// has the derived key, so a new provider in the module needs no change here.
func TestNotificationFeatureFlagDefaults_PinsKeysAndDefaults(t *testing.T) {
	got := NotificationFeatureFlagDefaults()
	for _, providerType := range SupportedNotificationProviderTypes() {
		spec := mustSpec(t, providerType)
		if spec.DefaultEnabled {
			continue
		}
		key := "feature.notifications.provider_type." + providerType + ".enabled"
		assert.Equal(t, key, spec.FlagKey)
		assert.Contains(t, got, key)
	}
	maps.DeleteFunc(got, func(_ string, on bool) bool { return !on })

	assert.Equal(t, map[string]bool{
		"feature.notifications.service.email.enabled":         true,
		"feature.notifications.service.gotify.enabled":        true,
		"feature.notifications.service.webhook.enabled":       true,
		"feature.notifications.service.telegram.enabled":      true,
		"feature.notifications.service.slack.enabled":         true,
		"feature.notifications.service.pushover.enabled":      true,
		"feature.notifications.service.ntfy.enabled":          true,
		"feature.notifications.service.webpush.enabled":       true,
		"feature.notifications.service.pinglet.enabled":       true,
		"feature.notifications.service.apprise.enabled":       true,
		"feature.notifications.provider_type.discord.enabled": true,
	}, got)
}

func newProviderTypeSwitchService(t *testing.T) *NotificationService {
	t.Helper()
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	return NewNotificationService(db, nil)
}

func TestSetProviderTypeEnabled_StoresAndReportsChange(t *testing.T) {
	for _, providerType := range SupportedNotificationProviderTypes() {
		t.Run(providerType, func(t *testing.T) {
			svc := newProviderTypeSwitchService(t)
			spec, ok := lookupProviderType(providerType)
			require.True(t, ok)

			// The first write creates the row and the second updates it.
			for _, enabled := range []bool{!spec.DefaultEnabled, spec.DefaultEnabled} {
				canonical, changed, err := svc.SetProviderTypeEnabled(" "+strings.ToUpper(providerType)+" ", enabled)
				require.NoError(t, err)
				assert.Equal(t, providerType, canonical)
				assert.True(t, changed)
				assert.Equal(t, enabled, svc.isDispatchEnabled(providerType))

				_, changed, err = svc.SetProviderTypeEnabled(providerType, enabled)
				require.NoError(t, err)
				assert.False(t, changed, "the same value again is not a change")
			}

			var rows []models.Setting
			require.NoError(t, svc.DB.Find(&rows).Error)
			require.Len(t, rows, 1)
			assert.Equal(t, spec.FlagKey, rows[0].Key)
			assert.Equal(t, "bool", rows[0].Type)
			assert.Equal(t, "feature", rows[0].Category)
		})
	}
}

func TestSetProviderTypeEnabled_LeavesTheOldDiscordRowAlone(t *testing.T) {
	const oldKey = "feature.notifications.service.discord.enabled"
	svc := newProviderTypeSwitchService(t)
	require.NoError(t, svc.DB.Create(&models.Setting{Key: oldKey, Value: "false"}).Error)

	_, changed, err := svc.SetProviderTypeEnabled("discord", true)
	require.NoError(t, err)
	assert.False(t, changed, "Discord is already on, whatever the old row says")
	_, _, err = svc.SetProviderTypeEnabled("discord", false)
	require.NoError(t, err)
	_, _, err = svc.SetProviderTypeEnabled("discord", true)
	require.NoError(t, err)

	var old models.Setting
	require.NoError(t, svc.DB.Where("key = ?", oldKey).First(&old).Error)
	assert.Equal(t, "false", old.Value)
	assert.True(t, svc.isDispatchEnabled("discord"))
}

func TestSetProviderTypeEnabled_Errors(t *testing.T) {
	svc := newProviderTypeSwitchService(t)
	for _, providerType := range []string{"", "generic", "nope"} {
		_, changed, err := svc.SetProviderTypeEnabled(providerType, true)
		require.ErrorIs(t, err, ErrUnsupportedProviderType)
		assert.False(t, changed)
	}

	require.NoError(t, svc.DB.Exec(`CREATE TRIGGER refuse_settings BEFORE INSERT ON settings BEGIN SELECT RAISE(ABORT, 'refused'); END`).Error)
	_, changed, err := svc.SetProviderTypeEnabled("matrix", true)
	require.ErrorContains(t, err, "save provider type switch")
	assert.False(t, changed)

	require.NoError(t, svc.DB.Migrator().DropTable(&models.Setting{}))
	_, _, err = svc.SetProviderTypeEnabled("matrix", true)
	require.ErrorContains(t, err, "read provider type switch")
}
