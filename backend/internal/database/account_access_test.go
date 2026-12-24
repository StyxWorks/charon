package database

import (
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// openAccessTestDB opens a file database with the accounts, proxy hosts and permitted-host join table.
func openAccessTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db := openAccountSessionTestDB(t, path)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}))
	require.NoError(t, db.Exec(`CREATE TABLE IF NOT EXISTS user_permitted_hosts (
		user_id INTEGER NOT NULL, proxy_host_id INTEGER NOT NULL, PRIMARY KEY (user_id, proxy_host_id))`).Error)
	return db
}

// setAccess writes an account's enabled flag, role and permission mode.
func setAccess(t *testing.T, db *gorm.DB, id uint, enabled bool, role models.UserRole, mode models.PermissionMode) {
	t.Helper()
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Updates(map[string]any{
		"enabled": enabled, "role": role, "permission_mode": mode,
	}).Error)
}

// insertHost writes a proxy host with an explicit ID and UUID.
func insertHost(t *testing.T, db *gorm.DB, id uint, uuid string) {
	t.Helper()
	require.NoError(t, db.Create(&models.ProxyHost{ID: id, UUID: uuid, DomainNames: uuid + ".example.com", ForwardHost: "10.0.0.1", ForwardPort: 80}).Error)
}

// permit adds a host to an account's permitted list.
func permit(t *testing.T, db *gorm.DB, userID, hostID uint) {
	t.Helper()
	require.NoError(t, db.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (?, ?)", userID, hostID).Error)
}

// permittedIDs returns the sorted proxy host IDs on an account's permitted list.
func permittedIDs(t *testing.T, db *gorm.DB, userID uint) []uint {
	t.Helper()
	var ids []uint
	require.NoError(t, db.Table("user_permitted_hosts").Where("user_id = ?", userID).Order("proxy_host_id").Pluck("proxy_host_id", &ids).Error)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// accountAccess reads an account's enabled flag, role and permission mode.
func accountAccess(t *testing.T, db *gorm.DB, id uint) models.User {
	t.Helper()
	var row models.User
	require.NoError(t, db.Where("id = ?", id).First(&row).Error)
	return row
}

// TestReconcileRestoredAccounts_KeepsCurrentEnabledRoleAndMode proves an account present in both databases keeps its
// current enabled flag, role and permission mode, and the backup's values are not restored over them.
func TestReconcileRestoredAccounts_KeepsCurrentEnabledRoleAndMode(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", false, 3)
	insertAccount(t, current, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, current, 1, false, models.RoleAdmin, models.PermissionModeDenyAll)
	setAccess(t, current, 2, true, models.RoleAdmin, models.PermissionModeAllowAll)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertAccount(t, restored, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	setAccess(t, restored, 2, true, models.RoleAdmin, models.PermissionModeAllowAll)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	a := accountAccess(t, restored, 1)
	assert.False(t, a.Enabled, "a disabled account stays disabled")
	assert.Equal(t, models.RoleAdmin, a.Role, "a role changed since the backup keeps its current value")
	assert.Equal(t, models.PermissionModeDenyAll, a.PermissionMode)
}

// TestReconcileRestoredAccounts_NoEnabledAdminRestoresBackupAdmins proves that when carrying the current state would
// leave no enabled admin, the accounts that were enabled admins in the backup keep that enabled state and role.
func TestReconcileRestoredAccounts_NoEnabledAdminRestoresBackupAdmins(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", false, 3)
	insertAccount(t, current, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, current, 1, false, models.RoleUser, models.PermissionModeAllowAll)
	setAccess(t, current, 2, true, models.RoleUser, models.PermissionModeAllowAll)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertAccount(t, restored, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleAdmin, models.PermissionModeAllowAll)
	setAccess(t, restored, 2, true, models.RoleAdmin, models.PermissionModeAllowAll)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	for _, id := range []uint{1, 2} {
		row := accountAccess(t, restored, id)
		assert.True(t, row.Enabled, "backup admin %d must be enabled so the database keeps an admin", id)
		assert.Equal(t, models.RoleAdmin, row.Role, "backup admin %d keeps its admin role", id)
	}
}

// TestReconcileRestoredAccounts_NoBackupAdminChangesNothingSpecial proves the lockout rule does nothing when the backup
// itself has no enabled admin: the restored accounts take the current state as it is.
func TestReconcileRestoredAccounts_NoBackupAdminChangesNothingSpecial(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", false, 3)
	setAccess(t, current, 1, false, models.RoleUser, models.PermissionModeAllowAll)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleUser, models.PermissionModeAllowAll)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))
	assert.False(t, accountAccess(t, restored, 1).Enabled)
}

