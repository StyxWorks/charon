package caddy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Folders CertMagic stores a certificate under, one per certificate authority. They must match Caddy's storage layout:
// check them when Caddy or CertMagic is updated.
const (
	letsEncryptFolder        = "acme-v02.api.letsencrypt.org-directory"
	letsEncryptStagingFolder = "acme-staging-v02.api.letsencrypt.org-directory"
	zeroSSLFolder            = "zerossl"
)

// storedCertificateLookup reports whether Caddy's storage holds a certificate for wildcard that Caddy would still
// serve, from one of the given issuer folders.
type storedCertificateLookup func(wildcard string, issuerFolders []string) bool

// issuerFolders returns the storage folders of the certificate authorities buildIssuers uses for the same settings.
// Without an email no policy is built, and Caddy uses Let's Encrypt production whatever the settings say.
func (s issuerSettings) issuerFolders() []string {
	if s.acmeEmail == "" {
		return []string{letsEncryptFolder}
	}
	acme := letsEncryptFolder
	if s.staging {
		acme = letsEncryptStagingFolder
	}
	switch s.sslProvider {
	case "letsencrypt":
		return []string{acme}
	case "zerossl":
		return []string{zeroSSLFolder}
	default: // "both" or empty
		return []string{acme, zeroSSLFolder}
	}
}

// storedCertificatesIn returns the lookup for the certificates below Caddy's storage root.
func storedCertificatesIn(storageDir string) storedCertificateLookup {
	return func(wildcard string, issuerFolders []string) bool {
		return slices.ContainsFunc(issuerFolders, func(folder string) bool {
			return hasStoredCertificate(filepath.Join(storageDir, "certificates", folder), wildcard)
		})
	}
}

// hasStoredCertificate reports whether the issuer folder holds an unexpired certificate for wildcard. Caddy needs the
// certificate, key and metadata files, so a missing one means there is no certificate. A certificate that is there but
// cannot be read counts as present: keeping the name costs a failed request, dropping it could remove HTTPS. The key is
// never read.
func hasStoredCertificate(issuerDir, wildcard string) bool {
	name := strings.Replace(wildcard, "*", "wildcard_", 1)
	base := filepath.Join(issuerDir, name, name)
	for _, extension := range []string{".crt", ".key", ".json"} {
		if _, err := os.Stat(base + extension); errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	bundle, err := os.ReadFile(base + ".crt") // #nosec G304 -- the storage directory and a validated domain name
	if err != nil {
		return true
	}
	leaf, err := parseLeafCertificate(bundle)
	if err != nil {
		return true
	}
	now := time.Now()
	return slices.Contains(leaf.DNSNames, wildcard) && !now.Before(leaf.NotBefore) && !now.After(leaf.NotAfter)
}
