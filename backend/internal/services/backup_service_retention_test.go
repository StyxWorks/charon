package services

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/models"
)

// newRetentionTestService returns a DB-backed service with the real archive
// pipeline, so retention runs exactly as it does in production (GitHub #2127).
func newRetentionTestService(t *testing.T) *BackupService {
	t.Helper()
	enc, err := crypto.NewEncryptionService(testEncryptionKeyBase64(t))
	require.NoError(t, err)
	return newOptionsTestService(t, enc)
}

func setRetentionCount(t *testing.T, svc *BackupService, count int) {
	t.Helper()
	require.NoError(t, upsertBackupSetting(svc.db, SettingKeyBackupRetentionCount, strconv.Itoa(count), "int"))
}

// seedBackup writes an empty archive dated modTime. A non-empty recordType
// also persists its BackupRecord; an empty one leaves the file unrecorded.
func seedBackup(t *testing.T, svc *BackupService, filename, recordType string, modTime time.Time) *models.BackupRecord {
	t.Helper()
	require.NoError(t, os.MkdirAll(svc.BackupDir, 0o700))
	writeEmptyBackupFile(t, svc.BackupDir, filename, modTime)
	if recordType == "" {
		return nil
	}
	record := &models.BackupRecord{UUID: uuid.NewString(), Filename: filename, Type: recordType, Status: "completed"}
	require.NoError(t, svc.db.Create(record).Error)
	return record
}

func seedDatedBackups(t *testing.T, svc *BackupService, prefix, recordType string, count int) []string {
	t.Helper()
	names := make([]string, 0, count)
	for i := 0; i < count; i++ {
		filename := fmt.Sprintf("backup_%s_%d.zip", prefix, i)
		seedBackup(t, svc, filename, recordType, time.Date(2020, 1, i+1, 0, 0, 0, 0, time.UTC))
		names = append(names, filename)
	}
	return names
}

func listedFilenames(t *testing.T, svc *BackupService) []string {
	t.Helper()
	backups, err := svc.ListBackups()
	require.NoError(t, err)
	names := make([]string, 0, len(backups))
	for _, b := range backups {
		names = append(names, b.Filename)
	}
	return names
}

func fileExists(svc *BackupService, filename string) bool {
	_, err := os.Stat(filepath.Join(svc.BackupDir, filename))
	return err == nil
}

// countingCleanup replaces the cleanupOld seam with a stub that records each
// requested keep count and reports no deletions.
func countingCleanup(svc *BackupService) *[]int {
	var keeps []int
	svc.cleanupOld = func(keep int) (int, error) {
		keeps = append(keeps, keep)
		return 0, nil
	}
	return &keeps
}

func TestRetention_ConfiguredCountHonoured(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 2)

	for i := 0; i < 3; i++ {
		createManualBackupForTest(t, svc)
	}

	assert.Len(t, listedFilenames(t, svc), 2, "the configured retention count of 2 must be honoured after each backup")
}

func TestRetention_ManualJobPrunes(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 2)

	for i := 0; i < 3; i++ {
		job, err := svc.StartCreateBackupJob(BackupOptions{Type: "manual"}, RequestAuditInfo{})
		require.NoError(t, err)
		svc.WaitForJobs()
		finished, err := svc.GetBackupJob(job.UUID)
		require.NoError(t, err)
		require.Equal(t, "completed", finished.Status)
	}

	assert.Len(t, listedFilenames(t, svc), 2, "the async manual job must prune to the configured count")
}

func TestRetention_PreDeleteTriggersRegularPruneButIsNotCounted(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 2)

	seeded := seedDatedBackups(t, svc, "manual_old", "manual", 3)
	_, err := svc.CreateAutomaticBackup("pre_delete")
	require.NoError(t, err)

	assert.False(t, fileExists(svc, seeded[0]), "the oldest regular backup must be pruned once the regular set exceeds the count")
	assert.Len(t, listedFilenames(t, svc), 3, "two regular backups plus the pre_delete backup must remain")
}

