package network

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The kernel routing tables. They are fixed kernel interfaces, not operator
// configuration, so they are not read from internal/config.
const (
	procNetRoutePath     = "/proc/net/route"
	procNetIPv6RoutePath = "/proc/net/ipv6_route"
)

// Route flags from linux/route.h. Both tables use them.
const (
	rtfUp      = 0x1
	rtfGateway = 0x2
)

// HostNetworks reads the networks this process is attached to. Every source is a
// field so tests never read the real host.
type HostNetworks struct {
	Interfaces     func() ([]net.Interface, error)
	Addrs          func(net.Interface) ([]net.Addr, error)
	IPv4RouteTable func() ([]byte, error) // contents of /proc/net/route; error off Linux
	IPv6RouteTable func() ([]byte, error) // contents of /proc/net/ipv6_route; error off Linux
}

// SystemHostNetworks reads the real host.
func SystemHostNetworks() HostNetworks {
	return HostNetworks{
		Interfaces:     net.Interfaces,
		Addrs:          func(ifc net.Interface) ([]net.Addr, error) { return ifc.Addrs() },
		IPv4RouteTable: func() ([]byte, error) { return os.ReadFile(procNetRoutePath) },
		IPv6RouteTable: func() ([]byte, error) { return os.ReadFile(procNetIPv6RoutePath) },
	}
}

// InterfaceAddr is one address on a running interface.
type InterfaceAddr struct {
	Interface string
	Addr      netip.Addr
	Prefix    netip.Prefix // masked
}

// InterfaceAddrs lists every address on running interfaces, loopback included.
func (h HostNetworks) InterfaceAddrs() ([]InterfaceAddr, error) {
	ifaces, err := h.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list interfaces: %w", err)
	}
	var out []InterfaceAddr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := h.Addrs(ifc)
		if err != nil {
			return nil, fmt.Errorf("list addresses of %s: %w", ifc.Name, err)
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			addr := p.Addr().Unmap()
			out = append(out, InterfaceAddr{
				Interface: ifc.Name,
				Addr:      addr,
				Prefix:    netip.PrefixFrom(addr, p.Bits()).Masked(),
			})
		}
	}
	return out, nil
}

// Gateways returns the gateway of every IPv4 and IPv6 route that has one, not
// only of default routes. It fails when a table, or a row of it, cannot be read,
// so a caller never takes a partial list for a complete one.
func (h HostNetworks) Gateways() ([]netip.Addr, error) {
	table, err := h.IPv4RouteTable()
	if err != nil {
		return nil, fmt.Errorf("read IPv4 routes: %w", err)
	}
	routes, err := IPv4GatewayRoutes(table)
	if err != nil {
		return nil, fmt.Errorf("read IPv4 routes: %w", err)
	}
	var out []netip.Addr
	for _, r := range routes {
		// The kernel prints zero when the gateway of an IPv4 route is an IPv6 address.
		if !r.Gateway.IsUnspecified() {
			out = append(out, r.Gateway)
		}
	}

	table, err = h.ipv6Routes()
	if err != nil {
		return nil, fmt.Errorf("read IPv6 routes: %w", err)
	}
	ipv6, err := ipv6Gateways(table)
	if err != nil {
		return nil, fmt.Errorf("read IPv6 routes: %w", err)
	}
	return append(out, ipv6...), nil
}

// ipv6Routes reads the IPv6 table. The file does not exist when the kernel has no
// IPv6, which counts as an empty table unless an interface has an IPv6 address.
func (h HostNetworks) ipv6Routes() ([]byte, error) {
	table, err := h.IPv6RouteTable()
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return table, err
	}
	addrs, addrsErr := h.InterfaceAddrs()
	if addrsErr != nil {
		return nil, addrsErr
	}
	for _, a := range addrs {
		if a.Addr.Is6() && !a.Addr.IsLoopback() {
			return nil, err
		}
	}
	return nil, nil
}

