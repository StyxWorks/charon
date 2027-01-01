package handlers

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

func buildUploadZipBytes(t *testing.T, dbPath string, missingCount *int, missing []string) []byte {
	t.Helper()
	dbBytes, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture
	require.NoError(t, err)
	sum := sha256.Sum256(dbBytes)

	out := filepath.Join(t.TempDir(), "upload.zip")
	f, err := os.Create(out) // #nosec G304 -- test fixture
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("charon.db")
	require.NoError(t, err)
	_, err = w.Write(dbBytes)
	require.NoError(t, err)

	manifest := services.BackupManifest{
		FormatVersion: 2,
		CreatedAt:     time.Now().UTC(),
		AppVersion:    "test",
		BackupType:    "manual",
		DatabaseName:  "charon.db",
		Contents: []services.ManifestEntry{
			{Path: "charon.db", Size: int64(len(dbBytes)), SHA256: hex.EncodeToString(sum[:])},
		},
		MissingCount: missingCount,
		Missing:      missing,
	}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	mw, err := zw.Create("manifest.json")
	require.NoError(t, err)
	_, err = mw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	content, err := os.ReadFile(out) // #nosec G304 -- test fixture
	require.NoError(t, err)
	return content
}

func TestBackupHandler_List_CompletenessAndFallbackType(t *testing.T) {
	router, svc, _, tmpDir := setupBackupTestWithDB(t)
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// New marked file without DB record (simulates record insert failure or post-restore).
	marked := "backup_2027-01-05_03-00-00-a1b2c3d4-scheduled-incomplete.zip.age"
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, marked), []byte("enc"), 0o600))

	// Older backup_*.zip without record whose manifest carries backup_type=pre_restore.
	olderPreRestore := "backup_2026-01-01_00-00-00.zip"
	oldBytes := func() []byte {
		out := filepath.Join(t.TempDir(), "old.zip")
		f, err := os.Create(out) //nolint:gosec // G304: path is a t.TempDir() fixture
		require.NoError(t, err)
		zw := zip.NewWriter(f)
		raw, _ := json.Marshal(services.BackupManifest{FormatVersion: 2, BackupType: "pre_restore", DatabaseName: "charon.db"})
		mw, err := zw.Create("manifest.json")
		require.NoError(t, err)
		_, err = mw.Write(raw)
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		require.NoError(t, f.Close())
		b, err := os.ReadFile(out) //nolint:gosec // G304: path is a t.TempDir() fixture
		require.NoError(t, err)
		return b
	}()
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, olderPreRestore), oldBytes, 0o600))

	// Older encrypted archive without record -> unknown, regular (manual).
	olderEnc := "backup_2026-01-02_00-00-00.zip.age"
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, olderEnc), []byte("enc"), 0o600))

	// Invalid zip without record -> unknown, regular (manual).
	corrupt := "backup_2026-01-03_00-00-00.zip"
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, corrupt), []byte("not-a-zip"), 0o600))

	// Unmarked uploaded archives without record -> unknown, type "uploaded".
	unmarkedUpload := "uploaded_2026-01-04_00-00-00-deadbeef.zip"
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, unmarkedUpload), []byte("not-a-zip"), 0o600))
	unmarkedUploadEnc := "uploaded_2026-01-05_00-00-00-deadbeef.zip.age"
	require.NoError(t, os.WriteFile(filepath.Join(svc.BackupDir, unmarkedUploadEnc), []byte("enc"), 0o600))

	// Complete file with DB record.
	completeRec, err := svc.CreateBackupWithOptions(services.BackupOptions{Type: "manual"})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/backups", http.NoBody)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code)

	var entries []backupListEntry
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &entries))
	byName := make(map[string]backupListEntry, len(entries))
	for _, e := range entries {
		byName[e.Filename] = e
	}

	assert.Equal(t, services.BackupCompletenessIncomplete, byName[marked].Completeness)
	assert.Equal(t, "scheduled", byName[marked].Type)
	assert.True(t, byName[marked].Encrypted)

	assert.Equal(t, services.BackupCompletenessUnknown, byName[olderPreRestore].Completeness)
	assert.Equal(t, "pre_restore", byName[olderPreRestore].Type)

	assert.Equal(t, services.BackupCompletenessUnknown, byName[olderEnc].Completeness)
	assert.Equal(t, "manual", byName[olderEnc].Type)

	assert.Equal(t, services.BackupCompletenessUnknown, byName[corrupt].Completeness)
	assert.Equal(t, "manual", byName[corrupt].Type)

	assert.Equal(t, services.BackupCompletenessUnknown, byName[unmarkedUpload].Completeness)
	assert.Equal(t, "uploaded", byName[unmarkedUpload].Type)
	assert.False(t, byName[unmarkedUpload].Encrypted)

	assert.Equal(t, services.BackupCompletenessUnknown, byName[unmarkedUploadEnc].Completeness)
	assert.Equal(t, "uploaded", byName[unmarkedUploadEnc].Type)
	assert.True(t, byName[unmarkedUploadEnc].Encrypted)

	assert.Equal(t, services.BackupCompletenessComplete, byName[completeRec.Filename].Completeness)
	assert.Equal(t, "manual", byName[completeRec.Filename].Type)
}

