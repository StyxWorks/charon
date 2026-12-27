package network

import (
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	ipv4Header   = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
	ipv4Default  = "eth0\t00000000\t010012AC\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
	ipv4Static   = "eth1\t0000320A\tFE00090A\t0003\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	ipv4Attached = "eth0\t000012AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"

	zero16       = "00000000000000000000000000000000"
	ipv6Default  = zero16 + " 00 " + zero16 + " 00 fd000000000000000000000000000001 00000400 00000001 00000000 00000003     eth0\n"
	ipv6Static   = "fd050000000000000000000000000000 40 " + zero16 + " 00 fd0100000000000000000000000000fe 00000400 00000001 00000000 00000003     eth1\n"
	ipv6Attached = "fd000000000000000000000000000000 40 " + zero16 + " 00 " + zero16 + " 00000100 00000001 00000000 00000001     eth0\n"
	ipv6Reject   = zero16 + " 00 " + zero16 + " 00 " + zero16 + " ffffffff 00000001 00000000 00200200       lo\n"
)

// textAddr is a net.Addr in CIDR notation, the shape net.IPNet produces.
type textAddr string

func (a textAddr) Network() string { return "ip+net" }
func (a textAddr) String() string  { return string(a) }

type testIface struct {
	name  string
	flags net.Flags
	addrs []string
}

func testHost(ipv4, ipv6 string, ifaces ...testIface) HostNetworks {
	list := make([]net.Interface, 0, len(ifaces))
	addrs := make(map[string][]net.Addr, len(ifaces))
	for i, f := range ifaces {
		list = append(list, net.Interface{Index: i + 1, Name: f.name, Flags: f.flags})
		for _, a := range f.addrs {
			addrs[f.name] = append(addrs[f.name], textAddr(a))
		}
	}
	return HostNetworks{
		Interfaces:     func() ([]net.Interface, error) { return list, nil },
		Addrs:          func(ifc net.Interface) ([]net.Addr, error) { return addrs[ifc.Name], nil },
		IPv4RouteTable: func() ([]byte, error) { return []byte(ipv4), nil },
		IPv6RouteTable: func() ([]byte, error) { return []byte(ipv6), nil },
	}
}

