package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationFeatureFlagDefaults_MatchProviderTable(t *testing.T) {
	want := make(map[string]bool)
	for _, spec := range notificationProviderTypes {
		if spec.FlagKey == "" {
			continue
		}
		want[spec.FlagKey] = spec.FlagDefault
	}

	got := NotificationFeatureFlagDefaults()

	assert.Equal(t, want, got, "every provider type with a switch is listed with the default sending uses")
}

func TestNotificationFeatureFlagDefaults_OmitsKeysNothingReads(t *testing.T) {
	defaults := NotificationFeatureFlagDefaults()

	assert.NotContains(t, defaults, "feature.notifications.service.discord.enabled", "discord has no switch")
	assert.NotContains(t, defaults, "feature.notifications.engine.notify_v1.enabled", "notify_v1 is not a switch")
	require.Contains(t, defaults, FlagGotifyServiceEnabled)
	assert.True(t, defaults[FlagGotifyServiceEnabled], "gotify sends unless switched off")
}