func TestBackupHandler_GetJob_CompletedCreate_IncludesCompletenessFields(t *testing.T) {
	router, _, db, tmpDir := setupBackupTestWithDB(t)
	defer func() { _ = os.RemoveAll(tmpDir) }()

	resultJSON, err := json.Marshal(services.CreateBackupJobResult{
		Filename:     "backup_2027-01-05_03-00-00-a1b2c3d4-manual-incomplete.zip",
		UUID:         "11111111-1111-1111-1111-111111111111",
		Completeness: services.BackupCompletenessIncomplete,
		MissingCount: 2,
		Missing:      []string{"caddy/a.txt", "caddy/b.txt"},
	})
	require.NoError(t, err)

	job := &models.BackupJob{
		Type:       "create",
		Status:     "completed",
		Filename:   "backup_2027-01-05_03-00-00-a1b2c3d4-manual-incomplete.zip",
		ResultUUID: "11111111-1111-1111-1111-111111111111",
		ResultJSON: string(resultJSON),
	}
	require.NoError(t, db.Create(job).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/backups/jobs/"+job.UUID, http.NoBody)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
	assert.Equal(t, "completed", body["status"])
	result := body["result"].(map[string]any)
	assert.Equal(t, services.BackupCompletenessIncomplete, result["completeness"])
	assert.Equal(t, float64(2), result["missing_count"])
	assert.Equal(t, []any{"caddy/a.txt", "caddy/b.txt"}, result["missing"])
}

func TestBackupHandler_Upload_CompletenessStates(t *testing.T) {
	router, svc, tmpDir := setupBackupTestV2(t)
	defer func() { _ = os.RemoveAll(tmpDir) }()

	dbPath := filepath.Join(t.TempDir(), "upload.db")
	createValidSQLiteDBWithCharonTables(t, dbPath)
	rawDB, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture
	require.NoError(t, err)

	zero := 0
	two := 2
	cases := []struct {
		name         string
		clientName   string
		payload      []byte
		wantState    string
		wantContains string
	}{
		{
			name:         "complete zip",
			clientName:   "spoofed-complete.zip",
			payload:      buildUploadZipBytes(t, dbPath, &zero, nil),
			wantState:    services.BackupCompletenessComplete,
			wantContains: "-complete.zip",
		},
		{
			name:         "incomplete zip",
			clientName:   "spoofed-complete.zip",
			payload:      buildUploadZipBytes(t, dbPath, &two, []string{"caddy/a", "caddy/b"}),
			wantState:    services.BackupCompletenessIncomplete,
			wantContains: "-incomplete.zip",
		},
		{
			name:       "older zip without missing_count stays unknown",
			clientName: "older-complete.zip",
			payload:    buildUploadZipBytes(t, dbPath, nil, nil),
			wantState:  services.BackupCompletenessUnknown,
		},
		{
			name:       "raw sqlite db stays unknown",
			clientName: "raw.db",
			payload:    rawDB,
			wantState:  services.BackupCompletenessUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, contentType := buildMultipartUpload(t, tc.clientName, tc.payload, nil)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/backups/upload", body)
			req.Header.Set("Content-Type", contentType)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			require.Equal(t, http.StatusCreated, resp.Code, resp.Body.String())

			var respBody map[string]any
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &respBody))
			assert.Equal(t, tc.wantState, respBody["completeness"])
			filename, _ := respBody["filename"].(string)
			assert.NotContains(t, filename, "spoofed")
			if tc.wantContains != "" {
				assert.Contains(t, filename, tc.wantContains)
			}
			parsed, ok := services.ParseBackupFilename(filename)
			require.True(t, ok)
			assert.Equal(t, tc.wantState, parsed.Completeness)
			require.FileExists(t, filepath.Join(svc.BackupDir, filename))
		})
	}
}

func TestCertificateDelete_IncompleteBackupReturns500WithCode(t *testing.T) {
	db := newBulkDeleteTestDB(t, "single_delete_incomplete_backup.db")
	certUUID := uuid.New().String()
	createBulkTestCert(t, db, certUUID)

	backup := &mockBackupService{
		createFunc: func() (string, error) {
			return "", fmt.Errorf("create pre_delete backup: %w: /secret/caddy/key.pem", services.ErrBackupIncomplete)
		},
	}
	r := certDeleteRouter(t, backup, db)

	req := httptest.NewRequest(http.MethodDelete, "/api/certificates/"+certUUID, http.NoBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "certificate_backup_incomplete", body["error_code"])
	assert.NotContains(t, w.Body.String(), "/secret/caddy/key.pem")
	assert.True(t, certExists(t, db, certUUID))
}
