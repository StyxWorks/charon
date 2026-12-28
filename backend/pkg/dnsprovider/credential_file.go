package dnsprovider

import "strings"

// credentialPathPrefix starts the credential keys that Charon sets itself.
const credentialPathPrefix = "charon:file:"

// FileCredentialProvider is implemented by providers whose Caddy module reads a credential from a file. It is optional.
// Charon writes each file so that only its own user can read it, and gives BuildCaddyConfig the path under
// CredentialPathKey(field). BuildCaddyConfig must return nil when that path is missing.
type FileCredentialProvider interface {
	// CredentialFiles returns file content keyed by credential field name. The error is logged, so it must never contain
	// a credential value.
	CredentialFiles(creds map[string]string) (map[string][]byte, error)
}

// CredentialPathKey is the reserved credential key that carries the path for field.
func CredentialPathKey(field string) string {
	return credentialPathPrefix + field
}

// IsCredentialPathKey reports whether key is reserved for a path that only Charon may set.
func IsCredentialPathKey(key string) bool {
	return strings.HasPrefix(key, credentialPathPrefix)
}
