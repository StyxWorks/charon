package caddy

import (
	"net/netip"

	"github.com/styxworks/charon/backend/internal/security"
)

// clientAddressRoutes returns the server's first routes, which settle the visitor address before any other route reads it.
func clientAddressRoutes(trusted []string) []*Route {
	var routes []*Route
	if route := clientAddressRoute(trusted); route != nil {
		routes = append(routes, route)
	}
	return append(routes, addressFormRoute())
}

// clientAddressRoute returns the route that corrects the visitor address when every forwarded address is trusted. Caddy
// would use the connection's address there, which is the proxy (GitHub #2456). The route is not terminal and must run
// before any other route. It is nil when only loopback is trusted. security.ResolveClientAddr applies the same rule in Go; change
// both together.
//
// Caddy answers 425 when an address matcher meets a request that arrived before the TLS handshake finished, so the outer
// matcher keeps such requests out. They keep the address Caddy chose.
func clientAddressRoute(trusted []string) *Route {
	prefixes := make([]netip.Prefix, 0, len(trusted))
	for _, entry := range trusted {
		if p, err := security.ParseTrustedProxy(entry); err == nil {
			prefixes = append(prefixes, p)
		}
	}
	configured := security.WithoutLoopback(prefixes)
	if len(configured) == 0 {
		return nil
	}
	loopback := addressRanges(prefixStrings(security.LoopbackPrefixes()))

	pickVisitor := map[string]any{
		"match": []map[string]any{{
			"vars_regexp": namedPattern("{http.request.header.X-Forwarded-For}", "charon_chain", security.ForwardedChainPattern(prefixes)),
		}},
		"handle": []Handler{
			// The pattern has one group per address form, and only one of them is filled.
			setClientIP("{http.regexp.charon_chain.1}{http.regexp.charon_chain.2}{http.regexp.charon_chain.3}"),
			// The pattern checks the form only. Text that is no address is in no range, and neither is loopback.
			subroute(usePeerRoute(map[string]any{
				"not": []map[string]any{{"client_ip": addressRanges(prefixStrings(configured))}},
			})),
		},
	}
	// Caddy's own choice is inside the trust list only when it found no untrusted address. This check has its own route
	// because Caddy evaluates the matchers of one set in random order: beside the pattern, any visitor could make Caddy
	// run the pattern over a very long header.
	allTrusted := map[string]any{
		"match":  []map[string]any{{"client_ip": addressRanges(trusted)}},
		"handle": []Handler{subroute(pickVisitor)},
	}
	// A proxy that names its own loopback address names no visitor. This route must stay last.
	loopbackVisitor := usePeerRoute(map[string]any{
		"client_ip": loopback,
		"not":       []map[string]any{{"remote_ip": loopback}},
	})

	return &Route{
		Match:  []Match{{Not: []map[string]any{{"tls": map[string]any{"handshake_complete": false}}}}},
		Handle: []Handler{subroute(allTrusted, loopbackVisitor)},
	}
}

// mappedIPv4Pattern matches an IPv4 address written in its IPv4-mapped IPv6 form and captures the IPv4 address. Caddy
// writes the addresses it parses in the dotted form, whichever spelling the header had.
const mappedIPv4Pattern = `(?i)^(?:::|(?:0{1,4}:){5})ffff:(\d+\.\d+\.\d+\.\d+)$`

// addressFormRoute returns the route that writes an IPv4-mapped visitor address as plain IPv4, so that every later
// matcher, header and log entry sees one form. The route is not terminal, and every configuration has it because a
// proxy on the loopback address is always trusted. It needs no finished TLS handshake: vars_regexp reads a variable and
// no address matcher is involved.
func addressFormRoute() *Route {
	return &Route{
		Match:  []Match{{VarsRegexp: namedPattern("{http.vars.client_ip}", "charon_mapped", mappedIPv4Pattern)}},
		Handle: []Handler{setClientIP("{http.regexp.charon_mapped.1}")},
	}
}

// subroute returns a handler that runs routes in order.
func subroute(routes ...map[string]any) Handler {
	return Handler{"handler": "subroute", "routes": routes}
}

// usePeerRoute returns a route that sets the visitor address to the connection's address, without an IPv6 zone, when
// matcher applies.
func usePeerRoute(matcher map[string]any) map[string]any {
	matcher["vars_regexp"] = namedPattern("{http.request.remote.host}", "charon_peer", `^([^%]+)`)
	return map[string]any{
		"match":  []map[string]any{matcher},
		"handle": []Handler{setClientIP("{http.regexp.charon_peer.1}")},
	}
}

// setClientIP returns the handler that replaces the visitor address. Caddy keeps it in the variable client_ip, which every
// proxy check, forwarded header and access log entry reads.
func setClientIP(value string) Handler {
	return Handler{"handler": "vars", "client_ip": value}
}

// namedPattern returns a vars_regexp matcher whose groups are available as {http.regexp.<name>.<n>}.
func namedPattern(placeholder, name, pattern string) map[string]any {
	return map[string]any{placeholder: map[string]any{"name": name, "pattern": pattern}}
}

// addressRanges returns the body of a client_ip or remote_ip matcher.
func addressRanges(ranges []string) map[string]any {
	return map[string]any{"ranges": ranges}
}

func prefixStrings(prefixes []netip.Prefix) []string {
	out := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		out = append(out, p.String())
	}
	return out
}
