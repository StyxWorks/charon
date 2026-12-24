package services

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// setupWebPushRecipientTestDB opens a database with the users, providers and subscriptions tables migrated.
func setupWebPushRecipientTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.NotificationProvider{}, &models.WebPushSubscription{}))
	return db
}

// seedRecipientUser stores a user with an explicit numeric ID, the form subscriptions reference.
func seedRecipientUser(t *testing.T, db *gorm.DB, id uint, role models.UserRole, enabled bool) {
	t.Helper()
	user := models.User{ID: id, UUID: "uuid-" + strconv.FormatUint(uint64(id), 10), Email: "user" + strconv.FormatUint(uint64(id), 10) + "@example.com", Role: role}
	require.NoError(t, db.Create(&user).Error)
	// The enabled and role columns have database defaults, which replace zero values on insert, so both are written after it.
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Updates(map[string]any{"enabled": enabled, "role": string(role)}).Error)
}

func seedRecipientSubscription(t *testing.T, db *gorm.DB, providerID, ownerID, endpoint string) {
	t.Helper()
	p256dh, auth := validSubscriberKeys(t)
	row := models.WebPushSubscription{ProviderID: providerID, UserID: ownerID, Endpoint: endpoint, P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&row).Error)
}

func TestDispatchWebPushViaNotify_RecipientsFollowAccountState(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	seedRecipientUser(t, db, 1, models.RoleAdmin, true)
	seedRecipientUser(t, db, 2, models.RoleUser, true)
	seedRecipientUser(t, db, 3, models.RoleUser, false)       // disabled: keeps its row, gets nothing
	seedRecipientUser(t, db, 4, models.RolePassthrough, true) // passthrough: no management access
	seedRecipientUser(t, db, 5, models.RoleUser, true)        // temporary lockout must not silence alerts
	lockedUntil := time.Now().Add(time.Hour)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 5).Update("locked_until", &lockedUntil).Error)
	seedRecipientUser(t, db, 6, models.UserRole("retired"), true) // unusual role: the management gate admits it, so it receives
	seedRecipientUser(t, db, 11, "", true)                        // empty role: still a recipient
	seedRecipientUser(t, db, 12, models.RoleUser, true)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 12).Update("role", nil).Error) // NULL role: still a recipient
	// No user 10 exists, so the subscription owned by "10" has no owner and is skipped. Owners match exactly.

	endpoints := map[string]string{
		"admin":      "https://push.example.net/admin",
		"user":       "https://push.example.net/user",
		"disabled":   "https://push.example.net/disabled",
		"proxy_only": "https://push.example.net/proxy-only",
		"locked":     "https://push.example.net/locked",
		"orphan":     "https://push.example.net/orphan",
		"prefix":     "https://push.example.net/prefix",
		"unusual":    "https://push.example.net/unusual",
		"empty_role": "https://push.example.net/empty-role",
		"null_role":  "https://push.example.net/null-role",
	}
	seedRecipientSubscription(t, db, provider.ID, "1", endpoints["admin"])
	seedRecipientSubscription(t, db, provider.ID, "2", endpoints["user"])
	seedRecipientSubscription(t, db, provider.ID, "3", endpoints["disabled"])
	seedRecipientSubscription(t, db, provider.ID, "4", endpoints["proxy_only"])
	seedRecipientSubscription(t, db, provider.ID, "5", endpoints["locked"])
	seedRecipientSubscription(t, db, provider.ID, "99", endpoints["orphan"])
	seedRecipientSubscription(t, db, provider.ID, "10", endpoints["prefix"])
	seedRecipientSubscription(t, db, provider.ID, "6", endpoints["unusual"])
	seedRecipientSubscription(t, db, provider.ID, "11", endpoints["empty_role"])
	seedRecipientSubscription(t, db, provider.ID, "12", endpoints["null_role"])

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	assert.Equal(t, 1, rt.count(endpoints["admin"]), "enabled admin receives")
	assert.Equal(t, 1, rt.count(endpoints["user"]), "enabled user receives")
	assert.Equal(t, 1, rt.count(endpoints["locked"]), "a temporary lockout does not stop delivery")
	assert.Equal(t, 1, rt.count(endpoints["unusual"]), "an unusual role receives, as the management gate admits it")
	assert.Equal(t, 1, rt.count(endpoints["empty_role"]), "an empty role receives")
	assert.Equal(t, 1, rt.count(endpoints["null_role"]), "a NULL role receives")
	assert.Zero(t, rt.count(endpoints["disabled"]), "disabled account receives nothing")
	assert.Zero(t, rt.count(endpoints["proxy_only"]), "passthrough account receives nothing")
	assert.Zero(t, rt.count(endpoints["orphan"]), "subscription without an owner receives nothing")
	assert.Zero(t, rt.count(endpoints["prefix"]), "owner ID must match exactly, not as a prefix")

	var kept int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("user_id = ?", "3").Count(&kept).Error)
	assert.Equal(t, int64(1), kept, "a disabled account keeps its subscription so it can be restored")
}

