package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestNotifyTransportProfileFor_AppriseIsOneAttemptWithinTheSendTimeout(t *testing.T) {
	assert.Equal(t, appriseTransportProfile, notifyTransportProfileFor("apprise"))
	assert.Equal(t, 30*time.Second, appriseTransportProfile.timeout)
	assert.Equal(t, 1, appriseTransportProfile.maxAttempts)
	assert.Less(t, appriseTransportProfile.timeout, 60*time.Second, "the Apprise timeout stays under the 60 s send timeout")
}

func TestNotifyTransportProfileFor_EveryOtherTypeKeepsTheDefault(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy", "webhook", "generic", "discord", "pinglet", "slack", "", " Apprise "} {
		got := notifyTransportProfileFor(providerType)
		if providerType == " Apprise " {
			assert.Equal(t, appriseTransportProfile, got, "the lookup normalises the type")
			continue
		}
		assert.Equal(t, defaultNotifyTransportProfile, got, providerType)
	}
	assert.Equal(t, 10*time.Second, defaultNotifyTransportProfile.timeout)
	assert.Equal(t, 3, defaultNotifyTransportProfile.maxAttempts)
}

// The private-only plain-HTTP client and the safe client both take the profile timeout, under either policy.
func TestNotifyClientFactoryFor_UsesTheGivenTimeout(t *testing.T) {
	for _, policy := range []notifyAddressPolicy{
		{},
		{privateNetworks: true},
		{envAllowHTTP: true},
	} {
		client := notifyClientFactoryFor(policy, nil, 30*time.Second)(false, 0)
		assert.Equal(t, 30*time.Second, client.Timeout, "policy %+v", policy)
	}

	client := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, nil, notifyClientTimeout)(false, 0)
	assert.Equal(t, notifyClientTimeout, client.Timeout, "the existing types keep their timeout")
}

// On a 503, Apprise makes one attempt under either profile, and gotify makes three under the default profile.
// The single attempt comes from Hermes's RetryOnlyIfUnsent, which refuses a 503 retry whatever maxAttempts says.
// It is not a Charon change: this commit leaves appriseTransportProfile.maxAttempts at 1.
func TestNotifyTransportWrapper_AppriseDoesOneAttemptOnServerError(t *testing.T) {
	useTestExactLoopback(t)

	// attempts dispatches one send of provider (built around the server URL) under profile and counts requests.
	attempts := func(profile notifyTransportProfile, newProvider func(baseURL string) models.NotificationProvider) int32 {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(server.Close)

		w := newNotifyTransportWrapper(notifyAddressPolicy{privateNetworks: true}, nil, profile)
		sender, err := buildNotifySender(newProvider(server.URL), w)
		require.NoError(t, err)
		_ = sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})
		return hits.Load()
	}
	apprise := func(baseURL string) models.NotificationProvider {
		return appriseDispatchProvider(t, appriseServiceConfig{BaseURL: baseURL, ConfigKey: "charon"}, "", "minimal", "")
	}
	gotify := func(baseURL string) models.NotificationProvider {
		return models.NotificationProvider{Name: "Gotify", Type: "gotify", URL: baseURL, Token: "gotify-test-token"}
	}

	assert.Equal(t, int32(1), attempts(appriseTransportProfile, apprise), "apprise, its own profile")
	assert.Equal(t, int32(1), attempts(defaultNotifyTransportProfile, apprise), "apprise, default profile")
	assert.Equal(t, int32(3), attempts(defaultNotifyTransportProfile, gotify), "gotify retries a 503 under the default profile")
}

// The service's wrapperFor applies the profile of the dispatched type: an Apprise send through the service makes
// one attempt, and a gotify send through the same service makes three.
func TestNotificationService_WrapperForAppliesTheTypeProfile(t *testing.T) {
	useTestExactLoopback(t)
	t.Setenv("CHARON_ENV", "test")

	// newProvider receives the test server's URL and returns the row to dispatch to it.
	countAttempts := func(newProvider func(baseURL string) models.NotificationProvider) int32 {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(server.Close)

		provider := newProvider(server.URL)
		s := NewNotificationService(setupNotificationTestDB(t), nil)
		sender, err := buildNotifySender(provider, s.wrapperFor(provider.Type))
		require.NoError(t, err)
		_ = sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})
		return hits.Load()
	}

	assert.Equal(t, int32(1), countAttempts(func(baseURL string) models.NotificationProvider {
		return appriseDispatchProvider(t, appriseServiceConfig{BaseURL: baseURL, ConfigKey: "charon"}, "", "minimal", "")
	}))
	assert.Equal(t, int32(3), countAttempts(func(baseURL string) models.NotificationProvider {
		return models.NotificationProvider{Type: "gotify", URL: baseURL, Template: "minimal"}
	}))
}
