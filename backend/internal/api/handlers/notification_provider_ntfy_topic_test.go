package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E8.3: a save of an ntfy provider whose URL gives no usable topic is refused with 400 on the url field. The message
// names the problem and never echoes the URL.
func TestNotificationProviderHandler_CreateNtfyWithoutTopicRefusedOnURL(t *testing.T) {
	r := newProviderValidationRouter(t)
	w := sendProviderJSON(t, r, http.MethodPost, "/api/v1/notifications/providers", map[string]any{
		"name": "n", "type": "ntfy", "url": "https://203.0.113.11", "template": "minimal",
	})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "url", body["field"])
	assert.Equal(t, "PROVIDER_VALIDATION_FAILED", body["code"])
	assert.Contains(t, body["error"], "topic")
	assert.NotContains(t, w.Body.String(), "203.0.113.11")
}

// E8.3: a save with no topic in the URL is accepted when the custom template sets one.
func TestNotificationProviderHandler_CreateNtfyTemplateTopicAccepted(t *testing.T) {
	r := newProviderValidationRouter(t)
	w := sendProviderJSON(t, r, http.MethodPost, "/api/v1/notifications/providers", map[string]any{
		"name": "n", "type": "ntfy", "url": "https://203.0.113.11", "template": "custom",
		"config": `{"topic": "alerts", "message": {{toJSON .Message}}}`,
	})
	assert.Equal(t, http.StatusCreated, w.Code, w.Body.String())
}
