package handlers

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/services"
)

func TestPreviewSampleData_FillsDefaultsAndKeepsSuppliedValues(t *testing.T) {
	got := previewSampleData(map[string]any{"Title": "Mine"})
	assert.Equal(t, "Mine", got["Title"])
	assert.Equal(t, "Preview Message", got["Message"])
	assert.Equal(t, "preview-host", got["HostName"])
	assert.Equal(t, "192.0.2.10", got["HostIP"])
	assert.Equal(t, 1, got["ServiceCount"])
	assert.Equal(t, "preview-service", got["Services"])
	assert.Equal(t, "preview", got["EventType"])

	empty := previewSampleData(nil)
	assert.Equal(t, "Preview Title", empty["Title"])
}

func TestNotificationProviderHandler_Preview_EmailIsRefused(t *testing.T) {
	db := setupNotificationCoverageDB(t)
	h := NewNotificationProviderHandler(services.NewNotificationService(db, nil))

	body, _ := json.Marshal(map[string]any{"type": "email", "template": "minimal"})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	setAdminContext(c)
	c.Request = httptest.NewRequest("POST", "/providers/preview", bytes.NewBuffer(body))
	c.Request.Header.Set("Content-Type", "application/json")

	h.Preview(c)

	require.Equal(t, 400, w.Code)
	assert.Contains(t, w.Body.String(), "PREVIEW_UNAVAILABLE")
}
