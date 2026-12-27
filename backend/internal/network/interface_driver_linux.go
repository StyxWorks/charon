package network

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// InterfaceDriver returns the name of the kernel driver behind a network
// interface, such as "veth" or "macvlan". It needs no privileges.
func InterfaceDriver(name string) (string, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("open socket for driver of %s: %w", name, err)
	}
	defer func() { _ = unix.Close(fd) }()

	info, err := unix.IoctlGetEthtoolDrvinfo(fd, name)
	if err != nil {
		return "", fmt.Errorf("read driver of %s: %w", name, err)
	}
	return unix.ByteSliceToString(info.Driver[:]), nil
}
