package services

import (
	"context"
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

// sessionRestoreScenario is a backup taken with four accounts, after which the live database changed: one account
// signed out, one was created, one was disabled and one was deleted. The tokens were issued at the points named.
type sessionRestoreScenario struct {
	backupFilename string
	restoreUserID  uint
	adminToken     string // issued just before the restore, by an account enabled throughout
	restoreOld     string // issued before the sign-out, so it carries the version the backup held
	restoreNew     string // issued after the sign-out
	disabledToken  string // for an account disabled after the backup
	deletedToken   string // for an account deleted after the backup
	createdToken   string // for an account created after the backup; its numeric ID is later assigned to another row
}

// setupSessionRestoreScenario builds the scenario on svc's live database and returns its tokens.
func setupSessionRestoreScenario(t *testing.T, svc *BackupService, auth *AuthService) sessionRestoreScenario {
	t.Helper()
	db := svc.db

	restoreUser, err := auth.GetUserByID(1) // created by newLiveDBHardeningTestService
	require.NoError(t, err)
	restoreOld, err := auth.GenerateToken(restoreUser)
	require.NoError(t, err)

	admin := createAccountWithID(t, auth, 2, "admin@example.com")
	disabled := createAccountWithID(t, auth, 3, "disabled-later@example.com")
	deleted := createAccountWithID(t, auth, 4, "deleted-later@example.com")

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	disabledToken, err := auth.GenerateToken(disabled)
	require.NoError(t, err)
	deletedToken, err := auth.GenerateToken(deleted)
	require.NoError(t, err)

	require.NoError(t, auth.InvalidateSessions(restoreUser.ID))
	restoreNew, err := auth.TokenForUser(restoreUser.ID)
	require.NoError(t, err)

	created := createAccountWithID(t, auth, 5, "created-later@example.com")
	createdToken, err := auth.GenerateToken(created)
	require.NoError(t, err)

	require.NoError(t, db.Model(&models.User{}).Where("id = ?", disabled.ID).Update("enabled", false).Error)
	require.NoError(t, db.Delete(&models.User{}, deleted.ID).Error)

	adminToken, err := auth.TokenForUser(admin.ID)
	require.NoError(t, err)

	return sessionRestoreScenario{
		backupFilename: record.Filename,
		restoreUserID:  restoreUser.ID,
		adminToken:     adminToken,
		restoreOld:     restoreOld,
		restoreNew:     restoreNew,
		disabledToken:  disabledToken,
		deletedToken:   deletedToken,
		createdToken:   createdToken,
	}
}

// assertSessionStateAfterRestore checks which tokens work once the scenario is restored into db.
func (s sessionRestoreScenario) assertSessionStateAfterRestore(t *testing.T, auth *AuthService, db *gorm.DB) {
	t.Helper()

	_, _, err := auth.AuthenticateToken(s.adminToken)
	assert.NoError(t, err, "the restoring admin's session must survive the restore")

	_, _, err = auth.AuthenticateToken(s.restoreNew)
	assert.NoError(t, err, "a session issued after the sign-out, before the restore, must survive")

	_, _, err = auth.AuthenticateToken(s.restoreOld)
	assert.Error(t, err, "a session ended after the backup must stay ended")

	_, _, err = auth.AuthenticateToken(s.disabledToken)
	assert.Error(t, err, "an account disabled after the backup must not be signed in by an old token")

	_, _, err = auth.AuthenticateToken(s.deletedToken)
	assert.Error(t, err, "an account deleted after the backup must not be signed in by an old token")

	_, _, err = auth.AuthenticateToken(s.createdToken)
	assert.Error(t, err, "an account created after the backup must not be signed in by an old token")

	// The restored database assigns the created account's numeric ID to a new row. A token for
	// the created account must not authenticate the row that now holds that numeric ID.
	successor := &models.User{ID: 5, UUID: "successor-uuid", Email: "successor@example.com", Name: "successor", Role: models.RoleUser}
	require.NoError(t, db.Create(successor).Error)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", successor.ID).Update("enabled", true).Error)
	_, _, err = auth.AuthenticateToken(s.createdToken)
	assert.Error(t, err, "a token for an account removed by the restore must not authenticate a different account")
}

// TestRestoreBackupSafe_LiveRestore_KeepsSessionStateForAccounts proves a live restore keeps the state of
// accounts that exist and are enabled, and refuses tokens for accounts the restore removes or disables.
func TestRestoreBackupSafe_LiveRestore_KeepsSessionStateForAccounts(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	scenario := setupSessionRestoreScenario(t, svc, auth)

	result, err := svc.RestoreBackupSafe(scenario.backupFilename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	scenario.assertSessionStateAfterRestore(t, auth, svc.db)
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsSessionStateForAccounts proves the boot-time path does the
// same: the restore is staged while the live database is unavailable, and applied before the database opens.
func TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsSessionStateForAccounts(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	scenario := setupSessionRestoreScenario(t, svc, auth)

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.RestoreBackupSafe(scenario.backupFilename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	booted := testutil.OpenFileDBAt(t, dbPath)

	scenario.assertSessionStateAfterRestore(t, NewAuthService(booted, config.Config{JWTSecret: forwardAuthTestSecret}), booted)
}

// TestRestoreBackupSafe_LiveRestoreFailure_LeavesCurrentStateUntouched proves that when the live copy cannot write the
// carried-over session state, the copy is rolled back: the current accounts and their versions are unchanged.
func TestRestoreBackupSafe_LiveRestoreFailure_LeavesCurrentStateUntouched(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	scenario := setupSessionRestoreScenario(t, svc, auth)

	require.NoError(t, svc.db.Exec(`CREATE TRIGGER block_session_update BEFORE UPDATE OF session_version ON users
		BEGIN SELECT RAISE(ABORT, 'blocked for test'); END`).Error)
	var before []models.User
	require.NoError(t, svc.db.Order("id").Find(&before).Error)

	result, err := svc.RestoreBackupSafe(scenario.backupFilename, "")
	require.NoError(t, err)
	assert.False(t, result.LiveRehydrateApplied, "the failed copy must not count as applied")

	var after []models.User
	require.NoError(t, svc.db.Order("id").Find(&after).Error)
	require.Len(t, after, len(before))
	for i := range before {
		assert.Equal(t, before[i].ID, after[i].ID)
		assert.Equal(t, before[i].UUID, after[i].UUID)
		assert.Equal(t, before[i].SessionVersion, after[i].SessionVersion, "a rolled back copy must not change versions")
	}
}

// TestRestoreBackupSafe_LiveRestoreUnreadableAccountState_LeavesCurrentStateUntouched proves that when the current
// accounts' session state cannot be read, the live copy does not run: the current rows keep their values.
func TestRestoreBackupSafe_LiveRestoreUnreadableAccountState_LeavesCurrentStateUntouched(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	scenario := setupSessionRestoreScenario(t, svc, auth)

	require.NoError(t, svc.db.Exec("UPDATE users SET session_version = 'not-a-number' WHERE id = ?", scenario.restoreUserID).Error)

	result, err := svc.RestoreBackupSafe(scenario.backupFilename, "")
	require.NoError(t, err)
	assert.False(t, result.LiveRehydrateApplied, "a restore that cannot read the current state must not be applied live")

	var stored string
	require.NoError(t, svc.db.Raw("SELECT session_version FROM users WHERE id = ?", scenario.restoreUserID).Scan(&stored).Error)
	assert.Equal(t, "not-a-number", stored, "the current row must keep the value it had")
}

// TestBackupService_RestoreFixupNames_ListsRegisteredInOrder proves the fix-up names come back in the order they are
// registered, so the restore log and the route wiring test can rely on it.
func TestBackupService_RestoreFixupNames_ListsRegisteredInOrder(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	assert.Empty(t, svc.RestoreFixupNames())

	noop := func(context.Context, *gorm.DB) error { return nil }
	svc.AddRestoreFixup("first", noop)
	svc.AddRestoreFixup("second", noop)
	assert.Equal(t, []string{"first", "second"}, svc.RestoreFixupNames())
}
