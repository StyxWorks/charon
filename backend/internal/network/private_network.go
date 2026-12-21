package network

import (
	"fmt"
	"net"
	"net/netip"
)

// IsPrivateNetwork reports whether ip is in an RFC 1918, IPv6 unique-local or CGNAT range: addresses that
// stay inside the operator's own network. It excludes loopback, link-local, multicast, unspecified and the
// cloud instance-service addresses (IsAlwaysBlocked wins over every range).
func IsPrivateNetwork(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if IsAlwaysBlocked(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return IsRFC1918(ip) || IsUniqueLocal(ip) || IsCGNAT(ip)
}

// RequirePrivateNetwork returns a DialGuard that refuses any literal address that is not IsPrivateNetwork
// and is not one of the exact addresses allow returns. allow may be nil. The guard only refuses: it never
// lets an address past the AddressPolicy.
func RequirePrivateNetwork(allow func() []netip.Addr) DialGuard {
	return func(dest netip.AddrPort) error {
		addr := dest.Addr().WithZone("").Unmap()
		if !addr.IsValid() {
			return fmt.Errorf("invalid destination: %w", ErrBlockedAddress)
		}
		ip := net.IP(addr.AsSlice())
		if allow != nil && containsExact(allow(), ip) {
			return nil
		}
		if IsPrivateNetwork(ip) {
			return nil
		}
		return fmt.Errorf("destination is not a private network address: %w", ErrBlockedAddress)
	}
}