func TestRetention_PreDeleteNotCountedAmongRegular(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 2)

	seeded := seedDatedBackups(t, svc, "manual_at_cap", "manual", 2)
	_, err := svc.CreateAutomaticBackup("pre_delete")
	require.NoError(t, err)

	for _, filename := range seeded {
		assert.True(t, fileExists(svc, filename), "a pre_delete backup must not count toward the regular retention count")
	}
}

func TestRetention_EightPreDeleteLeaveSevenAndSpareRegular(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 2)

	preDelete := seedDatedBackups(t, svc, "pre_delete_old", "pre_delete", DefaultBackupRetention)
	regular := seedDatedBackups(t, svc, "manual_recent", "manual", 2)

	_, err := svc.CreateAutomaticBackup("pre_delete")
	require.NoError(t, err)

	assert.False(t, fileExists(svc, preDelete[0]), "the oldest pre_delete backup must be pruned once the cap of 7 is exceeded")
	kept := 0
	for _, filename := range preDelete {
		if fileExists(svc, filename) {
			kept++
		}
	}
	assert.Equal(t, DefaultBackupRetention-1, kept, "pre_delete backups must be capped at 7 among themselves")
	for _, filename := range regular {
		assert.True(t, fileExists(svc, filename), "regular backups must not be touched by the pre_delete cap")
	}
}

func TestRetention_PreRestoreKept(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 1)

	preRestore := seedDatedBackups(t, svc, "pre_restore_old", "pre_restore", 3)
	seedBackup(t, svc, "backup_manual_old.zip", "manual", time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC))

	createManualBackupForTest(t, svc)

	for _, filename := range preRestore {
		assert.True(t, fileExists(svc, filename), "pre_restore backups must never be pruned")
	}
	assert.False(t, fileExists(svc, "backup_manual_old.zip"), "the older regular backup must be pruned")
}

func TestRetention_UploadingRemoteCopyKept(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 1)

	uploading := seedBackup(t, svc, "backup_uploading_old.zip", "manual", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, "backup_plain_old.zip", "manual", time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC))
	target := models.RemoteStorageTarget{UUID: uuid.NewString(), Name: "target", Type: "s3"}
	require.NoError(t, svc.db.Create(&target).Error)
	require.NoError(t, svc.db.Create(&models.BackupRemoteCopy{
		BackupRecordID: uploading.ID, RemoteTargetID: target.ID, Status: "uploading",
	}).Error)

	createManualBackupForTest(t, svc)

	assert.True(t, fileExists(svc, "backup_uploading_old.zip"), "an archive with an uploading remote copy must not be pruned")
	assert.False(t, fileExists(svc, "backup_plain_old.zip"), "the other older regular backup must be pruned")
}

func TestRetention_PruneRemovesRecordsAndRemoteCopies(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 1)

	old := seedBackup(t, svc, "backup_old_with_copy.zip", "manual", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	target := models.RemoteStorageTarget{UUID: uuid.NewString(), Name: "target", Type: "s3"}
	require.NoError(t, svc.db.Create(&target).Error)
	require.NoError(t, svc.db.Create(&models.BackupRemoteCopy{
		BackupRecordID: old.ID, RemoteTargetID: target.ID, Status: "uploaded",
	}).Error)

	createManualBackupForTest(t, svc)

	assert.False(t, fileExists(svc, "backup_old_with_copy.zip"))
	var recordCount, copyCount int64
	require.NoError(t, svc.db.Model(&models.BackupRecord{}).Where("filename = ?", "backup_old_with_copy.zip").Count(&recordCount).Error)
	require.NoError(t, svc.db.Model(&models.BackupRemoteCopy{}).Where("backup_record_id = ?", old.ID).Count(&copyCount).Error)
	assert.Zero(t, recordCount, "the pruned archive's BackupRecord must be deleted")
	assert.Zero(t, copyCount, "the pruned archive's BackupRemoteCopy rows must be deleted")
}

