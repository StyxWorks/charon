package services

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/internal/network"
)

// withTestLookupHost swaps the private-only HTTP resolver for one test. Tests using it must not call
// t.Parallel(): the swap is process-wide.
func withTestLookupHost(t *testing.T, answers map[string][]net.IPAddr) {
	t.Helper()
	prev := notifyLookupHost
	notifyLookupHost = func(_ context.Context, host string) ([]net.IPAddr, error) {
		return answers[host], nil
	}
	t.Cleanup(func() { notifyLookupHost = prev })
}

// literalPolicies are the four policies the literal matrix runs every URL through.
var literalPolicies = []struct {
	name   string
	policy notifyAddressPolicy
}{
	{"strict", notifyAddressPolicy{}},
	{"private", notifyAddressPolicy{privateNetworks: true}},
	{"env", notifyAddressPolicy{envAllowHTTP: true}},
	{"env+private", notifyAddressPolicy{envAllowHTTP: true, privateNetworks: true}},
}

// TestNotifyPolicyLiteralMatrix pins the allow or refuse decision for literal-IP destinations under each
// policy (spec §3.2). Literal addresses never reach DNS, so the expectations are exact.
func TestNotifyPolicyLiteralMatrix(t *testing.T) {
	// Columns: strict, private, env, env+private.
	tests := []struct {
		url  string
		want [4]bool
	}{
		{"https://192.168.1.5/hook", [4]bool{false, true, false, true}},
		{"http://192.168.1.5/hook", [4]bool{false, true, false, true}},
		{"http://[fd00::1]:8080/", [4]bool{false, true, false, true}},
		{"https://[fd00::1]:8080/", [4]bool{false, true, false, true}},
		{"http://100.64.0.1:8080/", [4]bool{false, true, true, true}},
		{"https://100.64.0.1/", [4]bool{true, true, true, true}},
		{"http://1.1.1.1/", [4]bool{false, false, true, true}},
		{"https://1.1.1.1/", [4]bool{true, true, true, true}},
		{"https://169.254.169.254/", [4]bool{false, false, false, false}},
		{"http://100.100.100.200/", [4]bool{false, false, false, false}},
		{"http://127.0.0.1:8080/", [4]bool{false, false, true, true}},
		{"http://169.254.1.2:8080/", [4]bool{false, false, false, false}},
		{"http://[fd00:ec2::254]/", [4]bool{false, false, false, false}},
		{"https://[fd00:ec2::254]/", [4]bool{false, false, false, false}},
		{"http://[fd20:ce::254]/", [4]bool{false, false, false, false}},
		{"https://[fd20:ce::254]/", [4]bool{false, false, false, false}},
		{"http://198.18.0.1/", [4]bool{false, false, false, false}},
		{"http://[fe80::1]/", [4]bool{false, false, false, false}},
		{"http://192.168.1.5:81/", [4]bool{false, false, false, true}},
		{"http://127.0.0.1:81/", [4]bool{false, false, true, true}},
	}
	for _, tt := range tests {
		for i, column := range literalPolicies {
			_, err := validateNotifyDestination(tt.url, column.policy)
			if got := err == nil; got != tt.want[i] {
				t.Errorf("%s under %s: allowed=%v, want %v (err=%v)", tt.url, column.name, got, tt.want[i], err)
			}
		}
	}
}

func TestNotifyPolicyLiteralMatrix_RejectsPlainHTTPToPublicUnderPrivatePolicy(t *testing.T) {
	_, err := validateNotifyDestination("http://1.1.1.1/hook", notifyAddressPolicy{privateNetworks: true})
	if !errors.Is(err, network.ErrBlockedAddress) {
		t.Fatalf("expected ErrBlockedAddress for plain HTTP to a public address, got %v", err)
	}
}

func TestRequirePrivateHTTPHost_AllPrivateResolutionPasses(t *testing.T) {
	withTestLookupHost(t, map[string][]net.IPAddr{
		"gotify.lan": {{IP: net.ParseIP("192.168.1.20")}, {IP: net.ParseIP("fd00::20")}},
	})
	if err := requirePrivateHTTPHost("http://gotify.lan:8080/message"); err != nil {
		t.Fatalf("all-private resolution refused: %v", err)
	}
}

