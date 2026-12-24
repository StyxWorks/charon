package services

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/internal/network"
)

// privateNotifyPolicies are the two notification policies whose dial behaviour the refusal tests pin: the
// strict policy and the private-network policy. Both routers are checked through their own transport.
var privateNotifyPolicies = map[string]notifyAddressPolicy{
	"strict":  {},
	"private": {privateNetworks: true},
}

// TestOutboundPolicy_CloudAndLocalRefusedUnderEveryPolicy: instance metadata, link-local, transition,
// benchmarking and the ULA instance-service addresses are refused at dial under both policies, on both
// the HTTPS and the plain-HTTP branch.
func TestOutboundPolicy_CloudAndLocalRefusedUnderEveryPolicy(t *testing.T) {
	refused := []string{
		"169.254.169.254:9",
		"100.100.100.200:9",
		"169.254.1.2:9",
		"192.0.0.1:9",
		"198.18.0.1:9",
		"[fd00:ec2::254]:9",
		"[fd20:ce::254]:9",
	}
	for name, policy := range privateNotifyPolicies {
		client := notifyClientFactoryFor(policy, nil, notifyClientTimeout)(false, 0)
		for _, scheme := range []string{"https", "http"} {
			transport := notifyTransportFor(t, client, scheme)
			for _, addr := range refused {
				if !dialPolicyProbe(t, transport, addr) {
					t.Errorf("%s/%s: %s not refused at dial", name, scheme, addr)
				}
			}
		}
	}
}

// TestOutboundPolicy_PrivateRangesOpenOnlyUnderPrivatePolicy: RFC 1918 and ULA are refused by the strict
// policy and reach the dialer under the private policy.
func TestOutboundPolicy_PrivateRangesOpenOnlyUnderPrivatePolicy(t *testing.T) {
	strict := notifyClientFactoryFor(notifyAddressPolicy{}, nil, notifyClientTimeout)(false, 0)
	private := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, nil, notifyClientTimeout)(false, 0)

	for _, addr := range []string{"192.168.1.5:9", "[fd00::1]:9"} {
		if !dialPolicyProbe(t, notifyTransportFor(t, strict, "https"), addr) {
			t.Errorf("strict policy let %s through", addr)
		}
		if dialPolicyProbe(t, notifyTransportFor(t, private, "https"), addr) {
			t.Errorf("private policy refused %s", addr)
		}
	}
}

// TestOutboundPolicy_PrivateHTTPBranchRefusesPublicAtDial: even if the pre-check were skipped, the http
// branch of the private policy refuses a public literal at connect time.
func TestOutboundPolicy_PrivateHTTPBranchRefusesPublicAtDial(t *testing.T) {
	client := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, nil, notifyClientTimeout)(false, 0)
	httpTransport := notifyTransportFor(t, client, "http")
	if !dialPolicyProbe(t, httpTransport, "1.1.1.1:9") {
		t.Fatal("plain-HTTP branch dialed a public address")
	}
	if dialPolicyProbe(t, notifyTransportFor(t, client, "https"), "1.1.1.1:9") {
		t.Fatal("HTTPS branch refused a public address")
	}
}

// TestSchemeRouter_RoundTripPicksBranchByScheme drives the router with real requests. The HTTP branch
// refuses a public host at dial with ErrBlockedAddress. The HTTPS branch gets past the policy, so it fails
// later for a different reason.
func TestSchemeRouter_RoundTripPicksBranchByScheme(t *testing.T) {
	client := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, nil, notifyClientTimeout)(false, 0)

	httpReq := mustRequest(t, "http://1.1.1.1:9/")
	err := roundTripError(client.Transport, httpReq)
	if !errors.Is(err, network.ErrBlockedAddress) {
		t.Errorf("http round trip to a public address: %v, want ErrBlockedAddress", err)
	}

	httpsReq := mustRequest(t, "https://1.1.1.1:9/")
	err = roundTripError(client.Transport, httpsReq)
	if errors.Is(err, network.ErrBlockedAddress) {
		t.Errorf("https round trip to a public address refused by policy: %v", err)
	}
}

// TestSchemeRouter_UnknownSchemeIsRefused: anything other than http or https returns an error and is never
// sent.
func TestSchemeRouter_UnknownSchemeIsRefused(t *testing.T) {
	router := notifySchemeRouter{https: http.DefaultTransport, http: http.DefaultTransport}
	req := &http.Request{Method: http.MethodPost, URL: &url.URL{Scheme: "gopher", Host: "1.1.1.1:70"}}
	if err := roundTripError(router, req); err == nil {
		t.Fatal("unknown scheme was accepted")
	}
}

// TestSchemeRouter_PrivatePolicyWithoutPrivateHTTPReturnsPlainClient: when the policy does not need the
// private-only HTTP rule (strict, or the env path), the factory returns the ordinary safe client, not a
// router.
func TestSchemeRouter_PrivatePolicyWithoutPrivateHTTPReturnsPlainClient(t *testing.T) {
	for _, policy := range []notifyAddressPolicy{{}, {envAllowHTTP: true, privateNetworks: true}} {
		client := notifyClientFactoryFor(policy, nil, notifyClientTimeout)(false, 0)
		if _, ok := client.Transport.(notifySchemeRouter); ok {
			t.Errorf("policy %+v got a scheme router", policy)
		}
	}
	client := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, nil, notifyClientTimeout)(false, 0)
	if _, ok := client.Transport.(notifySchemeRouter); !ok {
		t.Error("private policy did not get the scheme router")
	}
}

func mustRequest(t *testing.T, raw string) *http.Request {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, http.NoBody)
	if err != nil {
		t.Fatalf("build request %s: %v", raw, err)
	}
	return req
}

// roundTripError sends req through rt and returns only the error. A response, when there is one, is closed
// here because the callers only check the error.
func roundTripError(rt http.RoundTripper, req *http.Request) error {
	resp, err := rt.RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	return err
}
