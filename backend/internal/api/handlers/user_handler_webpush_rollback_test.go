package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// seedOwnerWithPermittedHost creates a user with one Web Push subscription and one permitted host.
func seedOwnerWithPermittedHost(t *testing.T, db *gorm.DB) *models.User {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&models.WebPushSubscription{}))
	owner := &models.User{UUID: uuid.NewString(), Email: "rollback-" + uuid.NewString() + "@example.com", Name: "Owner", Role: models.RoleUser, Enabled: true}
	require.NoError(t, db.Create(owner).Error)
	seedWebPushRowsForUser(t, db, owner.ID, "https://push.example.net/rollback-"+uuid.NewString())
	host := models.ProxyHost{UUID: uuid.NewString(), DomainNames: "host-" + uuid.NewString() + ".example.test", ForwardHost: "app.lan", ForwardPort: 8080, ForwardScheme: "http", Enabled: true}
	require.NoError(t, db.Create(&host).Error)
	require.NoError(t, db.Model(owner).Association("PermittedHosts").Append(&host))
	return owner
}

// failDeletesWhere makes every delete whose statement matches the predicate fail.
func failDeletesWhere(t *testing.T, db *gorm.DB, name string, matches func(*gorm.DB) bool) {
	t.Helper()
	failure := errors.New("forced delete failure " + name)
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:"+name, func(tx *gorm.DB) {
		if matches(tx) {
			_ = tx.AddError(failure)
		}
	}))
}

func countPermittedHostLinks(t *testing.T, db *gorm.DB, owner *models.User) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Table("user_permitted_hosts").Where("user_id = ?", owner.ID).Count(&count).Error)
	return count
}

func countSubscriptionsOf(t *testing.T, db *gorm.DB, owner *models.User) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", strconv.FormatUint(uint64(owner.ID), 10)).Count(&count).Error)
	return count
}

func userStillExists(t *testing.T, db *gorm.DB, owner *models.User) bool {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", owner.ID).Count(&count).Error)
	return count == 1
}

func TestUserHandler_DeleteUser_ClearingPermittedHostsFailureRollsEverythingBack(t *testing.T) {
	handler, db := setupUserHandlerWithProxyHosts(t)
	owner := seedOwnerWithPermittedHost(t, db)
	failDeletesWhere(t, db, "fail_permitted_host_clear", func(tx *gorm.DB) bool {
		return tx.Statement.Table == "user_permitted_hosts"
	})

	assert.Equal(t, http.StatusInternalServerError, deleteUserWithWebPush(t, handler, owner))

	assert.True(t, userStillExists(t, db, owner), "the user must remain when clearing the permitted hosts fails")
	assert.Equal(t, int64(1), countSubscriptionsOf(t, db, owner), "subscriptions must remain when clearing fails")
	assert.Equal(t, int64(1), countPermittedHostLinks(t, db, owner), "the permitted host link must remain")
}

func TestUserHandler_DeleteUser_SubscriptionDeleteFailureRollsEverythingBack(t *testing.T) {
	handler, db := setupUserHandlerWithProxyHosts(t)
	owner := seedOwnerWithPermittedHost(t, db)
	failDeletesWhere(t, db, "fail_subscription_delete", func(tx *gorm.DB) bool {
		return tx.Statement.Schema != nil && tx.Statement.Schema.Name == "WebPushSubscription"
	})

	assert.Equal(t, http.StatusInternalServerError, deleteUserWithWebPush(t, handler, owner))

	assert.True(t, userStillExists(t, db, owner), "the user must remain when deleting subscriptions fails")
	assert.Equal(t, int64(1), countSubscriptionsOf(t, db, owner), "subscriptions must remain when their delete fails")
	assert.Equal(t, int64(1), countPermittedHostLinks(t, db, owner), "the permitted host link cleared inside the transaction must be restored")
}
