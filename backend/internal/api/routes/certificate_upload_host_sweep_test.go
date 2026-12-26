package routes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// writeSelfSignedAutomaticCert writes a self-signed ACME-style certificate file for domain under
// dataDir/certificates, so a sync sees an automatic certificate for that domain.
func writeSelfSignedAutomaticCert(t *testing.T, dataDir, domain string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: domain},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{domain},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	certRoot := filepath.Join(dataDir, "certificates")
	require.NoError(t, os.MkdirAll(certRoot, 0o755)) //nolint:gosec // G301: 0755 standard for test directories
	require.NoError(t, os.WriteFile(filepath.Join(certRoot, domain+".crt"), certPEM, 0o600))
}

// TestStartupSweep_AttachedUploadSurvivesSyncAndHostSweep runs the real start-up order: the certificate
// sync, then the ProxyHost assignment sweep that Register runs. A host pinned to an upload keeps it.
func TestStartupSweep_AttachedUploadSurvivesSyncAndHostSweep(t *testing.T) {
	const domain = "startup-upload.example.com"
	dataDir := t.TempDir()
	writeSelfSignedAutomaticCert(t, dataDir, domain)

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.SSLCertificate{}, &models.ProxyHost{}))

	upload := models.SSLCertificate{
		UUID: uuid.NewString(), Name: domain, Domains: domain,
		Provider: "custom", Certificate: "uploaded-pem", Fingerprint: "upload-fp",
	}
	require.NoError(t, db.Create(&upload).Error)
	uploadID := upload.ID
	host := models.ProxyHost{
		UUID: uuid.NewString(), DomainNames: domain, ForwardHost: "10.0.0.2", ForwardPort: 80,
		CertificateID: &uploadID,
	}
	require.NoError(t, db.Create(&host).Error)

	svc := services.NewCertificateService(dataDir, db, nil)
	require.NoError(t, svc.SyncFromDisk())
	cleanInvalidLetsEncryptCertAssignments(db, "proxy_hosts", func(h models.ProxyHost) string { return h.DomainNames })

	var reloaded models.ProxyHost
	require.NoError(t, db.First(&reloaded, host.ID).Error)
	require.NotNil(t, reloaded.CertificateID)
	assert.Equal(t, uploadID, *reloaded.CertificateID)

	var kept models.SSLCertificate
	require.NoError(t, db.First(&kept, uploadID).Error)
	assert.Equal(t, "uploaded-pem", kept.Certificate)
}

// TestStartupSweep_AutomaticAssignmentIsStillCleared is the positive control for the host sweep: a host
// pinned to an automatic (letsencrypt) row is unassigned, so the test above is meaningful.
func TestStartupSweep_AutomaticAssignmentIsStillCleared(t *testing.T) {
	const domain = "startup-auto.example.com"
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.SSLCertificate{}, &models.ProxyHost{}))

	auto := models.SSLCertificate{UUID: uuid.NewString(), Name: domain, Domains: domain, Provider: "letsencrypt"}
	require.NoError(t, db.Create(&auto).Error)
	autoID := auto.ID
	host := models.ProxyHost{
		UUID: uuid.NewString(), DomainNames: domain, ForwardHost: "10.0.0.2", ForwardPort: 80,
		CertificateID: &autoID,
	}
	require.NoError(t, db.Create(&host).Error)

	cleanInvalidLetsEncryptCertAssignments(db, "proxy_hosts", func(h models.ProxyHost) string { return h.DomainNames })

	var reloaded models.ProxyHost
	require.NoError(t, db.First(&reloaded, host.ID).Error)
	assert.Nil(t, reloaded.CertificateID)
}
