package database

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// openCredentialTestDB opens a file database with the accounts, emergency token and agent tables.
func openCredentialTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db := openAccountSessionTestDB(t, path)
	require.NoError(t, db.AutoMigrate(&models.EmergencyToken{}, &models.OrthrusAgent{}))
	return db
}

// insertEmergencyToken writes a token row with the given hash and creator.
func insertEmergencyToken(t *testing.T, db *gorm.DB, hash string, creator *uint) {
	t.Helper()
	now := restoreTestNow
	require.NoError(t, db.Create(&models.EmergencyToken{
		TokenHash: hash, CreatedAt: now, UpdatedAt: now, ExpirationPolicy: "never", CreatedByUserID: creator,
	}).Error)
}

// emergencyTokens returns the token rows in ID order.
func emergencyTokens(t *testing.T, db *gorm.DB) []models.EmergencyToken {
	t.Helper()
	var rows []models.EmergencyToken
	require.NoError(t, db.Order("id").Find(&rows).Error)
	return rows
}

// insertAgent writes an agent row with the given key hash and status.
func insertAgent(t *testing.T, db *gorm.DB, agentUUID, keyHash string, status models.OrthrusStatus) {
	t.Helper()
	require.NoError(t, db.Create(&models.OrthrusAgent{UUID: agentUUID, Name: agentUUID, AuthKeyHash: keyHash, Status: status}).Error)
}

// agentRow reads one agent by UUID.
func agentRow(t *testing.T, db *gorm.DB, agentUUID string) models.OrthrusAgent {
	t.Helper()
	var row models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", agentUUID).First(&row).Error)
	return row
}

// snapshotThenReconcile reads the current database, then applies the restore to restored, as a restore does.
func snapshotThenReconcile(t *testing.T, current, restored *gorm.DB) error {
	t.Helper()
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)
	return ReconcileRestoredAccounts(restored, previous, restoreTestNow)
}

// TestReconcileRestoredAccounts_SameInstallKeepsCurrentTokenAndRemapsCreator proves that when the current database and the
// backup are the same install, the emergency token table ends up holding exactly the current token, and its creator is
// the restored ID of the same account.
func TestReconcileRestoredAccounts_SameInstallKeepsCurrentTokenAndRemapsCreator(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 7, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, restored, "backup-token", uintPtr(7))

	require.NoError(t, snapshotThenReconcile(t, current, restored))

	rows := emergencyTokens(t, restored)
	require.Len(t, rows, 1)
	assert.Equal(t, "current-token", rows[0].TokenHash)
	require.NotNil(t, rows[0].CreatedByUserID)
	assert.Equal(t, uint(7), *rows[0].CreatedByUserID, "the creator is remapped to the restored ID of the same account")
}

// TestReconcileRestoredAccounts_SameInstallWithoutCurrentTokenDropsBackupToken proves a token the current database has
// revoked does not come back from the backup.
func TestReconcileRestoredAccounts_SameInstallWithoutCurrentTokenDropsBackupToken(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, restored, "revoked-token", uintPtr(1))

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	assert.Empty(t, emergencyTokens(t, restored))
}

// TestReconcileRestoredAccounts_CreatorAbsentFromRestoreIsCleared proves a token whose creator the restored database
// does not hold keeps the token with no creator, rather than pointing at another account.
func TestReconcileRestoredAccounts_CreatorAbsentFromRestoreIsCleared(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAccount(t, current, 2, "uuid-gone", "gone@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(2))

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	rows := emergencyTokens(t, restored)
	require.Len(t, rows, 1)
	assert.Nil(t, rows[0].CreatedByUserID)
}

// TestReconcileRestoredAccounts_DifferentInstallKeepsCurrentToken proves that when the restored database shares no
// account with the current one, the current database's token is kept over the backup's.
func TestReconcileRestoredAccounts_DifferentInstallKeepsCurrentToken(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertEmergencyToken(t, restored, "backup-token", uintPtr(1))

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	rows := emergencyTokens(t, restored)
	require.Len(t, rows, 1)
	assert.Equal(t, "current-token", rows[0].TokenHash)
	assert.Nil(t, rows[0].CreatedByUserID, "the creator is not in the restored database, so none is set")
}

// TestReconcileRestoredAccounts_DifferentInstallWithoutCurrentTokenKeepsBackupToken proves a fresh database with no token
// takes the backup's token.
func TestReconcileRestoredAccounts_DifferentInstallWithoutCurrentTokenKeepsBackupToken(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertEmergencyToken(t, restored, "backup-token", uintPtr(1))

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	rows := emergencyTokens(t, restored)
	require.Len(t, rows, 1)
	assert.Equal(t, "backup-token", rows[0].TokenHash)
}

// TestReconcileRestoredAccounts_SameInstallKeepsCurrentAgentKey proves an agent present in both databases keeps the key
// the current database holds, while its other settings come from the backup.
func TestReconcileRestoredAccounts_SameInstallKeepsCurrentAgentKey(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, "current-key", row.AuthKeyHash)
	assert.Equal(t, models.OrthrusStatusOffline, row.Status, "every agent comes back offline until it reconnects")
}

