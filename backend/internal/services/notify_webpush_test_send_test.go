package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestTestWebPushProvider_SendsOnlyToTheTestersDevices(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	ownP256dh, ownAuth := validSubscriberKeys(t)
	otherP256dh, otherAuth := validSubscriberKeys(t)
	own := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/own", P256dh: ownP256dh, LegacyAuth: ownAuth}
	other := models.WebPushSubscription{ProviderID: provider.ID, UserID: "8", Endpoint: "https://push.example.net/other", P256dh: otherP256dh, LegacyAuth: otherAuth}
	require.NoError(t, db.Create(&own).Error)
	require.NoError(t, db.Create(&other).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.NoError(t, svc.TestWebPushProvider(context.Background(), provider, "7"))
	assert.Equal(t, 1, rt.count(own.Endpoint), "the tester's own device receives the test")
	assert.Zero(t, rt.count(other.Endpoint), "another user's device never receives a test")
}

func TestTestWebPushProvider_NoDeviceReturnsSentinel(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	other := models.WebPushSubscription{ProviderID: provider.ID, UserID: "8", Endpoint: "https://push.example.net/other", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&other).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")
	require.ErrorIs(t, err, ErrWebPushNoDevice)
	assert.Zero(t, rt.count(other.Endpoint))
}

func TestTestWebPushProvider_SucceedsWhenOneDeviceAcceptsAndRecordsTheFailure(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	okP256dh, okAuth := validSubscriberKeys(t)
	badP256dh, badAuth := validSubscriberKeys(t)
	ok := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/ok", P256dh: okP256dh, LegacyAuth: okAuth}
	bad := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/bad", P256dh: badP256dh, LegacyAuth: badAuth}
	require.NoError(t, db.Create(&ok).Error)
	require.NoError(t, db.Create(&bad).Error)

	rt := newStatusByEndpointRoundTripper()
	rt.statusByURL[bad.Endpoint] = 500
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.NoError(t, svc.TestWebPushProvider(context.Background(), provider, "7"))

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", bad.ID).Error)
	assert.Equal(t, 1, reloaded.FailureCount, "a failed test send goes through recordWebPushSendResult")
}

func TestTestWebPushProvider_AllDevicesFailingReturnsError(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/down", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	rt.statusByURL[sub.Endpoint] = 500
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrWebPushNoDevice))
}

func TestTestWebPushProvider_RefusedTemplateSendsNothing(t *testing.T) {
	db, provider, sub, rt := setupTemplateFailingWebPush(t, `{"message":"{{.Message}}"}`)
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "u1")

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "config", validationErr.Field)
	requireSubscriptionUntouched(t, db, sub, rt)
}

func TestTestWebPushProvider_MissingSavedTemplateIsAnsweredOnTheTemplateField(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	provider.Template = "11111111-2222-4333-8444-555555555555"
	require.NoError(t, db.Create(&provider).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "template", validationErr.Field)
}

func TestTestWebPushProvider_MissingVAPIDIdentitySendsNothing(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	provider.ServiceConfig = `{}`
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/vapid", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.Error(t, svc.TestWebPushProvider(context.Background(), provider, "7"))
	assert.Zero(t, rt.count(sub.Endpoint))
}

func TestTestWebPushProvider_CancelledRequestSendsNothing(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/cancelled", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Error(t, svc.TestWebPushProvider(ctx, provider, "7"))
	assert.Zero(t, rt.count(sub.Endpoint))

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Zero(t, reloaded.FailureCount, "a request that ended is not a device failure")
}

// TestTestWebPushProvider_ProviderProblemSendsNothing covers the refusals that are about the provider or the database,
// not a device. Each must stop before any request, and must not count against the tester's device.
func TestTestWebPushProvider_ProviderProblemSendsNothing(t *testing.T) {
	otherKeys := validWebPushProvider(t)
	tests := []struct {
		name    string
		change  func(t *testing.T, db *gorm.DB, provider *models.NotificationProvider)
		wantErr string
		wantIs  error
	}{
		{
			name: "stored key cannot be opened",
			change: func(_ *testing.T, _ *gorm.DB, provider *models.NotificationProvider) {
				provider.LegacyToken = ""
				provider.TokenEnc = "not-a-ciphertext"
			},
			wantIs: ErrProviderCredentialUnreadable,
		},
		{
			name: "signing keys do not match",
			change: func(_ *testing.T, _ *gorm.DB, provider *models.NotificationProvider) {
				provider.ServiceConfig = otherKeys.ServiceConfig
			},
			wantErr: "web push test payload refused",
		},
		{
			name: "device list cannot be read",
			change: func(t *testing.T, db *gorm.DB, _ *models.NotificationProvider) {
				require.NoError(t, db.Migrator().RenameTable("web_push_subscriptions", "web_push_subscriptions_moved"))
				t.Cleanup(func() { _ = db.Migrator().RenameTable("web_push_subscriptions_moved", "web_push_subscriptions") })
			},
			wantErr: "load web push subscriptions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupWebPushAdapterTestDB(t)
			provider := validWebPushProvider(t)
			require.NoError(t, db.Create(&provider).Error)
			sub := createWebPushDevices(t, db, provider.ID, 1)[0]
			tt.change(t, db, &provider)

			rt := newStatusByEndpointRoundTripper()
			svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

			err := svc.TestWebPushProvider(context.Background(), provider, "7")

			require.Error(t, err)
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
			}
			assert.ErrorContains(t, err, tt.wantErr)
			assert.NotErrorIs(t, err, ErrWebPushNoDevice)
			assert.Zero(t, rt.count(sub.Endpoint))
		})
	}
}
