package network

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

// TestIsPrivateNetwork pins the private-network classification used by the notification opt-in. The
// cloud instance-service addresses inside the ULA range must stay false.
func TestIsPrivateNetwork(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want bool
	}{
		{name: "rfc1918 10/8", ip: "10.1.2.3", want: true},
		{name: "rfc1918 172.16/12", ip: "172.16.0.1", want: true},
		{name: "rfc1918 192.168/16", ip: "192.168.1.5", want: true},
		{name: "ula", ip: "fd00::1", want: true},
		{name: "cgnat tailscale", ip: "100.64.0.1", want: true},
		{name: "ipv4 mapped rfc1918", ip: "::ffff:192.168.1.5", want: true},
		{name: "loopback v4", ip: "127.0.0.1", want: false},
		{name: "loopback v6", ip: "::1", want: false},
		{name: "metadata v4", ip: "169.254.169.254", want: false},
		{name: "link-local v4", ip: "169.254.1.2", want: false},
		{name: "cgnat metadata alias", ip: "100.100.100.200", want: false},
		{name: "aws instance service ula", ip: "fd00:ec2::254", want: false},
		{name: "gcp instance metadata ula", ip: "fd20:ce::254", want: false},
		{name: "link-local v6", ip: "fe80::1", want: false},
		{name: "public", ip: "8.8.8.8", want: false},
		{name: "benchmarking", ip: "198.18.0.1", want: false},
		{name: "multicast", ip: "224.0.0.1", want: false},
		{name: "unspecified", ip: "0.0.0.0", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPrivateNetwork(net.ParseIP(tt.ip)); got != tt.want {
				t.Errorf("IsPrivateNetwork(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
	if IsPrivateNetwork(nil) {
		t.Error("IsPrivateNetwork(nil) = true, want false")
	}
}

// TestRequirePrivateNetwork covers the dial-time guard on literal destinations.
func TestRequirePrivateNetwork(t *testing.T) {
	guard := RequirePrivateNetwork(nil)
	refused := []string{
		"1.1.1.1:80",
		"127.0.0.1:80",
		"169.254.1.2:80",
		"[fd00:ec2::254]:80",
		"[fd20:ce::254]:80",
		"169.254.169.254:80",
		"100.100.100.200:80",
	}
	for _, addr := range refused {
		dest := netip.MustParseAddrPort(addr)
		if err := guard(dest); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("guard(%s) = %v, want ErrBlockedAddress", addr, err)
		}
	}
	allowed := []string{"192.168.1.5:80", "10.0.0.1:80", "[fd00::1]:80", "100.64.0.1:80"}
	for _, addr := range allowed {
		if err := guard(netip.MustParseAddrPort(addr)); err != nil {
			t.Errorf("guard(%s) = %v, want nil", addr, err)
		}
	}
}

// TestRequirePrivateNetwork_ExactAllow checks that an exact address from the allow function passes even
// when it is outside the private ranges, and that the allow function is read on every call.
func TestRequirePrivateNetwork_ExactAllow(t *testing.T) {
	allowed := []netip.Addr{}
	guard := RequirePrivateNetwork(func() []netip.Addr { return allowed })

	loopback := netip.MustParseAddrPort("127.0.0.1:8080")
	if err := guard(loopback); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("loopback before exact allow = %v, want ErrBlockedAddress", err)
	}
	allowed = []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	if err := guard(loopback); err != nil {
		t.Errorf("loopback after exact allow = %v, want nil", err)
	}
	if err := guard(netip.MustParseAddrPort("169.254.1.2:8080")); !errors.Is(err, ErrBlockedAddress) {
		t.Errorf("link-local with unrelated exact allow = %v, want ErrBlockedAddress", err)
	}
}

// withTestLookup swaps the package resolver for the duration of one test. Tests using it must not call
// t.Parallel(): the swap is process-wide.
func withTestLookup(t *testing.T, answers map[string][]net.IPAddr) {
	t.Helper()
	prev := lookupIPAddr
	lookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		return answers[host], nil
	}
	t.Cleanup(func() { lookupIPAddr = prev })
}

// TestRequirePrivateNetwork_MixedResolution drives a real safe client through the dialer with a name
// that resolves to both a private and a public address. The dial guard must refuse the whole request,
// not only the address the dialer happens to pick. The test never reaches the network because every
// refusal happens before connect.
func TestRequirePrivateNetwork_MixedResolution(t *testing.T) {
	withTestLookup(t, map[string][]net.IPAddr{
		// Private address first: the dialer would pick it and pass the guard unless every address is checked.
		"mixed-public.test": {{IP: net.ParseIP("192.168.1.5")}, {IP: net.ParseIP("1.1.1.1")}},
		"mixed-link.test":   {{IP: net.ParseIP("192.168.1.5")}, {IP: net.ParseIP("169.254.1.2")}},
	})

	client := NewSafeHTTPClient(
		WithTimeout(2*time.Second),
		WithAllowRFC1918(),
		WithAllowCGNAT(),
		WithDialGuard(RequirePrivateNetwork(nil)),
	)
	for _, host := range []string{"mixed-public.test", "mixed-link.test"} {
		resp, err := client.Get("http://" + host + ":9/")
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: error = %v, want ErrBlockedAddress", host, err)
		}
	}
}

// TestRequirePrivateNetwork_AllPrivateResolutionPassesGuard checks the guard half of a name that resolves
// only to private addresses: the guard itself must not refuse any of them.
func TestRequirePrivateNetwork_AllPrivateResolutionPassesGuard(t *testing.T) {
	guard := RequirePrivateNetwork(nil)
	for _, addr := range []string{"192.168.1.5:9", "10.0.0.7:9", "[fd00::7]:9"} {
		if err := guard(netip.MustParseAddrPort(addr)); err != nil {
			t.Errorf("guard(%s) = %v, want nil", addr, err)
		}
	}
}
