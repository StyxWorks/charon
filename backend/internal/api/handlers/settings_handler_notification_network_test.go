package handlers_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

const useTypedNetworkSettingsCode = "use_typed_notification_network_settings_endpoint"

func TestSettingsHandler_UpdateSetting_RefusesNotificationNetworkKey(t *testing.T) {
	keys := []string{
		services.NotificationAllowPrivateDestinationsKey,
		"Notifications.Allow_Private_Destinations",
		"  notifications.allow_private_destinations  ",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			db := setupSettingsTestDB(t)
			router := newAdminRouter()
			router.POST("/settings", handlers.NewSettingsHandler(db).UpdateSetting)

			body := `{"key":"` + key + `","value":"true","category":"notifications","type":"bool"}`
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/settings", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), useTypedNetworkSettingsCode)
			var count int64
			require.NoError(t, db.Model(&models.Setting{}).Where("key = ?", services.NotificationAllowPrivateDestinationsKey).Count(&count).Error)
			assert.Zero(t, count, "the generic endpoint must not write the row")
		})
	}
}

func TestSettingsHandler_PatchConfig_RefusesNotificationNetworkKey(t *testing.T) {
	bodies := map[string]string{
		"flat key":          `{"notifications.allow_private_destinations":"true"}`,
		"nested key":        `{"notifications":{"allow_private_destinations":"true"}}`,
		"differently cased": `{"Notifications":{"Allow_Private_Destinations":"true"}}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			db := setupSettingsTestDB(t)
			router := newAdminRouter()
			router.PATCH("/config", handlers.NewSettingsHandler(db).PatchConfig)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPatch, "/config", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), useTypedNetworkSettingsCode)
			var count int64
			require.NoError(t, db.Model(&models.Setting{}).Count(&count).Error)
			assert.Zero(t, count, "the bulk endpoint must not write any row when one key is refused")
		})
	}
}

func TestSettingsHandler_GetSettings_ListsNotificationNetworkKey(t *testing.T) {
	db := setupSettingsTestDB(t)
	require.NoError(t, db.Create(&models.Setting{
		Key: services.NotificationAllowPrivateDestinationsKey, Value: "true", Type: "bool", Category: "notifications",
	}).Error)
	router := newAdminRouter()
	router.GET("/settings", handlers.NewSettingsHandler(db).GetSettings)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/settings", http.NoBody))

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), services.NotificationAllowPrivateDestinationsKey)
}
