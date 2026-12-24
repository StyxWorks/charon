package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// setWebPushTestLimitsForTest shortens the Send Test limits for one test and restores them afterwards.
func setWebPushTestLimitsForTest(t *testing.T, total, device time.Duration) {
	t.Helper()
	prevTotal, prevDevice := webPushTestTotalTimeout.Load(), webPushTestDeviceTimeout.Load()
	webPushTestTotalTimeout.Store(total)
	webPushTestDeviceTimeout.Store(device)
	t.Cleanup(func() {
		webPushTestTotalTimeout.Store(prevTotal)
		webPushTestDeviceTimeout.Store(prevDevice)
	})
}

// hangingEndpointRoundTripper answers the healthy endpoints like statusByEndpointRoundTripper, and blocks every request
// to a hanging endpoint until the request's context ends. It counts the hanging requests too.
type hangingEndpointRoundTripper struct {
	*statusByEndpointRoundTripper
	hang map[string]bool
}

func (rt hangingEndpointRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	url := req.URL.String()
	if !rt.hang[url] {
		return rt.statusByEndpointRoundTripper.RoundTrip(req)
	}
	rt.mu.Lock()
	rt.requestCounts[url]++
	rt.mu.Unlock()
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestTestWebPushProvider_HangingDeviceDoesNotStopTheHealthyOne(t *testing.T) {
	setWebPushTestLimitsForTest(t, 2*time.Second, 50*time.Millisecond)
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	hangP256dh, hangAuth := validSubscriberKeys(t)
	okP256dh, okAuth := validSubscriberKeys(t)
	hanging := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/hang", P256dh: hangP256dh, LegacyAuth: hangAuth}
	healthy := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/ok", P256dh: okP256dh, LegacyAuth: okAuth}
	require.NoError(t, db.Create(&hanging).Error)
	require.NoError(t, db.Create(&healthy).Error)

	rt := hangingEndpointRoundTripper{statusByEndpointRoundTripper: newStatusByEndpointRoundTripper(), hang: map[string]bool{hanging.Endpoint: true}}
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.NoError(t, svc.TestWebPushProvider(context.Background(), provider, "7"), "the healthy device accepts the test")
	assert.Equal(t, 1, rt.count(hanging.Endpoint), "the unresponsive device is tried, and cut off by its own limit")
	assert.Equal(t, 1, rt.count(healthy.Endpoint), "the healthy device is still tried")

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", hanging.ID).Error)
	assert.Zero(t, reloaded.FailureCount, "a test send cut off by the test limit is not a device failure")
}

func TestTestWebPushProvider_NoDeviceAnsweringInTimeIsATimeout(t *testing.T) {
	setWebPushTestLimitsForTest(t, 2*time.Second, 50*time.Millisecond)
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/stuck", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := hangingEndpointRoundTripper{statusByEndpointRoundTripper: newStatusByEndpointRoundTripper(), hang: map[string]bool{sub.Endpoint: true}}
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")
	require.ErrorIs(t, err, ErrWebPushTestTimedOut)
	assert.False(t, errors.Is(err, ErrWebPushNoDevice))

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Zero(t, reloaded.FailureCount)
}

func TestTestWebPushProvider_TotalLimitEndingBeforeDevicesAnswerIsATimeout(t *testing.T) {
	setWebPushTestLimitsForTest(t, 50*time.Millisecond, 2*time.Second)
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/slow", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := hangingEndpointRoundTripper{statusByEndpointRoundTripper: newStatusByEndpointRoundTripper(), hang: map[string]bool{sub.Endpoint: true}}
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.ErrorIs(t, svc.TestWebPushProvider(context.Background(), provider, "7"), ErrWebPushTestTimedOut)

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Zero(t, reloaded.FailureCount)
}

func TestTestWebPushProvider_GoneDevicePrunedDuringTestSend(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			db := setupWebPushAdapterTestDB(t)
			provider := validWebPushProvider(t)
			require.NoError(t, db.Create(&provider).Error)

			p256dh, auth := validSubscriberKeys(t)
			sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/gone", P256dh: p256dh, LegacyAuth: auth, FailureCount: 3}
			require.NoError(t, db.Create(&sub).Error)

			rt := newStatusByEndpointRoundTripper()
			rt.statusByURL[sub.Endpoint] = status
			svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

			err := svc.TestWebPushProvider(context.Background(), provider, "7")
			require.Error(t, err)
			assert.ErrorContains(t, err, fmt.Sprintf("provider returned status %d", status))

			var count int64
			require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("id = ?", sub.ID).Count(&count).Error)
			assert.Zero(t, count, "the device the push service reports gone is removed by the test send")
		})
	}
}

func TestTestWebPushProvider_UnreadableDeviceSecretIsCredentialUnreadable(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, _ := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "7", Endpoint: "https://push.example.net/locked", P256dh: p256dh, AuthEnc: "not-a-ciphertext", SubscriptionKeyVersion: 1, FailureCount: 2}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "7")
	require.ErrorIs(t, err, ErrProviderCredentialUnreadable)
	assert.Zero(t, rt.count(sub.Endpoint), "a device whose secret cannot be opened is not sent to")

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Equal(t, 2, reloaded.FailureCount, "an unreadable secret does not count as a device failure")
}
