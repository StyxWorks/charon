package services

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

func storePrivateDestinationsSetting(t *testing.T, s *NotificationService, value string) {
	t.Helper()
	require.NoError(t, s.DB.AutoMigrate(&models.Setting{}))
	require.NoError(t, s.DB.Create(&models.Setting{Key: NotificationAllowPrivateDestinationsKey, Value: value, Type: "bool", Category: "notifications"}).Error)
}

func TestPrivateDestinationsAllowed_MissingRowAndBadValuesAreOff(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	assert.False(t, s.privateDestinationsAllowed(), "no settings table row means off")

	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	assert.False(t, s.privateDestinationsAllowed(), "no row means off")

	storePrivateDestinationsSetting(t, s, "false")
	assert.False(t, s.privateDestinationsAllowed())
}

func TestPrivateDestinationsAllowed_TrueRowTurnsItOn(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, s, "true")
	assert.True(t, s.privateDestinationsAllowed())
}

func TestPrivateDestinationsAllowed_NoDatabaseIsOff(t *testing.T) {
	s := NewNotificationService(nil, nil)
	assert.False(t, s.privateDestinationsAllowed())
}

func TestPrivateDestinationsAllowed_ReadErrorFailsClosed(t *testing.T) {
	// The settings table is not migrated, so the read fails. A read error must mean off.
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	assert.False(t, s.privateDestinationsAllowed())
}

func TestAddressPolicyFor_SettingCountsOnlyForSelfHostedTypes(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, s, "true")

	for _, providerType := range []string{"gotify", "ntfy", "webhook", "pinglet", "apprise"} {
		assert.True(t, s.addressPolicyFor(providerType).privateNetworks, "%s follows the setting", providerType)
	}
	for _, providerType := range []string{"discord", "slack", "telegram", "pushover", "webpush", "email", "generic", "unknown"} {
		assert.False(t, s.addressPolicyFor(providerType).privateNetworks, "%s keeps the public-service policy", providerType)
	}
}

func TestAddressPolicyFor_EnvPathIsCarriedThrough(t *testing.T) {
	s := NewNotificationService(nil, nil)
	s.envAllowHTTP = true
	assert.True(t, s.addressPolicyFor("discord").envAllowHTTP)
	assert.True(t, s.addressPolicyFor("gotify").envAllowHTTP)
}

func TestDiagnosePrivateDestination(t *testing.T) {
	strict := notifyAddressPolicy{}
	env := notifyAddressPolicy{envAllowHTTP: true}
	privateOn := notifyAddressPolicy{privateNetworks: true}
	tests := []struct {
		name    string
		url     string
		policy  notifyAddressPolicy
		private bool // true means ErrPrivateDestinationDisabled
	}{
		{"private https, setting off", "https://192.168.1.5/hook", strict, true},
		{"private http, setting off", "http://192.168.1.5:8080/hook", strict, true},
		{"unique local, setting off", "http://[fd00::1]:8080/", strict, true},
		{"cgnat http, setting off", "http://100.64.0.1:8080/", strict, true},
		{"private http, env path, setting off", "http://192.168.1.5/hook", env, true},
		{"public http stays an ordinary refusal", "http://1.1.1.1/hook", strict, false},
		{"public https passes", "https://1.1.1.1/hook", strict, false},
		{"link-local stays an ordinary refusal", "https://169.254.1.2/hook", strict, false},
		{"metadata stays an ordinary refusal", "https://169.254.169.254/latest", strict, false},
		{"privileged port stays an ordinary refusal", "https://192.168.1.5:81/hook", strict, false},
		{"loopback stays an ordinary refusal", "https://127.0.0.1/hook", strict, false},
		{"setting already on is never diagnosed", "https://192.168.1.5/hook", privateOn, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := diagnosePrivateDestination(tt.url, tt.policy)
			if tt.private {
				assert.True(t, errors.Is(err, ErrPrivateDestinationDisabled), "got %v", err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestProviderDestinationURL(t *testing.T) {
	url, ok := providerDestinationURL(models.NotificationProvider{Type: "gotify", URL: "http://192.168.1.20:8080"})
	assert.True(t, ok)
	assert.Equal(t, "http://192.168.1.20:8080", url)

	url, ok = providerDestinationURL(models.NotificationProvider{Type: "webhook", URL: "http://gotify:80/hook"})
	assert.True(t, ok)
	assert.Equal(t, "http://gotify:80/hook", url)

	_, ok = providerDestinationURL(models.NotificationProvider{Type: "discord", URL: "https://discord.com/api/webhooks/x"})
	assert.False(t, ok, "public-service types have no self-hosted destination")

	_, ok = providerDestinationURL(models.NotificationProvider{Type: "webpush", URL: "https://push.example/x"})
	assert.False(t, ok)

	url, ok = providerDestinationURL(models.NotificationProvider{Type: "pinglet", ServiceConfig: `{"namespace":"a","topic":"b"}`})
	assert.True(t, ok)
	assert.Equal(t, pingletDefaultBaseURL, url, "a blank Pinglet base URL means the default server")

	url, ok = providerDestinationURL(models.NotificationProvider{Type: "pinglet", ServiceConfig: `{"namespace":"a","topic":"b","base_url":"http://192.168.1.9"}`})
	assert.True(t, ok)
	assert.Equal(t, "http://192.168.1.9", url)

	_, ok = providerDestinationURL(models.NotificationProvider{Type: "pinglet", ServiceConfig: "{not json"})
	assert.False(t, ok, "an unreadable Pinglet config has nothing to diagnose")
}

// countingRoundTripper records every request it receives. Used to prove a refused test send sends nothing.
type countingRoundTripper struct{ requests int }

func (c *countingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	c.requests++
	return nil, fmt.Errorf("no network in unit tests")
}

func TestTestProviderViaNotify_PrivateDestinationOffSendsNothing(t *testing.T) {
	db := setupNotificationTestDB(t)
	counter := &countingRoundTripper{}
	wrapper := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: counter} }),
		transport.WithURLValidator(notifyURLValidatorFor(notifyAddressPolicy{})),
	)
	s := NewNotificationService(db, nil, WithNotifyTransportWrapper(wrapper))

	err := s.testProviderViaNotify(models.NotificationProvider{Type: "webhook", URL: "http://192.168.1.5:8080/hook"})
	assert.True(t, errors.Is(err, ErrPrivateDestinationDisabled), "got %v", err)
	assert.Zero(t, counter.requests, "a refused test send must not reach the transport")
}

// An Apprise row is self-hosted, so the opt-in gates its test send. The stored base URL is what is diagnosed.
func TestTestProviderViaNotify_AppriseOffSendsNothing(t *testing.T) {
	db := setupNotificationTestDB(t)
	counter := &countingRoundTripper{}
	wrapper := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: counter} }),
		transport.WithURLValidator(notifyURLValidatorFor(notifyAddressPolicy{})),
	)
	s := NewNotificationService(db, nil, WithNotifyTransportWrapper(wrapper))

	provider := models.NotificationProvider{
		Name:          "Home Apprise",
		Type:          "apprise",
		Template:      "minimal",
		Enabled:       true,
		ServiceConfig: `{"base_url":"https://192.168.1.5","config_key":"charon"}`,
	}
	err := s.testProviderViaNotify(provider)
	assert.True(t, errors.Is(err, ErrPrivateDestinationDisabled), "got %v", err)
	assert.Zero(t, counter.requests, "a refused Apprise test send must not reach the transport")
}

