package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestUpdateProvider_OriginChangeWithBlankOrUnparsableStoredURLRequiresToken(t *testing.T) {
	for name, storedConfig := range map[string]string{
		"blank":      `{"values":{},"secret_keys":["token"]}`,
		"unparsable": `{"values":{"base_url":"https://[::1"},"secret_keys":["token"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc, created := createdTokenProvider(t, "gotify")
			require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET service_config = ? WHERE id = ?", storedConfig, created.ID).Error)

			update := updateProviderURL(created, "https://gotify-other.lan/")
			requireValidationField(t, svc.UpdateProvider(&update), "token")

			assert.Equal(t, "stored:credential", openedSetting(t, svc, created.ID, "token"))
		})
	}
}

func TestUpdateProvider_ClearTokenWhenStoredCredentialCannotBeOpened(t *testing.T) {
	svc, created := createdTokenProvider(t, "ntfy")
	require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET token_enc = ? WHERE id = ?", "not-a-valid-ciphertext", created.ID).Error)

	// The address of ntfy is in the same credential, so it must be entered again too.
	blank := updateProviderURL(created, "")
	blank.ClearToken = true
	requireValidationField(t, svc.UpdateProvider(&blank), providerURLField)

	update := updateProviderURL(created, createdServerURL("ntfy"))
	update.ClearToken = true
	require.NoError(t, svc.UpdateProvider(&update))
	assert.Empty(t, openedSetting(t, svc, created.ID, "token"))
	assert.Equal(t, createdServerURL("ntfy"), openedSetting(t, svc, created.ID, "url"))
}

func TestUpdateProvider_LegacyPlaintextCredentialFollowsTheOriginRule(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "gotify", Type: "gotify", URL: "https://gotify.lan", Token: "legacy:credential"} //nolint:gosec // G101: test fixture value, not a credential
	require.NoError(t, svc.CreateProvider(&provider))
	require.NotEmpty(t, readRawProviderSecret(t, svc.DB, provider.ID).Token, "no key configured, so the credential is stored as entered")

	moved := updateProviderURL(&provider, "https://gotify-other.lan/")
	requireValidationField(t, svc.UpdateProvider(&moved), "token")

	same := updateProviderURL(&provider, "https://gotify.lan/other")
	require.NoError(t, svc.UpdateProvider(&same))
	assert.Equal(t, "legacy:credential", openedSetting(t, svc, provider.ID, "token"))
}
