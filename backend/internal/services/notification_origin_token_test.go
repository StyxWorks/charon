package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// originTokenTypes are the token-optional server types whose stored credential is bound to the server origin.
var originTokenTypes = []string{"gotify", "ntfy"}

// updateProviderURL saves an update of created that changes only the server URL, keeping the stored credential
// untouched unless the caller sets Token or ClearToken.
func updateProviderURL(created *models.NotificationProvider, url string) models.NotificationProvider {
	return models.NotificationProvider{ID: created.ID, Name: created.Name, URL: url, Enabled: true, Template: "minimal"}
}

func TestUpdateProvider_SameOriginKeepsStoredToken(t *testing.T) {
	for _, providerType := range originTokenTypes {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			for _, nextURL := range []string{
				created.URL + "/other/path?x=1",
				"HTTPS://" + providerType + ".LAN:443/topic",
			} {
				update := updateProviderURL(created, nextURL)
				require.NoError(t, svc.UpdateProvider(&update), nextURL)

				token, err := svc.openProviderToken(reloadProvider(t, svc, created.ID))
				require.NoError(t, err)
				assert.Equal(t, "stored:credential", token, nextURL)
			}
		})
	}
}

func TestUpdateProvider_ChangedServerOriginRequiresTokenAgain(t *testing.T) {
	for _, providerType := range originTokenTypes {
		changes := map[string]string{
			"host":      "https://" + providerType + "-other.lan/",
			"scheme":    "http://" + providerType + ".lan/",
			"port":      "https://" + providerType + ".lan:8443/",
			"host form": "https://" + providerType + ".lan./",
		}
		for change, nextURL := range changes {
			t.Run(providerType+"/"+change, func(t *testing.T) {
				svc, created := createdTokenProvider(t, providerType)
				// Plain HTTP is enabled in this test, so a scheme change passes the URL check.
				svc.envAllowHTTP = true
				before := reloadProvider(t, svc, created.ID)

				update := updateProviderURL(created, nextURL)
				requireValidationField(t, svc.UpdateProvider(&update), "token")

				after := reloadProvider(t, svc, created.ID)
				assert.Equal(t, before.URL, after.URL, "a refused update changes nothing")
				assert.Equal(t, before.Name, after.Name)
				token, err := svc.openProviderToken(after)
				require.NoError(t, err)
				assert.Equal(t, "stored:credential", token, "the stored credential is kept")
			})
		}
	}
}

func TestUpdateProvider_ChangedServerOriginAcceptsNewToken(t *testing.T) {
	for _, providerType := range originTokenTypes {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			update := updateProviderURL(created, otherOriginURL(providerType))
			update.Token = "new:credential"
			require.NoError(t, svc.UpdateProvider(&update))

			token, err := svc.openProviderToken(reloadProvider(t, svc, created.ID))
			require.NoError(t, err)
			assert.Equal(t, "new:credential", token)
		})
	}
}

func TestUpdateProvider_ChangedServerOriginAcceptsClearToken(t *testing.T) {
	for _, providerType := range originTokenTypes {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			update := updateProviderURL(created, otherOriginURL(providerType))
			update.ClearToken = true
			require.NoError(t, svc.UpdateProvider(&update))

			stored := reloadProvider(t, svc, created.ID)
			assert.False(t, stored.HasStoredToken())
		})
	}
}

func TestUpdateProvider_ChangedServerOriginWithoutStoredTokenIsAllowed(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))
	provider := models.NotificationProvider{Name: "ntfy", Type: "ntfy", URL: "https://ntfy.lan/topic"}
	require.NoError(t, svc.CreateProvider(&provider))
	require.False(t, provider.HasStoredToken())

	update := updateProviderURL(&provider, "https://ntfy-other.lan/topic")
	require.NoError(t, svc.UpdateProvider(&update))
	assert.Equal(t, "https://ntfy-other.lan/topic", reloadProvider(t, svc, provider.ID).URL)
}

func TestUpdateProvider_WebhookServerChangeIsUnaffected(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))
	provider := models.NotificationProvider{Name: "hook", Type: "webhook", URL: "https://hook.lan/a"}
	require.NoError(t, svc.CreateProvider(&provider))

	update := updateProviderURL(&provider, "https://hook-other.lan/b")
	require.NoError(t, svc.UpdateProvider(&update))
	assert.Equal(t, "https://hook-other.lan/b", reloadProvider(t, svc, provider.ID).URL)
}

func TestUpdateProvider_UnchangedServerURLStillAllowsRenameAndDisable(t *testing.T) {
	for _, providerType := range originTokenTypes {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)

			update := models.NotificationProvider{ID: created.ID, Name: "renamed", URL: created.URL, Enabled: false, Template: "minimal"}
			require.NoError(t, svc.UpdateProvider(&update))

			stored := reloadProvider(t, svc, created.ID)
			assert.Equal(t, "renamed", stored.Name)
			assert.False(t, stored.Enabled)
			token, err := svc.openProviderToken(stored)
			require.NoError(t, err)
			assert.Equal(t, "stored:credential", token)
		})
	}
}

// otherOriginURL is a server URL on another host for providerType. An ntfy URL ends in its topic (E8.3).
func otherOriginURL(providerType string) string {
	if providerType == "ntfy" {
		return "https://ntfy-other.lan/topic"
	}
	return "https://" + providerType + "-other.lan/"
}
