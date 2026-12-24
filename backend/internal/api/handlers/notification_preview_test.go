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
