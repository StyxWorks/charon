package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestUpdateProvider_OriginChangeWithBlankOrUnparsableStoredURLRequiresToken(t *testing.T) {
	for name, storedURL := range map[string]string{"blank": "", "unparsable": "https://[::1"} {
		t.Run(name, func(t *testing.T) {
			svc, created := createdTokenProvider(t, "gotify")
			require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET url = ? WHERE id = ?", storedURL, created.ID).Error)

			update := updateProviderURL(created, "https://gotify-other.lan/")
			requireValidationField(t, svc.UpdateProvider(&update), "token")

			token, err := svc.openProviderToken(reloadProvider(t, svc, created.ID))
			require.NoError(t, err)
			assert.Equal(t, "stored:credential", token)
		})
	}
}

func TestUpdateProvider_ClearTokenWhenStoredCredentialCannotBeOpened(t *testing.T) {
	svc, created := createdTokenProvider(t, "ntfy")
	require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET token_enc = ? WHERE id = ?", "not-a-valid-ciphertext", created.ID).Error)

	update := updateProviderURL(created, created.URL)
	update.ClearToken = true
	require.NoError(t, svc.UpdateProvider(&update))
	stored := reloadProvider(t, svc, created.ID)
	assert.False(t, stored.HasStoredToken())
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
	assert.Equal(t, "legacy:credential", readRawProviderSecret(t, svc.DB, provider.ID).Token)
}
