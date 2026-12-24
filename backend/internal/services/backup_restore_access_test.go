package services

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/database"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// accessRestoreScenario builds a backup in which account 2 is an enabled user permitted to one proxy host. After the
// backup, the live database demotes it to a denied-by-default account, disables it, and removes the host from its list.
// It returns the backup's filename.
func accessRestoreScenario(t *testing.T, svc *BackupService, auth *AuthService) string {
	t.Helper()
	createAccountWithID(t, auth, 2, "member@example.com")
	require.NoError(t, svc.db.Create(&models.ProxyHost{
		ID: 20, UUID: "access-host-kept", DomainNames: "kept.example.test", ForwardHost: "10.0.0.2", ForwardPort: 80,
	}).Error)
	require.NoError(t, svc.db.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (2, 20)").Error)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	require.NoError(t, svc.db.Model(&models.User{}).Where("id = ?", 2).Updates(map[string]any{
		"enabled":         false,
		"role":            models.RoleAdmin,
		"permission_mode": models.PermissionModeDenyAll,
	}).Error)
	require.NoError(t, svc.db.Exec("DELETE FROM user_permitted_hosts WHERE user_id = 2").Error)
	return record.Filename
}

// assertAccessAfterRestore checks that account 2 keeps the settings the live database held, not the backup's.
func assertAccessAfterRestore(t *testing.T, db *gorm.DB) {
	t.Helper()
	var member models.User
	require.NoError(t, db.Where("id = ?", 2).First(&member).Error)
	assert.False(t, member.Enabled, "an account disabled since the backup stays disabled")
	assert.Equal(t, models.RoleAdmin, member.Role, "a role changed since the backup stays as it is now")
	assert.Equal(t, models.PermissionModeDenyAll, member.PermissionMode)

	var listed int64
	require.NoError(t, db.Table("user_permitted_hosts").Where("user_id = ?", 2).Count(&listed).Error)
	assert.Zero(t, listed, "a host removed from the list since the backup stays off it")
}

// TestRestoreBackupSafe_LiveRestore_KeepsAccountAccessSettings proves a live restore keeps the enabled flag, role,
// permission mode and permitted list the live database holds for an account it still has.
func TestRestoreBackupSafe_LiveRestore_KeepsAccountAccessSettings(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	filename := accessRestoreScenario(t, svc, auth)

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	assertAccessAfterRestore(t, svc.db)
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsAccountAccessSettings proves the boot-time path keeps the same access
// settings: the restore is staged while the live database is closed, and applied before the database opens.
func TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsAccountAccessSettings(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	filename := accessRestoreScenario(t, svc, auth)

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	booted := testutil.OpenFileDBAt(t, dbPath)
	assertAccessAfterRestore(t, booted)
}
