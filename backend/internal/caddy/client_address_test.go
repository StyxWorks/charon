package caddy

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
)

func TestClientAddressRoute_NoneWhenOnlyLoopbackIsTrusted(t *testing.T) {
	for name, trusted := range map[string][]string{
		"none":            nil,
		"always trusted":  security.AlwaysTrustedProxies(),
		"loopback ranges": append(security.AlwaysTrustedProxies(), "127.0.0.0/8", "127.0.0.2/32"),
	} {
		assert.Nil(t, clientAddressRoute(trusted), name)
	}
}

// TestClientAddressRoute_Shape pins the whole route. The shape was checked against a real Caddy (GitHub #2456); a change
// here needs the same check.
func TestClientAddressRoute_Shape(t *testing.T) {
	trusted := append(security.AlwaysTrustedProxies(), "10.77.0.0/16", "10.77.9.9/32")
	route := clientAddressRoute(trusted)
	require.NotNil(t, route)
	got, err := json.Marshal(route)
	require.NoError(t, err)

	prefixes := make([]netip.Prefix, 0, len(trusted))
	for _, entry := range trusted {
		prefixes = append(prefixes, netip.MustParsePrefix(entry))
	}
	pattern, err := json.Marshal(security.ForwardedChainPattern(prefixes))
	require.NoError(t, err)

	const loopback = `["127.0.0.0/8", "::1/128", "::ffff:127.0.0.0/104"]`
	const peer = `{"{http.request.remote.host}": {"name": "charon_peer", "pattern": "^([^%]+)"}}`
	const usePeer = `[{"handler": "vars", "client_ip": "{http.regexp.charon_peer.1}"}]`
	assert.JSONEq(t, `{
		"match": [{"not": [{"tls": {"handshake_complete": false}}]}],
		"handle": [{"handler": "subroute", "routes": [
			{
				"match": [{"client_ip": {"ranges": ["127.0.0.1/32", "::1/128", "10.77.0.0/16", "10.77.9.9/32"]}}],
				"handle": [{"handler": "subroute", "routes": [{
					"match": [{"vars_regexp": {"{http.request.header.X-Forwarded-For}": {"name": "charon_chain", "pattern": `+string(pattern)+`}}}],
					"handle": [
					{"handler": "vars", "client_ip": "{http.regexp.charon_chain.1}{http.regexp.charon_chain.2}{http.regexp.charon_chain.3}"},
					{"handler": "subroute", "routes": [{
						"match": [{"not": [{"client_ip": {"ranges": ["10.77.0.0/16", "10.77.9.9/32"]}}], "vars_regexp": `+peer+`}],
						"handle": `+usePeer+`
					}]}
					]
				}]}]
			},
			{
				"match": [{
					"client_ip": {"ranges": `+loopback+`},
					"not": [{"remote_ip": {"ranges": `+loopback+`}}],
					"vars_regexp": `+peer+`
				}],
				"handle": `+usePeer+`
			}
		]}]
	}`, string(got))
}

