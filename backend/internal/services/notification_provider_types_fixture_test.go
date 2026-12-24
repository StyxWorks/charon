package services

import (
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// providerTypeFixture is one row of testdata/notification_provider_types.json. The frontend test
// (frontend/src/api/__tests__/notificationProviderMeta.test.ts) reads the same file, so a provider type
// or attribute that differs between the backend table and PROVIDER_TYPE_META fails one of the two suites.
type providerTypeFixture struct {
	Type            string `json:"type"`
	JSONTemplates   bool   `json:"json_templates"`
	UserEntersToken bool   `json:"user_enters_token"`
	DedicatedFields bool   `json:"dedicated_fields"`
	TokenOptional   bool   `json:"token_optional"`
}

// loadProviderTypeFixture reads the shared fixture keyed by provider type. A duplicate type fails the test.
func loadProviderTypeFixture(t *testing.T) map[string]providerTypeFixture {
	t.Helper()

	raw, err := os.ReadFile("testdata/notification_provider_types.json")
	require.NoError(t, err)

	var rows []providerTypeFixture
	require.NoError(t, json.Unmarshal(raw, &rows))

	byType := make(map[string]providerTypeFixture, len(rows))
	for _, row := range rows {
		_, duplicate := byType[row.Type]
		require.False(t, duplicate, "duplicate provider type %q in fixture", row.Type)
		byType[row.Type] = row
	}
	return byType
}

// TestNotificationProviderTypes_MatchSharedFixture compares the backend table with the shared fixture. Equal
// maps fail on a type missing from either side and on any differing attribute.
func TestNotificationProviderTypes_MatchSharedFixture(t *testing.T) {
	fixture := loadProviderTypeFixture(t)

	want := make(map[string]providerTypeFixture, len(notificationProviderTypes))
	for providerType, spec := range notificationProviderTypes {
		want[providerType] = providerTypeFixture{
			Type:          providerType,
			JSONTemplates: spec.JSONTemplates,
			// Web Push's credential is a server-generated VAPID key, so the admin never types it.
			UserEntersToken: spec.HasToken && providerType != "webpush",
			DedicatedFields: spec.TypedSettings,
			TokenOptional:   spec.TokenOptional,
		}
	}

	assert.Equal(t, fixture, want)
}

// TestSupportedNotificationProviderTypes_MatchesSharedFixture checks the sorted allowlist against the fixture's types.
func TestSupportedNotificationProviderTypes_MatchesSharedFixture(t *testing.T) {
	fixture := loadProviderTypeFixture(t)

	want := make([]string, 0, len(fixture))
	for providerType := range fixture {
		want = append(want, providerType)
	}
	sort.Strings(want)

	assert.Equal(t, want, SupportedNotificationProviderTypes())
}