// TestReconcileRestoredAccounts_SameInstallDeletedAgentGetsUnusableKey proves an agent deleted since the backup comes
// back with a key nobody holds and no connected status, so an admin has to rotate a new key to use it.
func TestReconcileRestoredAccounts_SameInstallDeletedAgentGetsUnusableKey(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-gone", "backup-key", models.OrthrusStatusOnline)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-gone")
	assert.NotEqual(t, "backup-key", row.AuthKeyHash)
	assert.Equal(t, models.OrthrusStatusOffline, row.Status)
}

// TestReconcileRestoredAccounts_DifferentInstallKeepsBackupAgentKeys proves a rebuilt install takes the backup's agent
// keys, so its agents reconnect.
func TestReconcileRestoredAccounts_DifferentInstallKeepsBackupAgentKeys(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	assert.Equal(t, "backup-key", agentRow(t, restored, "agent-a").AuthKeyHash)
}

// TestReconcileRestoredAccounts_RefusedTokenWriteIsReturned proves a refused token replacement stops the restore with an
// error, and the backup's token row is left as the copy wrote it.
func TestReconcileRestoredAccounts_RefusedTokenWriteIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, restored, "backup-token", uintPtr(1))
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_token_deletes BEFORE DELETE ON emergency_tokens
		BEGIN SELECT RAISE(ABORT, 'token writes refused'); END`).Error)

	err := snapshotThenReconcile(t, current, restored)
	assert.ErrorContains(t, err, "replace emergency tokens")
}

// TestReconcileRestoredAccounts_MissingCredentialTablesAreSkipped proves a current database without the token or agent
// tables, and a restored database without them, both restore without error and without empty writes.
func TestReconcileRestoredAccounts_MissingCredentialTablesAreSkipped(t *testing.T) {
	dir := t.TempDir()

	bareCurrent := openAccountSessionTestDB(t, filepath.Join(dir, "bare-current.db"))
	insertAccount(t, bareCurrent, 1, "uuid-a", "a@example.com", true, 1)
	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, restored, "backup-token", uintPtr(1))
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	require.NoError(t, snapshotThenReconcile(t, bareCurrent, restored))
	assert.Equal(t, "backup-token", emergencyTokens(t, restored)[0].TokenHash)
	assert.Equal(t, "backup-key", agentRow(t, restored, "agent-a").AuthKeyHash)

	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))
	bareRestored := openAccountSessionTestDB(t, filepath.Join(dir, "bare-restored.db"))
	insertAccount(t, bareRestored, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, snapshotThenReconcile(t, current, bareRestored))
}

// TestSnapshotAccountStates_UnreadableEmergencyTokenIsReturned proves a stored token that cannot be read fails the
// snapshot, so a restore never proceeds from a partial view of the current database.
func TestSnapshotAccountStates_UnreadableEmergencyTokenIsReturned(t *testing.T) {
	current := openCredentialTestDB(t, filepath.Join(t.TempDir(), "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))
	require.NoError(t, current.Exec("UPDATE emergency_tokens SET created_at = 'not-a-time'").Error)

	_, err := SnapshotAccountStates(current)
	assert.ErrorContains(t, err, "read emergency tokens")
}

// TestReconcileRestoredAccounts_RefusedTokenInsertIsReturned proves a refused token insert stops the restore with an error.
func TestReconcileRestoredAccounts_RefusedTokenInsertIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_token_inserts BEFORE INSERT ON emergency_tokens
		BEGIN SELECT RAISE(ABORT, 'token inserts refused'); END`).Error)

	err := snapshotThenReconcile(t, current, restored)
	assert.ErrorContains(t, err, "replace emergency tokens")
}

