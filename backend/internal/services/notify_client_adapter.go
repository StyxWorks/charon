package services

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/hermes/transport"
)

// notifyClientTimeout is the outbound HTTP timeout used for every extracted
// notify-module provider dispatch. Matches the timeout the old
// internal/notifications.HTTPWrapper used before extraction (§3.2 Seam 1 of
// docs/plans/notifications_extraction_spec.md).
const notifyClientTimeout = 10 * time.Second

// appriseClientTimeout stays under the 60 s notificationSendTimeout. An Apprise server holds the request until
// every destination of the fan-out has been tried, so the default 10 s would cut off a healthy slow delivery.
const appriseClientTimeout = 30 * time.Second

// notifyMaxAttempts is the attempt budget per send for every provider type.
const notifyMaxAttempts = 3

// notifyTransportProfile is the timeout and retry budget for one provider type's dispatch.
type notifyTransportProfile struct {
	timeout     time.Duration
	maxAttempts int
}

// defaultNotifyTransportProfile is the budget every provider type had before per-type profiles: 10 s, 3 attempts.
var defaultNotifyTransportProfile = notifyTransportProfile{timeout: notifyClientTimeout, maxAttempts: notifyMaxAttempts}

// appriseTransportProfile uses the longer appriseClientTimeout because Apprise's /notify answers only after its
// whole fan-out has finished. Its retries are safe because Hermes (v0.6.2) sets RetryOnlyIfUnsent on Apprise
// requests, so a retry happens only after a failed dial or an HTTP 429. A timeout or 5xx, where the request may
// already have been delivered, is never repeated, so raising maxAttempts cannot duplicate alerts on those.
var appriseTransportProfile = notifyTransportProfile{timeout: appriseClientTimeout, maxAttempts: notifyMaxAttempts}

// notifyTransportProfileFor returns the dispatch profile for providerType. Only Apprise differs from the default.
func notifyTransportProfileFor(providerType string) notifyTransportProfile {
	if normalizeProviderType(providerType) == appriseProviderType {
		return appriseTransportProfile
	}
	return defaultNotifyTransportProfile
}

// resolveNotifyAllowHTTP determines whether outbound notification dispatch
// via the extracted notify module may use plain HTTP (and connect to
// localhost/private destinations) instead of requiring HTTPS.
//
// This is a deliberate, documented replacement for the old
// internal/notifications.allowNotifyHTTPOverride, which auto-allowed HTTP
// whenever os.Args[0] ended in ".test" (i.e. whenever the process was a
// compiled `go test` binary, regardless of any env var). That binary-name
// sniffing was flagged as a code smell in the extraction spec (§3.7) because
// it is implicit-environment coupling: a Go test binary is not, by itself, a
// declaration of intent to disable HTTPS enforcement.
//
// The replacement resolution is explicit and env-var-driven:
//
//   - CHARON_ENV=test auto-allows HTTP unconditionally, mirroring what the
//     ".test" suffix check was actually trying to achieve (frictionless
//     httptest.Server-backed unit tests) — but as an explicit opt-in test
//     setups declare via CHARON_ENV rather than something inferred from the
//     compiled binary's name. Test setup that relied on the old implicit
//     detection must set CHARON_ENV=test explicitly once this adapter is
//     wired into production dispatch (a later cutover phase, not this one).
//   - Outside of CHARON_ENV=test, behavior is unchanged from the old logic's
//     second branch: HTTP requires an explicit operator opt-in via
//     CHARON_NOTIFY_ALLOW_HTTP=true (env var name kept for backward
//     compatibility with existing deployments) AND CHARON_ENV set to
//     "development" or "test".
func resolveNotifyAllowHTTP() bool {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("CHARON_ENV")))
	if env == "test" {
		return true
	}

	allowHTTP := strings.EqualFold(strings.TrimSpace(os.Getenv("CHARON_NOTIFY_ALLOW_HTTP")), "true")
	if !allowHTTP {
		return false
	}
	return env == "development" || env == "test"
}

