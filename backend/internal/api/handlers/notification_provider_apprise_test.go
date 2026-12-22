package handlers_test

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

const appriseHandlerTestCredential = "charon:handler-s3cret"

// appriseRequestBody returns a valid create body for an Apprise provider on a public HTTPS address.
func appriseRequestBody(overrides map[string]any) map[string]any {
	body := map[string]any{
		"name":     "Home Apprise",
		"type":     "apprise",
		"token":    appriseHandlerTestCredential,
		"template": "minimal",
		"enabled":  true,
		"apprise": map[string]any{
			"base_url":    "https://93.184.216.34",
			"config_key":  "charon",
			"tag":         "ops",
			"notify_type": "warning",
			"format":      "",
		},
	}
	for key, value := range overrides {
		body[key] = value
	}
	return body
}

func TestNotificationProviderHandler_CreateApprise_ReturnsTypedSettingsWithoutTheCredential(t *testing.T) {
	r, db := setupPingletProviderRouter(t)

	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", appriseRequestBody(nil))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	body := decodeBody(t, w)
	assert.Equal(t, true, body["has_token"])
	assert.Equal(t, "https://93.184.216.34/notify/charon", body["url"])
	apprise, ok := body["apprise"].(map[string]any)
	require.True(t, ok, "the response carries the typed apprise object")
	assert.Equal(t, "https://93.184.216.34", apprise["base_url"])
	assert.Equal(t, "charon", apprise["config_key"])
	assert.Equal(t, "warning", apprise["notify_type"])
	assert.NotContains(t, apprise, "clear_basic_auth")
	assert.NotContains(t, w.Body.String(), "handler-s3cret")

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "name = ?", "Home Apprise").Error)
	assert.NotContains(t, stored.ServiceConfig, "handler-s3cret")
}

func TestNotificationProviderHandler_CreateApprise_ValidationErrorsNameTheField(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)

	body := appriseRequestBody(map[string]any{"token": "no-colon"})
	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", body)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "token", decodeBody(t, w)["field"])
	assert.NotContains(t, w.Body.String(), "no-colon")
}

func TestNotificationProviderHandler_CreateApprise_RequiresTheSettingsObject(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)

	body := appriseRequestBody(map[string]any{"apprise": nil})
	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", body)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "apprise", decodeBody(t, w)["field"])
}

func TestNotificationProviderHandler_UpdateApprise_ClearBasicAuthRemovesTheCredential(t *testing.T) {
	r, _ := setupPingletProviderRouter(t)
	created := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", appriseRequestBody(nil))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	id, _ := decodeBody(t, created)["id"].(string)
	require.NotEmpty(t, id)

	clearBody := appriseRequestBody(map[string]any{"token": ""})
	clearBody["apprise"].(map[string]any)["clear_basic_auth"] = true
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, clearBody)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, false, decodeBody(t, w)["has_token"])
}

func TestNotificationProviderHandler_AppriseIgnoredForOtherTypes(t *testing.T) {
	r, db := setupPingletProviderRouter(t)

	body := map[string]any{
		"name": "Discord", "type": "discord", "url": "https://discord.com/api/webhooks/1/a",
		"template": "minimal", "enabled": true,
		"apprise": map[string]any{"base_url": "https://93.184.216.34", "config_key": "charon"},
	}
	w := performProviderRequest(t, r, http.MethodPost, "/api/v1/notifications/providers", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.NotContains(t, decodeBody(t, w), "apprise")

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "name = ?", "Discord").Error)
	assert.Empty(t, stored.ServiceConfig, "an apprise object on another type writes no service_config")
}

func TestNotificationProviderHandler_ListRedactsApprise_ForNonAdmins(t *testing.T) {
	adminRouter, db := setupPingletProviderRouter(t)
	created := performProviderRequest(t, adminRouter, http.MethodPost, "/api/v1/notifications/providers", appriseRequestBody(nil))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())

	userHandler := handlers.NewNotificationProviderHandler(services.NewNotificationService(db, nil))
	userRouter := gin.New()
	userRouter.Use(func(c *gin.Context) {
		c.Set("role", "user")
		c.Set("userID", uint(2))
		c.Next()
	})
	userRouter.GET("/api/v1/notifications/providers", userHandler.List)

	w := performProviderRequest(t, userRouter, http.MethodGet, "/api/v1/notifications/providers", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "93.184.216.34")
	assert.NotContains(t, w.Body.String(), "config_key")
	assert.NotContains(t, w.Body.String(), appriseHandlerTestCredential)
}
