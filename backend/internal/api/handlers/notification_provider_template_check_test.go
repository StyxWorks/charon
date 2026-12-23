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

// uncheckedWebhookTemplate inserts the message without toJSON, so it breaks on a message with quotes or line breaks.
const uncheckedWebhookTemplate = `{"text": "{{.Message}}"}`

// checkedWebhookTemplate escapes the inserted value, so it is valid for every message.
const checkedWebhookTemplate = `{"text": {{toJSON .Message}}}`

// probeSafeWebhookURL is a literal public address, so no test depends on DNS.
const probeSafeWebhookURL = "https://93.184.216.34/hooks/charon"

// requireConfigRefusal checks the 400 body of a refused template: the config field, and no template text.
func requireConfigRefusal(t *testing.T, w *httptest.ResponseRecorder, template string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "config", body["field"])
	assert.NotContains(t, w.Body.String(), template, "a refusal never echoes the template")
}

func TestNotificationProviderHandler_Preview_RefusesUncheckedTemplate(t *testing.T) {
	r, _ := setupNotificationProviderTest(t)

	body, err := json.Marshal(map[string]any{
		"type":     "webhook",
		"url":      probeSafeWebhookURL,
		"template": "custom",
		"config":   uncheckedWebhookTemplate,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/providers/preview", bytes.NewBuffer(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	requireConfigRefusal(t, w, uncheckedWebhookTemplate)
	assert.NotContains(t, w.Body.String(), "rendered", "a refused template is not previewed")
}

func TestNotificationProviderHandler_Preview_AcceptsCheckedTemplate(t *testing.T) {
	r, _ := setupNotificationProviderTest(t)

	body, err := json.Marshal(map[string]any{
		"type":     "webhook",
		"url":      probeSafeWebhookURL,
		"template": "custom",
		"config":   checkedWebhookTemplate,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/providers/preview", bytes.NewBuffer(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "rendered")
}

func TestNotificationProviderHandler_Test_RefusesStoredUncheckedTemplate(t *testing.T) {
	r, db := setupNotificationProviderTest(t)

	// A row stored before the check existed: the text is written straight to the table.
	provider := models.NotificationProvider{
		Name: "stored", Type: "webhook", URL: probeSafeWebhookURL, Template: "custom", Config: checkedWebhookTemplate, Enabled: true,
	}
	require.NoError(t, db.Create(&provider).Error)
	require.NoError(t, db.Model(&provider).Update("config", uncheckedWebhookTemplate).Error)

	body, err := json.Marshal(map[string]any{"id": provider.ID, "type": "webhook"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/providers/test", bytes.NewBuffer(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	requireConfigRefusal(t, w, uncheckedWebhookTemplate)
}