func TestRequirePrivateHTTPHost_MixedResolutionIsRefused(t *testing.T) {
	withTestLookupHost(t, map[string][]net.IPAddr{
		"mixed.example": {{IP: net.ParseIP("192.168.1.20")}, {IP: net.ParseIP("93.184.216.34")}},
	})
	err := requirePrivateHTTPHost("http://mixed.example/hook")
	if !errors.Is(err, network.ErrBlockedAddress) {
		t.Fatalf("private+public resolution: expected ErrBlockedAddress, got %v", err)
	}
}

func TestRequirePrivateHTTPHost_PrivateAndLinkLocalIsRefused(t *testing.T) {
	withTestLookupHost(t, map[string][]net.IPAddr{
		"rebind.example": {{IP: net.ParseIP("192.168.1.20")}, {IP: net.ParseIP("169.254.1.2")}},
	})
	if err := requirePrivateHTTPHost("http://rebind.example/hook"); !errors.Is(err, network.ErrBlockedAddress) {
		t.Fatalf("private+link-local resolution: expected ErrBlockedAddress, got %v", err)
	}
}

func TestRequirePrivateHTTPHost_NoAddressesIsRefused(t *testing.T) {
	withTestLookupHost(t, map[string][]net.IPAddr{})
	if err := requirePrivateHTTPHost("http://empty.example/hook"); !errors.Is(err, network.ErrBlockedAddress) {
		t.Fatalf("empty resolution: expected ErrBlockedAddress, got %v", err)
	}
}

func TestRequirePrivateHTTPHost_HTTPSIsNotChecked(t *testing.T) {
	withTestLookupHost(t, map[string][]net.IPAddr{
		"public.example": {{IP: net.ParseIP("93.184.216.34")}},
	})
	if err := requirePrivateHTTPHost("https://public.example/hook"); err != nil {
		t.Fatalf("https must not run the private-only HTTP check: %v", err)
	}
}

func TestRequirePrivateHTTPHost_LookupFailureIsReturned(t *testing.T) {
	prev := notifyLookupHost
	notifyLookupHost = func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("resolver down")
	}
	t.Cleanup(func() { notifyLookupHost = prev })
	if err := requirePrivateHTTPHost("http://down.example/hook"); err == nil {
		t.Fatal("expected the lookup failure to be returned")
	}
}

func TestNotifyAddressAllowedForHTTP(t *testing.T) {
	if !notifyAddressAllowedForHTTP(net.ParseIP("192.168.1.5")) {
		t.Error("private address must be allowed for plain HTTP")
	}
	if notifyAddressAllowedForHTTP(net.ParseIP("1.1.1.1")) {
		t.Error("public address must not be allowed for plain HTTP")
	}
	if notifyAddressAllowedForHTTP(net.ParseIP("127.0.0.1")) {
		t.Error("loopback must not be allowed for plain HTTP without the test seam")
	}
}

// TestNotifyPolicy_GatewayNamesStayRefused is the regression for finding B1: a gateway name that maps to
// loopback or link-local must stay refused under the private policy, at pre-check and at dial.
func TestNotifyPolicy_GatewayNamesStayRefused(t *testing.T) {
	prev := gatewayCache.setLoad(func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("169.254.1.2")}
	})
	resetProbeAddrCaches()
	t.Cleanup(func() {
		gatewayCache.setLoad(prev)
		resetProbeAddrCaches()
	})

	policy := notifyAddressPolicy{privateNetworks: true}
	for _, raw := range []string{"http://127.0.0.1:8080/", "http://169.254.1.2:8080/"} {
		if _, err := validateNotifyDestination(raw, policy); err == nil {
			t.Errorf("pre-check accepted %s under the private policy", raw)
		}
	}

	client := notifyClientFactoryFor(policy, nil, notifyClientTimeout)(false, 0)
	for _, raw := range []string{"http://127.0.0.1:8080/", "http://169.254.1.2:8080/"} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, http.NoBody)
		if err != nil {
			cancel()
			t.Fatalf("build request: %v", err)
		}
		resp, err := client.Do(req)
		cancel()
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, network.ErrBlockedAddress) {
			t.Errorf("dial to %s under the private policy: error %v, want ErrBlockedAddress", raw, err)
		}
	}
}
