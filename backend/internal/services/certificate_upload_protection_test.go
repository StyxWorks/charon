package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// uploadProtectionFixture is a database plus an automatic certificate root for one domain.
type uploadProtectionFixture struct {
	db       *gorm.DB
	dataDir  string
	certRoot string
	domain   string
}

func newUploadProtectionFixture(t *testing.T, domain string) uploadProtectionFixture {
	t.Helper()
	dataDir := t.TempDir()
	certRoot := filepath.Join(dataDir, "certificates")
	require.NoError(t, os.MkdirAll(certRoot, 0o755)) //nolint:gosec // G301: 0755 standard for test directories

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.SSLCertificate{}, &models.ProxyHost{}))
	return uploadProtectionFixture{db: db, dataDir: dataDir, certRoot: certRoot, domain: domain}
}

// writeAutomaticFile writes an ACME-style certificate file for the fixture domain and returns its PEM.
func (f uploadProtectionFixture) writeAutomaticFile(t *testing.T) []byte {
	t.Helper()
	certPEM, _ := generateTestCertAndKey(t, f.domain, time.Now().Add(24*time.Hour))
	require.NoError(t, os.WriteFile(filepath.Join(f.certRoot, f.domain+".crt"), certPEM, 0o600))
	return certPEM
}

func (f uploadProtectionFixture) createRow(t *testing.T, row models.SSLCertificate) models.SSLCertificate {
	t.Helper()
	if row.UUID == "" {
		row.UUID = uuid.NewString()
	}
	if row.Name == "" {
		row.Name = f.domain
	}
	row.Domains = f.domain
	require.NoError(t, f.db.Create(&row).Error)
	return row
}

func (f uploadProtectionFixture) rowsForDomain(t *testing.T) []models.SSLCertificate {
	t.Helper()
	var rows []models.SSLCertificate
	require.NoError(t, f.db.Where("domains = ?", f.domain).Order("id").Find(&rows).Error)
	return rows
}

func (f uploadProtectionFixture) reload(t *testing.T, id uint) models.SSLCertificate {
	t.Helper()
	var row models.SSLCertificate
	require.NoError(t, f.db.First(&row, id).Error)
	return row
}

// TestSyncFromDisk_UploadWithLowerIDIsNotOverwritten covers an upload that is the first row for a domain
// that also has an automatic file: the upload must keep its content and provider, and the automatic
// certificate gets its own row.
func TestSyncFromDisk_UploadWithLowerIDIsNotOverwritten(t *testing.T) {
	f := newUploadProtectionFixture(t, "upload-first.example.com")
	autoPEM := f.writeAutomaticFile(t)

	upload := f.createRow(t, models.SSLCertificate{
		Provider:    "custom",
		Certificate: "uploaded-pem",
		Fingerprint: "upload-fp",
	})

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	kept := f.reload(t, upload.ID)
	assert.Equal(t, "custom", kept.Provider)
	assert.Equal(t, "uploaded-pem", kept.Certificate)

	rows := f.rowsForDomain(t)
	require.Len(t, rows, 2)
	auto := rows[1]
	assert.Equal(t, "letsencrypt", auto.Provider)
	assert.Equal(t, string(autoPEM), auto.Certificate)
}

// TestSyncFromDisk_AutomaticWithLowerIDIsUpdatedAndUploadKept is the regression guard for the existing
// protective case: an automatic row older than the upload is the one the sync updates.
func TestSyncFromDisk_AutomaticWithLowerIDIsUpdatedAndUploadKept(t *testing.T) {
	f := newUploadProtectionFixture(t, "auto-first.example.com")
	autoPEM := f.writeAutomaticFile(t)

	auto := f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "stale-auto"})
	upload := f.createRow(t, models.SSLCertificate{Provider: "custom", Certificate: "uploaded-pem", Fingerprint: "upload-fp"})

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	updatedAuto := f.reload(t, auto.ID)
	assert.Equal(t, "letsencrypt", updatedAuto.Provider)
	assert.Equal(t, string(autoPEM), updatedAuto.Certificate)

	kept := f.reload(t, upload.ID)
	assert.Equal(t, "custom", kept.Provider)
	assert.Equal(t, "uploaded-pem", kept.Certificate)
	assert.Len(t, f.rowsForDomain(t), 2)
}

