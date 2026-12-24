package services

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/styxworks/charon/backend/internal/testutil"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

func setupWebPushAdapterTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.NotificationProvider{}, &models.WebPushSubscription{}))
	// The owners of the fixture subscriptions. Dispatch only reaches owners that exist, are enabled and have management access.
	for _, id := range []uint{1, 2, 7, 8} {
		seedRecipientUser(t, db, id, models.RoleUser, true)
	}
	return db
}

// statusByEndpointRoundTripper is a fake http.RoundTripper that returns a
// configurable status code per request URL (defaulting to 200), so a test
// can drive different subscriptions in the same dispatch to different
// outcomes (success / 404 / 500) without hitting any real network
// destination. It also counts requests per URL for fan-out assertions.
type statusByEndpointRoundTripper struct {
	mu            sync.Mutex
	statusByURL   map[string]int
	requestCounts map[string]int
}

func newStatusByEndpointRoundTripper() *statusByEndpointRoundTripper {
	return &statusByEndpointRoundTripper{
		statusByURL:   map[string]int{},
		requestCounts: map[string]int{},
	}
}

func (rt *statusByEndpointRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	url := req.URL.String()
	rt.requestCounts[url]++
	status := rt.statusByURL[url]
	if status == 0 {
		status = http.StatusCreated
	}
	return &http.Response{
		StatusCode: status,
		Body:       http.NoBody,
		Header:     make(http.Header),
	}, nil
}

func (rt *statusByEndpointRoundTripper) count(url string) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.requestCounts[url]
}

func newWebPushTestWrapper(rt http.RoundTripper) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithURLValidator(func(rawURL string, _ bool) (string, error) { return rawURL, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: rt}
		}),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
}

// validSubscriberKeys generates a fresh, valid P256dh/Auth pair so a
// subscription can reach webpush.Client.Send's encryption step without
// error — mirrors Hermes's own providers/webpush test helper
// (testSubscriber, webpush_test.go), duplicated here since it's unexported.
func validSubscriberKeys(t *testing.T) (p256dh, auth string) {
	t.Helper()
	receiver, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	authSecret := make([]byte, 16)
	_, err = rand.Read(authSecret)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(authSecret)
}

func validWebPushProvider(t *testing.T) models.NotificationProvider {
	t.Helper()
	pub, priv, err := webpush.GenerateVAPIDKeyPair()
	require.NoError(t, err)
	return models.NotificationProvider{
		ID:            "provider-1",
		Name:          "Browser Push",
		Type:          "webpush",
		Enabled:       true,
		LegacyToken:   priv,
		ServiceConfig: fmt.Sprintf(`{"vapid_public_key":%q,"vapid_subject":"mailto:ops@example.com"}`, pub),
		Template:      "minimal",
	}
}

// --- extractHTTPStatusFromNotifyError ---

func TestExtractHTTPStatusFromNotifyError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantOK     bool
	}{
		{
			name:       "nil error",
			err:        nil,
			wantStatus: 0,
			wantOK:     false,
		},
		{
			name:       "status with hint, unwrapped (transport.Wrapper's own shape)",
			err:        errors.New("provider returned status 410: subscription has unsubscribed or expired"),
			wantStatus: 410,
			wantOK:     true,
		},
		{
			name:       "status without hint",
			err:        errors.New("provider returned status 404"),
			wantStatus: 404,
			wantOK:     true,
		},
		{
			name:       "wrapped by webpush.Client.Send's 'failed to send web push' prefix",
			err:        fmt.Errorf("failed to send web push: %w", errors.New("provider returned status 410: gone")),
			wantStatus: 410,
			wantOK:     true,
		},
		{
			name:       "unrelated error text",
			err:        errors.New("connection refused"),
			wantStatus: 0,
			wantOK:     false,
		},
		{
			name:       "provider request failed after retries (no status embedded)",
			err:        errors.New("provider request failed after retries: connection reset"),
			wantStatus: 0,
			wantOK:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, ok := extractHTTPStatusFromNotifyError(tt.err)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantStatus, status)
		})
	}
}