func addrList(addrs ...string) []netip.Addr {
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

var (
	loopback = testIface{"lo", net.FlagUp | net.FlagLoopback, []string{"127.0.0.1/8", "::1/128"}}
	eth0IPv4 = testIface{"eth0", net.FlagUp, []string{"172.18.0.4/16"}}
	eth0Both = testIface{"eth0", net.FlagUp, []string{"172.18.0.4/16", "fd00::5/64"}}
)

func TestInterfaceAddrs(t *testing.T) {
	got, err := testHost("", "", loopback, eth0Both,
		testIface{"eth1", 0, []string{"10.9.0.3/24"}},
		testIface{"eth2", net.FlagUp, []string{"garbage"}},
	).InterfaceAddrs()
	require.NoError(t, err)
	assert.Equal(t, []InterfaceAddr{
		{"lo", netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("127.0.0.0/8")},
		{"lo", netip.MustParseAddr("::1"), netip.MustParsePrefix("::1/128")},
		{"eth0", netip.MustParseAddr("172.18.0.4"), netip.MustParsePrefix("172.18.0.0/16")},
		{"eth0", netip.MustParseAddr("fd00::5"), netip.MustParsePrefix("fd00::/64")},
	}, got)
}

func TestInterfaceAddrs_Errors(t *testing.T) {
	boom := errors.New("boom")

	h := testHost("", "", eth0IPv4)
	h.Addrs = func(net.Interface) ([]net.Addr, error) { return nil, boom }
	_, err := h.InterfaceAddrs()
	require.ErrorIs(t, err, boom)

	h.Interfaces = func() ([]net.Interface, error) { return nil, boom }
	_, err = h.InterfaceAddrs()
	require.ErrorIs(t, err, boom)
}

func TestGateways_EveryRouteWithAGateway(t *testing.T) {
	got, err := testHost(
		ipv4Header+ipv4Default+ipv4Static+ipv4Attached,
		ipv6Default+ipv6Static+ipv6Attached+ipv6Reject,
		loopback, eth0Both,
	).Gateways()
	require.NoError(t, err)
	assert.Equal(t, addrList("172.18.0.1", "10.9.0.254", "fd00::1", "fd01::fe"), got)
}

func TestGateways_NoRoutes(t *testing.T) {
	got, err := testHost(ipv4Header, "", loopback).Gateways()
	require.NoError(t, err)
	assert.Empty(t, got)
}

// A route that is down, or whose gateway belongs to the other family and is
// printed as zero, names no gateway.
func TestGateways_SkipsRoutesWithoutAUsableGateway(t *testing.T) {
	got, err := testHost(ipv4Header+
		"eth0\t00000000\t0300A8C0\t0002\t0\t0\t0\t00000000\t0\t0\t0\n"+
		"eth0\t00000000\t00000000\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
		zero16+" 00 "+zero16+" 00 fd000000000000000000000000000001 00000400 00000001 00000000 00000002 eth0\n",
		eth0Both,
	).Gateways()
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestGateways_UnreadableTables(t *testing.T) {
	denied := func() ([]byte, error) { return nil, fs.ErrPermission }

	h := testHost(ipv4Header, "", eth0IPv4)
	h.IPv4RouteTable = denied
	_, err := h.Gateways()
	require.ErrorIs(t, err, fs.ErrPermission)

	h = testHost(ipv4Header, "", eth0IPv4)
	h.IPv6RouteTable = denied
	_, err = h.Gateways()
	require.ErrorIs(t, err, fs.ErrPermission, "only a missing table can mean that IPv6 is off")
}

func TestGateways_RowsThatCannotBeRead(t *testing.T) {
	for name, tables := range map[string][2]string{
		"IPv4 short row": {ipv4Header + "eth0\t00000000\n", ""},
		"IPv4 flags":     {ipv4Header + "eth0\t00000000\t010012AC\tZZ\t0\t0\t0\t00000000\t0\t0\t0\n", ""},
		"IPv4 gateway":   {ipv4Header + "eth0\t00000000\tZZZZZZZZ\t0003\t0\t0\t0\t00000000\t0\t0\t0\n", ""},
		"IPv6 short row": {ipv4Header, zero16 + " 00\n"},
		"IPv6 flags":     {ipv4Header, zero16 + " 00 " + zero16 + " 00 " + zero16 + " 0 0 0 ZZ eth0\n"},
		"IPv6 gateway":   {ipv4Header, zero16 + " 00 " + zero16 + " 00 fd00 0 0 0 00000003 eth0\n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := testHost(tables[0], tables[1], eth0Both).Gateways()
			require.Error(t, err)
		})
	}
}

func TestGateways_MissingIPv6Table(t *testing.T) {
	missing := func() ([]byte, error) { return nil, fs.ErrNotExist }

	h := testHost(ipv4Header+ipv4Default, "", loopback, eth0IPv4)
	h.IPv6RouteTable = missing
	got, err := h.Gateways()
	require.NoError(t, err, "only the loopback interface has an IPv6 address")
	assert.Equal(t, addrList("172.18.0.1"), got)

	h = testHost(ipv4Header+ipv4Default, "", loopback, eth0Both)
	h.IPv6RouteTable = missing
	_, err = h.Gateways()
	require.ErrorIs(t, err, fs.ErrNotExist)

	h.Interfaces = func() ([]net.Interface, error) { return nil, fs.ErrPermission }
	_, err = h.Gateways()
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestIPv4GatewayRoutes(t *testing.T) {
	routes, err := IPv4GatewayRoutes([]byte(ipv4Header + ipv4Default + ipv4Static + ipv4Attached +
		"eth2\t00000000\t010012AC\t0003\n"))
	require.NoError(t, err)
	gw := netip.MustParseAddr("172.18.0.1")
	assert.Equal(t, []GatewayRoute{
		{Interface: "eth0", Default: true, Gateway: gw, Metric: 100, HasMetric: true},
		{Interface: "eth1", Gateway: netip.MustParseAddr("10.9.0.254"), HasMetric: true},
		{Interface: "eth2", Default: true, Gateway: gw},
	}, routes)
}

func TestFirstAddrs(t *testing.T) {
	addrs, err := testHost("", "", loopback,
		testIface{"eth0", net.FlagUp, []string{"172.18.0.4/16", "172.18.0.9/16", "fd00::5/64"}},
		testIface{"eth1", net.FlagUp, []string{"10.9.0.35/28", "10.8.0.2/30", "fd01::5/126"}},
		testIface{"tun0", net.FlagUp, []string{"10.1.0.0/31", "10.2.0.1/32", "fd02::/127", "fd03::1/128"}},
	).InterfaceAddrs()
	require.NoError(t, err)
	assert.Equal(t, addrList("172.18.0.1", "fd00::1", "10.9.0.33", "10.8.0.1", "fd01::5"), FirstAddrs(addrs))
	assert.Empty(t, FirstAddrs(nil))
}

func TestIsDockerHostNetwork(t *testing.T) {
	assert.True(t, IsDockerHostNetwork([]net.Interface{{Name: "eth0"}, {Name: "docker0"}}))
	assert.True(t, IsDockerHostNetwork([]net.Interface{{Name: "br-1a2b3c"}}))
	assert.False(t, IsDockerHostNetwork([]net.Interface{{Name: "lo"}, {Name: "eth0"}, {Name: "br0"}}))
	assert.False(t, IsDockerHostNetwork(nil))
}

func TestInterfaceDriver_Unreadable(t *testing.T) {
	for _, name := range []string{"charon-none0", "a-name-longer-than-the-kernel-allows"} {
		driver, err := InterfaceDriver(name)
		require.Error(t, err)
		assert.Empty(t, driver)
	}
}

// Reads the real host. Only checks what holds anywhere.
func TestSystemHostNetworks(t *testing.T) {
	h := SystemHostNetworks()
	addrs, err := h.InterfaceAddrs()
	require.NoError(t, err)

	for _, a := range addrs {
		if driver, driverErr := InterfaceDriver(a.Interface); driverErr == nil {
			assert.NotEmpty(t, driver, a.Interface)
		}
	}

	gateways, err := h.Gateways()
	if runtime.GOOS != "linux" {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)
	for _, gw := range gateways {
		assert.True(t, gw.IsValid())
	}
}