func TestRetention_PruneErrorDoesNotFailJob(t *testing.T) {
	svc := newRetentionTestService(t)
	svc.cleanupOld = func(int) (int, error) { return 0, fmt.Errorf("forced prune failure") }

	job, err := svc.StartCreateBackupJob(BackupOptions{Type: "manual"}, RequestAuditInfo{})
	require.NoError(t, err)
	svc.WaitForJobs()

	finished, err := svc.GetBackupJob(job.UUID)
	require.NoError(t, err)
	assert.Equal(t, "completed", finished.Status, "a prune failure must not fail the backup job")

	_, err = svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	assert.NoError(t, err, "a prune failure must not fail a synchronous backup")
}

func TestRetention_ScheduledPathPrunesExactlyOnce(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 3)
	keeps := countingCleanup(svc)

	svc.RunScheduledBackup()

	assert.Equal(t, []int{3}, *keeps, "the scheduled path must prune exactly once with the configured count")
}

func TestRetention_ManualJobPrunesExactlyOnce(t *testing.T) {
	svc := newRetentionTestService(t)
	keeps := countingCleanup(svc)

	_, err := svc.StartCreateBackupJob(BackupOptions{Type: "manual"}, RequestAuditInfo{})
	require.NoError(t, err)
	svc.WaitForJobs()

	assert.Equal(t, []int{DefaultBackupRetention}, *keeps, "the manual job must prune exactly once")
}

func TestRetention_PreDeleteAutomaticBackupPrunesExactlyOnce(t *testing.T) {
	svc := newRetentionTestService(t)
	keeps := countingCleanup(svc)

	_, err := svc.CreateAutomaticBackup("pre_delete")
	require.NoError(t, err)

	assert.Equal(t, []int{DefaultBackupRetention}, *keeps, "a pre_delete backup must prune exactly once")
}

func TestRetention_RestoreSafetyBackupDoesNotPrune(t *testing.T) {
	svc := newRetentionTestService(t)
	keeps := countingCleanup(svc)

	require.True(t, svc.mu.TryLock())
	_, err := svc.createBackupLocked(BackupOptions{Type: "pre_restore"})
	svc.mu.Unlock()
	require.NoError(t, err)

	assert.Empty(t, *keeps, "the pre_restore safety backup taken by a restore must never trigger retention")
}

func TestRetention_NilCleanupSeamFallsBackToCleanupOldBackups(t *testing.T) {
	svc := newRetentionTestService(t)
	setRetentionCount(t, svc, 1)
	svc.cleanupOld = nil

	seedBackup(t, svc, "backup_fallback_old.zip", "manual", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	createManualBackupForTest(t, svc)

	assert.False(t, fileExists(svc, "backup_fallback_old.zip"), "without the seam, retention must still run through CleanupOldBackups")
}

func TestRetention_CountDefaultsAndMinimum(t *testing.T) {
	tests := []struct {
		name  string
		value *string
		want  int
	}{
		{name: "unset uses default", value: nil, want: DefaultBackupRetention},
		{name: "configured value is honoured", value: strPtr("4"), want: 4},
		{name: "zero clamps to one", value: strPtr("0"), want: 1},
		{name: "negative clamps to one", value: strPtr("-3"), want: 1},
		{name: "unparseable uses default", value: strPtr("many"), want: DefaultBackupRetention},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newRetentionTestService(t)
			if tc.value != nil {
				require.NoError(t, upsertBackupSetting(svc.db, SettingKeyBackupRetentionCount, *tc.value, "int"))
			}
			assert.Equal(t, tc.want, svc.retentionCount())
		})
	}
}

func TestRetention_RetentionCountWithoutDatabase(t *testing.T) {
	svc := &BackupService{}
	assert.Equal(t, DefaultBackupRetention, svc.retentionCount())
}

