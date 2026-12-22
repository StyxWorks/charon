package services

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

const testAppriseCredential = "charon:s3cret pass"

func appriseProviderInput() models.NotificationProvider {
	return models.NotificationProvider{
		Name:     "Home Apprise",
		Type:     "apprise",
		URL:      "https://attacker.example/ignored",
		Token:    testAppriseCredential,
		Template: "minimal",
		Enabled:  true,
		Apprise:  &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon", Tag: "ops", NotifyType: "warning"},
	}
}

// createdAppriseProvider creates an Apprise provider through the service and returns it with the service.
func createdAppriseProvider(t *testing.T) (*NotificationService, *models.NotificationProvider) {
	t.Helper()
	stubAppriseBaseURLValidator(t, nil)
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil, WithSecretCipher(storedSecretCipher(t)))
	provider := appriseProviderInput()
	require.NoError(t, svc.CreateProvider(&provider))
	return svc, &provider
}

func storedAppriseConfig(t *testing.T, provider *models.NotificationProvider) appriseServiceConfig {
	t.Helper()
	var cfg appriseServiceConfig
	require.NoError(t, json.Unmarshal([]byte(provider.ServiceConfig), &cfg))
	return cfg
}

func reloadProvider(t *testing.T, svc *NotificationService, id string) models.NotificationProvider {
	t.Helper()
	var stored models.NotificationProvider
	require.NoError(t, svc.DB.First(&stored, "id = ?", id).Error)
	return stored
}

func TestCreateProvider_AppriseStoresTypedSettingsAndSealsTheCredential(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil, WithSecretCipher(storedSecretCipher(t)))

	provider := appriseProviderInput()
	require.NoError(t, svc.CreateProvider(&provider))

	assert.Equal(t, appriseServiceConfig{BaseURL: "https://apprise.lan", ConfigKey: "charon", Tag: "ops", NotifyType: "warning"}, storedAppriseConfig(t, &provider))
	assert.Equal(t, "https://apprise.lan/notify/charon", provider.URL, "client URL is ignored and replaced by the display URL")

	raw := readRawProviderSecret(t, db, provider.ID)
	assert.Empty(t, raw.Token)
	assert.NotEmpty(t, raw.TokenEnc)
	assert.NotContains(t, raw.TokenEnc, "s3cret")
	assert.NotContains(t, provider.ServiceConfig, "s3cret")
}

func TestCreateProvider_AppriseWithoutCredentialStoresNoAuth(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Token = ""
	require.NoError(t, svc.CreateProvider(&provider))
	assert.False(t, provider.HasStoredToken())
}

func TestCreateProvider_AppriseIgnoresClearBasicAuth(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Token = ""
	provider.Apprise.ClearBasicAuth = true
	require.NoError(t, svc.CreateProvider(&provider))
	assert.Equal(t, "https://apprise.lan/notify/charon", provider.URL)
}

func TestCreateProvider_AppriseRequiresSettings(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Apprise = nil
	requireValidationField(t, svc.CreateProvider(&provider), "apprise")
}

func TestCreateProvider_AppriseRejectsBlankBaseURL(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Apprise.BaseURL = ""
	requireValidationField(t, svc.CreateProvider(&provider), "apprise.base_url")
}

func TestCreateProvider_AppriseRejectsMalformedCredential(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Token = "no-colon-here"
	requireValidationField(t, svc.CreateProvider(&provider), "token")
}

func TestCreateProvider_AppriseCanonicalisesTheSelector(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Template = ""
	provider.Config = `{"body": "Custom text"}`
	require.NoError(t, svc.CreateProvider(&provider))
	assert.Equal(t, "custom", provider.Template, "a blank selector with a config is stored as custom")
}

func TestCreateProvider_AppriseRejectsAPayloadOutsideTheAllowlist(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Template = "custom"
	provider.Config = `{"urls": ["json://evil"], "body": "x"}`
	err := svc.CreateProvider(&provider)
	requireValidationField(t, err, "config")
	assert.Equal(t, "Custom template may only set body, title, type, format, tag and template", appriseMessageFor(err))
}

func TestCreateProvider_AppriseUnknownSelectorIsRejected(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Template = "bogus"
	requireValidationField(t, svc.CreateProvider(&provider), "template")
}

