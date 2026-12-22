package services

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/internal/network"
)

// notifyTransportFor returns the *http.Transport that carries scheme traffic for a notification client. A
// plain client has one transport for every scheme. A client built for the private-network policy routes
// http and https through separate transports, so the router is unwrapped for the requested scheme.
func notifyTransportFor(t *testing.T, client *http.Client, scheme string) *http.Transport {
	t.Helper()
	if router, ok := client.Transport.(notifySchemeRouter); ok {
		var branch http.RoundTripper
		switch scheme {
		case "https":
			branch = router.https
		case "http":
			branch = router.http
		default:
			t.Fatalf("unsupported scheme %q", scheme)
		}
		transport, ok := branch.(*http.Transport)
		if !ok {
			t.Fatalf("unexpected branch transport type %T", branch)
		}
		return transport
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", client.Transport)
	}
	return transport
}

// dialPolicyProbe dials addr through transport and reports whether the address
// policy refused it. An allowed address fails later (nothing listens there)
// without the policy sentinel.
func dialPolicyProbe(t *testing.T, transport *http.Transport, addr string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	conn, err := transport.DialContext(ctx, "tcp", addr)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return errors.Is(err, network.ErrBlockedAddress)
}

func TestOutboundClients_OverlayDestinations(t *testing.T) {
	clients := map[string]*http.Client{
		"uptime": newUptimeChecker(&UptimeService{}).httpClient,
		"notify": notifyClientFactoryFor(notifyAddressPolicy{envAllowHTTP: true}, nil, notifyClientTimeout)(true, 0),
	}
	for name, client := range clients {
		if dialPolicyProbe(t, notifyTransportFor(t, client, "https"), "100.64.0.1:9") {
			t.Errorf("%s: overlay address refused", name)
		}
		if !dialPolicyProbe(t, notifyTransportFor(t, client, "https"), "100.100.100.200:9") {
			t.Errorf("%s: metadata alias allowed", name)
		}
		if !dialPolicyProbe(t, notifyTransportFor(t, client, "https"), "169.254.169.254:9") {
			t.Errorf("%s: link-local allowed", name)
		}
		// Benchmarking addresses (198.18.0.0/15) are allowed for probes only, so the
		// uptime client accepts them and the notification client refuses them.
		refused := []string{"192.0.0.1:9", "[2002::1]:9", "[64:ff9b::808:808]:9"}
		if name == "notify" {
			refused = append(refused, "198.18.0.1:9")
		}
		for _, addr := range refused {
			if !dialPolicyProbe(t, notifyTransportFor(t, client, "https"), addr) {
				t.Errorf("%s: %s allowed", name, addr)
			}
		}
	}
}

func TestNotifyURLValidator_OverlayDestinations(t *testing.T) {
	t.Parallel()
	if _, err := validateNotifyDestination("http://100.64.0.1/hook", notifyAddressPolicy{envAllowHTTP: true}); err != nil {
		t.Errorf("overlay address rejected: %v", err)
	}
	if _, err := validateNotifyDestination("http://100.100.100.200/hook", notifyAddressPolicy{envAllowHTTP: true}); err == nil {
		t.Error("metadata alias accepted")
	}
	if _, err := validateNotifyDestination("http://198.18.0.1/hook", notifyAddressPolicy{envAllowHTTP: true}); err == nil {
		t.Error("benchmark-range address accepted")
	}
}
