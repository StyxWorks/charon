package database

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// openAccountSessionTestDB opens a file database with the users table and returns it.
func openAccountSessionTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	return testutil.OpenFileDBAt(t, path, testutil.WithModels(&models.User{}))
}

// insertAccount writes one account row with an explicit ID, UUID, enabled flag and session version.
func insertAccount(t *testing.T, db *gorm.DB, id uint, uuid, email string, enabled bool, version uint) {
	t.Helper()
	require.NoError(t, db.Create(&models.User{
		ID: id, UUID: uuid, Email: email, Role: models.RoleUser, Enabled: true, SessionVersion: version,
	}).Error)
	// Enabled carries a default of true, so a false set on create is dropped. Write it explicitly.
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Update("enabled", enabled).Error)
}

// versionOf reads one account's session version by UUID.
func versionOf(t *testing.T, db *gorm.DB, uuid string) uint {
	t.Helper()
	var user models.User
	require.NoError(t, db.Where("uuid = ?", uuid).First(&user).Error)
	return user.SessionVersion
}

// accountRow reads one account row by UUID.
func accountRow(t *testing.T, db *gorm.DB, uuid string) models.User {
	t.Helper()
	var user models.User
	require.NoError(t, db.Where("uuid = ?", uuid).First(&user).Error)
	return user
}

// closeTestDB closes the connection pool behind db.
func closeTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
}

var restoreTestNow = time.Unix(restoreTestClock, 0)

// restoreTestClock is the fixed clock the restore tests run at, in unix seconds.
const restoreTestClock = 1_800_000_000

func TestSnapshotAccountStates_ReturnsOnlyAccountsWithAUUID(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "snap.db"))
	insertAccount(t, db, 1, "uuid-a", "a@example.com", true, 4)
	insertAccount(t, db, 2, "uuid-b", "b@example.com", false, 7)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 2).Update("uuid", nil).Error)
	insertAccount(t, db, 3, "uuid-c", "c@example.com", true, 1)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 3).Update("uuid", "").Error)

	got, err := SnapshotAccountStates(db)
	require.NoError(t, err)
	require.Len(t, got.Accounts, 1)
	assert.Equal(t, "uuid-a", got.Accounts[0].UUID)
	assert.True(t, got.Accounts[0].Enabled)
	assert.Equal(t, uint(4), got.Accounts[0].SessionVersion)
}

func TestBackfillAccountUUIDs_AssignsUUIDsToNullAndEmptyRows(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "backfill.db"))
	insertAccount(t, db, 1, "keep-me", "keep@example.com", true, 0)
	insertAccount(t, db, 2, "x", "null@example.com", true, 0)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 2).Update("uuid", nil).Error)
	insertAccount(t, db, 3, "y", "empty@example.com", true, 0)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 3).Update("uuid", "").Error)

	changed, err := BackfillAccountUUIDs(db)
	require.NoError(t, err)
	assert.Equal(t, 2, changed)

	var rows []models.User
	require.NoError(t, db.Order("id").Find(&rows).Error)
	require.Len(t, rows, 3)
	assert.Equal(t, "keep-me", rows[0].UUID, "accounts that already have a UUID keep it")
	assert.NotEmpty(t, rows[1].UUID)
	assert.NotEmpty(t, rows[2].UUID)
	assert.NotEqual(t, rows[1].UUID, rows[2].UUID)

	again, err := BackfillAccountUUIDs(db)
	require.NoError(t, err)
	assert.Zero(t, again, "a second run changes nothing")
}

// TestReconcileRestoredAccounts_EnabledAccountKeepsCurrentVersion proves an account enabled in the current database
// keeps its current session version after a restore, so its valid session stays valid and an ended one stays ended.
func TestReconcileRestoredAccounts_EnabledAccountKeepsCurrentVersion(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "keep.db"))
	insertAccount(t, db, 1, "uuid-a", "a@example.com", true, 2) // restored from an older backup

	previous := AccountSnapshot{Accounts: []AccountState{{UUID: "uuid-a", Enabled: true, SessionVersion: 5}}}
	require.NoError(t, ReconcileRestoredAccounts(db, previous, restoreTestNow))

	assert.Equal(t, uint(5), versionOf(t, db, "uuid-a"))
}