// TestReconcileRestoredAccounts_RestoredTokenTableWithoutColumnsIsNotWritten proves a restored token table that lacks
// columns is left as the backup wrote it, rather than written with partial rows.
func TestReconcileRestoredAccounts_RestoredTokenTableWithoutColumnsGetsThemAndKeepsCurrentToken(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", uintPtr(1))

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, restored.Exec("CREATE TABLE emergency_tokens (id INTEGER PRIMARY KEY, token_hash TEXT)").Error)
	require.NoError(t, restored.Exec("INSERT INTO emergency_tokens (id, token_hash) VALUES (1, 'backup-token')").Error)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	tokens := emergencyTokens(t, restored)
	require.Len(t, tokens, 1)
	assert.Equal(t, "current-token", tokens[0].TokenHash)
}

// TestRestoreSchema_AddsNotNullColumnsWithZeroDefault proves a restored table missing a NOT NULL column gets it, even when
// the table has rows, so the restore can write the current rows.
func TestRestoreSchema_AddsNotNullColumnsWithZeroDefault(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openAccountSessionTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, restored.Exec("CREATE TABLE orthrus_agents (id INTEGER PRIMARY KEY, uuid TEXT, auth_key_hash TEXT, name TEXT)").Error)
	require.NoError(t, restored.Exec("INSERT INTO orthrus_agents (id, uuid, auth_key_hash, name) VALUES (1, 'agent-old', 'old-hash', 'old')").Error)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	var row struct {
		WriteEnabled      bool
		ExternalProxyPort int
		ExternalProxyBind string
	}
	require.NoError(t, restored.Raw("SELECT write_enabled, external_proxy_port, external_proxy_bind FROM orthrus_agents WHERE uuid = 'agent-old'").Scan(&row).Error)
	assert.False(t, row.WriteEnabled)
	assert.Zero(t, row.ExternalProxyPort)
	assert.Empty(t, row.ExternalProxyBind)
}

