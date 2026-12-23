package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"gorm.io/gorm"
)

// switchOffForTest stores a false switch for one provider type, as the feature-flag API does.
func switchOffForTest(t *testing.T, db *gorm.DB, flagKey string) {
	t.Helper()
	require.NoError(t, db.Create(&models.Setting{Key: flagKey, Value: "false"}).Error)
}

func postProviderTest(t *testing.T, r http.Handler, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/providers/test", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestNotificationProviderHandler_Test_SwitchedOffEmailAnswersTypeDisabled(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	switchOffForTest(t, db, services.FlagEmailServiceEnabled)

	// No mail service is configured, so only the switch can produce the type-disabled answer.
	w := postProviderTest(t, r, map[string]any{"type": "email", "url": "user@example.com"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "PROVIDER_TYPE_DISABLED", resp["code"])
	assert.Equal(t, "validation", resp["category"])
	assert.Contains(t, resp["error"], "notifications to email are switched off")
	assert.Contains(t, resp["error"], "feature.notifications.service.email.enabled")
}

func TestNotificationProviderHandler_Test_SwitchedOffStoredProviderChecksBeforeConfig(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	switchOffForTest(t, db, services.FlagWebPushServiceEnabled)

	// The stored Web Push row has no URL. The switch is answered before the configuration check.
	stored := models.NotificationProvider{ID: "off-push-id", Name: "Off push", Type: "webpush", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	w := postProviderTest(t, r, map[string]any{"id": stored.ID, "type": "webpush"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), `"code":"PROVIDER_TYPE_DISABLED"`)
	assert.NotContains(t, w.Body.String(), "PROVIDER_CONFIG_MISSING")
}

func TestNotificationProviderHandler_Test_SwitchedOffDoesNotRecordTestFailure(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	switchOffForTest(t, db, services.FlagWebhookServiceEnabled)
	stored := models.NotificationProvider{ID: "off-webhook-id", Name: "Off webhook", Type: "webhook", URL: "http://127.0.0.1:9/hook", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	w := postProviderTest(t, r, map[string]any{"id": stored.ID, "type": "webhook"})

	assert.Contains(t, w.Body.String(), `"code":"PROVIDER_TYPE_DISABLED"`)
	var count int64
	require.NoError(t, db.Model(&models.Notification{}).Count(&count).Error)
	assert.Zero(t, count, "a refused test is not a failed test and records no internal notification")
}

func TestNotificationProviderHandler_Test_SwitchedOnEmailIsNotRefusedBySwitch(t *testing.T) {
	r, _ := setupNotificationProviderTest(t)

	w := postProviderTest(t, r, map[string]any{"type": "email", "url": "user@example.com"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "PROVIDER_TYPE_DISABLED")
}