// TestReconcileRestoredAccounts_PermittedHostsFollowCurrentAndRestoredRules proves the permitted list of an account
// present in both databases is matched by proxy host UUID: a host in both follows the current list, a host the restore
// brings back takes the backup's list only when the permission mode did not change, and a host no longer restored drops.
func TestReconcileRestoredAccounts_PermittedHostsFollowCurrentAndRestoredRules(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 3)
	insertAccount(t, current, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, current, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	setAccess(t, current, 2, true, models.RoleUser, models.PermissionModeDenyAll)
	insertHost(t, current, 1, "h1")
	insertHost(t, current, 3, "h3")
	insertHost(t, current, 4, "h4")
	permit(t, current, 1, 1)
	permit(t, current, 1, 3)
	permit(t, current, 2, 4)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertAccount(t, restored, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	setAccess(t, restored, 2, true, models.RoleUser, models.PermissionModeAllowAll)
	insertHost(t, restored, 11, "h1")
	insertHost(t, restored, 12, "h2")
	insertHost(t, restored, 14, "h4")
	insertHost(t, restored, 15, "h5")
	permit(t, restored, 1, 12) // h2 brought back, same mode: the backup list applies
	permit(t, restored, 1, 15) // h5 brought back, same mode: the backup list applies
	permit(t, restored, 1, 14) // h4 is in both, but the current list of account a does not have it
	// h3 is on the current list of account a but the restore does not hold it, so it drops off.
	permit(t, restored, 2, 12) // h2 brought back, but the mode changed since the backup: it stays off the list

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	assert.Equal(t, []uint{11, 12, 15}, permittedIDs(t, restored, 1), "h1 follows the current list; h2 and h5 follow the backup; h4 and the gone host are dropped")
	assert.Equal(t, []uint{14}, permittedIDs(t, restored, 2), "h4 follows the current list; h2 is not carried over a mode change")
}

// TestReconcileRestoredAccounts_AbsentAccountKeepsBackupAccess proves an account the current database does not hold
// keeps the backup's enabled flag, role, permission mode and permitted list.
func TestReconcileRestoredAccounts_AbsentAccountKeepsBackupAccess(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 3)
	setAccess(t, current, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertAccount(t, restored, 2, "uuid-gone", "gone@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	setAccess(t, restored, 2, true, models.RoleAdmin, models.PermissionModeDenyAll)
	insertHost(t, restored, 5, "h5")
	permit(t, restored, 2, 5)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	gone := accountAccess(t, restored, 2)
	assert.True(t, gone.Enabled)
	assert.Equal(t, models.RoleAdmin, gone.Role)
	assert.Equal(t, models.PermissionModeDenyAll, gone.PermissionMode)
	assert.Equal(t, []uint{5}, permittedIDs(t, restored, 2))
}

// TestReconcileRestoredAccounts_OlderCurrentSchemaKeepsBackupAccess proves a current database without the role,
// permission mode and permitted-host tables writes nothing empty for them: the backup's values stay.
func TestReconcileRestoredAccounts_OlderCurrentSchemaKeepsBackupAccess(t *testing.T) {
	dir := t.TempDir()
	current := openOlderSchemaDB(t, filepath.Join(dir, "current.db"), `CREATE TABLE users (
		id INTEGER PRIMARY KEY, uuid TEXT, email TEXT, enabled NUMERIC, session_version INTEGER, password_hash TEXT)`)
	require.NoError(t, current.Exec(`INSERT INTO users (id, uuid, email, enabled, session_version, password_hash)
		VALUES (1, 'uuid-a', 'a@example.com', 0, 3, '')`).Error)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleAdmin, models.PermissionModeDenyAll)
	insertAccount(t, restored, 2, "uuid-b", "b@example.com", true, 3)
	setAccess(t, restored, 2, true, models.RoleAdmin, models.PermissionModeAllowAll)
	insertHost(t, restored, 5, "h5")
	permit(t, restored, 1, 5)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountAccess(t, restored, 1)
	assert.False(t, row.Enabled, "the enabled flag is carried because the current schema has it")
	assert.Equal(t, models.RoleAdmin, row.Role, "the backup's role stays because the current schema lacks the column")
	assert.Equal(t, models.PermissionModeDenyAll, row.PermissionMode)
	assert.Equal(t, []uint{5}, permittedIDs(t, restored, 1), "the backup's list stays because the current schema lacks it")
}

// TestReconcileRestoredAccounts_BackupWithoutPermittedHostsTable proves a backup from an older schema, with no
// permitted-host table, restores cleanly: enabled flag, role and mode are carried and no list is written.
func TestReconcileRestoredAccounts_BackupWithoutPermittedHostsTable(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", false, 3)
	setAccess(t, current, 1, false, models.RoleAdmin, models.PermissionModeAllowAll)
	insertHost(t, current, 1, "h1")
	permit(t, current, 1, 1)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	setAccess(t, restored, 1, true, models.RoleUser, models.PermissionModeAllowAll)
	require.NoError(t, restored.Exec("DROP TABLE user_permitted_hosts").Error)

	require.NoError(t, ReconcileRestoredAccounts(restored, previous, restoreTestNow))

	row := accountAccess(t, restored, 1)
	assert.False(t, row.Enabled)
	assert.Equal(t, models.RoleAdmin, row.Role)
}

// TestReconcileRestoredAccounts_RefusedPermittedListWriteIsReturned proves a restore stops when a permitted list cannot
// be rewritten, so the error is returned to the caller rather than leaving a partly written list.
func TestReconcileRestoredAccounts_RefusedPermittedListWriteIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 3)
	insertHost(t, current, 1, "h1")
	permit(t, current, 1, 1)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertHost(t, restored, 1, "h1")
	permit(t, restored, 1, 1)
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_list_deletes BEFORE DELETE ON user_permitted_hosts
		BEGIN SELECT RAISE(ABORT, 'list writes refused'); END`).Error)

	err = ReconcileRestoredAccounts(restored, previous, restoreTestNow)
	assert.ErrorContains(t, err, "apply permitted hosts to account 1")
}

// openOlderSchemaDB opens a file database and runs schema, for fixtures that need an older table layout.
func openOlderSchemaDB(t *testing.T, path, schema string) *gorm.DB {
	t.Helper()
	db := openAccountSessionTestDB(t, path)
	require.NoError(t, db.Exec("DROP TABLE users").Error)
	require.NoError(t, db.Exec(schema).Error)
	return db
}

// TestReconcileRestoredAccounts_RefusedPermittedListInsertIsReturned proves a restore stops when a permitted host cannot
// be added to a restored list, and the error names the account's host.
func TestReconcileRestoredAccounts_RefusedPermittedListInsertIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openAccessTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 3)
	insertHost(t, current, 1, "h1")
	permit(t, current, 1, 1)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	closeTestDB(t, current)

	restored := openAccessTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 3)
	insertHost(t, restored, 1, "h1")
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_list_inserts BEFORE INSERT ON user_permitted_hosts
		BEGIN SELECT RAISE(ABORT, 'list inserts refused'); END`).Error)

	err = ReconcileRestoredAccounts(restored, previous, restoreTestNow)
	assert.ErrorContains(t, err, "add permitted host 1")
}