// TestReconcileRestoredAccounts_RefusedAgentKeyWriteIsReturned proves a refused agent key write stops the restore with an
// error, rather than leaving an agent with a key the restore did not decide.
func TestReconcileRestoredAccounts_RefusedAgentKeyWriteIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_agent_key_writes BEFORE UPDATE OF auth_key_hash ON orthrus_agents
		BEGIN SELECT RAISE(ABORT, 'agent key writes refused'); END`).Error)

	err := snapshotThenReconcile(t, current, restored)
	assert.ErrorContains(t, err, "apply state to agent")
}

// TestReconcileRestoredAccounts_RefusedDeletedAgentWriteIsReturned proves a refused write that disables an agent deleted
// since the backup stops the restore with an error.
func TestReconcileRestoredAccounts_RefusedDeletedAgentWriteIsReturned(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-gone", "backup-key", models.OrthrusStatusOnline)
	require.NoError(t, restored.Exec(`CREATE TRIGGER refuse_gone_agent_writes BEFORE UPDATE OF auth_key_hash ON orthrus_agents
		BEGIN SELECT RAISE(ABORT, 'agent writes refused'); END`).Error)

	err := snapshotThenReconcile(t, current, restored)
	assert.ErrorContains(t, err, "apply state to agent")
}

// TestSnapshotAccountStates_PinnedConnectionReadsEmergencyTokens proves the snapshot reads the token rows when it runs in
// a transaction on a connection that has already served other queries, as the live restore does.
func TestSnapshotAccountStates_PinnedConnectionReadsEmergencyTokens(t *testing.T) {
	db := openCredentialTestDB(t, filepath.Join(t.TempDir(), "pinned.db"))
	insertEmergencyToken(t, db, "held-hash", nil)

	source := filepath.Join(t.TempDir(), "source.db")

	err := db.Connection(func(conn *gorm.DB) error {
		var names []string
		if execErr := conn.Exec("PRAGMA foreign_keys = OFF").Error; execErr != nil {
			return execErr
		}
		if execErr := conn.Exec("ATTACH DATABASE ? AS restore_src", source).Error; execErr != nil {
			return execErr
		}
		var restored []string
		if scanErr := conn.Raw(`SELECT name FROM restore_src.sqlite_master WHERE type='table'`).Scan(&restored).Error; scanErr != nil {
			return scanErr
		}
		if scanErr := conn.Raw(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&names).Error; scanErr != nil {
			return scanErr
		}
		return conn.Transaction(func(tx *gorm.DB) error {
			snapshot, snapErr := SnapshotAccountStates(tx)
			if snapErr != nil {
				return snapErr
			}
			assert.Len(t, snapshot.Tokens, 1)
			return nil
		})
	})
	require.NoError(t, err)
}

// setAgentAccess writes the access settings of an agent row.
func setAgentAccess(t *testing.T, db *gorm.DB, agentUUID string, writeEnabled bool, proxyPort int) {
	t.Helper()
	require.NoError(t, db.Model(&models.OrthrusAgent{}).Where("uuid = ?", agentUUID).Updates(map[string]any{
		"write_enabled": writeEnabled, "external_proxy_port": proxyPort,
	}).Error)
}

// TestReconcileRestoredAccounts_SameInstallKeepsCurrentAgentAccess proves an agent present in both databases keeps the
// write access and proxy listener the current database holds, not the backup's.
func TestReconcileRestoredAccounts_SameInstallKeepsCurrentAgentAccess(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)
	setAgentAccess(t, current, "agent-a", false, 0)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentAccess(t, restored, "agent-a", true, 2222)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.False(t, row.WriteEnabled, "write access turned off since the backup stays off")
	assert.Zero(t, row.ExternalProxyPort, "a proxy listener turned off since the backup stays off")
}

// TestReconcileRestoredAccounts_SameInstallDeletedAgentComesBackWithoutAccess proves an agent deleted since the backup
// comes back with write access and its proxy listener off.
func TestReconcileRestoredAccounts_SameInstallDeletedAgentComesBackWithoutAccess(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-gone", "backup-key", models.OrthrusStatusOnline)
	setAgentAccess(t, restored, "agent-gone", true, 2222)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-gone")
	assert.False(t, row.WriteEnabled)
	assert.Zero(t, row.ExternalProxyPort)
}

// TestReconcileRestoredAccounts_DifferentInstallKeepsBackupAgentAccess proves a rebuilt install takes the backup's agent
// access settings, as it takes the backup's keys.
func TestReconcileRestoredAccounts_DifferentInstallKeepsBackupAgentAccess(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)
	setAgentAccess(t, current, "agent-a", false, 0)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentAccess(t, restored, "agent-a", true, 2222)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.True(t, row.WriteEnabled)
	assert.Equal(t, 2222, row.ExternalProxyPort)
}

// TestReconcileRestoredAccounts_SameInstallAgentWithoutAccessColumnsGetsNoAccess proves an agent kept from a current
// database without the access columns is not granted access by the restore.
func TestReconcileRestoredAccounts_SameInstallAgentWithoutAccessColumnsGetsNoAccess(t *testing.T) {
	dir := t.TempDir()
	current := openAccountSessionTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, current.Exec("CREATE TABLE orthrus_agents (id INTEGER PRIMARY KEY, uuid TEXT, auth_key_hash TEXT, status TEXT)").Error)
	require.NoError(t, current.Exec("INSERT INTO orthrus_agents (id, uuid, auth_key_hash, status) VALUES (1, 'agent-a', 'current-key', 'offline')").Error)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentAccess(t, restored, "agent-a", true, 2222)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, "current-key", row.AuthKeyHash)
	assert.False(t, row.WriteEnabled)
	assert.Zero(t, row.ExternalProxyPort)
}

// TestReconcileRestoredAccounts_TokenWithoutCreatorStaysWithoutCreator proves a token that never had a creator keeps none.
func TestReconcileRestoredAccounts_TokenWithoutCreatorStaysWithoutCreator(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, current, "current-token", nil)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	tokens := emergencyTokens(t, restored)
	require.Len(t, tokens, 1)
	assert.Nil(t, tokens[0].CreatedByUserID)
}

// TestReconcileRestoredAccounts_CreatorWithoutAccountUUIDIsCleared proves a token whose creator has no UUID in the current
// database leaves no creator, because the creator cannot be matched across the restore.
func TestReconcileRestoredAccounts_CreatorWithoutAccountUUIDIsCleared(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	require.NoError(t, current.Exec("INSERT INTO users (id, uuid, email, name, role, enabled, session_version) VALUES (2, '', 'noid@example.com', 'noid', 'user', 1, 1)").Error)
	creator := uint(2)
	insertEmergencyToken(t, current, "current-token", &creator)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	tokens := emergencyTokens(t, restored)
	require.Len(t, tokens, 1)
	assert.Nil(t, tokens[0].CreatedByUserID)
}
