package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/services"
)

// previewNtfy posts a preview for an ntfy form and returns the recorder.
func previewNtfy(t *testing.T, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	h := NewNotificationProviderHandler(services.NewNotificationService(setupNotificationCoverageDB(t), nil))
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	setAdminContext(c)
	c.Request = httptest.NewRequest(http.MethodPost, "/providers/preview", bytes.NewBuffer(body))
	c.Request.Header.Set("Content-Type", "application/json")
	h.Preview(c)
	return w
}

// E8.2 and E8.3: a preview of an ntfy form whose URL gives no usable topic is refused on the url field with the same
// topic message as a save, and the URL is never echoed.
func TestNotificationProviderHandler_PreviewNtfyWithoutTopicRefusedOnURL(t *testing.T) {
	w := previewNtfy(t, map[string]any{"type": "ntfy", "url": "https://203.0.113.11", "template": "minimal"})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "url", body["field"])
	assert.Equal(t, "TEMPLATE_PREVIEW_FAILED", body["code"])
	assert.Contains(t, body["error"], "ntfy topic")
	assert.NotContains(t, w.Body.String(), "203.0.113.11")
}

// E8.2: a preview of an ntfy form whose URL names a topic renders as before.
func TestNotificationProviderHandler_PreviewNtfyWithTopicRenders(t *testing.T) {
	w := previewNtfy(t, map[string]any{"type": "ntfy", "url": "https://203.0.113.11/my-topic", "template": "minimal"})
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

// E8.3: the topic refusal goes to the url field, not to the custom template text, so the rule that a template check
// comes first still holds for templates.
func TestNotificationProviderHandler_PreviewNtfyTemplateRefusalStillOnConfig(t *testing.T) {
	w := previewNtfy(t, map[string]any{"type": "ntfy", "url": "https://203.0.113.11", "template": "custom", "config": `{"message": 5}`})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "config", body["field"])
}

// E8.4 (ntfy status messages): a 403 or 404 from an ntfy server names the proxy rule as well as the credentials or the
// path, and other types keep the generic answers.
func TestClassifyProviderTestFailure_NtfyStatusMessages(t *testing.T) {
	code, _, message := classifyProviderTestFailure("ntfy", errors.New("provider returned status 403"))
	assert.Equal(t, "PROVIDER_TEST_AUTH_REJECTED", code)
	assert.Contains(t, message, "server root")
	assert.Contains(t, message, "sub-path")
	assert.Contains(t, message, "proxy or firewall")

	code, _, message = classifyProviderTestFailure("ntfy", errors.New("provider returned status 404"))
	assert.Equal(t, "PROVIDER_TEST_ENDPOINT_NOT_FOUND", code)
	assert.Contains(t, message, "server root")
	assert.Contains(t, message, "sub-path")
	assert.Contains(t, message, "proxy or firewall")
}

// E8.4: the generic 403 and 404 answers stay the same for every type without its own rule.
func TestClassifyProviderTestFailure_GenericStatusMessagesUnchanged(t *testing.T) {
	_, _, message := classifyProviderTestFailure("gotify", errors.New("provider returned status 403"))
	assert.Equal(t, "Provider rejected authentication. Verify your credentials", message)

	_, _, message = classifyProviderTestFailure("gotify", errors.New("provider returned status 404"))
	assert.Equal(t, "Provider endpoint was not found. Verify the provider URL path", message)
}