// TestReconcileRestoredAccounts_AbsentOrDisabledGetsFreshVersion proves an account that is absent or disabled in the
// current database gets a version above every version either side held, so no earlier token can carry it.
func TestReconcileRestoredAccounts_AbsentOrDisabledGetsFreshVersion(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "fresh.db"))
	insertAccount(t, db, 1, "disabled-now", "d@example.com", true, 0)
	insertAccount(t, db, 2, "absent-now", "x@example.com", true, 3)

	const hugeCurrent = uint(2_000_000_000_000) // larger than the clock, so the floor must follow the maximum
	previous := AccountSnapshot{Accounts: []AccountState{{UUID: "disabled-now", Enabled: false, SessionVersion: hugeCurrent}}}
	require.NoError(t, ReconcileRestoredAccounts(db, previous, restoreTestNow))

	disabled := versionOf(t, db, "disabled-now")
	absent := versionOf(t, db, "absent-now")
	assert.Greater(t, disabled, hugeCurrent, "fresh value must exceed the current database's version")
	assert.Greater(t, disabled, uint(restoreTestClock), "fresh value must not be below the clock")
	assert.Equal(t, disabled, absent, "one fresh value serves every such account; the UUID keeps them apart")
}

// TestReconcileRestoredAccounts_BackfillsRestoredRowsWithoutUUID proves a restored row with no UUID gets one, and that
// it counts as absent so it receives a fresh version.
func TestReconcileRestoredAccounts_BackfillsRestoredRowsWithoutUUID(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "old.db"))
	insertAccount(t, db, 1, "tmp", "old@example.com", true, 0)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 1).Update("uuid", nil).Error)

	previous := AccountSnapshot{Accounts: []AccountState{{UUID: "tmp-live", Enabled: true, SessionVersion: 9}}}
	require.NoError(t, ReconcileRestoredAccounts(db, previous, restoreTestNow))

	var row models.User
	require.NoError(t, db.Where("id = ?", 1).First(&row).Error)
	assert.NotEmpty(t, row.UUID)
	assert.Greater(t, row.SessionVersion, uint(9))
}

func TestReconcileRestoredAccounts_NoUsersTableIsNoOp(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.Exec("CREATE TABLE marker (id INTEGER)").Error)

	require.NoError(t, ReconcileRestoredAccounts(db, AccountSnapshot{}, restoreTestNow))
}

// TestReconcileRestoredAccounts_SchemaCheckFailureIsReturned proves a failed schema read is an error, not a silent
// no-op: a no-op there would leave rewound session state in place.
func TestReconcileRestoredAccounts_SchemaCheckFailureIsReturned(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "closed.db"))
	closeTestDB(t, db)

	assert.Error(t, ReconcileRestoredAccounts(db, AccountSnapshot{}, restoreTestNow))
}

// TestReconcileRestoredAccounts_KeepsCurrentAPIKeyAndInviteState proves an account present in the current database keeps
// its current API key and invite state, and the backup's values are not restored over them.
func TestReconcileRestoredAccounts_KeepsCurrentAPIKeyAndInviteState(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	currentHash := "current-key-hash"
	require.NoError(t, current.Model(&models.User{}).Where("id = ?", 1).Updates(map[string]any{
		"api_key_hash": currentHash, "api_key_prefix": "cur", "invite_status": "accepted",
	}).Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 0)
	oldHash := "backup-key-hash"
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 1).Updates(map[string]any{
		"api_key_hash": oldHash, "api_key_prefix": "old", "invite_token_hash": "backup-invite", "invite_status": "pending",
	}).Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountRow(t, restored, "uuid-a")
	require.NotNil(t, row.APIKeyHash)
	assert.Equal(t, currentHash, *row.APIKeyHash)
	assert.Equal(t, "cur", row.APIKeyPrefix)
	assert.Equal(t, "accepted", row.InviteStatus)
	assert.Empty(t, row.InviteTokenHash)
}

// TestReconcileRestoredAccounts_AbsentAccountKeepsBackupAPIKey proves an account absent from the current database keeps
// the API key its backup holds, so a restore onto a fresh installation keeps its integrations working.
func TestReconcileRestoredAccounts_AbsentAccountKeepsBackupAPIKey(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 2, "uuid-gone", "gone@example.com", true, 0)
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 2).Update("api_key_hash", "gone-hash").Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountRow(t, restored, "uuid-gone")
	require.NotNil(t, row.APIKeyHash)
	assert.Equal(t, "gone-hash", *row.APIKeyHash)
}

// TestReconcileRestoredAccounts_CurrentWithoutKeyClearsBackupKey proves an account with no key now has none after a
// restore, even when its backup holds one that was revoked later.
func TestReconcileRestoredAccounts_CurrentWithoutKeyClearsBackupKey(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 0)
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 1).Update("api_key_hash", "revoked-hash").Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	assert.Nil(t, accountRow(t, restored, "uuid-a").APIKeyHash)
}

