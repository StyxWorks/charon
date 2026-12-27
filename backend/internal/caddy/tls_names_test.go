package caddy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// testCertificatePEM returns a self-signed certificate for names, valid from notBefore to notAfter.
func testCertificatePEM(t *testing.T, commonName string, notBefore, notAfter time.Time, names ...string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: commonName},
		DNSNames:     names,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func validCertificatePEM(t *testing.T, names ...string) string {
	t.Helper()
	return testCertificatePEM(t, "", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), names...)
}

// The expected values are those of CertMagic v0.25.6 (SubjectIsInternal, SubjectQualifiesForPublicCert).
func TestInternalNames(t *testing.T) {
	tests := []struct {
		name             string
		internalSuffix   bool
		internalWildcard bool
	}{
		{"localhost", true, false},
		{"app.localhost", true, false},
		{"app.local", true, false},
		{"app.internal", true, false},
		{"app.home.arpa", true, false},
		{"home.arpa", false, false},
		{"app.lan", false, false},
		{"example.com", false, false},
		{"mylocal", false, false},
		{"*.localhost", true, true},
		{"*.home.arpa", true, true},
		{"*.app.internal", true, true},
		{"*.lan", false, true},
		{"*.corp", false, true},
		{"*.example.lan", false, false},
		{"*.example.org", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.internalSuffix, hasInternalSuffix(tt.name))
			require.Equal(t, tt.internalWildcard, isInternalWildcard(tt.name))
		})
	}
}

func TestParentWildcard(t *testing.T) {
	require.Equal(t, "*.example.org", parentWildcard("app.example.org"))
	require.Equal(t, "*.org", parentWildcard("example.org"))
	require.Empty(t, parentWildcard("nas"))
}

func TestCertificateNames(t *testing.T) {
	bundle := testCertificatePEM(t, "CN.Example.org", time.Now(), time.Now().Add(time.Hour), "App.example.org", "*.example.org")
	require.Equal(t, []string{"cn.example.org", "app.example.org", "*.example.org"}, certificateNames(bundle))
	require.Empty(t, certificateNames("not a certificate"))
	require.Empty(t, certificateNames("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"))
}
