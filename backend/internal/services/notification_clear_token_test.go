package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// createdTokenProvider creates a provider of a token-optional type with a stored credential.
func createdTokenProvider(t *testing.T, providerType string) (*NotificationService, *models.NotificationProvider) {
	t.Helper()
	stubProviderDestinationCheck(t, nil)
	stubAppriseBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))

	// An ntfy URL must end in its topic, so the fixture gets one (E8.3).
	url := "https://" + providerType + ".lan"
	if providerType == "ntfy" {
		url += "/topic"
	}
	provider := models.NotificationProvider{Name: providerType, Type: providerType, URL: url, Token: "stored:credential"} //nolint:gosec // G101: test fixture value, not a credential
	if providerType == "apprise" {
		provider = appriseProviderInput()
	}
	require.NoError(t, svc.CreateProvider(&provider), providerType)
	require.True(t, provider.HasStoredToken(), providerType)
	return svc, &provider
}

func TestUpdateProvider_ClearTokenRemovesTheStoredCredential(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy", "apprise"} {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			update := models.NotificationProvider{ID: created.ID, Name: "cleared", URL: created.URL, Enabled: true, Template: "minimal", ClearToken: true}
			if providerType == "apprise" {
				update.Apprise = &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon"}
			}
			require.NoError(t, svc.UpdateProvider(&update))

			assert.False(t, update.HasStoredToken(), "the answer reports no credential")
			stored := reloadProvider(t, svc, created.ID)
			assert.False(t, stored.HasStoredToken())
			raw := readRawProviderSecret(t, svc.DB, created.ID)
			assert.Empty(t, raw.Token, "the plaintext form is cleared too")
			assert.Empty(t, raw.TokenEnc, "the encrypted form is cleared too")
			assert.Equal(t, 0, raw.TokenKeyVersion)
		})
	}
}

func TestUpdateProvider_ClearTokenWithNewTokenIsRejectedAndKeepsTheStoredOne(t *testing.T) {
	svc, created := createdTokenProvider(t, "gotify")

	update := models.NotificationProvider{ID: created.ID, Name: "conflict", URL: created.URL, Enabled: true, Template: "minimal", Token: "new:credential", ClearToken: true} //nolint:gosec // G101: test fixture value, not a credential
	requireValidationField(t, svc.UpdateProvider(&update), "token")

	stored := reloadProvider(t, svc, created.ID)
	token, err := svc.openProviderToken(stored)
	require.NoError(t, err)
	assert.Equal(t, "stored:credential", token, "a rejected clear keeps the stored credential")
}

func TestUpdateProvider_ClearTokenOnRequiredTokenTypeIsRejected(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))
	provider := models.NotificationProvider{Name: "tg", Type: "telegram", Token: "123456:stored-bot-token"}
	require.NoError(t, svc.CreateProvider(&provider))

	update := models.NotificationProvider{ID: provider.ID, Name: "tg", Type: "telegram", ClearToken: true}
	requireValidationField(t, svc.UpdateProvider(&update), "token")

	stored := reloadProvider(t, svc, provider.ID)
	token, err := svc.openProviderToken(stored)
	require.NoError(t, err)
	assert.Equal(t, "123456:stored-bot-token", token, "a required credential is never removed")
}

func TestCreateProvider_ClearTokenIsIgnored(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))

	provider := models.NotificationProvider{Name: "gotify", Type: "gotify", URL: "https://gotify.lan", ClearToken: true}
	require.NoError(t, svc.CreateProvider(&provider))
	assert.False(t, provider.HasStoredToken())
}

func TestUpdateProvider_BlankTokenWithoutClearKeepsTheStoredToken(t *testing.T) {
	svc, created := createdTokenProvider(t, "ntfy")

	update := models.NotificationProvider{ID: created.ID, Name: "renamed", URL: created.URL, Enabled: true, Template: "minimal"}
	require.NoError(t, svc.UpdateProvider(&update))

	stored := reloadProvider(t, svc, created.ID)
	token, err := svc.openProviderToken(stored)
	require.NoError(t, err)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, "stored:credential", token)
}

func TestUpdateProvider_AppriseClearSkipsTheOriginCheck(t *testing.T) {
	svc, created := createdTokenProvider(t, "apprise")

	update := models.NotificationProvider{
		ID: created.ID, Name: "moved", Enabled: true, Template: "minimal", ClearToken: true,
		Apprise: &models.AppriseSettings{BaseURL: "https://apprise.other", ConfigKey: "charon"},
	}
	require.NoError(t, svc.UpdateProvider(&update), "clearing the credentials is allowed when the server URL changes")

	stored := reloadProvider(t, svc, created.ID)
	assert.False(t, stored.HasStoredToken())
	assert.Equal(t, "https://apprise.other/notify/charon", stored.URL)
}
