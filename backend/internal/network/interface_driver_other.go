//go:build !linux

package network

import (
	"errors"
	"fmt"
)

// InterfaceDriver is only available on Linux.
func InterfaceDriver(name string) (string, error) {
	return "", fmt.Errorf("read driver of %s: %w", name, errors.ErrUnsupported)
}
