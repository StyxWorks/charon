package security

import (
	"encoding/json"
	"net/netip"
	"os"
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

func TestPrefixesContain(t *testing.T) {
	list := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	assert.True(t, prefixesContain(list, netip.MustParseAddr("10.1.2.3")))
	assert.False(t, prefixesContain(list, netip.MustParseAddr("192.0.2.1")))
	assert.False(t, prefixesContain(nil, netip.MustParseAddr("10.1.2.3")))
}