func TestRetention_BackupRecordTypesSingleQuery(t *testing.T) {
	svc := newRetentionTestService(t)
	seedBackup(t, svc, "backup_types_manual.zip", "manual", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, "backup_types_restore.zip", "pre_restore", time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC))

	types, err := svc.backupRecordTypes([]string{"backup_types_manual.zip", "backup_types_restore.zip", "backup_unrecorded.zip"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"backup_types_manual.zip":  "manual",
		"backup_types_restore.zip": "pre_restore",
	}, types, "only recorded files appear in the map")

	noDB := &BackupService{}
	empty, err := noDB.backupRecordTypes([]string{"backup_types_manual.zip"})
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestRetention_PruneFailsClosedWhenRecordLookupFails(t *testing.T) {
	svc := newRetentionTestService(t)
	seedBackup(t, svc, "backup_closed_db_old.zip", "manual", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, "backup_closed_db_new.zip", "pre_restore", time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC))

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	deleted, err := svc.CleanupOldBackups(1)
	require.Error(t, err)
	assert.Zero(t, deleted)
	assert.True(t, fileExists(svc, "backup_closed_db_old.zip"), "without record types nothing may be pruned")
	assert.True(t, fileExists(svc, "backup_closed_db_new.zip"))
}

func writeZipWithManifestType(t *testing.T, backupDir, filename, backupType string, modTime time.Time) {
	t.Helper()
	require.NoError(t, os.MkdirAll(backupDir, 0o700))
	archivePath := filepath.Join(backupDir, filename)
	f, err := os.Create(archivePath) // #nosec G304 -- test fixture
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	raw, err := json.Marshal(BackupManifest{FormatVersion: 2, BackupType: backupType, DatabaseName: "charon.db"})
	require.NoError(t, err)
	mw, err := zw.Create("manifest.json")
	require.NoError(t, err)
	_, err = mw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
	require.NoError(t, os.Chtimes(archivePath, modTime, modTime))
}

