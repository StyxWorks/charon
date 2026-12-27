package testutil

import "strings"

// cloudflareTokenLength is within the 35 to 50 characters the Cloudflare provider accepts.
const cloudflareTokenLength = 40

// CloudflareToken returns a fake API token that passes the Cloudflare provider's format
// check. Different labels give different tokens, and equal labels the same one. Labels may
// hold letters, digits, '-' and '_', up to 33 characters.
func CloudflareToken(label string) string {
	token := "fake-" + label + "-"
	return token + strings.Repeat("0", max(0, cloudflareTokenLength-len(token)))
}