// --- dispatchWebPushViaNotify: guard-clause paths ---

func TestDispatchWebPushViaNotify_MalformedServiceConfigLogsAndReturns(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush", LegacyToken: "priv", ServiceConfig: "not-json"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/a", P256dh: "x", LegacyAuth: "y"}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	// Must not panic; must not touch the subscription row.
	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	assert.Equal(t, 0, rt.count("https://push.example.net/a"), "no HTTP request should be sent for a malformed service config")
}

func TestDispatchWebPushViaNotify_MissingVAPIDFieldsLogsAndReturns(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{
		ID: "p1", Type: "webpush", LegacyToken: "", // missing private key
		ServiceConfig: `{"vapid_public_key":"BN...","vapid_subject":"mailto:ops@example.com"}`,
	}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/b", P256dh: "x", LegacyAuth: "y"}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	assert.Equal(t, 0, rt.count("https://push.example.net/b"))
}

func TestDispatchWebPushViaNotify_NoSubscriptionsIsNoop(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	// Should return cleanly with zero subscription rows and no HTTP calls.
	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)
}

// --- dispatchWebPushViaNotify: fan-out ---

func TestDispatchWebPushViaNotify_FansOutToEverySubscription(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dhA, authA := validSubscriberKeys(t)
	p256dhB, authB := validSubscriberKeys(t)
	subA := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/subA", P256dh: p256dhA, LegacyAuth: authA, FailureCount: 3}
	subB := models.WebPushSubscription{ProviderID: provider.ID, UserID: "2", Endpoint: "https://push.example.net/subB", P256dh: p256dhB, LegacyAuth: authB}
	require.NoError(t, db.Create(&subA).Error)
	require.NoError(t, db.Create(&subB).Error)

	rt := newStatusByEndpointRoundTripper() // both default to 201 (success)
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	assert.Equal(t, 1, rt.count(subA.Endpoint))
	assert.Equal(t, 1, rt.count(subB.Endpoint))

	var reloadedA, reloadedB models.WebPushSubscription
	require.NoError(t, db.First(&reloadedA, "id = ?", subA.ID).Error)
	require.NoError(t, db.First(&reloadedB, "id = ?", subB.ID).Error)
	assert.Equal(t, 0, reloadedA.FailureCount, "successful send resets FailureCount")
	assert.False(t, reloadedA.LastSeenAt.IsZero())
	assert.False(t, reloadedB.LastSeenAt.IsZero())
}

func TestDispatchWebPushViaNotify_Prunes404And410Immediately(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh404, auth404 := validSubscriberKeys(t)
	p256dh410, auth410 := validSubscriberKeys(t)
	sub404 := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/gone404", P256dh: p256dh404, LegacyAuth: auth404}
	sub410 := models.WebPushSubscription{ProviderID: provider.ID, UserID: "2", Endpoint: "https://push.example.net/gone410", P256dh: p256dh410, LegacyAuth: auth410}
	require.NoError(t, db.Create(&sub404).Error)
	require.NoError(t, db.Create(&sub410).Error)

	rt := newStatusByEndpointRoundTripper()
	rt.statusByURL[sub404.Endpoint] = http.StatusNotFound
	rt.statusByURL[sub410.Endpoint] = http.StatusGone
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("provider_id = ?", provider.ID).Count(&count).Error)
	assert.Equal(t, int64(0), count, "both 404 and 410 subscriptions should be pruned")
}

func TestDispatchWebPushViaNotify_NonGoneFailureIncrementsFailureCountBelowThreshold(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/flaky", P256dh: p256dh, LegacyAuth: auth, FailureCount: 3}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	rt.statusByURL[sub.Endpoint] = http.StatusInternalServerError
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Equal(t, 4, reloaded.FailureCount)
	require.NotNil(t, reloaded.LastFailureAt)
}

