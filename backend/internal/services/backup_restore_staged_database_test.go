package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/database"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestRestoreBackupSafe_OldSchemaBackupAtBoot_KeepsSessionState proves a backup whose users table predates the session
// columns, which always takes the boot-time path, keeps the session state of the database it replaces.
func TestRestoreBackupSafe_OldSchemaBackupAtBoot_KeepsSessionState(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	account := createAccountWithID(t, auth, 2, "old-schema@example.com")
	stale, err := auth.GenerateToken(account)
	require.NoError(t, err)
	require.NoError(t, auth.InvalidateSessions(account.ID))
	current, err := auth.TokenForUser(account.ID)
	require.NoError(t, err)

	oldDB := columnsPipelineDB(t, filepath.Join(t.TempDir(), "old-schema.db"),
		`CREATE TABLE users (id INTEGER PRIMARY KEY, uuid TEXT, email TEXT, enabled NUMERIC, name TEXT, role TEXT)`,
		`INSERT INTO users (id, uuid, email, enabled, name, role) VALUES (2, '`+account.UUID+`', 'old-schema@example.com', 1, 'Old', 'user')`,
	)
	writeLimitsArchive(t, svc, "old-schema.zip", []limitsTestEntry{{name: "charon.db", data: oldDB}}, nil)

	result, err := svc.RestoreBackupSafe("old-schema.zip", "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: an older schema is applied at boot")

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	booted := openRestoredTestDB(t, dbPath)
	bootAuth := NewAuthService(booted, config.Config{JWTSecret: forwardAuthTestSecret})
	_, _, err = bootAuth.AuthenticateToken(current)
	assert.NoError(t, err, "the session that was valid before the restore stays valid")
	_, _, err = bootAuth.AuthenticateToken(stale)
	assert.Error(t, err, "a session ended before the restore stays ended")
}

// TestRestoreBackupSafe_LiveSuccess_RemovesStaleStagedDatabase proves a successful live restore removes a staged
// database left by an earlier restore, so the next boot cannot install it over the restored state.
func TestRestoreBackupSafe_LiveSuccess_RemovesStaleStagedDatabase(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	staged := filepath.Join(svc.DataDir, svc.DatabaseName+".pending-restore")
	writeColumnsTestDB(t, staged, `CREATE TABLE marker (id INTEGER)`)

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)

	assert.NoFileExists(t, staged)
	assert.NoFileExists(t, staged+"-wal")
	assert.NoFileExists(t, staged+"-shm")
}

// openRestoredTestDB opens the database file at path as the next boot would, and closes it when the test ends.
func openRestoredTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	return testutil.OpenFileDBAt(t, path)
}

// TestRestoreBackupSafe_RevokedAPIKeyStaysRevokedAtBoot proves a key revoked after the backup stays revoked when the
// restore is applied at boot.
func TestRestoreBackupSafe_RevokedAPIKeyStaysRevokedAtBoot(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	keys := NewAPIKeyService(svc.db, time.Now)
	user, err := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret}).GetUserByID(1)
	require.NoError(t, err)
	key, _, _, err := keys.Generate(user.ID)
	require.NoError(t, err)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	require.NoError(t, keys.Revoke(user.ID))

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	booted := openRestoredTestDB(t, dbPath)
	_, err = NewAPIKeyService(booted, time.Now).Authenticate(key)
	assert.ErrorIs(t, err, ErrAPIKeyInvalid)
}

// TestRestoreBackupSafe_LiveSuccess_UnremovableStagedPathWarns proves a staged path that cannot be removed does not
// fail a live restore that already succeeded; the restore reports the leftover as a warning and keeps the path.
func TestRestoreBackupSafe_LiveSuccess_UnremovableStagedPathWarns(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	staged := filepath.Join(svc.DataDir, svc.DatabaseName+".pending-restore")
	require.NoError(t, os.MkdirAll(staged, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(staged, "held"), []byte("x"), 0o600))

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)
	assert.Contains(t, result.Warnings, "a database staged by an earlier restore could not be removed; it would be applied at the next start")
	assert.DirExists(t, staged)
}
