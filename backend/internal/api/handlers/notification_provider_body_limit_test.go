package handlers_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// TestNotificationProviderHandler_CreateOverBodyLimitIsRefused sends a create body one byte over the small JSON limit
// through the body limit middleware. The handler must answer 413 request_too_large and store nothing.
func TestNotificationProviderHandler_CreateOverBodyLimitIsRefused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := handlers.OpenTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}, &models.Notification{}))

	handler := handlers.NewNotificationProviderHandler(services.NewNotificationService(db, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(1))
		c.Next()
	})
	r.POST("/providers", handlers.LimitSmallJSONBody(), handler.Create)

	const head = `{"name":"Big","type":"webhook","url":"https://93.184.216.34/hook","pad":"`
	const tail = `"}`
	padding := strings.Repeat("a", 64<<10+1-len(head)-len(tail))
	req := httptest.NewRequest(http.MethodPost, "/providers", strings.NewReader(head+padding+tail))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Contains(t, w.Body.String(), "request_too_large")

	var count int64
	require.NoError(t, db.Model(&models.NotificationProvider{}).Count(&count).Error)
	assert.Zero(t, count, "an oversized create must not store a provider")
}

// failingBody is a request body whose read fails with an error that is not a body limit error.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// TestNotificationProviderHandler_CreateUnreadableBodyIsBadRequest checks that a body read failing for a reason other
// than the size limit is answered 400, not 413, and stores nothing.
func TestNotificationProviderHandler_CreateUnreadableBodyIsBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := handlers.OpenTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}, &models.Notification{}))

	handler := handlers.NewNotificationProviderHandler(services.NewNotificationService(db, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(1))
		c.Next()
	})
	r.POST("/providers", handlers.LimitSmallJSONBody(), handler.Create)

	req := httptest.NewRequest(http.MethodPost, "/providers", failingBody{})
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "request_too_large")
}