// TestClientAddressRoute_AddressMatchersNeedAFinishedHandshake: Caddy answers 425 when an address matcher meets a request
// that arrived before the TLS handshake finished. The route's own matcher therefore holds no address matcher and lets
// only finished handshakes reach the ones inside.
func TestClientAddressRoute_AddressMatchersNeedAFinishedHandshake(t *testing.T) {
	route := clientAddressRoute([]string{"10.77.0.0/16"})
	require.NotNil(t, route)
	outer, err := json.Marshal(route.Match)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"not": [{"tls": {"handshake_complete": false}}]}]`, string(outer))
	assert.False(t, route.Terminal, "the request must continue to its host")
}

// TestClientAddressRoute_PatternRunsOnlyForTrustedChains: Caddy evaluates the matchers of one set in random order. If one
// set held both the client_ip check and the forwarded-chain pattern, the pattern could run first on any request, so a
// direct visitor could make Caddy spend time on a very long header. The pattern must sit behind the check, in a route
// inside it.
func TestClientAddressRoute_PatternRunsOnlyForTrustedChains(t *testing.T) {
	raw, err := json.Marshal(clientAddressRoute([]string{"10.77.0.0/16", "10.77.9.9/32"}))
	require.NoError(t, err)
	var route map[string]any
	require.NoError(t, json.Unmarshal(raw, &route))

	patterns := 0
	var walk func(route map[string]any, checked bool)
	walk = func(route map[string]any, checked bool) {
		sets, _ := route["match"].([]any)
		inside := checked
		for _, rawSet := range sets {
			set := rawSet.(map[string]any)
			_, hasAddress := set["client_ip"]
			variables, _ := set["vars_regexp"].(map[string]any)
			if _, hasPattern := variables["{http.request.header.X-Forwarded-For}"]; hasPattern {
				patterns++
				assert.False(t, hasAddress, "no matcher set holds both client_ip and the forwarded-chain pattern")
				assert.True(t, checked, "an enclosing route has checked client_ip")
			}
			inside = inside || (hasAddress && len(sets) == 1)
		}
		handlers, _ := route["handle"].([]any)
		for _, handler := range handlers {
			routes, _ := handler.(map[string]any)["routes"].([]any)
			for _, sub := range routes {
				walk(sub.(map[string]any), inside)
			}
		}
	}
	walk(route, false)
	assert.Equal(t, 1, patterns, "the forwarded-chain pattern is used once")
}

func generateWithTrust(t *testing.T, trusted []string) *Config {
	t.Helper()
	hosts := []models.ProxyHost{{UUID: "app", DomainNames: "app.example.com", ForwardHost: "app.internal", ForwardPort: 8000, Enabled: true}}
	cfg, err := GenerateConfig(hosts, "/data/caddy/data", "", "/frontend/dist", "", false,
		false, false, false, false, "", nil, nil, nil, nil, nil, WithTrustedProxies(trusted))
	require.NoError(t, err)
	return cfg
}

func TestGenerateConfig_ClientAddressRoute(t *testing.T) {
	plain := generateWithTrust(t, security.AlwaysTrustedProxies())
	plainRoutes := plain.Apps.HTTP.Servers["charon_server"].Routes
	assert.Equal(t, addressFormRoute(), plainRoutes[0], "every configuration writes the address in one form first")
	require.NoError(t, Validate(plain))

	trusted := append(security.AlwaysTrustedProxies(), "10.77.0.0/16")
	cfg := generateWithTrust(t, trusted)
	require.NoError(t, Validate(cfg))
	routes := cfg.Apps.HTTP.Servers["charon_server"].Routes

	require.Len(t, routes, len(plainRoutes)+1)
	assert.Equal(t, clientAddressRoute(trusted), routes[0], "the address is decided before any other route")
	assert.Equal(t, plainRoutes, routes[1:], "the address form comes next, and the other routes are unchanged")

	// A snapshot is read back into the same types on rollback, so the matcher must survive.
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	var decoded Config
	require.NoError(t, json.Unmarshal(raw, &decoded))
	again, err := json.Marshal(&decoded)
	require.NoError(t, err)
	assert.JSONEq(t, string(raw), string(again))
}

func TestAddressFormRoute_Shape(t *testing.T) {
	pattern, err := json.Marshal(mappedIPv4Pattern)
	require.NoError(t, err)
	got, err := json.Marshal(addressFormRoute())
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"match": [{"vars_regexp": {"{http.vars.client_ip}": {"name": "charon_mapped", "pattern": `+string(pattern)+`}}}],
		"handle": [{"handler": "vars", "client_ip": "{http.regexp.charon_mapped.1}"}]
	}`, string(got), "no address matcher, so the route needs no finished TLS handshake, and the request continues")
}

// TestMappedIPv4Pattern_AgreesWithGo: for every address as Caddy writes it, the pattern gives what Unmap gives.
func TestMappedIPv4Pattern_AgreesWithGo(t *testing.T) {
	pattern := regexp.MustCompile(mappedIPv4Pattern)
	for _, text := range []string{
		"::ffff:198.51.100.7", "0:0:0:0:0:ffff:198.51.100.7", "0000:0000:0000:0000:0000:FFFF:198.51.100.7", "::ffff:c633:6407",
		"198.51.100.7", "2001:db8::ffff:1", "::1", "::198.51.100.7", "64:ff9b::198.51.100.7", "1::ffff:198.51.100.7",
	} {
		addr := netip.MustParseAddr(text)
		got := addr.String()
		if groups := pattern.FindStringSubmatch(got); groups != nil {
			got = groups[1]
		}
		assert.Equal(t, addr.Unmap().String(), got, text)
	}
	for _, text := range []string{"0:0:0:0:0:ffff:198.51.100.7", "0000:0000:0000:0000:0000:FFFF:198.51.100.7"} {
		assert.Equal(t, "198.51.100.7", pattern.ReplaceAllString(text, "$1"), "the long form is read as it is written")
	}
}