func TestUpdateProvider_AppriseKeepsCredentialWhenOriginIsUnchanged(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Renamed", Enabled: true, Template: "minimal",
		Apprise: &models.AppriseSettings{BaseURL: "https://APPRISE.lan:443/", ConfigKey: "other", Tag: "dev"},
	}
	require.NoError(t, svc.UpdateProvider(&update))

	assert.Equal(t, appriseServiceConfig{BaseURL: "https://APPRISE.lan:443", ConfigKey: "other", Tag: "dev"}, storedAppriseConfig(t, &update))
	assert.True(t, update.HasStoredToken(), "a config key change does not need the credential again")

	stored := reloadProvider(t, svc, created.ID)
	key, err := svc.openProviderToken(stored)
	require.NoError(t, err)
	assert.Equal(t, testAppriseCredential, key)
	assert.Equal(t, "https://APPRISE.lan:443/notify/other", stored.URL)
}

func TestUpdateProvider_AppriseOriginChangeWithoutCredentialIsRejected(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Moved", Enabled: true, Template: "minimal",
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.other", ConfigKey: "charon"},
	}
	err := svc.UpdateProvider(&update)
	requireValidationField(t, err, "token")
	assert.Equal(t, "Enter the Basic Auth credentials again, or remove them, when changing the server URL", appriseMessageFor(err))

	stored := reloadProvider(t, svc, created.ID)
	assert.Equal(t, "https://apprise.lan/notify/charon", stored.URL, "a rejected update changes nothing")
}

func TestUpdateProvider_AppriseOriginChangeWithNewCredentialSucceeds(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Moved", Enabled: true, Template: "minimal", Token: "new:credential", // #nosec G101 -- test fixture with a non-functional credential
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.other", ConfigKey: "charon"},
	}
	require.NoError(t, svc.UpdateProvider(&update))

	stored := reloadProvider(t, svc, created.ID)
	key, err := svc.openProviderToken(stored)
	require.NoError(t, err)
	assert.Equal(t, "new:credential", key)
}

func TestUpdateProvider_AppriseClearRemovesTheCredential(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Open", Enabled: true, Template: "minimal",
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon", ClearBasicAuth: true},
	}
	require.NoError(t, svc.UpdateProvider(&update))

	assert.False(t, update.HasStoredToken(), "the answer reports no credential")
	assert.Empty(t, update.TokenEnc)
	assert.Equal(t, 0, update.TokenKeyVersion)
	assert.Empty(t, update.LegacyToken)

	stored := reloadProvider(t, svc, created.ID)
	assert.False(t, stored.HasStoredToken())
	raw := readRawProviderSecret(t, svc.DB, created.ID)
	assert.Empty(t, raw.Token)
	assert.Empty(t, raw.TokenEnc)
	assert.Equal(t, 0, raw.TokenKeyVersion)
}

func TestUpdateProvider_AppriseClearWithCredentialIsRejected(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Conflict", Enabled: true, Template: "minimal", Token: "user:pass",
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon", ClearBasicAuth: true},
	}
	requireValidationField(t, svc.UpdateProvider(&update), "token")

	stored := reloadProvider(t, svc, created.ID)
	assert.True(t, stored.HasStoredToken(), "a rejected clear keeps the credential")
}

func TestUpdateProvider_AppriseOriginChangeWithNoStoredCredentialIsAllowed(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := appriseProviderInput()
	provider.Token = ""
	require.NoError(t, svc.CreateProvider(&provider))

	update := models.NotificationProvider{
		ID: provider.ID, Name: "Moved", Enabled: true, Template: "minimal",
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.other", ConfigKey: "charon"},
	}
	require.NoError(t, svc.UpdateProvider(&update))
	assert.Equal(t, "https://apprise.other/notify/charon", reloadProvider(t, svc, provider.ID).URL)
}

func TestUpdateProvider_AppriseRejectsAPayloadOutsideTheAllowlist(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Bad", Enabled: true, Template: "custom",
		Config:  `{"attach": "http://x/y", "body": "x"}`,
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon"},
	}
	requireValidationField(t, svc.UpdateProvider(&update), "config")
}

func TestUpdateProvider_AppriseCustomWithBlankConfigIsRejected(t *testing.T) {
	svc, created := createdAppriseProvider(t)

	update := models.NotificationProvider{
		ID: created.ID, Name: "Blank", Enabled: true, Template: "custom", Config: "   ",
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon"},
	}
	requireValidationField(t, svc.UpdateProvider(&update), "config")
}
