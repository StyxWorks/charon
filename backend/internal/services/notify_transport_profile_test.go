package services

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

// appriseTestProvider returns an Apprise row that dispatches to baseURL.
func appriseTestProvider(t *testing.T, baseURL string) models.NotificationProvider {
	t.Helper()
	return appriseDispatchProvider(t, appriseServiceConfig{BaseURL: baseURL, ConfigKey: "charon"}, "", "minimal", "")
}

// sendThroughProfile sends one test message to provider through a private-network wrapper built for guard and
// profile, and returns the send error.
func sendThroughProfile(t *testing.T, profile notifyTransportProfile, guard network.DialGuard, provider models.NotificationProvider) error {
	t.Helper()
	sender, err := buildNotifySender(provider, newNotifyTransportWrapper(notifyAddressPolicy{privateNetworks: true}, guard, profile))
	require.NoError(t, err)
	return sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})
}

// shortenAppriseTimeout sets the Apprise profile timeout for one test and restores it in cleanup. The profile is a
// package variable, so a test that calls this must not run in parallel.
func shortenAppriseTimeout(t *testing.T, timeout time.Duration) {
	t.Helper()
	prev := appriseTransportProfile.timeout
	appriseTransportProfile.timeout = timeout
	t.Cleanup(func() { appriseTransportProfile.timeout = prev })
}

// closedLoopbackAddr returns a 127.0.0.1 address that refuses connections, because nothing listens on it.
func closedLoopbackAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	return addr
}

func TestNotifyTransportProfileFor_AppriseRetriesWithinTheSendTimeout(t *testing.T) {
	assert.Equal(t, appriseTransportProfile, notifyTransportProfileFor("apprise"))
	assert.Equal(t, 30*time.Second, appriseTransportProfile.timeout)
	assert.Equal(t, notifyMaxAttempts, appriseTransportProfile.maxAttempts)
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
	assert.Equal(t, notifyMaxAttempts, defaultNotifyTransportProfile.maxAttempts)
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
// Hermes's RetryOnlyIfUnsent refuses a 503 retry whatever maxAttempts says, so the Apprise profile's
// notifyMaxAttempts does not add attempts on a 503. The 503 case is a request that may already have been delivered.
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
	apprise := func(baseURL string) models.NotificationProvider { return appriseTestProvider(t, baseURL) }
	gotify := func(baseURL string) models.NotificationProvider {
		return models.NotificationProvider{Name: "Gotify", Type: "gotify", URL: baseURL, Token: "gotify-test-token"}
	}

	assert.Equal(t, int32(1), attempts(appriseTransportProfile, apprise), "apprise, its own profile")
	assert.Equal(t, int32(1), attempts(defaultNotifyTransportProfile, apprise), "apprise, default profile")
	assert.Equal(t, int32(3), attempts(defaultNotifyTransportProfile, gotify), "gotify retries a 503 under the default profile")
}

// The service's wrapperFor applies the profile of the dispatched type. With a 100 ms Apprise timeout and a server
// that answers after 400 ms, the Apprise send times out, while gotify (10 s default timeout) succeeds.
func TestNotificationService_WrapperForAppliesTheTypeProfile(t *testing.T) {
	useTestExactLoopback(t)
	t.Setenv("CHARON_ENV", "test")
	shortenAppriseTimeout(t, 100*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(400 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	s := NewNotificationService(setupNotificationTestDB(t), nil)
	send := func(provider models.NotificationProvider) error {
		sender, err := buildNotifySender(provider, s.wrapperFor(provider.Type))
		require.NoError(t, err)
		return sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})
	}

	err := send(appriseTestProvider(t, server.URL))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "request timed out")

	gotify := models.NotificationProvider{Name: "Gotify", Type: "gotify", URL: server.URL, Token: "gotify-test-token", Template: "minimal"}
	assert.NoError(t, send(gotify))
}

// Apprise retries a 429 under the attempt budget: two rate-limited answers, then success, takes three requests.
func TestNotifyTransportWrapper_AppriseRetriesRateLimitedSends(t *testing.T) {
	useTestExactLoopback(t)

	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	require.NoError(t, sendThroughProfile(t, appriseTransportProfile, nil, appriseTestProvider(t, server.URL)))
	assert.Equal(t, int32(3), hits.Load())
}

// A failed dial is retried under the attempt budget. The dial guard runs on each dial, so the count is compared
// with a one-attempt profile instead of a fixed number.
func TestNotifyTransportWrapper_AppriseDialsThreeTimes(t *testing.T) {
	useTestExactLoopback(t)
	provider := appriseTestProvider(t, "http://"+closedLoopbackAddr(t))

	dials := func(profile notifyTransportProfile) int32 {
		var calls atomic.Int32
		guard := network.DialGuard(func(netip.AddrPort) error {
			calls.Add(1)
			return nil
		})
		_ = sendThroughProfile(t, profile, guard, provider)
		return calls.Load()
	}

	oneAttempt := notifyTransportProfile{timeout: appriseClientTimeout, maxAttempts: 1}
	single := dials(oneAttempt)
	require.NotZero(t, single, "the dial guard runs on each dial")
	assert.Equal(t, single*notifyMaxAttempts, dials(appriseTransportProfile))
}

// A timeout may mean the request was delivered, so Apprise does not retry it, even with the larger attempt budget.
func TestNotifyTransportWrapper_AppriseDoesNotRetryATimeout(t *testing.T) {
	useTestExactLoopback(t)
	shortenAppriseTimeout(t, 100*time.Millisecond)

	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		time.Sleep(400 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	require.Error(t, sendThroughProfile(t, appriseTransportProfile, nil, appriseTestProvider(t, server.URL)))
	assert.Equal(t, int32(1), hits.Load())
}
