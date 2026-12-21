package services

import (
	"net/netip"

	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security"
)

// notifyAddressPolicy is the outbound address policy for one notification dispatch. The zero value is
// the strictest policy: HTTPS to public addresses only (CGNAT allowed, as today).
type notifyAddressPolicy struct {
	envAllowHTTP    bool // CHARON_ENV test/development opt-in: plain HTTP anywhere plus literal loopback (unchanged)
	privateNetworks bool // RFC 1918 and ULA ranges (no exact-address carve-out); plain HTTP only to private addresses
}

// notifyTestExactAllow lets unit tests add exact addresses (an httptest server's 127.0.0.1) to every
// notification policy, so a real send runs through the validator and the dial guards. It is nil in
// production and nothing outside _test.go files assigns it. Tests that set it must not call t.Parallel().
var notifyTestExactAllow func() []netip.Addr

// resolveNotifyAddressPolicy combines the env path (read once at service construction) with the stored
// private-network setting. The setting counts only for self-hosted server types.
func resolveNotifyAddressPolicy(envAllowHTTP, selfHosted, privateOptIn bool) notifyAddressPolicy {
	return notifyAddressPolicy{
		envAllowHTTP:    envAllowHTTP,
		privateNetworks: selfHosted && privateOptIn,
	}
}

// requiresPrivateForHTTP reports whether plain HTTP is allowed only to private addresses. The env path
// allows plain HTTP everywhere, so the private-only check does not apply to it.
func (p notifyAddressPolicy) requiresPrivateForHTTP() bool {
	return p.privateNetworks && !p.envAllowHTTP
}

// validationOptions returns the security.ValidationOption list for the policy.
func (p notifyAddressPolicy) validationOptions() []security.ValidationOption {
	opts := []security.ValidationOption{security.WithAllowCGNAT()}
	if p.envAllowHTTP {
		opts = append(opts, security.WithAllowHTTP(), security.WithAllowLocalhost())
	}
	if p.privateNetworks {
		opts = append(opts, security.WithAllowHTTP(), security.WithAllowRFC1918(), security.WithAllowUniqueLocal())
	}
	if notifyTestExactAllow != nil {
		opts = append(opts, security.WithAllowExact(notifyTestExactAllow))
	}
	return opts
}

// clientOptions returns the network.Option list for the policy. Timeout and redirects are set by the
// caller, and the dial guard is passed separately to notifyClientFactoryFor.
func (p notifyAddressPolicy) clientOptions() []network.Option {
	opts := []network.Option{network.WithAllowCGNAT()}
	if p.envAllowHTTP {
		opts = append(opts, network.WithAllowLocalhost())
	}
	if p.privateNetworks {
		opts = append(opts, network.WithAllowRFC1918(), network.WithAllowUniqueLocal())
	}
	if notifyTestExactAllow != nil {
		opts = append(opts, network.WithAllowExact(notifyTestExactAllow))
	}
	return opts
}
