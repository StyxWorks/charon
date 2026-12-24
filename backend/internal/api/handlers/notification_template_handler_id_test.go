package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// A create request that carries an id gets a server-generated id back, and the client's id is not stored.
func TestNotificationTemplateHandler_CreateIgnoresClientSentID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}, &models.Notification{}, &models.NotificationProvider{}))

	h := NewNotificationTemplateHandler(services.NewNotificationService(db, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(1))
		c.Next()
	})
	r.POST("/api/v1/notifications/templates", h.Create)

	const clientID = "11111111-2222-4333-8444-555555555555"
	payload := `{"id":"` + clientID + `","name":"test","config":"{\"hello\":\"world\"}"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/templates", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)

	var created models.NotificationTemplate
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	assert.NotEqual(t, clientID, created.ID)
	_, err := uuid.Parse(created.ID)
	require.NoError(t, err, "the returned id is a server-generated UUID")

	var count int64
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("id = ?", clientID).Count(&count).Error)
	assert.Zero(t, count, "the client-sent id is never stored")
}