// TestReconcileRestoredAccounts_AcceptedInviteKeepsCurrentPassword proves an account whose backup row has no password, and
// whose current account has one, keeps the current password and enabled state, so the account can still sign in.
func TestReconcileRestoredAccounts_AcceptedInviteKeepsCurrentPassword(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-i", "i@example.com", true, 0)
	require.NoError(t, current.Model(&models.User{}).Where("id = ?", 1).Update("password_hash", "current-hash").Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-i", "i@example.com", false, 0)
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 1).Updates(map[string]any{
		"invite_token_hash": "pending-invite", "invite_status": "pending", "password_hash": "",
	}).Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountRow(t, restored, "uuid-i")
	assert.Equal(t, "current-hash", row.PasswordHash)
	assert.True(t, row.Enabled)
	assert.Empty(t, row.InviteTokenHash, "the invitation stays closed")
}

// TestReconcileRestoredAccounts_OldSchemaGetsMissingColumns proves a restored users table written by an older schema is
// brought up to the current columns inside the same transaction, and then gets its session state.
func TestReconcileRestoredAccounts_OldSchemaGetsMissingColumns(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 5)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	old := testutil.OpenFileDBAt(t, filepath.Join(dir, "old.db"))
	require.NoError(t, old.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, uuid TEXT, email TEXT, enabled NUMERIC)`).Error)
	require.NoError(t, old.Exec(`INSERT INTO users (id, uuid, email, enabled) VALUES (1, 'uuid-a', 'a@example.com', 1)`).Error)

	require.NoError(t, ReconcileRestoredAccounts(old, previous, restoreTestNow))
	assert.Equal(t, uint(5), versionOf(t, old, "uuid-a"))
}

// TestReconcileRestoredAccounts_BackupPasswordWins proves a restored account whose backup row has a password
// takes that password, which is the rule for every account the exception does not cover.
func TestReconcileRestoredAccounts_BackupPasswordWins(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-p", "p@example.com", true, 0)
	require.NoError(t, current.Model(&models.User{}).Where("id = ?", 1).Update("password_hash", "current-hash").Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-p", "p@example.com", true, 0)
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 1).Update("password_hash", "backup-hash").Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))
	assert.Equal(t, "backup-hash", accountRow(t, restored, "uuid-p").PasswordHash)
}

// TestReconcileRestoredAccounts_ExpiredInviteKeepsCurrentPassword proves the password rule keys on the data, not on the
// invitation status: a backup whose invitation had expired holds no password, so a password set since the backup is kept.
func TestReconcileRestoredAccounts_ExpiredInviteKeepsCurrentPassword(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-e", "e@example.com", true, 0)
	require.NoError(t, current.Model(&models.User{}).Where("id = ?", 1).Update("password_hash", "current-hash").Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-e", "e@example.com", false, 0)
	require.NoError(t, restored.Model(&models.User{}).Where("id = ?", 1).Updates(map[string]any{
		"invite_status": models.InviteStatusExpired, "password_hash": "",
	}).Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountRow(t, restored, "uuid-e")
	assert.Equal(t, "current-hash", row.PasswordHash, "a password set after the backup must not be lost")
	assert.True(t, row.Enabled)
}

// TestReconcileRestoredAccounts_KeepsCurrentLegacyInviteToken proves an invitation still held in the legacy plaintext
// column in the current database is carried over, so the start-up step that hashes it still finds it.
func TestReconcileRestoredAccounts_KeepsCurrentLegacyInviteToken(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-l", "l@example.com", false, 0)
	require.NoError(t, current.Model(&models.User{}).Where("id = ?", 1).Updates(map[string]any{
		"invite_token": "legacy-token", "invite_status": models.InviteStatusPending,
	}).Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-l", "l@example.com", false, 0)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	assert.Equal(t, "legacy-token", accountRow(t, restored, "uuid-l").LegacyInviteToken)
}

// TestBackfillAccountUUIDs_NoUsersTableIsAnError proves the UUID pass reports a database without an accounts table
// rather than treating it as empty.
func TestBackfillAccountUUIDs_NoUsersTableIsAnError(t *testing.T) {
	db := testutil.OpenMemoryDB(t)

	_, err := BackfillAccountUUIDs(db)
	assert.ErrorContains(t, err, "list accounts without a UUID")
}

// rejectUUIDWrites makes the users table refuse every write to the uuid column, the way a write failure would.
func rejectUUIDWrites(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Exec(`CREATE TRIGGER refuse_uuid_writes BEFORE UPDATE OF uuid ON users
		BEGIN SELECT RAISE(ABORT, 'uuid writes refused'); END`).Error)
}

// openAccountWithoutUUID writes one account and clears its UUID, so the account needs a backfill.
func openAccountWithoutUUID(t *testing.T, db *gorm.DB) {
	t.Helper()
	insertAccount(t, db, 1, "uuid-cleared", "a@example.com", true, 1)
	require.NoError(t, db.Exec("UPDATE users SET uuid = NULL WHERE id = 1").Error)
}

// TestBackfillAccountUUIDs_WriteFailureIsReturned proves a refused UUID write is returned, and the account keeps the
// empty UUID it had, so the next start can try again.
func TestBackfillAccountUUIDs_WriteFailureIsReturned(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "backfill.db"))
	openAccountWithoutUUID(t, db)
	rejectUUIDWrites(t, db)

	changed, err := BackfillAccountUUIDs(db)
	assert.ErrorContains(t, err, "assign UUID to account 1")
	assert.Equal(t, 0, changed)
	var uuidValue *string
	require.NoError(t, db.Raw("SELECT uuid FROM users WHERE id = 1").Scan(&uuidValue).Error)
	assert.Nil(t, uuidValue)
}

// TestReconcileRestoredAccounts_BackfillFailureIsReturned proves a restore whose accounts cannot be given UUIDs stops
// before any account state is written.
func TestReconcileRestoredAccounts_BackfillFailureIsReturned(t *testing.T) {
	restored := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "restored.db"))
	openAccountWithoutUUID(t, restored)
	rejectUUIDWrites(t, restored)

	err := ReconcileRestoredAccounts(restored, AccountSnapshot{}, restoreTestNow)
	assert.ErrorContains(t, err, "backfill restored account UUIDs")
}

// TestReconcileRestoredAccounts_RefusedAPIKeyClearIsReturned proves a restore stops when the restored API key hashes
// cannot be cleared, and leaves the restored key in place.
func TestReconcileRestoredAccounts_RefusedAPIKeyClearIsReturned(t *testing.T) {
	restored := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "restored.db"))
	insertAccount(t, restored, 1, "uuid-k", "k@example.com", true, 1)
	require.NoError(t, restored.Exec("UPDATE users SET api_key_hash = 'restored-key' WHERE id = 1").Error)
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_key_writes BEFORE UPDATE OF api_key_hash ON users
		BEGIN SELECT RAISE(ABORT, 'key writes refused'); END`).Error)

	err := ReconcileRestoredAccounts(restored, AccountSnapshot{}, restoreTestNow)
	assert.ErrorContains(t, err, "clear restored API key hashes")
	var hash string
	require.NoError(t, restored.Raw("SELECT api_key_hash FROM users WHERE id = 1").Scan(&hash).Error)
	assert.Equal(t, "restored-key", hash)
}

