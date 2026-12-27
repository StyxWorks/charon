package handlers_test

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const clearTokenTestCredential = "clear-test-credential"

// createClearTokenProvider creates a provider of a token-optional type with a stored token and returns its ID.
func createClearTokenProvider(t *testing.T, r *gin.Engine, body map[string]any) string {
	t.Helper()
	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, true, decodeBody(t, w)["has_token"])
	id, _ := decodeBody(t, w)["id"].(string)
	require.NotEmpty(t, id)
	return id
}

func tokenOptionalBody(providerType string) map[string]any {
	return map[string]any{
		"name": providerType, "type": providerType, "url": tokenOptionalURL(providerType),
		"token": clearTokenTestCredential, "template": "minimal", "enabled": true,
	}
}

func TestNotificationProviderHandler_UpdateClearTokenRemovesTheStoredToken(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy"} {
		t.Run(providerType, func(t *testing.T) {
			r, _ := setupPingletProviderRouter(t)
			id := createClearTokenProvider(t, r, tokenOptionalBody(providerType))

			clearBody := tokenOptionalBody(providerType)
			clearBody["token"] = ""
			clearBody["clear_token"] = true
			w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, clearBody)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			if providerType == "ntfy" {
				assert.Equal(t, []any{"url"}, decodeBody(t, w)["stored_secrets"], "only the address of ntfy, also a secret, is left")
			} else {
				assert.Equal(t, false, decodeBody(t, w)["has_token"])
			}
			assert.NotContains(t, w.Body.String(), clearTokenTestCredential)
		})
	}
}

func TestNotificationProviderHandler_UpdateClearTokenRemovesAppriseCredentials(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)
	id := createClearTokenProvider(t, r, appriseRequestBody(nil))

	clearBody := appriseRequestBody(map[string]any{"token": "", "clear_token": true})
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, clearBody)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, false, decodeBody(t, w)["has_token"])
}

func TestNotificationProviderHandler_UpdateClearTokenWithNewTokenIsRefused(t *testing.T) {
	r, db := setupPingletProviderRouter(t)
	id := createClearTokenProvider(t, r, tokenOptionalBody("gotify"))

	conflict := tokenOptionalBody("gotify")
	conflict["token"] = "replacement-token"
	conflict["clear_token"] = true
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, conflict)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	body := decodeBody(t, w)
	assert.Equal(t, "PROVIDER_VALIDATION_FAILED", body["code"])
	assert.Equal(t, "token", body["field"])
	assert.NotContains(t, w.Body.String(), "replacement-token")

	var stored struct {
		TokenEnc string `gorm:"column:token_enc"`
		Token    string `gorm:"column:token"`
	}
	require.NoError(t, db.Table("notification_providers").Where("id = ?", id).Take(&stored).Error)
	assert.True(t, stored.TokenEnc != "" || stored.Token != "", "a refused clear keeps the stored token")
}

func TestNotificationProviderHandler_UpdateClearTokenOnRequiredTokenIsRefused(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)
	body := map[string]any{
		"name": "Telegram", "type": "telegram", "url": "123456789",
		"token": "123456:clear-test-bot", "template": "minimal", "enabled": true,
	}
	id := createClearTokenProvider(t, r, body)

	clearBody := map[string]any{
		"name": "Telegram", "url": "123456789", "template": "minimal", "enabled": true, "clear_token": true,
	}
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, clearBody)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "token", decodeBody(t, w)["field"])
}

func TestNotificationProviderHandler_CreateClearTokenIsIgnored(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)
	body := tokenOptionalBody("gotify")
	body["token"] = ""
	body["clear_token"] = true

	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, false, decodeBody(t, w)["has_token"])
}

func TestNotificationProviderHandler_UpdateBlankTokenWithoutClearKeepsTheStoredToken(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)
	id := createClearTokenProvider(t, r, tokenOptionalBody("ntfy"))

	keepBody := tokenOptionalBody("ntfy")
	keepBody["token"] = ""
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, keepBody)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, true, decodeBody(t, w)["has_token"])
}

// tokenOptionalURL is a server URL on a public address for providerType. An ntfy URL ends in its topic (E8.3).
func tokenOptionalURL(providerType string) string {
	if providerType == "ntfy" {
		return "https://93.184.216.34/topic"
	}
	return "https://93.184.216.34"
}

// movedTokenOptionalURL is a server URL on a different public address for providerType. An ntfy URL ends in its topic.
func movedTokenOptionalURL(providerType string) string {
	if providerType == "ntfy" {
		return "https://93.184.216.35/topic"
	}
	return "https://93.184.216.35"
}
