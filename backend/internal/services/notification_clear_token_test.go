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

	provider := models.NotificationProvider{Name: providerType, Type: providerType, URL: createdServerURL(providerType), Token: "stored:credential"} //nolint:gosec // G101: test fixture value, not a credential
	if providerType == "apprise" {
		provider = appriseProviderInput()
	}
	require.NoError(t, svc.CreateProvider(&provider), providerType)
	require.True(t, provider.HasStoredToken(), providerType)
	return svc, &provider
}

// createdServerURL is the server address createdTokenProvider saves. A stored provider does not carry it in its
// URL. An ntfy URL must end in its topic.
func createdServerURL(providerType string) string {
	if providerType == "ntfy" {
		return "https://ntfy.lan/topic"
	}
	return "https://" + providerType + ".lan"
}

func TestUpdateProvider_ClearTokenRemovesTheStoredCredential(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy", "apprise"} {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			update := models.NotificationProvider{ID: created.ID, Name: "cleared", URL: createdServerURL(providerType), Enabled: true, Template: "minimal", ClearToken: true}
			if providerType == "apprise" {
				update.Apprise = &models.AppriseSettings{BaseURL: "https://apprise.lan", ConfigKey: "charon"}
			}
			require.NoError(t, svc.UpdateProvider(&update))

			if providerType == "ntfy" {
				// The address of ntfy is a secret too, so a credential remains and holds only that.
				assert.Empty(t, openedSetting(t, svc, created.ID, "token"))
				assert.Equal(t, createdServerURL(providerType), openedSetting(t, svc, created.ID, "url"))
				PresentProvider(&update)
				assert.Equal(t, []string{"url"}, update.StoredSecrets, "the answer reports no token")
				return
			}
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

	update := models.NotificationProvider{ID: created.ID, Name: "conflict", URL: createdServerURL("gotify"), Enabled: true, Template: "minimal", Token: "new:credential", ClearToken: true} //nolint:gosec // G101: test fixture value, not a credential
	requireValidationField(t, svc.UpdateProvider(&update), "token")

	assert.Equal(t, "stored:credential", openedSetting(t, svc, created.ID, "token"), "a rejected clear keeps the stored credential")
}

func TestUpdateProvider_ClearTokenOnRequiredTokenTypeIsRejected(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))
	provider := models.NotificationProvider{Name: "tg", Type: "telegram", URL: "987654321", Token: "123456:stored-bot-token"}
	require.NoError(t, svc.CreateProvider(&provider))

	update := models.NotificationProvider{ID: provider.ID, Name: "tg", Type: "telegram", ClearToken: true}
	requireValidationField(t, svc.UpdateProvider(&update), "token")

	assert.Equal(t, "123456:stored-bot-token", openedSetting(t, svc, provider.ID, "bot_token"), "a required credential is never removed")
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

	update := models.NotificationProvider{ID: created.ID, Name: "renamed", URL: createdServerURL("ntfy"), Enabled: true, Template: "minimal"}
	require.NoError(t, svc.UpdateProvider(&update))

	stored := reloadProvider(t, svc, created.ID)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, "stored:credential", openedSetting(t, svc, created.ID, "token"))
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
