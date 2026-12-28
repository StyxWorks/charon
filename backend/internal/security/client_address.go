package security

import (
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// forwardedAddr matches one forwarded address. It has one group for each form: bracketed, IPv4 and plain IPv6. Ports and
// IPv6 zones stay outside the groups. It checks the form only, so a match may still not be an address.
const forwardedAddr = `(?:\[([0-9a-f]*:[0-9a-f:.]*|\d+\.\d+\.\d+\.\d+)(?:%[^\]]*)?\](?::\d+)?|(\d+\.\d+\.\d+\.\d+)(?::\d+)?|([0-9a-f]*:[0-9a-f:.]*)(?:%[^,\s]*)?)`

// LoopbackPrefixes returns every form of a loopback address. It returns a fresh slice.
func LoopbackPrefixes() []netip.Prefix {
	return []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("::ffff:127.0.0.0/104"),
	}
}

// WithoutLoopback returns the trusted ranges that are not entirely loopback: the proxies the operator configured.
func WithoutLoopback(trusted []netip.Prefix) []netip.Prefix {
	var configured []netip.Prefix
	for _, p := range trusted {
		isLoopback := slices.ContainsFunc(LoopbackPrefixes(), func(block netip.Prefix) bool {
			return block.Bits() <= p.Bits() && block.Contains(p.Addr())
		})
		if !isLoopback {
			configured = append(configured, p)
		}
	}
	return configured
}

// ForwardedChainPattern returns the pattern that picks the visitor from X-Forwarded-For when every forwarded address is
// trusted: the rightmost entry that is not a proxy listed by its exact address, or the leftmost entry when all of them
// are. The address is in the one group that is not empty. There is no match when the last entry does not have the form
// of an address. An unusable entry further left is ignored, as is everything before it.
//
// Exact proxies are compared by their canonical text, ignoring case. Caddy and ResolveClientAddr use the same pattern.
func ForwardedChainPattern(trusted []netip.Prefix) string {
	var ipv4, bracketed, plain []string
	for _, p := range WithoutLoopback(trusted) {
		if !p.IsSingleIP() {
			continue
		}
		text := regexp.QuoteMeta(p.Addr().String())
		if p.Addr().Is4() {
			ipv4 = append(ipv4, text+`(?::\d+)?`)
		} else {
			bracketed = append(bracketed, `\[`+text+`\](?::\d+)?`)
			plain = append(plain, text)
		}
	}
	// Similar entries next to each other let the regexp package share their common prefixes.
	exact := slices.Concat(ipv4, bracketed, plain)
	pattern := `(?i)(?:^|,)\s*` + forwardedAddr + `\s*`
	if len(exact) > 0 {
		pattern += `(?:,\s*(?:` + strings.Join(exact, "|") + `)\s*)*`
	}
	return pattern + `$`
}

// ResolveClientAddr returns the visitor address the proxy decides on for a connection from peer. An untrusted peer is
// the visitor itself. For a trusted peer it is the rightmost untrusted forwarded address or, when all of them are
// trusted, the one ForwardedChainPattern picks. The peer is used when neither gives a usable address, and when the
// result is loopback although the connection is not: a proxy that names its own loopback address names no visitor.
//
// The generated Caddy configuration applies the same rule (clientAddressRoute in the caddy package); change both
// together. Requests that arrive before the TLS handshake finishes are the exception there. An IPv4-mapped
// result is returned as plain IPv4.
func ResolveClientAddr(peer netip.Addr, forwardedFor string, trusted []netip.Prefix) netip.Addr {
	peer = peer.WithZone("").Unmap()
	if !prefixesContain(trusted, peer) {
		// Caddy reads no forwarded entry from an untrusted peer.
		return peer
	}
	visitor, ok := rightmostUntrusted(forwardedFor, trusted)
	if !ok {
		visitor, ok = pickTrusted(forwardedFor, trusted)
	}
	loopback := LoopbackPrefixes()
	if !ok || (prefixesContain(loopback, visitor) && !prefixesContain(loopback, peer)) {
		return peer
	}
	return visitor.Unmap()
}

// rightmostUntrusted is Caddy's own strict walk: it reads the chain from the right and returns the first address outside
// trusted. Entries may carry a port or an IPv6 zone, and unparsable entries are skipped.
func rightmostUntrusted(forwardedFor string, trusted []netip.Prefix) (netip.Addr, bool) {
	for _, host := range slices.Backward(strings.Split(forwardedFor, ",")) {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host, _, _ = strings.Cut(strings.TrimSpace(host), "%")
		if addr, err := netip.ParseAddr(host); err == nil && !prefixesContain(trusted, addr) {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// pickTrusted returns the address ForwardedChainPattern picks when it is a real address inside a configured range.
func pickTrusted(forwardedFor string, trusted []netip.Prefix) (netip.Addr, bool) {
	groups := regexp.MustCompile(ForwardedChainPattern(trusted)).FindStringSubmatch(forwardedFor)
	if groups == nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(strings.Join(groups[1:], ""))
	return addr, err == nil && prefixesContain(WithoutLoopback(trusted), addr)
}

// prefixesContain reports whether any prefix in list contains addr.
func prefixesContain(list []netip.Prefix, addr netip.Addr) bool {
	for _, p := range list {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}
