package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// deleteUserWithWebPush deletes owner through the handler as an admin and returns the response status code.
func deleteUserWithWebPush(t *testing.T, handler *UserHandler, owner *models.User) int {
	t.Helper()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(999))
		c.Next()
	})
	r.DELETE("/users/:id", handler.DeleteUser)

	req := httptest.NewRequest(http.MethodDelete, "/users/"+strconv.FormatUint(uint64(owner.ID), 10), http.NoBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

func seedWebPushRowsForUser(t *testing.T, db *gorm.DB, ownerID uint, endpoints ...string) {
	t.Helper()
	for _, endpoint := range endpoints {
		row := models.WebPushSubscription{
			ProviderID: "webpush-provider",
			UserID:     strconv.FormatUint(uint64(ownerID), 10),
			Endpoint:   endpoint,
			P256dh:     "p256dh",
			LegacyAuth: "auth",
		}
		require.NoError(t, db.Create(&row).Error)
	}
}

func TestUserHandler_DeleteUser_RemovesWebPushSubscriptions(t *testing.T) {
	handler, db := setupUserHandlerWithProxyHosts(t)
	require.NoError(t, db.AutoMigrate(&models.WebPushSubscription{}))

	owner := &models.User{UUID: uuid.NewString(), Email: "push-owner@example.com", Name: "Owner", Role: models.RoleUser, Enabled: true}
	require.NoError(t, db.Create(owner).Error)
	other := &models.User{UUID: uuid.NewString(), Email: "push-other@example.com", Name: "Other", Role: models.RoleUser, Enabled: true}
	require.NoError(t, db.Create(other).Error)

	seedWebPushRowsForUser(t, db, owner.ID, "https://push.example.net/owner-a", "https://push.example.net/owner-b")
	seedWebPushRowsForUser(t, db, other.ID, "https://push.example.net/other")

	assert.Equal(t, http.StatusOK, deleteUserWithWebPush(t, handler, owner))

	var ownerRows int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", strconv.FormatUint(uint64(owner.ID), 10)).Count(&ownerRows).Error)
	assert.Zero(t, ownerRows, "deleted user's subscriptions must be removed with the user")

	var otherRows int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", strconv.FormatUint(uint64(other.ID), 10)).Count(&otherRows).Error)
	assert.Equal(t, int64(1), otherRows, "another user's subscriptions must be left alone")
}

func TestUserHandler_DeleteUser_RollsBackSubscriptionRemovalWhenUserDeleteFails(t *testing.T) {
	handler, db := setupUserHandlerWithProxyHosts(t)
	require.NoError(t, db.AutoMigrate(&models.WebPushSubscription{}))

	owner := &models.User{UUID: uuid.NewString(), Email: "rollback-owner@example.com", Name: "Owner", Role: models.RoleUser, Enabled: true}
	require.NoError(t, db.Create(owner).Error)
	seedWebPushRowsForUser(t, db, owner.ID, "https://push.example.net/rollback")

	// Make the user row delete fail after the subscription delete has run inside the same transaction.
	failure := errors.New("forced user delete failure")
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:fail_user_delete", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "User" {
			_ = tx.AddError(failure)
		}
	}))

	assert.Equal(t, http.StatusInternalServerError, deleteUserWithWebPush(t, handler, owner))

	var ownerRows int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", strconv.FormatUint(uint64(owner.ID), 10)).Count(&ownerRows).Error)
	assert.Equal(t, int64(1), ownerRows, "a failed user delete must keep the subscriptions")
}
