package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
