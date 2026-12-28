package database

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// setAgentWriteRate stores a write request limit on one agent row.
func setAgentWriteRate(t *testing.T, db *gorm.DB, agentUUID string, burst, perMinute int) {
	t.Helper()
	require.NoError(t, db.Model(&models.OrthrusAgent{}).Where("uuid = ?", agentUUID).Updates(map[string]any{
		"write_rate_burst": burst, "write_rate_per_minute": perMinute,
	}).Error)
}

// dropWriteRateColumns removes the write request limit columns, as an installation from before they existed has them.
func dropWriteRateColumns(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Exec("ALTER TABLE orthrus_agents DROP COLUMN write_rate_burst").Error)
	require.NoError(t, db.Exec("ALTER TABLE orthrus_agents DROP COLUMN write_rate_per_minute").Error)
}

// TestReconcileRestoredAccounts_SameInstallKeepsCurrentWriteRate proves an agent present in both databases keeps the
// write request limit the current database holds, not the backup's.
func TestReconcileRestoredAccounts_SameInstallKeepsCurrentWriteRate(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)
	setAgentWriteRate(t, current, "agent-a", 40, 70)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentWriteRate(t, restored, "agent-a", 90, 110)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, 40, row.WriteRateBurst)
	assert.Equal(t, 70, row.WriteRatePerMinute)
}

// TestReconcileRestoredAccounts_SameInstallWithoutWriteRateColumnsGetsDefaultsAndKeepsAccess proves that a current
// database without the limit columns gives the agent the default limit, while its write access is carried as it is today.
func TestReconcileRestoredAccounts_SameInstallWithoutWriteRateColumnsGetsDefaultsAndKeepsAccess(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)
	setAgentAccess(t, current, "agent-a", true, 2222)
	dropWriteRateColumns(t, current)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentWriteRate(t, restored, "agent-a", 90, 110)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, 5, row.WriteRateBurst, "a current database without the columns restores the default burst")
	assert.Equal(t, 30, row.WriteRatePerMinute, "a current database without the columns restores the default rate")
	assert.True(t, row.WriteEnabled, "missing limit columns must not remove write access")
	assert.Equal(t, 2222, row.ExternalProxyPort, "missing limit columns must not remove the proxy listener")
}

// TestReconcileRestoredAccounts_SameInstallDeletedAgentGetsDefaultWriteRate proves an agent deleted since the backup
// comes back with the default write request limit.
func TestReconcileRestoredAccounts_SameInstallDeletedAgentGetsDefaultWriteRate(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-gone", "backup-key", models.OrthrusStatusOnline)
	setAgentWriteRate(t, restored, "agent-gone", 90, 110)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-gone")
	assert.Equal(t, 5, row.WriteRateBurst)
	assert.Equal(t, 30, row.WriteRatePerMinute)
}

// TestReconcileRestoredAccounts_DifferentInstallKeepsBackupWriteRate proves a rebuilt install takes the backup's write
// request limit, as it takes the backup's other access settings.
func TestReconcileRestoredAccounts_DifferentInstallKeepsBackupWriteRate(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)
	insertAgent(t, current, "agent-a", "current-key", models.OrthrusStatusOffline)
	setAgentWriteRate(t, current, "agent-a", 40, 70)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentWriteRate(t, restored, "agent-a", 90, 110)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, 90, row.WriteRateBurst)
	assert.Equal(t, 110, row.WriteRatePerMinute)
}

// TestReconcileRestoredAccounts_OldBackupWithoutWriteRateColumnsGetsDefaults proves a backup made before the limit
// existed restores with the default limit. The restore adds the columns, and the column default fills the rows.
func TestReconcileRestoredAccounts_OldBackupWithoutWriteRateColumnsGetsDefaults(t *testing.T) {
	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-current", "c@example.com", true, 1)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-backup", "b@example.com", true, 1)
	insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
	setAgentAccess(t, restored, "agent-a", true, 2222)
	dropWriteRateColumns(t, restored)

	require.NoError(t, snapshotThenReconcile(t, current, restored))
	row := agentRow(t, restored, "agent-a")
	assert.Equal(t, 5, row.WriteRateBurst)
	assert.Equal(t, 30, row.WriteRatePerMinute)
	assert.True(t, row.WriteEnabled, "the backup's access settings are still carried")
}
