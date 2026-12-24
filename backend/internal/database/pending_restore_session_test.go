package database

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// writePendingAccounts writes a valid pending-restore database holding the given accounts, the way a restore
// stages the archive's database for the next boot.
func writePendingAccounts(t *testing.T, dbPath string, accounts []models.User) {
	t.Helper()
	pendingDB := openAccountSessionTestDB(t, dbPath+".pending-restore")
	for i := range accounts {
		require.NoError(t, pendingDB.Create(&accounts[i]).Error)
	}
	sqlDB, err := pendingDB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

// TestApplyPendingRestore_CarriesSessionStateFromTheCurrentDatabase proves a restore applied at boot keeps the session
// version of an account enabled in the database it replaces, and gives a fresh version to one that is absent or disabled.
func TestApplyPendingRestore_CarriesSessionStateFromTheCurrentDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	current := openAccountSessionTestDB(t, dbPath)
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	insertAccount(t, current, 2, "uuid-b", "b@example.com", false, 2)
	sqlDB, err := current.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	writePendingAccounts(t, dbPath, []models.User{
		{ID: 1, UUID: "uuid-a", Email: "a@example.com", Role: models.RoleUser, Enabled: true},
		{ID: 2, UUID: "uuid-b", Email: "b@example.com", Role: models.RoleUser, Enabled: true},
		{ID: 3, UUID: "uuid-c", Email: "c@example.com", Role: models.RoleUser, Enabled: true},
	})

	require.NoError(t, ApplyPendingRestore(dbPath))
	require.NoFileExists(t, dbPath+".pending-restore")

	swapped := openAccountSessionTestDB(t, dbPath)
	assert.Equal(t, uint(5), versionOf(t, swapped, "uuid-a"))
	bVersion := versionOf(t, swapped, "uuid-b")
	cVersion := versionOf(t, swapped, "uuid-c")
	assert.Equal(t, bVersion, cVersion)
	assert.Greater(t, bVersion, uint(5), "a fresh value must exceed the version either side held")
}

// TestApplyPendingRestore_UnreadableCurrentDatabase_GivesEveryAccountAFreshVersion proves that when the database being
// replaced cannot be read, every restored account gets a fresh version.
func TestApplyPendingRestore_UnreadableCurrentDatabase_GivesEveryAccountAFreshVersion(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	require.NoError(t, os.WriteFile(dbPath, []byte("not a sqlite database at all, padded to be a file"), 0o600))

	writePendingAccounts(t, dbPath, []models.User{
		{ID: 1, UUID: "uuid-a", Email: "a@example.com", Role: models.RoleUser, Enabled: true, SessionVersion: 3},
	})

	require.NoError(t, ApplyPendingRestore(dbPath))

	swapped := openAccountSessionTestDB(t, dbPath)
	version := versionOf(t, swapped, "uuid-a")
	assert.Greater(t, version, uint(3), "an unreadable current database must not leave the restored version in place")
}

