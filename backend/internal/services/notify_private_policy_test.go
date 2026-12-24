package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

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

// Same-origin redirect tests for the self-hosted Apprise client: notifyAddressPolicy{privateNetworks: true}, no
// CHARON_ENV, redirect limit 2. The redirect is a 307 to another path on the same origin, so the origin rule
// allows it, and the three tests differ only in which of Charon's checks runs on the hop.
//
// These tests swap process-wide seams (notifyTestExactAllow, notifyLookupHost), so none of them may run in parallel.

const (
	privateRedirectSendPath  = "/notify/charon"
	privateRedirectRelayPath = "/notify/charon/relay"
	privateRedirectPublicIP  = "93.184.216.34"
)

// privateHopRecorder records every request one server endpoint receives in a redirect test.
type privateHopRecorder struct {
	mu     sync.Mutex
	hits   int
	method string
	auth   string
	body   []byte
}

func (r *privateHopRecorder) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits++
	r.method = req.Method
	r.auth = req.Header.Get("Authorization")
	r.body, _ = io.ReadAll(req.Body)
}

func (r *privateHopRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits
}

// privateRedirectRig is a server that answers the send path with a 307 to the relay path and the relay path with
// 200. first records the send, target records the relay.
type privateRedirectRig struct {
	server *httptest.Server
	first  *privateHopRecorder
	target *privateHopRecorder
}

// newPrivateRedirectRig starts the rig on ln, or on a fresh 127.0.0.1 listener when ln is nil.
func newPrivateRedirectRig(t *testing.T, ln net.Listener) *privateRedirectRig {
	t.Helper()
	rig := &privateRedirectRig{first: &privateHopRecorder{}, target: &privateHopRecorder{}}
	rig.server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == privateRedirectSendPath {
			rig.first.record(r)
			http.Redirect(w, r, privateRedirectRelayPath, http.StatusTemporaryRedirect)
			return
		}
		rig.target.record(r)
		w.WriteHeader(http.StatusOK)
	}))
	if ln != nil {
		_ = rig.server.Listener.Close()
		rig.server.Listener = ln
	}
	rig.server.Start()
	t.Cleanup(rig.server.Close)
	return rig
}

// listenOnLoopbackAlias listens on 127.0.0.2. Linux routes the whole 127/8 to loopback. Elsewhere the test is
// skipped when the address is unavailable.
func listenOnLoopbackAlias(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		if runtime.GOOS != "linux" {
			t.Skipf("cannot listen on 127.0.0.2 on %s: %v", runtime.GOOS, err)
		}
		require.NoError(t, err, "127.0.0.2 must be loopback-routable on linux")
	}
	return ln
}

// useExactAllowList makes addrs exact allows for one test, the same seam the existing send tests use.
func useExactAllowList(t *testing.T, addrs ...string) {
	t.Helper()
	parsed := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		parsed = append(parsed, netip.MustParseAddr(a))
	}
	prev := notifyTestExactAllow
	notifyTestExactAllow = func() []netip.Addr { return parsed }
	t.Cleanup(func() { notifyTestExactAllow = prev })
}

// sendPrivateApprise sends one Apprise notification to baseURL through the self-hosted policy, with the production
// transport and a redirect limit of 2.
func sendPrivateApprise(t *testing.T, baseURL string) error {
	t.Helper()
	t.Setenv("CHARON_ENV", "")
	t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", "2")

	provider := appriseProviderInput()
	provider.Token = testAppriseCredential
	provider.Apprise.BaseURL = baseURL
	raw, err := json.Marshal(appriseServiceConfig{BaseURL: baseURL, ConfigKey: "charon"})
	require.NoError(t, err)
	provider.ServiceConfig = string(raw)
	provider.Template = "minimal"

	sender, err := buildNotifySender(provider, newNotifyTransportWrapper(notifyAddressPolicy{privateNetworks: true}, nil, appriseTransportProfile))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return sender.Send(ctx, notify.Message{Body: "hi", EventType: "test"})
}

// assertRedirectRefused checks the refused-hop outcome: the send fails, the server saw exactly one request in total,
// and the redirect target saw none.
func assertRedirectRefused(t *testing.T, rig *privateRedirectRig, sendErr error) {
	t.Helper()
	require.Error(t, sendErr)
	assert.Equal(t, 1, rig.first.count()+rig.target.count(), "exactly one request across both paths")
	assert.Equal(t, 0, rig.target.count(), "the redirect target must receive nothing")
}

// TestNotifyPrivatePolicy_SameOriginRedirectIsFollowed: an allowed private address is followed. The relay receives
// the same POST, body and Authorization as the first hop.
func TestNotifyPrivatePolicy_SameOriginRedirectIsFollowed(t *testing.T) {
	ln := listenOnLoopbackAlias(t)
	useExactAllowList(t, "127.0.0.2")
	rig := newPrivateRedirectRig(t, ln)

	require.NoError(t, sendPrivateApprise(t, rig.server.URL))

	require.Equal(t, 1, rig.first.count(), "the send path receives one request")
	require.Equal(t, 1, rig.target.count(), "the relay receives the redirected request once")
	assert.Equal(t, http.MethodPost, rig.target.method, "a 307 keeps the POST method")
	assert.NotEmpty(t, rig.first.auth, "the first hop carries Authorization")
	assert.Equal(t, rig.first.auth, rig.target.auth, "Authorization is kept on the same origin")
	assert.Equal(t, rig.first.body, rig.target.body, "the body is re-sent unchanged")
	assert.NotEmpty(t, rig.target.body)
}

// TestNotifyPrivatePolicy_ValidatorRefusesRedirectHop: the first hop is allowed, but when the redirect is checked the
// host resolves to a public address. Charon's URL validator refuses the hop.
func TestNotifyPrivatePolicy_ValidatorRefusesRedirectHop(t *testing.T) {
	ln := listenOnLoopbackAlias(t)
	useExactAllowList(t, "127.0.0.2")

	var rig *privateRedirectRig
	prev := notifyLookupHost
	notifyLookupHost = func(_ context.Context, _ string) ([]net.IPAddr, error) {
		if rig == nil || rig.first.count() == 0 {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.2")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP(privateRedirectPublicIP)}}, nil
	}
	t.Cleanup(func() { notifyLookupHost = prev })

	rig = newPrivateRedirectRig(t, ln)

	assertRedirectRefused(t, rig, sendPrivateApprise(t, rig.server.URL))
}

// TestNotifyPrivatePolicy_ClientHookRefusesRedirectHop: the first hop is allowed, but Charon's CheckRedirect hook
// (validateRedirectTarget) refuses a redirect to a loopback literal.
func TestNotifyPrivatePolicy_ClientHookRefusesRedirectHop(t *testing.T) {
	useExactAllowList(t, "127.0.0.1")
	rig := newPrivateRedirectRig(t, nil)

	assertRedirectRefused(t, rig, sendPrivateApprise(t, rig.server.URL))
}