func TestTestWebPushProvider_DisabledCallerIsNotSent(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	seedRecipientUser(t, db, 7, models.RoleUser, false)
	seedRecipientUser(t, db, 8, models.RolePassthrough, true)
	seedRecipientSubscription(t, db, provider.ID, "7", "https://push.example.net/disabled-caller")
	seedRecipientSubscription(t, db, provider.ID, "8", "https://push.example.net/proxy-only-caller")

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")
	require.ErrorIs(t, err, ErrWebPushNoDevice)
	err = svc.TestWebPushProvider(context.Background(), provider, "8")
	require.ErrorIs(t, err, ErrWebPushNoDevice)

	assert.Zero(t, rt.count("https://push.example.net/disabled-caller"))
	assert.Zero(t, rt.count("https://push.example.net/proxy-only-caller"))
}

func TestPruneOrphanedWebPushSubscriptions_RemovesOnlyRowsWithoutOwner(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientUser(t, db, 1, models.RoleAdmin, true)
	seedRecipientUser(t, db, 2, models.RolePassthrough, false)
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/keep-admin")
	seedRecipientSubscription(t, db, "p", "2", "https://push.example.net/keep-disabled")
	seedRecipientSubscription(t, db, "p", "42", "https://push.example.net/orphan-a")
	seedRecipientSubscription(t, db, "p", "not-a-number", "https://push.example.net/orphan-b")

	removed, err := PruneOrphanedWebPushSubscriptions(db)

	require.NoError(t, err)
	assert.Equal(t, int64(2), removed)
	var remaining []models.WebPushSubscription
	require.NoError(t, db.Order("endpoint").Find(&remaining).Error)
	require.Len(t, remaining, 2)
	assert.Equal(t, "https://push.example.net/keep-admin", remaining[0].Endpoint)
	assert.Equal(t, "https://push.example.net/keep-disabled", remaining[1].Endpoint)
}

func TestPruneOrphanedWebPushSubscriptions_EmptyUsersTableKeepsEverything(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/unmigrated-owner")

	removed, err := PruneOrphanedWebPushSubscriptions(db)

	require.NoError(t, err)
	assert.Zero(t, removed)
	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestPruneOrphanedWebPushSubscriptions_MissingUsersTableKeepsEverything(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.WebPushSubscription{}))
	seedRecipientSubscription(t, db, "p", "1", "https://push.example.net/no-users-table")

	removed, err := PruneOrphanedWebPushSubscriptions(db)

	require.NoError(t, err)
	assert.Zero(t, removed)
	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestPruneOrphanedWebPushSubscriptions_ReadErrorDeletesNothing(t *testing.T) {
	db := setupWebPushRecipientTestDB(t)
	seedRecipientUser(t, db, 1, models.RoleAdmin, true)
	seedRecipientSubscription(t, db, "p", "42", "https://push.example.net/read-error")

	failure := errors.New("forced users read failure")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:fail_users_read", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "User" {
			_ = tx.AddError(failure)
		}
	}))

	removed, err := PruneOrphanedWebPushSubscriptions(db)

	require.Error(t, err)
	assert.Zero(t, removed)
	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Count(&count).Error)
	assert.Equal(t, int64(1), count, "a read error must never delete subscriptions")
}