func TestDispatchWebPushViaNotify_PrunesAtMaxConsecutiveFailures(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/dying", P256dh: p256dh, LegacyAuth: auth, FailureCount: webpushMaxConsecutiveFailures - 1}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	rt.statusByURL[sub.Endpoint] = http.StatusInternalServerError
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	var count int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Where("id = ?", sub.ID).Count(&count).Error)
	assert.Equal(t, int64(0), count, "subscription should be pruned once FailureCount reaches the max threshold")
}

// --- recordWebPushSendResult: direct unit coverage of the branch logic ---

func TestRecordWebPushSendResult_SuccessResetsFailureCount(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/ok", P256dh: "x", LegacyAuth: "y", FailureCount: 5}
	require.NoError(t, db.Create(&sub).Error)

	svc := NewNotificationService(db, nil)
	svc.recordWebPushSendResult("Web Push test", sub, nil)

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Equal(t, 0, reloaded.FailureCount)
	assert.WithinDuration(t, time.Now(), reloaded.LastSeenAt, 5*time.Second)
}

func TestExtractHTTPStatusFromNotifyError_UnparsableNumberIsNotOK(t *testing.T) {
	// A status string wide enough to overflow int (still matches \d+, but
	// strconv.Atoi fails) exercises the defensive fallback branch.
	status, ok := extractHTTPStatusFromNotifyError(errors.New("provider returned status 99999999999999999999"))
	assert.False(t, ok)
	assert.Equal(t, 0, status)
}

func TestDispatchWebPushViaNotify_SubscriptionLoadErrorLogsAndReturns(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	// Drop the table out from under the query to force a DB error on the
	// subscriptions Find call, without panicking the dispatch path.
	require.NoError(t, db.Migrator().DropTable(&models.WebPushSubscription{}))

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)
}

func TestRecordWebPushSendResult_DBErrorsAreLoggedNotPanicked(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/closed", P256dh: "x", LegacyAuth: "y", FailureCount: webpushMaxConsecutiveFailures - 1}
	require.NoError(t, db.Create(&sub).Error)

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	svc := NewNotificationService(db, nil)

	// Each branch's DB write now fails (connection closed) — all must be
	// logged, never panicked.
	assert.NotPanics(t, func() { svc.recordWebPushSendResult("Web Push test", sub, nil) })
	assert.NotPanics(t, func() {
		svc.recordWebPushSendResult("Web Push test", sub, errors.New("provider returned status 410: gone"))
	})
	assert.NotPanics(t, func() {
		svc.recordWebPushSendResult("Web Push test", sub, errors.New("provider returned status 500"))
	})
	lowFailureSub := sub
	lowFailureSub.FailureCount = 0
	assert.NotPanics(t, func() {
		svc.recordWebPushSendResult("Web Push test", lowFailureSub, errors.New("provider returned status 500"))
	})
}

func TestRecordWebPushSendResult_AmbiguousFailureNoStatusStillCountsAsFailure(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := models.NotificationProvider{ID: "p1", Type: "webpush"}
	require.NoError(t, db.Create(&provider).Error)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/ambiguous", P256dh: "x", LegacyAuth: "y"}
	require.NoError(t, db.Create(&sub).Error)

	svc := NewNotificationService(db, nil)
	svc.recordWebPushSendResult("Web Push test", sub, errors.New("outbound request failed: connection refused"))

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Equal(t, 1, reloaded.FailureCount)
}

// --- dispatchWebPushViaNotify: private destinations ---

