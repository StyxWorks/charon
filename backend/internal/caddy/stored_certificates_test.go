package caddy

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const testWildcard = "*.example.org"

// storeCertificate writes the three files CertMagic keeps for the test wildcard and returns the path of the certificate.
func storeCertificate(t *testing.T, storageDir, issuerFolder, certificate string) string {
	t.Helper()
	dir := filepath.Join(storageDir, "certificates", issuerFolder, "wildcard_.example.org")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for extension, content := range map[string]string{".crt": certificate, ".key": "fake key", ".json": "{}"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "wildcard_.example.org"+extension), []byte(content), 0o600))
	}
	return filepath.Join(dir, "wildcard_.example.org.crt")
}

// The names are part of Caddy's storage layout. Check them against CertMagic before changing this test.
func TestIssuerFolders(t *testing.T) {
	const (
		production = "acme-v02.api.letsencrypt.org-directory"
		staging    = "acme-staging-v02.api.letsencrypt.org-directory"
		zeroSSL    = "acme.zerossl.com-v2-dv90" // lowercase, unlike the URL
		email      = "admin@example.org"
	)
	tests := []struct {
		name     string
		settings issuerSettings
		want     []string
	}{
		{"letsencrypt", issuerSettings{acmeEmail: email, sslProvider: "letsencrypt"}, []string{production}},
		{"letsencrypt staging", issuerSettings{acmeEmail: email, sslProvider: "letsencrypt", staging: true}, []string{staging}},
		{"zerossl", issuerSettings{acmeEmail: email, sslProvider: "zerossl"}, []string{zeroSSL}},
		{"both", issuerSettings{acmeEmail: email}, []string{production, zeroSSL}},
		// A test system must not get trusted certificates from the fallback.
		{"both staging", issuerSettings{acmeEmail: email, staging: true}, []string{staging}},
		// ZeroSSL needs an email (GitHub #2500).
		{"no email, letsencrypt", issuerSettings{sslProvider: "letsencrypt"}, []string{production}},
		{"no email, staging", issuerSettings{sslProvider: "letsencrypt", staging: true}, []string{staging}},
		{"no email, zerossl", issuerSettings{sslProvider: "zerossl"}, []string{production}},
		{"no email, both", issuerSettings{}, []string{production}},
		{"no email, both staging", issuerSettings{staging: true}, []string{staging}},
		{"unusable email, zerossl", issuerSettings{acmeEmail: "{x}@example.org", sslProvider: "zerossl"}, []string{production}},
		{"unusable email, both", issuerSettings{acmeEmail: "{x}@example.org"}, []string{production}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { require.Equal(t, tt.want, tt.settings.issuerFolders()) })
	}
}

func TestStoredCertificatesIn(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name  string
		store func(t *testing.T, storageDir string)
		want  bool
	}{
		{"absent", func(*testing.T, string) {}, false},
		{"valid", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptFolder, validCertificatePEM(t, testWildcard))
		}, true},
		{"second issuer in use", func(t *testing.T, dir string) {
			storeCertificate(t, dir, zeroSSLFolder, validCertificatePEM(t, testWildcard))
		}, true},
		{"issuer not in use", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptStagingFolder, validCertificatePEM(t, testWildcard))
		}, false},
		{"expired", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptFolder, testCertificatePEM(t, "", now.Add(-2*time.Hour), now.Add(-time.Hour), testWildcard))
		}, false},
		{"not valid yet", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptFolder, testCertificatePEM(t, "", now.Add(time.Hour), now.Add(2*time.Hour), testWildcard))
		}, false},
		{"other name", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptFolder, validCertificatePEM(t, "example.org"))
		}, false},
		{"key missing", func(t *testing.T, dir string) {
			crt := storeCertificate(t, dir, letsEncryptFolder, validCertificatePEM(t, testWildcard))
			require.NoError(t, os.Remove(crt[:len(crt)-len(".crt")]+".key"))
		}, false},
		// A directory in place of the file cannot be read by any user, root included.
		{"unreadable", func(t *testing.T, dir string) {
			crt := storeCertificate(t, dir, letsEncryptFolder, "")
			require.NoError(t, os.Remove(crt))
			require.NoError(t, os.Mkdir(crt, 0o700))
		}, true},
		{"not a certificate", func(t *testing.T, dir string) {
			storeCertificate(t, dir, letsEncryptFolder, "garbage")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.store(t, dir)
			require.Equal(t, tt.want, storedCertificatesIn(dir)(testWildcard, []string{letsEncryptFolder, zeroSSLFolder}))
		})
	}
}
