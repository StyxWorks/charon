package caddy

import (
	"net/mail"
	"strings"
)

// UsableACMEEmail returns the address as it may be sent to Caddy, without surrounding spaces. It reports false for
// anything but one plain address, and for an address with braces, which Caddy reads as a placeholder.
func UsableACMEEmail(raw string) (string, bool) {
	address := strings.TrimSpace(raw)
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || strings.ContainsAny(address, "{}") {
		return "", false
	}
	return address, true
}