// A Web Push subscription on a private address is refused through the real dispatch path (no transport override)
// even with the private-destinations setting on. Web Push is a public-service type, so it keeps the strict policy.
// If the adapter's provider type string drifted from "webpush", the self-hosted policy would apply here instead.
func TestDispatchWebPushViaNotify_PrivateEndpointRefusedWithSettingOn(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://192.168.1.5/push/sub", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	svc := NewNotificationService(db, nil)
	storePrivateDestinationsSetting(t, svc, "true")
	hook := captureWebPushLogs(t)

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	var reloaded models.WebPushSubscription
	require.NoError(t, db.First(&reloaded, "id = ?", sub.ID).Error)
	assert.Equal(t, 1, reloaded.FailureCount, "the refused send is recorded as an ordinary failure")
	assert.True(t, webPushLogMentions(hook, "destination URL validation failed"), "refusal must come from the URL validator, not from a dial")
}

// captureWebPushLogs attaches a test hook to the shared logger and detaches it when the test ends.
func captureWebPushLogs(t *testing.T) *logtest.Hook {
	t.Helper()
	lg := logger.Log().Logger
	original := make(logrus.LevelHooks, len(lg.Hooks))
	for level, hooks := range lg.Hooks {
		original[level] = append([]logrus.Hook(nil), hooks...)
	}
	hook := logtest.NewLocal(lg)
	t.Cleanup(func() { lg.ReplaceHooks(original) })
	return hook
}

func webPushLogMentions(hook *logtest.Hook, substr string) bool {
	for _, entry := range hook.AllEntries() {
		if v, ok := entry.Data[logrus.ErrorKey]; ok {
			if err, isErr := v.(error); isErr && strings.Contains(err.Error(), substr) {
				return true
			}
		}
	}
	return false
}

// --- render and validation failures are not device failures ---

// setupTemplateFailingWebPush returns a provider with the given custom template and one subscription that already
// has webpushMaxConsecutiveFailures-1 failures, so any counted failure would prune it.
func setupTemplateFailingWebPush(t *testing.T, template string) (*gorm.DB, models.NotificationProvider, models.WebPushSubscription, *statusByEndpointRoundTripper) {
	t.Helper()
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	provider.Template = "custom"
	provider.Config = template
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/device", P256dh: p256dh, LegacyAuth: auth, FailureCount: webpushMaxConsecutiveFailures - 1}
	require.NoError(t, db.Create(&sub).Error)
	return db, provider, sub, newStatusByEndpointRoundTripper()
}

func requireSubscriptionUntouched(t *testing.T, db *gorm.DB, sub models.WebPushSubscription, rt *statusByEndpointRoundTripper) {
	t.Helper()
	var stored models.WebPushSubscription
	require.NoError(t, db.First(&stored, "id = ?", sub.ID).Error, "the subscription is not pruned")
	assert.Equal(t, sub.FailureCount, stored.FailureCount, "no failure is counted for a render or validation error")
	assert.Zero(t, rt.count(sub.Endpoint), "no request is made for a payload that does not render")
}

func TestDispatchWebPushViaNotify_RenderErrorDoesNotCountAsDeviceFailure(t *testing.T) {
	db, provider, sub, rt := setupTemplateFailingWebPush(t, `{"text": {{.Message}}}`)
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))
	hook := captureWebPushLogs(t)

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	requireSubscriptionUntouched(t, db, sub, rt)
	assert.True(t, webPushLogHasReason(hook, webPushPayloadRefusedReason), "the fixed reason is logged")
}

func TestDispatchWebPushViaNotify_OversizePayloadDoesNotCountAsDeviceFailure(t *testing.T) {
	pad := strings.Repeat("x", webpush.MaxPlaintextSize)
	db, provider, sub, rt := setupTemplateFailingWebPush(t, `{"message": {{toJSON .Message}}, "pad": "`+pad+`"}`)
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	requireSubscriptionUntouched(t, db, sub, rt)
}

// webPushLogHasReason reports whether an entry carries reason as its fixed reason field.
func webPushLogHasReason(hook *logtest.Hook, reason string) bool {
	for _, entry := range hook.AllEntries() {
		if got, _ := entry.Data["reason"].(string); got == reason {
			return true
		}
	}
	return false
}