// TestSyncFromDisk_AttachedUploadKeepsHostAssignment checks that an upload referenced by a host keeps
// that reference across repeated syncs. The start-up host assignment sweep is covered separately in the
// routes package, because it lives there.
func TestSyncFromDisk_AttachedUploadKeepsHostAssignment(t *testing.T) {
	f := newUploadProtectionFixture(t, "attached.example.com")
	f.writeAutomaticFile(t)

	upload := f.createRow(t, models.SSLCertificate{Provider: "custom", Certificate: "uploaded-pem", Fingerprint: "upload-fp"})
	uploadID := upload.ID
	require.NoError(t, f.db.Create(&models.ProxyHost{
		UUID: uuid.NewString(), DomainNames: f.domain, ForwardHost: "10.0.0.2", ForwardPort: 80,
		CertificateID: &uploadID,
	}).Error)

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())
	require.NoError(t, svc.SyncFromDisk())

	var host models.ProxyHost
	require.NoError(t, f.db.Where("domain_names = ?", f.domain).First(&host).Error)
	require.NotNil(t, host.CertificateID)
	assert.Equal(t, uploadID, *host.CertificateID)
	assert.Equal(t, "uploaded-pem", f.reload(t, uploadID).Certificate)
}

// TestSyncFromDisk_ConvertedRowSurvivesStaleSweep simulates a row already converted by the historical bug
// (automatic provider, uploaded key still present) with no automatic file on disk. It must not be deleted.
func TestSyncFromDisk_ConvertedRowSurvivesStaleSweep(t *testing.T) {
	f := newUploadProtectionFixture(t, "converted.example.com")

	converted := f.createRow(t, models.SSLCertificate{
		Provider:            "letsencrypt",
		Certificate:         "auto-pem-overwrote-upload",
		PrivateKeyEncrypted: "encrypted-upload-key",
		Fingerprint:         "upload-fp",
	})

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	kept := f.reload(t, converted.ID)
	assert.Equal(t, "encrypted-upload-key", kept.PrivateKeyEncrypted)
}

// TestDeleteCertificate_ConvertedRowLeavesAutomaticFilesUntouched deletes an already-converted row and
// verifies the Caddy/ACME files for the same domain (the real automatic certificate) survive.
func TestDeleteCertificate_ConvertedRowLeavesAutomaticFilesUntouched(t *testing.T) {
	f := newUploadProtectionFixture(t, "converted-delete.example.com")
	f.writeAutomaticFile(t)
	certFile := filepath.Join(f.certRoot, f.domain+".crt")
	keyFile := filepath.Join(f.certRoot, f.domain+".key")
	require.NoError(t, os.WriteFile(keyFile, []byte("key"), 0o600))

	converted := f.createRow(t, models.SSLCertificate{
		Provider:            "letsencrypt",
		PrivateKeyEncrypted: "encrypted-upload-key",
	})

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.DeleteCertificate(converted.UUID))

	var count int64
	require.NoError(t, f.db.Model(&models.SSLCertificate{}).Where("id = ?", converted.ID).Count(&count).Error)
	assert.Zero(t, count)
	assert.FileExists(t, certFile)
	assert.FileExists(t, keyFile)
}

// TestSyncFromDisk_NullMarkersAutomaticRowIsUpdatedNotDuplicated covers an automatic row whose
// private_key_enc and fingerprint are NULL (older schema rows). It must match and update in place.
func TestSyncFromDisk_NullMarkersAutomaticRowIsUpdatedNotDuplicated(t *testing.T) {
	f := newUploadProtectionFixture(t, "null-markers.example.com")
	autoPEM := f.writeAutomaticFile(t)

	auto := f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "stale-auto"})
	require.NoError(t, f.db.Exec("UPDATE ssl_certificates SET private_key_enc = NULL, fingerprint = NULL WHERE id = ?", auto.ID).Error)

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	rows := f.rowsForDomain(t)
	require.Len(t, rows, 1)
	assert.Equal(t, auto.ID, rows[0].ID)
	assert.Equal(t, string(autoPEM), rows[0].Certificate)
}

// newLegacyKeyRow adds the legacy private_key column and creates a converted row whose only upload
// marker is a plaintext key in that column.
func newLegacyKeyRow(t *testing.T, f uploadProtectionFixture) models.SSLCertificate {
	t.Helper()
	require.NoError(t, f.db.Exec("ALTER TABLE ssl_certificates ADD COLUMN private_key TEXT").Error)
	legacy := f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "uploaded-pem"})
	require.NoError(t, f.db.Exec("UPDATE ssl_certificates SET private_key = ? WHERE id = ?", "legacy-plaintext", legacy.ID).Error)
	return legacy
}

