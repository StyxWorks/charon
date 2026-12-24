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

// missingTableCase describes a backup written by an older schema that lacks one table the restore keeps state for. The
// live database has the table when the backup is taken; the backup is taken without it.
type missingTableCase struct {
	name  string
	table string
	model any
	// seed writes the state the live database holds after the backup, which the restore must keep.
	seed func(t *testing.T, db *gorm.DB)
	// assertKept checks the restored database after the restore.
	assertKept func(t *testing.T, db *gorm.DB)
}

// missingTableCases are the tables a restore reconciles that an older backup can lack.
func missingTableCases() []missingTableCase {
	return []missingTableCase{
		{
			name:  "emergency_tokens",
			table: "emergency_tokens",
			model: &models.EmergencyToken{},
			seed: func(t *testing.T, db *gorm.DB) {
				creator := uint(2)
				require.NoError(t, db.Create(&models.EmergencyToken{
					TokenHash: "current-token-hash", ExpirationPolicy: "never", CreatedByUserID: &creator,
				}).Error)
			},
			assertKept: func(t *testing.T, db *gorm.DB) {
				var tokens []models.EmergencyToken
				require.NoError(t, db.Find(&tokens).Error)
				require.Len(t, tokens, 1)
				assert.Equal(t, "current-token-hash", tokens[0].TokenHash)
			},
		},
		{
			name:  "orthrus_agents",
			table: "orthrus_agents",
			model: &models.OrthrusAgent{},
			seed: func(t *testing.T, db *gorm.DB) {
				require.NoError(t, db.Create(&models.OrthrusAgent{
					UUID: "agent-after-backup", Name: "agent-after-backup", AuthKeyHash: "current-key-hash",
				}).Error)
			},
			assertKept: func(t *testing.T, db *gorm.DB) {
				// The backup holds no agents, and an agent only in the current database is removed by a restore.
				var agents int64
				require.NoError(t, db.Model(&models.OrthrusAgent{}).Count(&agents).Error)
				assert.Zero(t, agents)
			},
		},
		{
			name:  "user_permitted_hosts",
			table: "user_permitted_hosts",
			model: &models.User{},
			seed: func(t *testing.T, db *gorm.DB) {
				// The account is allow-all: the host is blocked for it, so it must stay on the list.
				require.NoError(t, db.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (2, 20)").Error)
			},
			assertKept: func(t *testing.T, db *gorm.DB) {
				var listed int64
				require.NoError(t, db.Table("user_permitted_hosts").Where("user_id = ? AND proxy_host_id = ?", 2, 20).Count(&listed).Error)
				assert.EqualValues(t, 1, listed, "the blocked host stays on the account's list")
			},
		},
	}
}

// missingTableScenario builds a backup taken without table, then restores it through the path the caller chooses.
// Account 2 is an allow-all member that has host 20 on its list, so the restore has access state to keep.
func missingTableScenario(t *testing.T, svc *BackupService, auth *AuthService, tc missingTableCase) string {
	t.Helper()
	createAccountWithID(t, auth, 2, "member@example.com")
	require.NoError(t, svc.db.AutoMigrate(&models.EmergencyToken{}, &models.OrthrusAgent{}, &models.ProxyHost{}))
	require.NoError(t, svc.db.Create(&models.ProxyHost{
		ID: 20, UUID: "missing-table-host", DomainNames: "missing.example.test", ForwardHost: "10.0.0.2", ForwardPort: 80,
	}).Error)
	require.NoError(t, svc.db.Model(&models.User{}).Where("id = ?", 2).Update("permission_mode", models.PermissionModeAllowAll).Error)
	require.NoError(t, svc.db.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (2, 20)").Error)

	require.NoError(t, svc.db.Migrator().DropTable(tc.table))
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	require.NoError(t, svc.db.AutoMigrate(tc.model))
	tc.seed(t, svc.db)
	return record.Filename
}

// TestRestoreBackupSafe_LiveRestore_MissingTableKeepsCurrentState proves a live restore from a backup without one of the
// restored tables keeps the current state for it.
func TestRestoreBackupSafe_LiveRestore_MissingTableKeepsCurrentState(t *testing.T) {
	for _, tc := range missingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			svc := newLiveDBHardeningTestService(t)
			auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
			filename := missingTableScenario(t, svc, auth, tc)

			result, err := svc.RestoreBackupSafe(filename, "")
			require.NoError(t, err)
			require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

			tc.assertKept(t, svc.db)
		})
	}
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_MissingTableKeepsCurrentState proves the boot-time path keeps the same state
// as the live path when the backup lacks one of the restored tables.
func TestRestoreBackupSafe_PendingRestoreAtBoot_MissingTableKeepsCurrentState(t *testing.T) {
	for _, tc := range missingTableCases() {
		t.Run(tc.name, func(t *testing.T) {
			svc := newLiveDBHardeningTestService(t)
			auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
			filename := missingTableScenario(t, svc, auth, tc)

			sqlDB, err := svc.db.DB()
			require.NoError(t, err)
			require.NoError(t, sqlDB.Close())

			result, err := svc.RestoreBackupSafe(filename, "")
			require.NoError(t, err)
			require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

			dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
			require.NoError(t, database.ApplyPendingRestore(dbPath))

			tc.assertKept(t, testutil.OpenFileDBAt(t, dbPath))
		})
	}
}
