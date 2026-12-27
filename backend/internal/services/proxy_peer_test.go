package services

import (
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security/selfhop"
)

// peerHost is a container on two bridge networks. eth1 also has a gateway that is
// not the first address of its network.
type peerHost struct {
	ifaces  []net.Interface
	addrs   map[string][]string
	drivers map[string]string
	markers map[string]error // container marker files; a nil error means the file exists
	routes  string
	err     error // returned by the interface list when set
	reads   int
	clock   time.Time
}

func newPeerHost() *peerHost {
	return &peerHost{
		ifaces: []net.Interface{
			{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}, {Name: "eth0", Flags: net.FlagUp}, {Name: "eth1", Flags: net.FlagUp},
		},
		addrs: map[string][]string{
			"lo": {"127.0.0.1/8"}, "eth0": {"172.18.0.4/16", "fd00:18::4/64"}, "eth1": {"10.9.0.3/24"},
		},
		markers: map[string]error{"/.dockerenv": nil},
		drivers: map[string]string{"eth0": "veth", "eth1": "veth"},
		routes: "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
			"eth1\t0000320A\tFE00090A\t0003\t0\t0\t0\t0000FFFF\t0\t0\t0\n",
		clock: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}
}

func (h *peerHost) classifier() *ProxyPeerClassifier {
	c := NewProxyPeerClassifier(selfhop.NewLocalAddrs())
	c.now = func() time.Time { return h.clock }
	c.isOwn = func(a netip.Addr) bool {
		for _, list := range h.addrs {
			for _, p := range list {
				if netip.MustParsePrefix(p).Addr() == a {
					return true
				}
			}
		}
		return false
	}
	c.driver = func(name string) (string, error) {
		if d, ok := h.drivers[name]; ok {
			return d, nil
		}
		return "", errors.New("no driver")
	}
	c.stat = func(name string) (fs.FileInfo, error) {
		if err, ok := h.markers[name]; ok {
			return nil, err
		}
		return nil, fs.ErrNotExist
	}
	c.networks = network.HostNetworks{
		Interfaces: func() ([]net.Interface, error) {
			h.reads++
			return h.ifaces, h.err
		},
		Addrs: func(ifc net.Interface) ([]net.Addr, error) {
			var out []net.Addr
			for _, a := range h.addrs[ifc.Name] {
				ip, ipnet, err := net.ParseCIDR(a)
				if err != nil {
					return nil, err
				}
				out = append(out, &net.IPNet{IP: ip, Mask: ipnet.Mask})
			}
			return out, nil
		},
		IPv4RouteTable: func() ([]byte, error) { return []byte(h.routes), nil },
		IPv6RouteTable: func() ([]byte, error) { return nil, nil },
	}
	return c
}

func (h *peerHost) classify(addr string) PeerClass {
	return h.classifier().Classify(netip.MustParseAddr(addr))
}

func TestClassifyPeer_Kinds(t *testing.T) {
	for _, tc := range []struct {
		name, addr string
		want       PeerClass
	}{
		{"neighbour", "172.18.0.5", PeerClass{PeerKindProxy, true}},
		{"neighbour, IPv6", "fd00:18::5", PeerClass{PeerKindProxy, true}},
		{"mapped neighbour", "::ffff:172.18.0.5", PeerClass{PeerKindProxy, true}},
		{"outside every network", "192.168.1.20", PeerClass{PeerKindProxy, false}},
		{"own address", "172.18.0.4", PeerClass{PeerKindUnknown, true}},
		{"own address, second interface", "10.9.0.3", PeerClass{PeerKindUnknown, true}},
		{"own address, IPv6", "fd00:18::4", PeerClass{PeerKindUnknown, true}},
		{"first address", "172.18.0.1", PeerClass{PeerKindGateway, true}},
		{"first address, IPv6", "fd00:18::1", PeerClass{PeerKindGateway, true}},
		{"route gateway", "10.9.0.254", PeerClass{PeerKindGateway, true}},
		{"Docker Desktop", "192.168.65.1", PeerClass{PeerKindGateway, false}},
		{"Podman Machine, gateway", "192.168.127.1", PeerClass{PeerKindGateway, false}},
		{"Podman Machine, virtual machine", "192.168.127.2", PeerClass{PeerKindGateway, false}},
		{"Podman Machine, host", "192.168.127.254", PeerClass{PeerKindGateway, false}},
		{"slirp4netns", "10.0.2.2", PeerClass{PeerKindGateway, false}},
		{"pasta", "169.254.1.2", PeerClass{PeerKindGateway, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, newPeerHost().classify(tc.addr))
		})
	}
	assert.Equal(t, PeerClass{Kind: PeerKindUnknown}, newPeerHost().classifier().Classify(netip.Addr{}))
}

// An address of Charon's own is unknown even when it is also the first address of its network.
func TestClassifyPeer_OwnAddressComesBeforeGateway(t *testing.T) {
	h := newPeerHost()
	h.addrs["eth0"] = []string{"172.18.0.1/16"}
	assert.Equal(t, PeerKindUnknown, h.classify("172.18.0.1").Kind)
}