// TestSyncFromDisk_LegacyPlaintextKeyRowSurvivesSweepWithoutAutomaticFile covers a converted row that only
// has the legacy plaintext private_key column populated, and no automatic file for its domain. The sweep can
// only keep the row because the legacy marker is recognised, so disabling that clause fails this test.
func TestSyncFromDisk_LegacyPlaintextKeyRowSurvivesSweepWithoutAutomaticFile(t *testing.T) {
	f := newUploadProtectionFixture(t, "legacy-key.example.com")
	legacy := newLegacyKeyRow(t, f)

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	var count int64
	require.NoError(t, f.db.Model(&models.SSLCertificate{}).Where("id = ?", legacy.ID).Count(&count).Error)
	assert.Equal(t, int64(1), count, "row with only a legacy plaintext key must be kept")
}

// TestSyncFromDisk_LegacyPlaintextKeyRowNotMergedWithAutomaticFile covers a legacy-key upload whose domain
// also has an automatic file. The upload keeps its content and a separate automatic row is created.
func TestSyncFromDisk_LegacyPlaintextKeyRowNotMergedWithAutomaticFile(t *testing.T) {
	f := newUploadProtectionFixture(t, "legacy-merge.example.com")
	autoPEM := f.writeAutomaticFile(t)
	legacy := newLegacyKeyRow(t, f)

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	kept := f.reload(t, legacy.ID)
	assert.Equal(t, "uploaded-pem", kept.Certificate)

	rows := f.rowsForDomain(t)
	require.Len(t, rows, 2)
	assert.Equal(t, string(autoPEM), rows[1].Certificate)
	assert.NotEqual(t, legacy.ID, rows[1].ID)
}

// TestSyncFromDisk_WorksWithoutLegacyPrivateKeyColumn runs the upload protection path against a schema
// that has no legacy private_key column, which must not produce a query error.
func TestSyncFromDisk_WorksWithoutLegacyPrivateKeyColumn(t *testing.T) {
	f := newUploadProtectionFixture(t, "no-legacy.example.com")
	require.False(t, f.db.Migrator().HasColumn(&models.SSLCertificate{}, "private_key"))
	f.writeAutomaticFile(t)

	upload := f.createRow(t, models.SSLCertificate{Provider: "custom", Certificate: "uploaded-pem", Fingerprint: "upload-fp"})

	svc := newTestCertificateService(f.dataDir, f.db)
	require.NoError(t, svc.SyncFromDisk())

	assert.Equal(t, "uploaded-pem", f.reload(t, upload.ID).Certificate)
	assert.Len(t, f.rowsForDomain(t), 2)
}

// TestCountConvertedUploads counts only automatic-provider rows that still carry upload markers,
// ignoring genuine uploads and genuine automatic rows.
func TestCountConvertedUploads(t *testing.T) {
	f := newUploadProtectionFixture(t, "count-converted.example.com")

	f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "auto-only"})
	f.createRow(t, models.SSLCertificate{Provider: "custom", Certificate: "uploaded", Fingerprint: "fp"})
	f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", PrivateKeyEncrypted: "enc"})

	svc := newTestCertificateService(f.dataDir, f.db)
	count, err := svc.countConvertedUploads()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	require.NoError(t, svc.WarnConvertedUploads())
}

// TestWarnConvertedUploads_NoConvertedRows covers the normal start-up case: nothing was overwritten.
func TestWarnConvertedUploads_NoConvertedRows(t *testing.T) {
	f := newUploadProtectionFixture(t, "none-converted.example.com")
	f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "auto-only"})

	svc := newTestCertificateService(f.dataDir, f.db)
	count, err := svc.countConvertedUploads()
	require.NoError(t, err)
	assert.Zero(t, count)
	require.NoError(t, svc.WarnConvertedUploads())
}

// TestUploadStateQueryFailure drops a marker column so the upload check fails while plain row lookups
// still work. The failure must be reported, and a delete must stop before removing the row or its files.
func TestUploadStateQueryFailure(t *testing.T) {
	f := newUploadProtectionFixture(t, "query-failure.example.com")
	f.writeAutomaticFile(t)
	row := f.createRow(t, models.SSLCertificate{Provider: "letsencrypt", Certificate: "auto"})
	require.NoError(t, f.db.Exec("ALTER TABLE ssl_certificates DROP COLUMN fingerprint").Error)

	svc := newTestCertificateService(f.dataDir, f.db)
	require.ErrorContains(t, svc.WarnConvertedUploads(), "counting converted certificate uploads")
	require.ErrorContains(t, svc.DeleteCertificate(row.UUID), "check certificate upload state")

	assert.Len(t, f.rowsForDomain(t), 1)
	assert.FileExists(t, filepath.Join(f.certRoot, f.domain+".crt"))
}