// resolveNotifyMaxRedirects reads CHARON_NOTIFY_MAX_REDIRECTS, clamping the
// result to [0, 5]. Mirrors the old internal/notifications.notifyMaxRedirects
// exactly (same env var name and clamping behavior, for backward
// compatibility with existing deployments).
func resolveNotifyMaxRedirects() int {
	raw := strings.TrimSpace(os.Getenv("CHARON_NOTIFY_MAX_REDIRECTS"))
	if raw == "" {
		return 0
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	if value < 0 {
		return 0
	}
	if value > 5 {
		return 5
	}
	return value
}

// notifyClientFactoryFor returns the transport.ClientFactory for policy, backed by Charon's SSRF-safe
// HTTP client (internal/network) — Seam 1 of the extraction spec (§3.2). Hermes passes its own allowHTTP
// argument, which is ignored because the policy is fixed for the dispatch. guard, when non-nil, refuses
// literal destinations on top of the policy (the reserved-port check on this machine).
func notifyClientFactoryFor(policy notifyAddressPolicy, guard network.DialGuard, timeout time.Duration) transport.ClientFactory {
	return func(_ bool, maxRedirects int) *http.Client {
		base := network.NewSafeHTTPClient(notifyClientOptions(policy, guard, maxRedirects, timeout)...)
		if !policy.requiresPrivateForHTTP() {
			return base
		}
		// Plain HTTP gets its own transport whose dial guard refuses any connected address that is not
		// private. The pre-check alone could be defeated by DNS changing between check and connect.
		httpOpts := append(notifyClientOptions(policy, guard, maxRedirects, timeout),
			network.WithDialGuard(network.RequirePrivateNetwork(notifyTestExactAllow)))
		privateOnly := network.NewSafeHTTPClient(httpOpts...)
		return &http.Client{
			Timeout:       timeout,
			Transport:     notifySchemeRouter{https: base.Transport, http: privateOnly.Transport},
			CheckRedirect: base.CheckRedirect,
		}
	}
}

// notifyClientOptions is the option list for one safe client under policy, with the reserved-port guard.
func notifyClientOptions(policy notifyAddressPolicy, guard network.DialGuard, maxRedirects int, timeout time.Duration) []network.Option {
	opts := []network.Option{
		network.WithTimeout(timeout),
		network.WithMaxRedirects(maxRedirects),
	}
	opts = append(opts, policy.clientOptions()...)
	if guard != nil {
		opts = append(opts, network.WithDialGuard(guard))
	}
	return opts
}

// notifySchemeRouter sends https requests through the base transport and http requests through the
// private-only transport. Any other scheme is refused.
type notifySchemeRouter struct {
	https http.RoundTripper
	http  http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (r notifySchemeRouter) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Scheme {
	case "https":
		return r.https.RoundTrip(req)
	case "http":
		return r.http.RoundTrip(req)
	default:
		return nil, fmt.Errorf("notify client adapter: unsupported scheme %q", req.URL.Scheme)
	}
}

// notifyLookupHost resolves a host for the private-only HTTP check. It is a package variable so unit tests
// can supply mixed-resolution answers; production uses network.LookupHostIPs.
var notifyLookupHost = network.LookupHostIPs

// notifyPrivateCheckLookupTimeout bounds the DNS lookup of the private-only HTTP check.
const notifyPrivateCheckLookupTimeout = 3 * time.Second

// requirePrivateHTTPHost enforces the plain-HTTP rule on the pre-check: when rawURL uses http, every address
// the host resolves to must be private. A single public address refuses the whole destination.
func requirePrivateHTTPHost(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse destination URL: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "http") {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyPrivateCheckLookupTimeout)
	defer cancel()
	addrs, err := notifyLookupHost(ctx, parsed.Hostname())
	if err != nil {
		return fmt.Errorf("resolve destination host: %w", err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("resolve destination host: no addresses: %w", network.ErrBlockedAddress)
	}
	for _, addr := range addrs {
		if !notifyAddressAllowedForHTTP(addr.IP) {
			return fmt.Errorf("plain http is allowed only to private network addresses: %w", network.ErrBlockedAddress)
		}
	}
	return nil
}

// notifyAddressAllowedForHTTP reports whether one resolved address may carry plain HTTP: a private address,
// or an exact test-seam address.
func notifyAddressAllowedForHTTP(ip net.IP) bool {
	if network.IsPrivateNetwork(ip) {
		return true
	}
	if notifyTestExactAllow == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.WithZone("").Unmap()
	for _, allowed := range notifyTestExactAllow() {
		if allowed.WithZone("").Unmap() == addr {
			return true
		}
	}
	return false
}

// notifyURLValidatorFor returns the transport.URLValidator for policy, backed by Charon's SSRF-safe URL
// validation (internal/security) — Seam 2 of the extraction spec (§3.2). The allowHTTP argument Hermes
// passes is ignored: the policy is fixed for the dispatch.
func notifyURLValidatorFor(policy notifyAddressPolicy) transport.URLValidator {
	return func(rawURL string, _ bool) (string, error) {
		return validateNotifyDestination(rawURL, policy)
	}
}

// validateNotifyDestination validates a notification destination URL against policy. It is the body of
// the validator returned by notifyURLValidatorFor, and the pre-check used by the Pinglet save path.
func validateNotifyDestination(rawURL string, policy notifyAddressPolicy) (string, error) {
	validated, err := security.ValidateExternalURL(rawURL, policy.validationOptions()...)
	if err != nil {
		return "", fmt.Errorf("notify client adapter: validate destination URL: %w", err)
	}
	if policy.requiresPrivateForHTTP() {
		if err := requirePrivateHTTPHost(validated); err != nil {
			return "", fmt.Errorf("notify client adapter: validate destination URL: %w", err)
		}
	}
	return validated, nil
}

// newNotifyTransportWrapper builds the *transport.Wrapper that the extracted notify-module provider
// packages are injected with (§3.6 step 3 of the extraction spec), for one policy and provider profile. The
// profile sets the timeout and attempt budget; the redirect limit matches the previous shared wrapper. CHARON_NOTIFY_MAX_REDIRECTS is read
// here, as it was when the wrapper was built.
func newNotifyTransportWrapper(policy notifyAddressPolicy, guard network.DialGuard, profile notifyTransportProfile) *transport.Wrapper {
	return transport.NewWrapper(
		transport.WithClientFactory(notifyClientFactoryFor(policy, guard, profile.timeout)),
		transport.WithURLValidator(notifyURLValidatorFor(policy)),
		transport.WithRetryPolicy(transport.RetryPolicy{
			MaxAttempts: profile.maxAttempts,
			BaseDelay:   200 * time.Millisecond,
			MaxDelay:    2 * time.Second,
		}),
		transport.WithAllowHTTP(policy.envAllowHTTP),
		transport.WithMaxRedirects(resolveNotifyMaxRedirects()),
	)
}