// TestReconcileRestoredAccounts_UnreadableRestoredRowIsReturned proves a restored row whose stored session version is
// not a number stops the restore with an error rather than being read as zero.
func TestReconcileRestoredAccounts_UnreadableRestoredRowIsReturned(t *testing.T) {
	restored := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "restored.db"))
	insertAccount(t, restored, 1, "uuid-bad", "bad@example.com", true, 1)
	require.NoError(t, restored.Exec("UPDATE users SET session_version = 'not-a-number' WHERE id = 1").Error)

	err := ReconcileRestoredAccounts(restored, AccountSnapshot{}, restoreTestNow)
	assert.ErrorContains(t, err, "read restored accounts")
}

// TestReconcileRestoredAccounts_ColumnThatCannotBeAddedIsReturned proves a restored schema that cannot take a column it
// lacks stops the restore with the schema error. The column name differs only in case, which SQLite treats as the same
// name, so the missing column cannot be added.
func TestReconcileRestoredAccounts_ColumnThatCannotBeAddedIsReturned(t *testing.T) {
	restored := testutil.OpenFileDBAt(t, filepath.Join(t.TempDir(), "restored.db"))
	require.NoError(t, restored.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, uuid TEXT, email TEXT, enabled NUMERIC, SESSION_VERSION INTEGER)`).Error)

	err := ReconcileRestoredAccounts(restored, AccountSnapshot{}, restoreTestNow)
	assert.ErrorContains(t, err, "add users column session_version")
}

// TestSnapshotAccountStates_WithoutUUIDColumnIsEmpty proves an older database without a UUID column has no accounts to
// match, and the snapshot reports none rather than an error.
func TestSnapshotAccountStates_WithoutUUIDColumnIsEmpty(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)`).Error)

	states, err := SnapshotAccountStates(db)
	require.NoError(t, err)
	assert.Empty(t, states.Accounts)
}

// TestSnapshotAccountStates_ClosedDatabaseIsAnError proves a snapshot taken from a closed handle is an error, so a
// restore never proceeds with an empty previous state.
func TestSnapshotAccountStates_ClosedDatabaseIsAnError(t *testing.T) {
	db := openAccountSessionTestDB(t, filepath.Join(t.TempDir(), "closed.db"))
	closeTestDB(t, db)

	_, err := SnapshotAccountStates(db)
	assert.Error(t, err)
}
