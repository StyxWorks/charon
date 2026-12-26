package services

import (
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security/selfhop"
)

// PeerKind says what an untrusted private peer most likely is.
type PeerKind string

const (
	// PeerKindProxy is any peer that is not one of the others.
	PeerKindProxy PeerKind = "proxy"
	// PeerKindGateway is an address that many visitors can share, so trusting it is rarely right.
	PeerKindGateway PeerKind = "gateway"
	// PeerKindUnknown is an address of Charon itself, or any peer while the network state cannot be read.
	PeerKindUnknown PeerKind = "unknown"
)

// PeerClass is the result of classifying a peer.
type PeerClass struct {
	Kind PeerKind
	// Attached is true when the peer is a neighbour on a container bridge network of Charon's.
	Attached bool
}

// peerNetworkTTL is how long the network state is reused, a failed read included.
const peerNetworkTTL = 30 * time.Second

// bridgeDriver is the kernel driver of a container's normal bridge connection. It does not prove a container-only network:
// in a system container such as LXC the same driver can lead to the home network. See inContainer.
const bridgeDriver = "veth"

// containerMarkers are the files that Docker and Podman create in every container.
var containerMarkers = []string{"/.dockerenv", "/run/.containerenv"}

// runtimeNATAddrs are addresses from which container runtimes deliver translated traffic by default. They can lie
// outside Charon's own networks, so its routes do not show them.
var runtimeNATAddrs = []netip.Addr{
	// Docker Desktop, network 192.168.65.0/24: gateway, host and virtual machine addresses of current and older versions.
	netip.MustParseAddr("192.168.65.1"),
	netip.MustParseAddr("192.168.65.2"),
	netip.MustParseAddr("192.168.65.3"),
	netip.MustParseAddr("192.168.65.254"),
	// Podman Machine with gvproxy, network 192.168.127.0/24: gateway, virtual machine and host.
	netip.MustParseAddr("192.168.127.1"),
	netip.MustParseAddr("192.168.127.2"),
	netip.MustParseAddr("192.168.127.254"),
	// Rootless Docker and Podman with slirp4netns, network 10.0.2.0/24: gateway and tap device.
	netip.MustParseAddr("10.0.2.2"),
	netip.MustParseAddr("10.0.2.100"),
	// Rootless Podman with pasta: the address that stands for the host.
	netip.MustParseAddr("169.254.1.2"),
}

// peerNetworks is the network state one classification needs.
type peerNetworks struct {
	err         error
	inContainer bool // Docker or Podman runs this process
	hostNetwork bool
	gateways    []netip.Addr // route gateways and the first address of each network
	addrs       []network.InterfaceAddr
	bridged     map[string]bool // interfaces whose driver is bridgeDriver
}

// ProxyPeerClassifier tells a likely reverse proxy from a network gateway. It is safe for concurrent use.
type ProxyPeerClassifier struct {
	networks network.HostNetworks
	driver   func(iface string) (string, error)
	stat     func(name string) (fs.FileInfo, error)
	isOwn    func(netip.Addr) bool
	now      func() time.Time

	mu      sync.Mutex
	state   *peerNetworks // nil until the first read
	fetched time.Time
}

// NewProxyPeerClassifier returns a classifier for the real host. local knows Charon's own addresses.
func NewProxyPeerClassifier(local *selfhop.LocalAddrs) *ProxyPeerClassifier {
	return &ProxyPeerClassifier{
		networks: network.SystemHostNetworks(),
		driver:   network.InterfaceDriver,
		stat:     os.Stat,
		isOwn:    local.IsOwnAddr,
		now:      time.Now,
	}
}

// Classify says what the peer at addr most likely is. The zone is ignored and an IPv4-mapped address counts as IPv4.
func (c *ProxyPeerClassifier) Classify(addr netip.Addr) PeerClass {
	addr = addr.WithZone("").Unmap()
	state := c.current()
	if !addr.IsValid() || state.err != nil {
		return PeerClass{Kind: PeerKindUnknown}
	}
	class := PeerClass{Kind: PeerKindProxy, Attached: state.attached(addr)}
	switch {
	case c.isOwn(addr):
		class.Kind = PeerKindUnknown
	case slices.Contains(state.gateways, addr), slices.Contains(runtimeNATAddrs, addr):
		class.Kind = PeerKindGateway
	}
	return class
}

// NetworkGateways returns the gateways of Charon's own networks: those of its routes and the first address of each
// network, without addresses of Charon itself. It is empty, never nil, while the network state cannot be read.
func (c *ProxyPeerClassifier) NetworkGateways() []netip.Addr {
	out := []netip.Addr{}
	for _, gateway := range c.current().gateways {
		if !slices.Contains(out, gateway) && !c.isOwn(gateway) {
			out = append(out, gateway)
		}
	}
	return out
}

// current returns the cached network state and reads it again when it is too old.
func (c *ProxyPeerClassifier) current() *peerNetworks {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.now(); c.state == nil || now.Sub(c.fetched) >= peerNetworkTTL {
		c.state, c.fetched = c.read(), now
	}
	return c.state
}

// read collects the network state. A driver that cannot be read only means that its interface is not a bridge
// connection; any other failure makes every peer unknown.
func (c *ProxyPeerClassifier) read() *peerNetworks {
	ifaces, err := c.networks.Interfaces()
	if err != nil {
		return &peerNetworks{err: fmt.Errorf("list interfaces: %w", err)}
	}
	addrs, err := c.networks.InterfaceAddrs()
	if err != nil {
		return &peerNetworks{err: err}
	}
	gateways, err := c.networks.Gateways()
	if err != nil {
		return &peerNetworks{err: err}
	}

	bridged := make(map[string]bool)
	for _, a := range addrs {
		if _, known := bridged[a.Interface]; !known {
			driver, err := c.driver(a.Interface)
			bridged[a.Interface] = err == nil && driver == bridgeDriver
		}
	}
	return &peerNetworks{
		inContainer: c.inContainer(),
		hostNetwork: network.IsDockerHostNetwork(ifaces),
		gateways:    append(gateways, network.FirstAddrs(addrs)...),
		addrs:       addrs,
		bridged:     bridged,
	}
}

// inContainer reports whether Docker or Podman runs this process. A marker that cannot be read counts as absent.
func (c *ProxyPeerClassifier) inContainer() bool {
	return slices.ContainsFunc(containerMarkers, func(name string) bool {
		_, err := c.stat(name)
		return err == nil
	})
}

// attached reports whether addr is a neighbour on a container bridge network. When several interfaces share its
// network, all of them must be bridge connections, because any of them may carry the traffic.
func (n *peerNetworks) attached(addr netip.Addr) bool {
	if !n.inContainer || n.hostNetwork {
		return false
	}
	found := false
	for _, a := range n.addrs {
		if !a.Prefix.Contains(addr) {
			continue
		}
		if !n.bridged[a.Interface] {
			return false
		}
		found = true
	}
	return found
}
