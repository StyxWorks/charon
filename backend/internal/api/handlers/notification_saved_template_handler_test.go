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
)

const savedTemplateHandlerID = "8e1d4c2b-6a7f-4b3e-9d0c-2f5a1b7e9c31"

// savedTemplateHandlerBody is an escaped template that renders a valid webhook payload for any message.
const savedTemplateHandlerBody = `{"text": {{toJSON .Message}}}`

// postProviderJSON sends body to path on r and returns the response.
func postProviderJSON(t *testing.T, r http.Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, path, bytes.NewBuffer(raw))
	require.NoError(t, err)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestNotificationProviderHandler_Preview_SavedTemplateMissingIsA400OnTemplate(t *testing.T) {
	r, _ := setupNotificationProviderTest(t)

	w := postProviderJSON(t, r, "/api/v1/notifications/providers/preview", map[string]any{
		"type":     "webhook",
		"url":      "https://hooks.example.test/in",
		"template": "gone",
	})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), `"field":"template"`)
}

func TestNotificationProviderHandler_Preview_SavedTemplateRendersItsText(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateHandlerID, Name: "Saved", Config: savedTemplateHandlerBody}).Error)

	w := postProviderJSON(t, r, "/api/v1/notifications/providers/preview", map[string]any{
		"type":     "webhook",
		"url":      "https://hooks.example.test/in",
		"template": savedTemplateHandlerID,
		"data":     map[string]any{"Message": "from the saved text"},
	})

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "from the saved text")
}

func TestNotificationProviderHandler_Preview_UnreadableSavedTemplateIsA500(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))

	w := postProviderJSON(t, r, "/api/v1/notifications/providers/preview", map[string]any{
		"type":     "webhook",
		"url":      "https://hooks.example.test/in",
		"template": savedTemplateHandlerID,
	})

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "TEMPLATE_READ_FAILED")
}

func TestNotificationProviderHandler_Test_SavedTemplateMissingIsA400AndSendsNothing(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "saved-missing", Name: "Hook", Type: "webhook", URL: "https://hooks.example.test/in", Template: "gone", Enabled: true,
	}).Error)

	w := postProviderJSON(t, r, "/api/v1/notifications/providers/test", map[string]any{"id": "saved-missing"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), `"field":"template"`)
}

func TestNotificationProviderHandler_Test_UnreadableSavedTemplateIsA500(t *testing.T) {
	r, db := setupNotificationProviderTest(t)
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "saved-unreadable", Name: "Hook", Type: "webhook", URL: "https://hooks.example.test/in", Template: savedTemplateHandlerID, Enabled: true,
	}).Error)
	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))

	w := postProviderJSON(t, r, "/api/v1/notifications/providers/test", map[string]any{"id": "saved-unreadable"})

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "TEMPLATE_READ_FAILED")
}