// GatewayRoute is one active IPv4 route that goes through a gateway.
type GatewayRoute struct {
	Interface string
	Default   bool       // destination 0.0.0.0
	Gateway   netip.Addr // invalid when the row's gateway cannot be read
	Metric    uint64
	HasMetric bool // false when the row's metric is missing or cannot be read
}

// IPv4GatewayRoutes returns the active routes with a gateway in a /proc/net/route
// table. The error names the rows it could not read; the routes are valid even
// then, for callers that make do with what is readable.
func IPv4GatewayRoutes(table []byte) ([]GatewayRoute, error) {
	var out []GatewayRoute
	var errs []error
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || (len(fields) > 1 && fields[1] == "Destination") {
			continue
		}
		if len(fields) < 4 {
			errs = append(errs, fmt.Errorf("route row has %d fields", len(fields)))
			continue
		}
		active, err := hasActiveGateway(fields[3])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !active {
			continue
		}
		gateway, err := parseIPv4Gateway(fields[2])
		if err != nil {
			errs = append(errs, err)
		}
		route := GatewayRoute{Interface: fields[0], Default: fields[1] == "00000000", Gateway: gateway}
		if len(fields) >= 8 {
			if metric, err := strconv.ParseUint(fields[6], 10, 32); err == nil {
				route.Metric, route.HasMetric = metric, true
			}
		}
		out = append(out, route)
	}
	return out, errors.Join(errs...)
}

// ipv6Gateways returns the gateways of the active routes in a
// /proc/net/ipv6_route table, which has no header row.
func ipv6Gateways(table []byte) ([]netip.Addr, error) {
	var out []netip.Addr
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 10 {
			return nil, fmt.Errorf("route row has %d fields", len(fields))
		}
		active, err := hasActiveGateway(fields[8])
		if err != nil {
			return nil, err
		}
		if !active {
			continue
		}
		raw, err := hex.DecodeString(fields[4])
		if err != nil || len(raw) != net.IPv6len {
			return nil, fmt.Errorf("invalid route gateway %q", fields[4])
		}
		out = append(out, netip.AddrFrom16([16]byte(raw)))
	}
	return out, nil
}

// hasActiveGateway reports whether a route's flags say it is up and has a gateway.
func hasActiveGateway(flags string) (bool, error) {
	f, err := strconv.ParseUint(flags, 16, 32)
	if err != nil {
		return false, fmt.Errorf("invalid route flags: %w", err)
	}
	return f&rtfUp != 0 && f&rtfGateway != 0, nil
}

// parseIPv4Gateway reads an address that /proc/net/route stores as little-endian hex.
func parseIPv4Gateway(s string) (netip.Addr, error) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != net.IPv4len {
		return netip.Addr{}, fmt.Errorf("invalid route gateway %q", s)
	}
	var b [net.IPv4len]byte
	binary.LittleEndian.PutUint32(b[:], binary.BigEndian.Uint32(raw))
	return netip.AddrFrom4(b), nil
}

// FirstAddrs returns the first address of each attached network, where container
// runtimes place their gateway. Loopback is left out, and so are networks of one
// or two addresses, which have no room for a gateway of their own.
func FirstAddrs(addrs []InterfaceAddr) []netip.Addr {
	var out []netip.Addr
	for _, a := range addrs {
		if !a.Prefix.IsValid() || a.Addr.IsLoopback() || a.Addr.BitLen()-a.Prefix.Bits() < 2 {
			continue
		}
		if first := a.Prefix.Addr().Next(); !slices.Contains(out, first) {
			out = append(out, first)
		}
	}
	return out
}

// IsDockerHostNetwork reports whether the interface list shows the host's
// Docker bridges. Charon then shares the host namespace, so "its own Docker
// network" does not exist.
func IsDockerHostNetwork(ifaces []net.Interface) bool {
	return slices.ContainsFunc(ifaces, func(ifc net.Interface) bool {
		return ifc.Name == "docker0" || strings.HasPrefix(ifc.Name, "br-")
	})
}
