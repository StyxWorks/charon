package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

func TestNotificationHandler_AdminOnlyNotifications(t *testing.T) {
	for role, sees := range map[models.UserRole]bool{models.RoleAdmin: true, models.RoleUser: false, "": false} {
		t.Run(string(role), func(t *testing.T) {
			db := setupNotificationTestDB(t)
			hidden := &models.Notification{Title: "hidden", AdminOnly: true}
			require.NoError(t, db.Create(hidden).Error)
			require.NoError(t, db.Create(&models.Notification{Title: "shown"}).Error)
			handler := handlers.NewNotificationHandler(services.NewNotificationService(db, nil))
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("role", string(role)) })
			router.GET("/notifications", handler.List)
			router.POST("/notifications/:id/read", handler.MarkAsRead)
			router.POST("/notifications/read-all", handler.MarkAllAsRead)
			call := func(method, path string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(method, path, http.NoBody))
				require.Equal(t, http.StatusOK, w.Code)
				return w
			}
			isRead := func() bool {
				var n models.Notification
				require.NoError(t, db.Where("id = ?", hidden.ID).Take(&n).Error)
				return n.Read
			}

			body := call(http.MethodGet, "/notifications").Body.Bytes()
			var listed []map[string]any
			require.NoError(t, json.Unmarshal(body, &listed))
			assert.Len(t, listed, map[bool]int{true: 2, false: 1}[sees])
			assert.NotContains(t, string(body), "admin_only")
			assert.NotContains(t, string(body), "kind")

			call(http.MethodPost, "/notifications/"+hidden.ID+"/read")
			assert.Equal(t, sees, isRead())
			require.NoError(t, db.Model(hidden).Update("read", false).Error)
			call(http.MethodPost, "/notifications/read-all")
			assert.Equal(t, sees, isRead())
		})
	}
}
