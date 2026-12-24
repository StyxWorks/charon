package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

func postTemplatePreview(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}, &models.NotificationProvider{}))
	h := NewNotificationTemplateHandler(services.NewNotificationService(db, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(1))
		c.Next()
	})
	r.POST("/api/v1/notifications/templates/preview", h.Preview)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/templates/preview", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestNotificationTemplateHandler_Preview_RunsTheRealisticCheckFirst(t *testing.T) {
	w := postTemplatePreview(t, `{"template":"{\"text\": \"{{.Message}}\"}"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, "a template that Save would refuse is not previewed")
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, services.CustomTemplateRefusalMessage, body["error"], "the UI shows the fixed message")
	assert.NotContains(t, w.Body.String(), "rendered", "no rendered text is returned for a refused template")
}

func TestNotificationTemplateHandler_Preview_InvalidJSONHasItsOwnMessage(t *testing.T) {
	w := postTemplatePreview(t, `{"template":"{\"text\": \"plain\",}"}`)

	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "The template does not produce valid JSON")
}

func TestNotificationTemplateHandler_Preview_RawErrorsAreNeverReturned(t *testing.T) {
	w := postTemplatePreview(t, `{"template":"{{.Title"}`)

	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "template:", "the parser's text, which can quote the template, is never returned")
	assert.Contains(t, w.Body.String(), "Notification provider validation failed")
}

func TestNotificationTemplateHandler_Preview_ValidTemplateRenders(t *testing.T) {
	w := postTemplatePreview(t, `{"template":"{\"text\": {{toJSON .Message}}}"}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "rendered")
}
