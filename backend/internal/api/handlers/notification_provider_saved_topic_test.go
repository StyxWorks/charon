package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// A preview of a saved ntfy provider with no typed address checks the saved one, so a credential that cannot be
// opened gets the same named answer as Send Test.
func TestNotificationProviderHandler_PreviewSavedNtfyWithUnreadableCredential(t *testing.T) {
	db := setupNotificationCoverageDB(t)
	row := models.NotificationProvider{Name: "n", Type: "ntfy", URL: "https://203.0.113.11/my-topic", Template: "minimal", TokenEnc: "sealed", TokenKeyVersion: 1}
	require.NoError(t, db.Create(&row).Error)
	h := NewNotificationProviderHandler(services.NewNotificationService(db, nil))

	body, err := json.Marshal(map[string]any{"id": row.ID, "type": "ntfy", "template": "minimal"})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	setAdminContext(c)
	c.Request = httptest.NewRequest(http.MethodPost, "/providers/preview", bytes.NewBuffer(body))
	c.Request.Header.Set("Content-Type", "application/json")
	h.Preview(c)

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "PROVIDER_CREDENTIAL_UNREADABLE")
	assert.NotContains(t, w.Body.String(), "203.0.113.11")
}