func TestRetention_IncompleteNeverRemovesNewestComplete(t *testing.T) {
	t.Run("protects newest complete regular backup", func(t *testing.T) {
		svc := newRetentionTestService(t)
		oldComplete := "backup_2027-01-01_00-00-00-aaaa0001-manual-complete.zip"
		newestComplete := "backup_2027-01-02_00-00-00-aaaa0002-scheduled-complete.zip"
		olderIncomplete := "backup_2027-01-03_00-00-00-aaaa0003-manual-incomplete.zip"
		newestIncomplete := "backup_2027-01-04_00-00-00-aaaa0004-scheduled-incomplete.zip"

		seedBackup(t, svc, oldComplete, "manual", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestComplete, "scheduled", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, olderIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestIncomplete, "scheduled", time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(1)
		require.NoError(t, err)
		assert.Equal(t, 2, deleted)
		assert.True(t, fileExists(svc, newestIncomplete))
		assert.True(t, fileExists(svc, newestComplete), "newest complete regular backup must be kept when kept entries are incomplete")
		assert.False(t, fileExists(svc, olderIncomplete))
		assert.False(t, fileExists(svc, oldComplete))
	})

	t.Run("does not keep extra older complete when kept set already has one", func(t *testing.T) {
		svc := newRetentionTestService(t)
		oldComplete := "backup_2027-01-01_00-00-00-bbbb0001-manual-complete.zip"
		oldUnknown := "backup_2027-01-02_00-00-00.zip"
		newestComplete := "backup_2027-01-03_00-00-00-bbbb0003-manual-complete.zip"

		seedBackup(t, svc, oldComplete, "manual", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, oldUnknown, "manual", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestComplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(1)
		require.NoError(t, err)
		assert.Equal(t, 2, deleted)
		assert.True(t, fileExists(svc, newestComplete))
		assert.False(t, fileExists(svc, oldUnknown))
		assert.False(t, fileExists(svc, oldComplete))
	})
}

func TestRetention_NoCompleteKeepsNewestUnknown(t *testing.T) {
	t.Run("protects newest unknown when kept entries are incomplete", func(t *testing.T) {
		svc := newRetentionTestService(t)
		oldUnknown := "backup_2026-01-01_00-00-00.zip"
		newestUnknown := "backup_2026-01-02_00-00-00.zip"
		newestIncomplete := "backup_2027-01-03_00-00-00-cccc0003-manual-incomplete.zip"

		seedBackup(t, svc, oldUnknown, "manual", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestUnknown, "scheduled", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(1)
		require.NoError(t, err)
		assert.Equal(t, 1, deleted)
		assert.True(t, fileExists(svc, newestIncomplete))
		assert.True(t, fileExists(svc, newestUnknown), "with no complete backup, newest unknown backup must survive")
		assert.False(t, fileExists(svc, oldUnknown))
	})

	t.Run("does not keep extra older unknown when newest unknown is already kept", func(t *testing.T) {
		svc := newRetentionTestService(t)
		oldUnknown := "backup_2026-01-01_00-00-00.zip"
		newestUnknown := "backup_2026-01-02_00-00-00.zip"
		newestIncomplete := "backup_2027-01-03_00-00-00-cccc0004-manual-incomplete.zip"

		seedBackup(t, svc, oldUnknown, "manual", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestUnknown, "manual", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, newestIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(2)
		require.NoError(t, err)
		assert.Equal(t, 1, deleted)
		assert.True(t, fileExists(svc, newestIncomplete))
		assert.True(t, fileExists(svc, newestUnknown))
		assert.False(t, fileExists(svc, oldUnknown))
	})
}

func TestRetention_UploadsDoNotSatisfyProtectionRule(t *testing.T) {
	t.Run("complete upload does not satisfy complete protection", func(t *testing.T) {
		svc := newRetentionTestService(t)
		manualComplete := "backup_2027-01-01_00-00-00-dddd0001-manual-complete.zip"
		manualIncomplete := "backup_2027-01-02_00-00-00-dddd0002-manual-incomplete.zip"
		uploadedComplete := "uploaded_2027-01-03_00-00-00-dddd0003-complete.zip"

		seedBackup(t, svc, manualComplete, "manual", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, manualIncomplete, "manual", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, uploadedComplete, "uploaded", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(2)
		require.NoError(t, err)
		assert.Equal(t, 0, deleted)
		assert.True(t, fileExists(svc, manualComplete), "uploaded complete backup must not satisfy the complete-backup protection rule")
		assert.True(t, fileExists(svc, manualIncomplete))
		assert.True(t, fileExists(svc, uploadedComplete))
	})

	t.Run("complete upload does not satisfy protection when only unknown regular exists", func(t *testing.T) {
		svc := newRetentionTestService(t)
		manualUnknown := "backup_2026-01-01_00-00-00.zip"
		uploadedComplete := "uploaded_2027-01-02_00-00-00-dddd0004-complete.zip"
		manualIncomplete := "backup_2027-01-03_00-00-00-dddd0005-manual-incomplete.zip"

		seedBackup(t, svc, manualUnknown, "manual", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, uploadedComplete, "uploaded", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, manualIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(1)
		require.NoError(t, err)
		assert.Equal(t, 1, deleted)
		assert.True(t, fileExists(svc, manualIncomplete))
		assert.True(t, fileExists(svc, manualUnknown), "newest unknown regular backup must stay when only complete backup is an upload")
		assert.False(t, fileExists(svc, uploadedComplete))
	})

	t.Run("legacy unmarked upload without record does not satisfy unknown protection", func(t *testing.T) {
		svc := newRetentionTestService(t)
		manualUnknown := "backup_2026-01-01_00-00-00.zip"
		legacyUpload := "uploaded_2026-01-02_00-00-00.zip"
		manualIncomplete := "backup_2027-01-03_00-00-00-dddd0006-manual-incomplete.zip"

		seedBackup(t, svc, manualUnknown, "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, legacyUpload, "", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
		seedBackup(t, svc, manualIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

		deleted, err := svc.CleanupOldBackups(1)
		require.NoError(t, err)
		assert.Equal(t, 1, deleted)
		assert.True(t, fileExists(svc, manualIncomplete))
		assert.True(t, fileExists(svc, manualUnknown), "legacy unmarked upload must not satisfy unknown-backup protection")
		assert.False(t, fileExists(svc, legacyUpload))
	})
}

func TestRetention_AfterLiveRestore_PreservesCompletePreRestoreAndPreDeleteCap(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	require.NoError(t, svc.db.AutoMigrate(&models.Setting{}, &models.BackupRemoteCopy{}, &models.RemoteStorageTarget{}))
	setRetentionCount(t, svc, 1)

	goodRec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	oldRestoreTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(filepath.Join(svc.BackupDir, goodRec.Filename), oldRestoreTime, oldRestoreTime))

	// Seed archives that will have NO rows in backup_records after restoring goodRec.
	legacyPreRestore := "backup_2025-01-01_00-00-00.zip"
	writeZipWithManifestType(t, svc.BackupDir, legacyPreRestore, "pre_restore", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))

	markedPreRestore := "backup_2026-02-01_00-00-00-eeee0001-pre_restore-incomplete.zip"
	seedBackup(t, svc, markedPreRestore, "pre_restore", time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))

	newestComplete := "backup_2026-03-01_00-00-00-eeee0002-scheduled-complete.zip"
	seedBackup(t, svc, newestComplete, "scheduled", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	olderIncomplete := "backup_2026-04-01_00-00-00-eeee0003-manual-incomplete.zip"
	seedBackup(t, svc, olderIncomplete, "manual", time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))

	newestIncomplete := "backup_2026-05-01_00-00-00-eeee0004-manual-incomplete.zip"
	seedBackup(t, svc, newestIncomplete, "manual", time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC))

	preDeletes := make([]string, 0, maxPreDeleteBackups+1)
	for i := 0; i < maxPreDeleteBackups+1; i++ {
		name := fmt.Sprintf("backup_2026-06-%02d_00-00-00-eeee%04x-pre_delete-complete.zip", i+1, i+10)
		seedBackup(t, svc, name, "pre_delete", time.Date(2026, 6, i+1, 0, 0, 0, 0, time.UTC))
		preDeletes = append(preDeletes, name)
	}

	res, err := svc.RestoreBackupSafe(goodRec.Filename, "")
	require.NoError(t, err)
	require.NotEmpty(t, res.PreRestoreBackup)

	// Confirm the live restore dropped backup_records rows created after goodRec.
	var remaining int64
	require.NoError(t, svc.db.Model(&models.BackupRecord{}).Where("filename = ?", newestComplete).Count(&remaining).Error)
	assert.Zero(t, remaining)

	_, err = svc.CleanupOldBackups(1)
	require.NoError(t, err)

	assert.True(t, fileExists(svc, newestIncomplete))
	assert.True(t, fileExists(svc, newestComplete), "newest complete backup must survive cleanup even without a DB record")
	assert.False(t, fileExists(svc, olderIncomplete))
	assert.False(t, fileExists(svc, goodRec.Filename))

	assert.True(t, fileExists(svc, markedPreRestore), "marked pre_restore archive must survive after restore")
	assert.True(t, fileExists(svc, legacyPreRestore), "unmarked pre_restore archive must survive via manifest backup_type")
	assert.True(t, fileExists(svc, res.PreRestoreBackup), "safety backup created by the restore must survive")

	assert.False(t, fileExists(svc, preDeletes[0]), "oldest pre_delete beyond cap of 7 must be pruned")
	keptPreDeletes := 0
	for _, name := range preDeletes {
		if fileExists(svc, name) {
			keptPreDeletes++
		}
	}
	assert.Equal(t, maxPreDeleteBackups, keptPreDeletes, "pre_delete archives must keep their own cap of 7 after restore")
}

func TestRetention_UnreadableUnmarkedZipSkipped(t *testing.T) {
	svc := newRetentionTestService(t)
	regularOld := "backup_2025-01-01_00-00-00-ffff0001-manual-incomplete.zip"
	regularNew := "backup_2027-01-02_00-00-00-ffff0002-manual-incomplete.zip"
	unreadableNewest := "backup_2027-01-03_00-00-00.zip"

	seedBackup(t, svc, regularOld, "", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, regularNew, "manual", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, unreadableNewest, "", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

	// Simulate an unreadable archive deterministically (chmod 000 has no effect as root).
	svc.readManifestType = func(archivePath string) (string, bool) {
		if filepath.Base(archivePath) == unreadableNewest {
			return "", false
		}
		return ReadArchiveManifestType(archivePath)
	}

	deleted, err := svc.CleanupOldBackups(1)
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.True(t, fileExists(svc, unreadableNewest), "unreadable older unmarked backup_*.zip must be skipped, not deleted")
	assert.True(t, fileExists(svc, regularNew), "unreadable archive must not count against keep")
	assert.False(t, fileExists(svc, regularOld), "readable older unmarked backup must still be pruned")
}

func TestRetention_UnmarkedEncryptedWithoutRecordTreatedAsRegular(t *testing.T) {
	svc := newRetentionTestService(t)
	oldEncrypted := "backup_2025-01-01_00-00-00.zip.age"
	newestComplete := "backup_2027-01-02_00-00-00-ffff0010-manual-complete.zip"

	seedBackup(t, svc, oldEncrypted, "", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, newestComplete, "manual", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))

	// Ensure manifest reader is never called for encrypted unmarked archives.
	svc.readManifestType = func(archivePath string) (string, bool) {
		t.Fatalf("readManifestType must not be called for encrypted archive %s", archivePath)
		return "", false
	}

	deleted, err := svc.CleanupOldBackups(1)
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.False(t, fileExists(svc, oldEncrypted))
	assert.True(t, fileExists(svc, newestComplete))
}

func TestRetention_ManifestUploadedTypeExcludedFromProtection(t *testing.T) {
	svc := newRetentionTestService(t)
	manualUnknown := "backup_2026-01-01_00-00-00.zip"
	manifestUpload := "backup_2026-01-02_00-00-00.zip"
	newestIncomplete := "backup_2027-01-03_00-00-00-ffff0020-manual-incomplete.zip"

	seedBackup(t, svc, manualUnknown, "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	writeZipWithManifestType(t, svc.BackupDir, manifestUpload, "uploaded", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	seedBackup(t, svc, newestIncomplete, "manual", time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC))

	deleted, err := svc.CleanupOldBackups(1)
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.True(t, fileExists(svc, manualUnknown))
	assert.False(t, fileExists(svc, manifestUpload))
	assert.True(t, fileExists(svc, newestIncomplete))
}

func TestSelectBackupsToPrune(t *testing.T) {
	base := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	assert.Empty(t, selectBackupsToPrune(nil, 2))

	// keep < 1 clamps to 1.
	entries := []retentionCandidate{
		{key: "old", name: "old", modTime: base, backupType: "manual", completeness: BackupCompletenessComplete},
		{key: "new", name: "new", modTime: base.Add(time.Hour), backupType: "manual", completeness: BackupCompletenessComplete},
	}
	victims := selectBackupsToPrune(entries, 0)
	require.Len(t, victims, 1)
	assert.Equal(t, "old", victims[0].key)

	// Older unknown is pruned when an even older complete regular exists.
	mixed := []retentionCandidate{
		{key: "t1-complete", name: "t1", modTime: base, backupType: "manual", completeness: BackupCompletenessComplete},
		{key: "t2-unknown", name: "t2", modTime: base.Add(time.Hour), backupType: "scheduled", completeness: BackupCompletenessUnknown},
		{key: "t3-incomplete", name: "t3", modTime: base.Add(2 * time.Hour), backupType: "manual", completeness: BackupCompletenessIncomplete},
	}
	victims = selectBackupsToPrune(mixed, 1)
	require.Len(t, victims, 1)
	assert.Equal(t, "t2-unknown", victims[0].key)
}
