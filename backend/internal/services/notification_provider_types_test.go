package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
	notify "github.com/styxworks/hermes"
)

// TestNotificationProviderTypes_PinsCurrentPolicy pins Charon's own policy for the types that were offered before
// the catalogue: a module update must not change it.
func TestNotificationProviderTypes_PinsCurrentPolicy(t *testing.T) {
	tests := []struct {
		providerType string
		dedicated    bool
		jsonTemplate bool
		selfHosted   bool
		legacyShape  bool
		flagKey      string
	}{
		{"discord", false, true, false, true, "feature.notifications.provider_type.discord.enabled"},
		{"email", true, false, false, false, FlagEmailServiceEnabled},
		{"gotify", false, true, true, true, FlagGotifyServiceEnabled},
		{"webhook", false, true, true, true, FlagWebhookServiceEnabled},
		{"telegram", false, true, false, true, FlagTelegramServiceEnabled},
		{"slack", false, true, false, true, FlagSlackServiceEnabled},
		{"pushover", false, true, false, true, FlagPushoverServiceEnabled},
		{"ntfy", false, true, true, true, FlagNtfyServiceEnabled},
		{"webpush", true, true, false, true, FlagWebPushServiceEnabled},
		{"pinglet", true, true, true, false, FlagPingletServiceEnabled},
		{"apprise", true, true, true, false, FlagAppriseServiceEnabled},
	}

	for _, tt := range tests {
		t.Run(tt.providerType, func(t *testing.T) {
			spec, ok := lookupProviderType(tt.providerType)
			require.True(t, ok)
			assert.Equal(t, tt.jsonTemplate, spec.JSONTemplates)
			assert.Equal(t, tt.dedicated, spec.Dedicated)
			assert.Equal(t, tt.selfHosted, spec.SelfHosted)
			assert.Equal(t, tt.legacyShape, spec.LegacyDetailed)
			assert.Equal(t, tt.flagKey, spec.FlagKey)
			assert.True(t, spec.DefaultEnabled)
		})
	}
}

// TestNotificationProviderTypes_NewTypesStartSwitchedOff covers types the module adds: an update must not offer them by itself.
func TestNotificationProviderTypes_NewTypesStartSwitchedOff(t *testing.T) {
	for _, providerType := range []string{"matrix", "mqtt", "notifiarr"} {
		spec, ok := lookupProviderType(providerType)
		require.True(t, ok, providerType)
		assert.False(t, spec.DefaultEnabled, providerType)
	}
}

func TestLookupProviderType_NormalisesCaseAndWhitespace(t *testing.T) {
	for _, raw := range []string{"Gotify", " ntfy ", "WEBHOOK", "\tslack\n"} {
		_, ok := lookupProviderType(raw)
		assert.True(t, ok, "lookupProviderType(%q)", raw)
	}
	_, ok := lookupProviderType("generic")
	assert.False(t, ok, "generic is a legacy alias, not an allowlisted type")
	_, ok = lookupProviderType("")
	assert.False(t, ok)
}

func TestSupportsJSONTemplates_GenericLegacyAlias(t *testing.T) {
	assert.True(t, supportsJSONTemplates("generic"))
	assert.True(t, supportsJSONTemplates(" Discord "))
	assert.False(t, supportsJSONTemplates("email"))
	assert.False(t, supportsJSONTemplates("unknown"))
}

func TestIsSupportedNotificationProviderType_Lookup(t *testing.T) {
	for _, providerType := range SupportedNotificationProviderTypes() {
		assert.True(t, isSupportedNotificationProviderType(providerType), providerType)
		assert.True(t, IsSupportedNotificationProviderType(providerType), providerType)
	}
	assert.True(t, isSupportedNotificationProviderType("Email"))
	assert.False(t, isSupportedNotificationProviderType("generic"))
	assert.False(t, IsSupportedNotificationProviderType("legacy_sms"))
}

func TestIsDispatchEnabled_FromTable(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)

	// A stored "off" under Discord's old, ignored key does not switch it off.
	require.NoError(t, db.Create(&models.Setting{Key: "feature.notifications.service.discord.enabled", Value: "false"}).Error)
	assert.True(t, svc.isDispatchEnabled("discord"))
	// Email is on by default; the other flagged types are on by default.
	assert.True(t, svc.isDispatchEnabled("email"))
	assert.True(t, svc.isDispatchEnabled("gotify"))
	assert.True(t, svc.isDispatchEnabled(" WebPush "))
	// Unknown types are never dispatchable.
	assert.False(t, svc.isDispatchEnabled("generic"))
	assert.False(t, svc.isDispatchEnabled("unknown"))

	require.NoError(t, db.Create(&models.Setting{Key: FlagNtfyServiceEnabled, Value: "false"}).Error)
	assert.False(t, svc.isDispatchEnabled("ntfy"))
}

// TestSupportedNotificationProviderTypes_AreRegistered is the derived drift guard: every type the
// catalogue offers must have its package blank-imported and registered with the Hermes registry.
func TestSupportedNotificationProviderTypes_AreRegistered(t *testing.T) {
	registered := make(map[string]struct{}, len(notify.RegisteredTypes()))
	for _, name := range notify.RegisteredTypes() {
		registered[name] = struct{}{}
	}

	for _, providerType := range SupportedNotificationProviderTypes() {
		_, ok := registered[providerType]
		assert.True(t, ok, "provider type %q is in the catalogue but not registered in the notify registry", providerType)
	}
}

// TestProviderTypeSettingsFlags pins the typed-settings and native-detailed-template flags. Only Pinglet and
// Apprise set them; unknown types fail safe.
func TestProviderTypeSettingsFlags(t *testing.T) {
	tests := []struct {
		providerType   string
		typedSettings  bool
		nativeDetailed bool
	}{
		{"pinglet", true, true},
		{"apprise", true, true},
		{"webhook", false, false},
		{"unknown-type", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.providerType, func(t *testing.T) {
			spec, _ := lookupProviderType(tt.providerType)
			assert.Equal(t, tt.typedSettings, spec.TypedSettings)
			assert.Equal(t, tt.nativeDetailed, providerUsesNativeDetailedTemplate(tt.providerType))
		})
	}
}
