package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// templateListForRole saves one template and returns the decoded list response for a caller with role.
func templateListForRole(t *testing.T, role string) []map[string]any {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	require.NoError(t, db.Create(&models.NotificationTemplate{
		ID:          "tpl-1",
		Name:        "Ops digest",
		Description: "Digest for the ops channel",
		Config:      `{"text":"{{ .Title }}"}`,
		Template:    "custom",
	}).Error)

	svc := services.NewNotificationService(db, nil)
	h := NewNotificationTemplateHandler(svc)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", role)
		c.Next()
	})
	r.GET("/api/v1/notifications/external-templates", h.List)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/external-templates", http.NoBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var list []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	return list
}

func TestNotificationTemplateHandler_List_AdminReceivesConfig(t *testing.T) {
	list := templateListForRole(t, string(models.RoleAdmin))
	require.Len(t, list, 1)
	assert.Equal(t, `{"text":"{{ .Title }}"}`, list[0]["config"])
	assert.Equal(t, "Ops digest", list[0]["name"])
}

func TestNotificationTemplateHandler_List_StandardUserOmitsConfig(t *testing.T) {
	list := templateListForRole(t, string(models.RoleUser))
	require.Len(t, list, 1)
	assert.NotContains(t, list[0], "config")
	assert.Equal(t, "tpl-1", list[0]["id"])
	assert.Equal(t, "Ops digest", list[0]["name"])
	assert.Equal(t, "Digest for the ops channel", list[0]["description"])
	assert.Equal(t, "custom", list[0]["template"])
}

func TestNotificationTemplateHandler_List_StandardUserEmptyListEncodesAsArray(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	h := NewNotificationTemplateHandler(services.NewNotificationService(db, nil))

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", string(models.RoleUser))
		c.Next()
	})
	r.GET("/api/v1/notifications/external-templates", h.List)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/external-templates", http.NoBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, "[]", w.Body.String())
}