func TestClassifyPeer_UnreadableStateIsUnknown(t *testing.T) {
	denied := errors.New("denied")

	h := newPeerHost()
	h.err = denied
	for _, addr := range []string{"172.18.0.5", "172.18.0.1", "192.168.65.1"} {
		assert.Equal(t, PeerClass{Kind: PeerKindUnknown}, h.classify(addr), addr)
	}

	for name, breakTable := range map[string]func(*network.HostNetworks){
		"IPv4 routes": func(n *network.HostNetworks) { n.IPv4RouteTable = func() ([]byte, error) { return nil, denied } },
		"IPv6 routes": func(n *network.HostNetworks) { n.IPv6RouteTable = func() ([]byte, error) { return nil, denied } },
		"addresses": func(n *network.HostNetworks) {
			n.Addrs = func(net.Interface) ([]net.Addr, error) { return nil, denied }
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newPeerHost().classifier()
			breakTable(&c.networks)
			assert.Equal(t, PeerClass{Kind: PeerKindUnknown}, c.Classify(netip.MustParseAddr("172.18.0.5")))
		})
	}
}

func TestClassifyPeer_OnlyABridgeConnectionIsAttached(t *testing.T) {
	for _, driver := range []string{"macvlan", "ipvlan", "tun", "bridge", ""} {
		h := newPeerHost()
		h.drivers["eth0"] = driver
		assert.Equal(t, PeerClass{PeerKindProxy, false}, h.classify("172.18.0.5"), driver)
	}

	h := newPeerHost()
	delete(h.drivers, "eth0")
	assert.Equal(t, PeerClass{PeerKindProxy, false}, h.classify("172.18.0.5"), "unreadable driver")
}

// In a system container such as LXC, eth0 is also a veth, but its bridge can be the home network.
func TestClassifyPeer_BridgeConnectionToTheHomeNetworkIsNotAttached(t *testing.T) {
	h := newPeerHost()
	h.markers = nil
	h.addrs["eth0"] = []string{"192.168.1.10/24"}
	assert.Equal(t, PeerClass{PeerKindProxy, false}, h.classify("192.168.1.20"))
}

func TestClassifyPeer_AttachedNeedsAContainerMarker(t *testing.T) {
	for _, tc := range []struct {
		name    string
		markers map[string]error
		want    bool
	}{
		{"Docker", map[string]error{"/.dockerenv": nil}, true},
		{"Podman", map[string]error{"/run/.containerenv": nil}, true},
		{"none", nil, false},
		{"unreadable", map[string]error{"/.dockerenv": fs.ErrPermission, "/run/.containerenv": fs.ErrPermission}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPeerHost()
			h.markers = tc.markers
			assert.Equal(t, PeerClass{PeerKindProxy, tc.want}, h.classify("172.18.0.5"))
		})
	}
}

func TestClassifyPeer_OverlappingNetworksMustAllBeBridges(t *testing.T) {
	h := newPeerHost()
	h.addrs["eth1"] = []string{"172.18.7.3/16"}
	assert.True(t, h.classify("172.18.0.5").Attached)
	h.drivers["eth1"] = "macvlan"
	assert.False(t, h.classify("172.18.0.5").Attached)
}

func TestClassifyPeer_HostNetworkIsNeverAttached(t *testing.T) {
	h := newPeerHost()
	h.ifaces = append(h.ifaces, net.Interface{Name: "docker0"})
	assert.Equal(t, PeerClass{PeerKindProxy, false}, h.classify("172.18.0.5"))
}

func TestClassifyPeer_CachesTheNetworkState(t *testing.T) {
	h := newPeerHost()
	h.err = errors.New("denied")
	c := h.classifier()
	peer := netip.MustParseAddr("172.18.0.5")

	assert.Equal(t, PeerKindUnknown, c.Classify(peer).Kind)
	reads := h.reads
	h.err = nil
	h.clock = h.clock.Add(29 * time.Second)
	assert.Equal(t, PeerKindUnknown, c.Classify(peer).Kind, "an error is cached too")
	assert.Equal(t, reads, h.reads)

	h.clock = h.clock.Add(time.Second)
	assert.Equal(t, PeerKindProxy, c.Classify(peer).Kind)
}

// Reads the real host. Only checks what holds anywhere.
func TestClassifyPeer_RealHost(t *testing.T) {
	c := NewProxyPeerClassifier(selfhop.NewLocalAddrs())
	assert.Equal(t, PeerKindUnknown, c.Classify(netip.MustParseAddr("127.0.0.1")).Kind)
}

func TestNetworkGateways(t *testing.T) {
	h := newPeerHost()
	h.routes += "eth1\t00000000\t0100090A\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" // also the first address of eth1
	got := h.classifier().NetworkGateways()
	want := []string{"10.9.0.254", "10.9.0.1", "172.18.0.1", "fd00:18::1"}
	names := make([]string, 0, len(got))
	for _, a := range got {
		names = append(names, a.String())
	}
	assert.Equal(t, want, names, "each once, without the addresses of container runtimes")

	h = newPeerHost()
	h.addrs["eth0"] = []string{"172.18.0.1/16"}
	assert.NotContains(t, h.classifier().NetworkGateways(), netip.MustParseAddr("172.18.0.1"), "Charon's own address")

	h = newPeerHost()
	h.err = errors.New("denied")
	got = h.classifier().NetworkGateways()
	assert.NotNil(t, got)
	assert.Empty(t, got)
}
