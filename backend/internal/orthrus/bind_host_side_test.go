package orthrus

import (
	"errors"
	"net"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nonDefaultRouteEth1 reaches 10.50.0.0/16 through 10.9.0.254.
const nonDefaultRouteEth1 = "eth1\t0000320A\tFE00090A\t0003\t0\t0\t0\t0000FFFF\t0\t0\t0\n"

// mixedNetworkEnv has everything the automatic bind and HostSideAddrs must keep
// treating as they do: a non-default gateway, IPv6 networks, a /32, two
// addresses in one network and an interface that is down.
func mixedNetworkEnv() netEnv {
	return fakeEnv(routeTableHeader+nonDefaultRouteEth1+defaultRouteEth1+defaultRouteEth0+subnetRouteEth0,
		fakeIface{name: "lo", flags: up | net.FlagLoopback, addrs: []string{"127.0.0.1/8", "::1/128"}},
		fakeIface{name: "eth0", flags: up, addrs: []string{"fd00::5/64", "172.18.0.4/16", "172.18.0.9/16"}},
		fakeIface{name: "eth1", flags: up, addrs: []string{"10.9.0.3/24", "fe80::1/64"}},
		fakeIface{name: "tun0", flags: up, addrs: []string{"100.64.0.7/32"}},
		fakeIface{name: "eth2", flags: 0, addrs: []string{"192.168.5.5/24"}},
	)
}

func parseAddrs(addrs ...string) []netip.Addr {
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

// The forward-target and dial checks depend on this exact selection: IPv4
// default gateways, then the first address of each IPv4 network.
func TestHostSideAddrs_SelectionIsPinned(t *testing.T) {
	assert.Equal(t, parseAddrs(
		"10.9.0.1", "192.168.0.1", // default gateways, in table order
		"172.18.0.1", "172.18.0.1", // one per eth0 address
		"10.9.0.1",
		"100.64.0.8", // the address after a /32
	), mixedNetworkEnv().hostSideAddrs())
}

func TestHostSideAddrs_SourcesAreIndependent(t *testing.T) {
	noRoutes := mixedNetworkEnv()
	noRoutes.routeTable = func() ([]byte, error) { return nil, errors.New("denied") }
	assert.Equal(t, parseAddrs("172.18.0.1", "172.18.0.1", "10.9.0.1", "100.64.0.8"), noRoutes.hostSideAddrs())

	noInterfaces := mixedNetworkEnv()
	noInterfaces.interfaces = func() ([]net.Interface, error) { return nil, errors.New("denied") }
	assert.Equal(t, parseAddrs("10.9.0.1", "192.168.0.1"), noInterfaces.hostSideAddrs())

	noInterfaces.routeTable = noRoutes.routeTable
	assert.Nil(t, noInterfaces.hostSideAddrs())
}

func TestAutomaticBind_SelectionIsPinned(t *testing.T) {
	addr, source := mixedNetworkEnv().automaticBind()
	assert.Equal(t, netip.MustParseAddr("172.18.0.4"), addr)
	assert.Equal(t, BindSourceDefaultRoute, source)
}

// A default route counts for the automatic bind only with a readable metric. Its
// gateway is not looked at. HostSideAddrs is the other way round.
func TestDefaultRoute_PartlyReadableRows(t *testing.T) {
	const (
		badGateway = "eth0\t00000000\tZZZZZZZZ\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
		badMetric  = "eth0\t00000000\t0100A8C0\t0003\t0\t0\tbad\t00000000\t0\t0\t0\n"
		short      = "eth0\t00000000\t0100A8C0\t0003\n"
	)
	for _, tc := range []struct {
		name, row  string
		wantSource BindSource
		wantHost   []netip.Addr
	}{
		{"gateway", badGateway, BindSourceDefaultRoute, nil},
		{"metric", badMetric, BindSourceLoopbackFallback, parseAddrs("192.168.0.1")},
		{"short row", short, BindSourceLoopbackFallback, parseAddrs("192.168.0.1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := fakeEnv(routeTableHeader+tc.row,
				fakeIface{name: "eth0", flags: up, addrs: []string{"fd00::5/64"}},
				fakeIface{name: "eth1", flags: up, addrs: []string{"fd01::5/64"}},
			)
			_, source := env.automaticBind()
			assert.Equal(t, tc.wantSource, source)
			assert.Equal(t, tc.wantHost, env.hostSideAddrs())
		})
	}
}

func TestResolveBind_ErrorTextIsPinned(t *testing.T) {
	env := mixedNetworkEnv()
	env.addrs = func(net.Interface) ([]net.Addr, error) { return nil, errors.New("boom") }
	_, _, _, err := env.ResolveBind("172.18.0.4")
	require.EqualError(t, err, "orthrus: list addresses of lo: boom")

	env.interfaces = func() ([]net.Interface, error) { return nil, errors.New("denied") }
	_, _, _, err = env.ResolveBind("172.18.0.4")
	require.EqualError(t, err, "orthrus: list interfaces: denied")
}
