package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/hermes/transport"
)

// thisMachineCGNATAddr is a Tailscale-style CGNAT address that each test declares as this machine.
const thisMachineCGNATAddr = "100.100.1.2"

// caddyOnlyReservedGuard returns a guard that reserves only the Caddy admin port and never expires its cache.
func caddyOnlyReservedGuard(queries *int) *ReservedListenerGuard {
	now := time.Unix(1000, 0)
	return guardWithClock(&now, func(*gorm.DB) (map[int]struct{}, error) {
		if queries != nil {
			*queries++
		}
		return map[int]struct{}{caddyAdminAPIPort: {}}, nil
	})
}

func TestNotifyPoliciesRefuseThisMachineOnReservedPort(t *testing.T) {
	setHostSideAddrs(t, thisMachineCGNATAddr)
	guard := caddyOnlyReservedGuard(nil)
	addr := thisMachineCGNATAddr + ":" + strconv.Itoa(caddyAdminAPIPort)

	policies := map[string]notifyAddressPolicy{
		"strict":  {},
		"private": {privateNetworks: true},
		"env":     {envAllowHTTP: true},
	}
	for name, policy := range policies {
		t.Run(name, func(t *testing.T) {
			client := notifyClientFactoryFor(policy, guard.Check, notifyClientTimeout)(false, 0)
			assert.True(t, dialPolicyProbe(t, notifyTransportFor(t, client, "https"), addr),
				"this machine on a Charon-reserved port must be refused")
		})
	}
}

func TestNotifyWrapperRefusesThisMachineOnReservedPort(t *testing.T) {
	setHostSideAddrs(t, thisMachineCGNATAddr)
	guard := caddyOnlyReservedGuard(nil)
	wrapper := newNotifyTransportWrapper(notifyAddressPolicy{}, guard.Check, defaultNotifyTransportProfile)

	_, err := wrapper.Send(context.Background(), transport.Request{
		URL:  "https://" + thisMachineCGNATAddr + ":" + strconv.Itoa(caddyAdminAPIPort) + "/hook",
		Body: []byte(`{"message":"hi"}`),
	})
	require.Error(t, err)
}

func TestNotifyEphemeralHTTPTestPortStillPasses(t *testing.T) {
	t.Setenv("CHARON_ENV", "test")
	t.Setenv("CHARON_NOTIFY_ALLOW_HTTP", "")
	t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", "")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	guard := caddyOnlyReservedGuard(nil)
	wrapper := newNotifyTransportWrapper(resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), false, false), guard.Check, defaultNotifyTransportProfile)
	result, err := wrapper.Send(context.Background(), transport.Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hi"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, result.StatusCode)
}

func TestNotifyPublicDestinationMakesNoReservedPortQuery(t *testing.T) {
	setHostSideAddrs(t)
	queries := 0
	guard := caddyOnlyReservedGuard(&queries)

	require.NoError(t, guard.Check(netip.MustParseAddrPort("1.1.1.1:443")))
	assert.Zero(t, queries, "a public destination must not query the reserved-port set")
}

func TestNotifyServiceWrapperForPassesReservedGuard(t *testing.T) {
	setHostSideAddrs(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	port := netip.MustParseAddrPort(server.Listener.Addr().String()).Port()

	now := time.Unix(1000, 0)
	s := NewNotificationService(nil, nil)
	s.envAllowHTTP = true
	s.reservedGuard = guardWithClock(&now, func(*gorm.DB) (map[int]struct{}, error) {
		return map[int]struct{}{int(port): {}}, nil
	})

	_, err := s.wrapperFor("gotify").Send(context.Background(), transport.Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hi"}`),
	})
	require.Error(t, err, "the service's reserved guard must refuse this machine on a reserved port")
}
