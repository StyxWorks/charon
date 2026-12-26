package security

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// expectPeer is the expected value in the vector file that stands for the connection's address.
const expectPeer = "peer"

// clientAddressVectors is testdata/client_address_vectors.json. The file explains its own fields.
type clientAddressVectors struct {
	About   []string `json:"about"`
	Trusted []string `json:"trusted"`
	Vectors []struct {
		Name         string   `json:"name"`
		Connection   string   `json:"connection"`
		ForwardedFor []string `json:"forwarded_for"`
		Expect       string   `json:"expect"`
		Note         string   `json:"note"`
	} `json:"vectors"`
}

func loadClientAddressVectors(t *testing.T) clientAddressVectors {
	t.Helper()
	file, err := os.Open("testdata/client_address_vectors.json")
	require.NoError(t, err)
	defer func() { _ = file.Close() }()

	var table clientAddressVectors
	decoder := json.NewDecoder(file)
	// A misspelled field must fail here instead of leaving a row that checks nothing.
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&table))
	require.NotEmpty(t, table.Vectors)
	return table
}

func TestResolveClientAddr_Vectors(t *testing.T) {
	table := loadClientAddressVectors(t)

	// The default connection is a proxy listed by its exact address, outside every range in the file.
	defaultPeer := netip.MustParseAddr("192.0.2.10")
	trusted := []netip.Prefix{netip.PrefixFrom(defaultPeer, defaultPeer.BitLen())}
	for _, entry := range append(AlwaysTrustedProxies(), table.Trusted...) {
		trusted = append(trusted, netip.MustParsePrefix(entry))
	}

	for _, vector := range table.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			peer := defaultPeer
			if vector.Connection != "" {
				peer = netip.MustParseAddr(vector.Connection)
			}
			want := peer
			if vector.Expect != expectPeer {
				want = netip.MustParseAddr(vector.Expect)
			}

			// Caddy joins the header lines with a comma, both for its own walk and in the hop header.
			got := ResolveClientAddr(peer, strings.Join(vector.ForwardedFor, ","), trusted)
			assert.Equal(t, want.String(), got.String(), vector.Note)
		})
	}
}

// TestResolveClientAddr_ZonedConnection: a link-local connection is judged without its zone, as Caddy judges it.
func TestResolveClientAddr_ZonedConnection(t *testing.T) {
	peer := netip.MustParseAddr("fe80::1%eth0")
	trusted := []netip.Prefix{netip.MustParsePrefix("fe80::1/128"), netip.MustParsePrefix("10.77.0.0/16")}
	assert.Equal(t, "10.77.1.10", ResolveClientAddr(peer, "10.77.1.10", trusted).String())
	assert.Equal(t, "fe80::1", ResolveClientAddr(peer, "", trusted).String())
	assert.Equal(t, "fe80::1", ResolveClientAddr(peer, "10.77.1.10", nil).String())
}

func TestWithoutLoopback(t *testing.T) {
	var trusted []netip.Prefix
	for _, entry := range []string{"127.0.0.1/32", "::1/128", "127.0.0.0/8", "127.0.0.2/32", "10.77.9.9/32", "::/24"} {
		trusted = append(trusted, netip.MustParsePrefix(entry))
	}
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("10.77.9.9/32"), netip.MustParsePrefix("::/24")}, WithoutLoopback(trusted),
		"a range that only includes loopback among other addresses stays")
	assert.Empty(t, WithoutLoopback(trusted[:4]))
}

func TestForwardedChainPattern_NoExactProxies(t *testing.T) {
	ranges := []netip.Prefix{netip.MustParsePrefix("10.77.0.0/16")}
	withLoopback := append([]netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}, ranges...)
	assert.Equal(t, ForwardedChainPattern(ranges), ForwardedChainPattern(withLoopback), "loopback is never an exact proxy")
	assert.NotContains(t, ForwardedChainPattern(ranges), "(?:)", "an empty group would match everywhere")
}

// TestResolveClientAddr_ExactProxyIsComparedWhole: an exact proxy matches only its own text, not a pattern or a prefix.
func TestResolveClientAddr_ExactProxyIsComparedWhole(t *testing.T) {
	peer := netip.MustParseAddr("192.0.2.10")
	trusted := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.10/32"), netip.MustParsePrefix("10.77.0.0/16"), netip.MustParsePrefix("10.77.9.9/32"),
	}
	for chain, want := range map[string]string{
		"10.77.1.10, 10.77.9.99": "10.77.9.99",
		"10.77.1.10, 10.77.99.9": "10.77.99.9",
		"10.77.1.10, 10a77.9.9":  "192.0.2.10",
		"10.77.1.10, 10.77a9.9":  "192.0.2.10",
		"10.77.1.10 10.77.9.9":   "192.0.2.10",
	} {
		assert.Equal(t, want, ResolveClientAddr(peer, chain, trusted).String(), chain)
	}
}

// fullTrustList returns the largest trust list the settings allow, all exact proxies, plus the connection's address.
func fullTrustList(peer netip.Addr) (trusted []netip.Prefix, proxies []string) {
	trusted = []netip.Prefix{netip.PrefixFrom(peer, peer.BitLen()), netip.MustParsePrefix("10.77.0.0/16")}
	for i := range MaxTrustedProxies {
		addr := netip.MustParseAddr(fmt.Sprintf("fd00:77::%x", i+1))
		if i%2 == 0 {
			addr = netip.AddrFrom4([4]byte{10, 77, 9, byte(i + 1)})
		}
		trusted = append(trusted, netip.PrefixFrom(addr, addr.BitLen()))
		proxies = append(proxies, addr.String())
	}
	return trusted, proxies
}

// longChain is a visitor followed by about 8 KB of exact proxies, near the header limit of common proxies. last ends it.
func longChain(proxies []string, last string) string {
	return "10.77.1.10, " + strings.Repeat(strings.Join(proxies, ", ")+", ", 10) + last
}

func TestResolveClientAddr_FullTrustListAndLongChain(t *testing.T) {
	peer := netip.MustParseAddr("192.0.2.10")
	trusted, proxies := fullTrustList(peer)
	assert.Equal(t, "10.77.1.10", ResolveClientAddr(peer, longChain(proxies, proxies[0]), trusted).String())
	assert.Equal(t, "10.77.1.50", ResolveClientAddr(peer, longChain(proxies, "10.77.1.50"), trusted).String())
	assert.Equal(t, peer.String(), ResolveClientAddr(peer, longChain(proxies, "unknown"), trusted).String())
}

// BenchmarkForwardedChainPattern measures what the proxy adds to each request: the match alone, compiled once.
func BenchmarkForwardedChainPattern(b *testing.B) {
	trusted, proxies := fullTrustList(netip.MustParseAddr("192.0.2.10"))
	pattern := regexp.MustCompile(ForwardedChainPattern(trusted))
	for name, chain := range map[string]string{
		"typical":           "10.77.1.10, " + proxies[0],
		"long":              longChain(proxies, proxies[0]),
		"long_unusable_end": longChain(proxies, "unknown"),
	} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(chain)))
			for b.Loop() {
				pattern.FindStringSubmatch(chain)
			}
		})
	}
}

func TestPrefixesContain(t *testing.T) {
	list := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	assert.True(t, prefixesContain(list, netip.MustParseAddr("10.1.2.3")))
	assert.False(t, prefixesContain(list, netip.MustParseAddr("192.0.2.1")))
	assert.False(t, prefixesContain(nil, netip.MustParseAddr("10.1.2.3")))
}