func TestTestProviderViaNotify_OrdinaryRefusalKeepsItsOwnError(t *testing.T) {
	db := setupNotificationTestDB(t)
	counter := &countingRoundTripper{}
	wrapper := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: counter} }),
		transport.WithURLValidator(notifyURLValidatorFor(notifyAddressPolicy{})),
	)
	s := NewNotificationService(db, nil, WithNotifyTransportWrapper(wrapper))

	err := s.testProviderViaNotify(models.NotificationProvider{Type: "webhook", URL: "https://169.254.1.2/hook"})
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrPrivateDestinationDisabled))
	assert.Zero(t, counter.requests)
}

func TestTestProviderViaNotify_SettingOnSkipsDiagnosis(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, s, "true")

	err := s.diagnosePrivateTestDestination(models.NotificationProvider{Type: "webhook", URL: "http://192.168.1.5/hook"})
	assert.NoError(t, err)
}

func TestDiagnosePrivateTestDestination_PublicServiceIsNotDiagnosed(t *testing.T) {
	s := NewNotificationService(nil, nil)
	err := s.diagnosePrivateTestDestination(models.NotificationProvider{Type: "discord", URL: "http://192.168.1.5/hook"})
	assert.NoError(t, err)
}

// countSettingsQueries counts every GORM query issued through db until the test ends.
func countSettingsQueries(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	queries := new(int)
	const name = "test:count_settings_queries"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, func(*gorm.DB) { *queries++ }))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
	return queries
}

// Public-service types resolve their policy without any settings read. The control case proves the counter sees
// the query that self-hosted types make, so a zero count for public types is meaningful.
func TestAddressPolicyFor_PublicTypesMakeNoSettingsQuery(t *testing.T) {
	db := setupNotificationTestDB(t)
	s := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, s, "true")
	queries := countSettingsQueries(t, db)

	for _, providerType := range []string{"discord", "slack", "telegram", "pushover", "webpush"} {
		*queries = 0
		assert.False(t, s.addressPolicyFor(providerType).privateNetworks, "%s keeps the public-service policy", providerType)
		assert.Zero(t, *queries, "%s must not read the settings or feature flags", providerType)
	}

	*queries = 0
	assert.True(t, s.addressPolicyFor("gotify").privateNetworks, "control: a self-hosted type follows the setting")
	assert.NotZero(t, *queries, "control: the counter observes the settings read for a self-hosted type")
}
