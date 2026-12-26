package handlers_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// countingWebPushRoundTripper answers every push request with 201 and counts requests per endpoint, so these tests
// never reach a real push service.
type countingWebPushRoundTripper struct {
	mu     sync.Mutex
	counts map[string]int
}

func (rt *countingWebPushRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.counts[req.URL.String()]++
	return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Header: make(http.Header)}, nil
}

func (rt *countingWebPushRoundTripper) count(endpoint string) int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.counts[endpoint]
}

// setupWebPushTestHandler wires the provider handler to a service whose sends reach only the counting transport.
func setupWebPushTestHandler(t *testing.T) (http.Handler, *gorm.DB, *countingWebPushRoundTripper) {
	t.Helper()
	rt := &countingWebPushRoundTripper{counts: map[string]int{}}
	wrapper := transport.NewWrapper(
		transport.WithURLValidator(func(rawURL string, _ bool) (string, error) { return rawURL, nil }),
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithRetryPolicy(transport.RetryPolicy{MaxAttempts: 1}),
	)
	r, db := setupNotificationProviderTestWith(t, services.WithNotifyTransportWrapper(wrapper))
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.WebPushSubscription{}))
	// The caller of the Send Test requests is user 1, an enabled admin.
	require.NoError(t, db.Create(&models.User{ID: 1, UUID: "webpush-caller", Email: "webpush-caller@example.com", Role: models.RoleAdmin, Enabled: true}).Error)
	return r, db, rt
}

// storeWebPushProvider saves a provisioned Web Push row with fresh VAPID keys.
func storeWebPushProvider(t *testing.T, db *gorm.DB) models.NotificationProvider {
	t.Helper()
	pub, priv, err := webpush.GenerateVAPIDKeyPair()
	require.NoError(t, err)
	provider := models.NotificationProvider{
		ID:            "webpush-test-provider",
		Name:          "Browser Push",
		Type:          "webpush",
		Enabled:       true,
		LegacyToken:   priv,
		ServiceConfig: fmt.Sprintf(`{"vapid_public_key":%q,"vapid_subject":"mailto:ops@example.com"}`, pub),
		Template:      "minimal",
	}
	require.NoError(t, db.Create(&provider).Error)
	return provider
}

// storeWebPushDevice saves one subscribed device for userID, with a valid browser key pair.
func storeWebPushDevice(t *testing.T, db *gorm.DB, providerID, userID, endpoint string) {
	t.Helper()
	receiver, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	authSecret := make([]byte, 16)
	_, err = rand.Read(authSecret)
	require.NoError(t, err)
	sub := models.WebPushSubscription{
		ProviderID: providerID,
		UserID:     userID,
		Endpoint:   endpoint,
		P256dh:     base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()),
		LegacyAuth: base64.RawURLEncoding.EncodeToString(authSecret),
	}
	require.NoError(t, db.Create(&sub).Error)
}

func decodeProviderResponse(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

// The Send Test handler test uses caller ID 1 from setupNotificationProviderTest.
const webPushTestCallerID = "1"

func TestNotificationProviderHandler_Test_WebPushWithoutOwnDeviceAsksToSubscribe(t *testing.T) {
	r, db, _ := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)
	storeWebPushDevice(t, db, provider.ID, "someone-else", "https://push.example.net/other")

	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webpush"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	resp := decodeProviderResponse(t, w)
	assert.Equal(t, "WEBPUSH_NO_DEVICE", resp["code"])
	assert.Contains(t, resp["error"], "subscribe")
	assert.NotContains(t, w.Body.String(), "PROVIDER_CONFIG_MISSING", "a stored Web Push row has no URL and is not refused for it")
}

func TestNotificationProviderHandler_Test_WebPushSendsToCallersDeviceOnly(t *testing.T) {
	r, db, rt := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)
	const own = "https://push.example.net/own"
	const other = "https://push.example.net/other"
	storeWebPushDevice(t, db, provider.ID, webPushTestCallerID, own)
	storeWebPushDevice(t, db, provider.ID, "someone-else", other)

	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webpush"})

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "Test notification sent")
	assert.Equal(t, 1, rt.count(own))
	assert.Zero(t, rt.count(other))
}

func TestNotificationProviderHandler_Test_WebPushOutcomeUsesStoredTypeNotRequestType(t *testing.T) {
	r, db, _ := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)

	// The client claims a webhook; the stored row is Web Push, so the Web Push path answers.
	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webhook"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "WEBPUSH_NO_DEVICE")
}

func TestNotificationProviderHandler_Test_SlackWithoutURLIsNotRefusedAsMissingConfig(t *testing.T) {
	r, db, _ := setupWebPushTestHandler(t)
	stored := models.NotificationProvider{ID: "slack-no-url", Name: "Slack", Type: "slack", LegacyToken: "stored-legacy-credential-fixture", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	w := postProviderTest(t, r, map[string]any{"id": stored.ID, "type": "webhook"})

	assert.NotContains(t, w.Body.String(), "PROVIDER_CONFIG_MISSING", "Slack keeps its webhook URL as the credential, so an empty url column is complete")
}

func TestNotificationProviderHandler_Test_WebPushRefusedTemplateAnswersConfigField(t *testing.T) {
	r, db, rt := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)
	provider.Template = "custom"
	provider.Config = `{"message":"{{.Message}}"}`
	require.NoError(t, db.Save(&provider).Error)
	const own = "https://push.example.net/own"
	storeWebPushDevice(t, db, provider.ID, webPushTestCallerID, own)

	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webpush"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	resp := decodeProviderResponse(t, w)
	assert.Equal(t, "config", resp["field"])
	assert.Zero(t, rt.count(own), "a refused template sends nothing")
}

func TestNotificationProviderHandler_Test_WebPushNoDeviceCreatesNoFailureNotification(t *testing.T) {
	r, db, _ := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)

	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webpush"})

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "WEBPUSH_NO_DEVICE")
	var failures int64
	require.NoError(t, db.Model(&models.Notification{}).Where("title = ?", "Test Failed").Count(&failures).Error)
	assert.Zero(t, failures, "nothing was sent, so no Test Failed notification is created")
}

func TestNotificationProviderHandler_Test_WebPushWithoutCallerIDSendsNothing(t *testing.T) {
	signedIn, db, rt := setupWebPushTestHandler(t)
	provider := storeWebPushProvider(t, db)
	const own = "https://push.example.net/own"
	storeWebPushDevice(t, db, provider.ID, webPushTestCallerID, own)
	require.Equal(t, http.StatusOK, postProviderTest(t, signedIn, map[string]any{"id": provider.ID, "type": "webpush"}).Code)

	r := gin.New()
	r.POST("/api/v1/notifications/providers/test", handlers.NewNotificationProviderHandler(services.NewNotificationService(db, nil)).Test)
	w := postProviderTest(t, r, map[string]any{"id": provider.ID, "type": "webpush"})

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, 1, rt.count(own), "only the signed-in request was sent")
}