// TestApplyPendingRestore_CarryOverFailure_KeepsCurrentDatabase proves that when the session carry-over fails, the
// restored database is not installed: it is quarantined and the current database stays as it was.
func TestApplyPendingRestore_CarryOverFailure_KeepsCurrentDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	current := openAccountSessionTestDB(t, dbPath)
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	sqlDB, err := current.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	writePendingAccounts(t, dbPath, []models.User{
		{ID: 1, UUID: "uuid-a", Email: "a@example.com", Role: models.RoleUser, Enabled: true},
	})
	pending := openAccountSessionTestDB(t, dbPath+".pending-restore")
	require.NoError(t, pending.Exec(`CREATE TRIGGER block_session_update BEFORE UPDATE OF session_version ON users
		BEGIN SELECT RAISE(ABORT, 'blocked for test'); END`).Error)
	pendingSQL, err := pending.DB()
	require.NoError(t, err)
	require.NoError(t, pendingSQL.Close())

	require.Error(t, ApplyPendingRestore(dbPath))

	require.NoFileExists(t, dbPath+".pending-restore")
	require.FileExists(t, dbPath+".pending-restore.failed")
	kept := openAccountSessionTestDB(t, dbPath)
	assert.Equal(t, uint(5), versionOf(t, kept, "uuid-a"), "the current database must be left as it was")
	var count int64
	require.NoError(t, kept.Model(&models.User{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

// TestApplyPendingRestore_OldSchemaBackupCarriesSessionState proves a pending database written by an older schema, with
// no session_version column, takes the session state of the database it replaces, as a current-schema one does.
func TestApplyPendingRestore_OldSchemaBackupCarriesSessionState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	current := openAccountSessionTestDB(t, dbPath)
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	insertAccount(t, current, 2, "uuid-gone", "gone@example.com", true, 2)
	closeTestDB(t, current)

	old := testutil.OpenFileDBAt(t, dbPath+".pending-restore")
	require.NoError(t, old.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, uuid TEXT, email TEXT, enabled NUMERIC)`).Error)
	require.NoError(t, old.Exec(`INSERT INTO users (id, uuid, email, enabled) VALUES (1, 'uuid-a', 'a@example.com', 1)`).Error)
	require.NoError(t, old.Exec(`CREATE TABLE proxy_hosts (id INTEGER PRIMARY KEY, domain_names TEXT)`).Error)
	closeTestDB(t, old)

	require.NoError(t, ApplyPendingRestore(dbPath))

	swapped := openAccountSessionTestDB(t, dbPath)
	assert.Equal(t, uint(5), versionOf(t, swapped, "uuid-a"), "an enabled account keeps its current version")
}

// TestApplyPendingRestore_LeavesDeleteJournalAndNoSidecars proves the swapped-in file is a single self-contained file:
// it is switched out of WAL mode first, so no write-ahead sidecar is left behind for the renamed file.
func TestApplyPendingRestore_LeavesDeleteJournalAndNoSidecars(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	writePendingAccounts(t, dbPath, []models.User{
		{ID: 1, UUID: "uuid-a", Email: "a@example.com", Role: models.RoleUser, Enabled: true},
	})
	pending := openAccountSessionTestDB(t, dbPath+".pending-restore")
	require.NoError(t, pending.Exec("PRAGMA journal_mode=WAL").Error)
	closeTestDB(t, pending)

	require.NoError(t, ApplyPendingRestore(dbPath))

	swapped := openAccountSessionTestDB(t, dbPath)
	var mode string
	require.NoError(t, swapped.Raw("PRAGMA journal_mode").Scan(&mode).Error)
	assert.Equal(t, "delete", mode)
}

// TestApplyPendingRestore_QuarantineRemovesPendingSidecars proves a quarantined pending file leaves no sidecar behind.
func TestApplyPendingRestore_QuarantineRemovesPendingSidecars(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "charon.db")
	current := openAccountSessionTestDB(t, dbPath)
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	closeTestDB(t, current)

	writePendingAccounts(t, dbPath, []models.User{
		{ID: 1, UUID: "uuid-a", Email: "a@example.com", Role: models.RoleUser, Enabled: true},
	})
	pending := openAccountSessionTestDB(t, dbPath+".pending-restore")
	require.NoError(t, pending.Exec(`CREATE TRIGGER block_session_update BEFORE UPDATE OF session_version ON users
		BEGIN SELECT RAISE(ABORT, 'blocked for test'); END`).Error)
	closeTestDB(t, pending)
	require.NoError(t, os.WriteFile(dbPath+".pending-restore-wal", nil, 0o600))

	require.Error(t, ApplyPendingRestore(dbPath))

	require.FileExists(t, dbPath+".pending-restore.failed")
	assert.NoFileExists(t, dbPath+".pending-restore-wal")
	assert.NoFileExists(t, dbPath+".pending-restore-shm")
}

// TestWithSQLiteGorm_SetsBusyTimeout proves the restore helpers wait for a busy database rather than failing at once.
func TestWithSQLiteGorm_SetsBusyTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "busy.db")
	seed := openAccountSessionTestDB(t, path)
	closeTestDB(t, seed)

	var timeout int
	require.NoError(t, withSQLiteGorm(path, func(db *gorm.DB) error {
		return db.Raw("PRAGMA busy_timeout").Scan(&timeout).Error
	}))
	assert.Equal(t, 5000, timeout)
}

// TestWithSQLiteGorm_RejectsQueryInPath proves a path that would be read as a connection-string query is refused before
// any file is opened.
func TestWithSQLiteGorm_RejectsQueryInPath(t *testing.T) {
	called := false
	err := withSQLiteGorm(filepath.Join(t.TempDir(), "bad?name.db"), func(*gorm.DB) error {
		called = true
		return nil
	})
	assert.ErrorContains(t, err, "build database connection string")
	assert.False(t, called, "the callback must not run for a refused path")
}

// TestCarryAccountStates_ReaderBlocksModeSwitchIsReturned proves a pending database that another connection is still
// reading cannot leave WAL mode, so the carry fails and reports it instead of leaving a WAL file behind.
func TestCarryAccountStates_ReaderBlocksModeSwitchIsReturned(t *testing.T) {
	pending, pendingPath := testutil.OpenFileDB(t, testutil.WithModels(&models.User{}))
	require.NotEmpty(t, pendingPath)
	closeTestDB(t, pending)

	reader := testutil.OpenFileDBAt(t, pendingPath)
	readTx := reader.Begin()
	require.NoError(t, readTx.Error)
	var count int64
	require.NoError(t, readTx.Raw("SELECT COUNT(*) FROM users").Scan(&count).Error)
	defer readTx.Rollback()

	err := carryAccountStatesIntoPending(pendingPath, AccountSnapshot{}, restoreTestNow)
	assert.ErrorContains(t, err, "switch pending database out of WAL mode")
}
