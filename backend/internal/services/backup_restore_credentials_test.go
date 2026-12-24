package services

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

// TestRestoreBackupSafe_LiveRestore_RevokedAPIKeyStaysRevoked proves a key revoked after the backup does not come back
// when the backup is restored, because the current key state is kept for an account that still exists.
func TestRestoreBackupSafe_LiveRestore_RevokedAPIKeyStaysRevoked(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	keys := NewAPIKeyService(svc.db, time.Now)
	user, err := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret}).GetUserByID(1)
	require.NoError(t, err)

	key, _, _, err := keys.Generate(user.ID)
	require.NoError(t, err)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	require.NoError(t, keys.Revoke(user.ID))

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)

	_, err = keys.Authenticate(key)
	assert.ErrorIs(t, err, ErrAPIKeyInvalid)
}

// TestRestoreBackupSafe_LiveRestore_RotatedAPIKeyKeepsOnlyTheNewKey proves that after a rotation, only the current key
// authenticates once the backup from before the rotation is restored.
func TestRestoreBackupSafe_LiveRestore_RotatedAPIKeyKeepsOnlyTheNewKey(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	keys := NewAPIKeyService(svc.db, time.Now)
	user, err := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret}).GetUserByID(1)
	require.NoError(t, err)

	oldKey, _, _, err := keys.Generate(user.ID)
	require.NoError(t, err)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	newKey, _, _, err := keys.Generate(user.ID)
	require.NoError(t, err)

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)

	_, err = keys.Authenticate(oldKey)
	assert.ErrorIs(t, err, ErrAPIKeyInvalid, "the key replaced by the rotation must not come back")
	authed, err := keys.Authenticate(newKey)
	require.NoError(t, err)
	assert.Equal(t, user.ID, authed.ID)
}

// TestRestoreBackupSafe_LiveRestore_AcceptedInviteStaysClosedAndSignsIn proves an invitation accepted after the backup
// stays closed after a restore, and the account keeps the password it set, so it can still sign in.
func TestRestoreBackupSafe_LiveRestore_AcceptedInviteStaysClosedAndSignsIn(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	const inviteToken = "invite-token-for-restore-test" // #nosec G101 -- test fixture
	const newPassword = "a-new-password-1"              // #nosec G101 -- test fixture
	expires := time.Now().Add(time.Hour)
	invitee := &models.User{
		UUID: "invitee-uuid", Email: "invitee@example.com", Role: models.RoleUser,
		InviteTokenHash: util.HashInviteToken(inviteToken), InviteExpires: &expires, InviteStatus: models.InviteStatusPending,
	}
	require.NoError(t, svc.db.Create(invitee).Error)
	require.NoError(t, svc.db.Model(&models.User{}).Where("id = ?", invitee.ID).Update("enabled", false).Error)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	invites := NewInviteService(svc.db)
	_, err = invites.Accept(inviteToken, "Invitee", newPassword, "")
	require.NoError(t, err)

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)

	_, err = invites.Lookup(inviteToken)
	assert.Error(t, err, "an invitation accepted after the backup must stay closed")
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	_, err = auth.Login("invitee@example.com", newPassword)
	assert.NoError(t, err, "the account keeps the password it set when it accepted the invitation")
}

// TestRestoreBackupSafe_LiveRestore_KeyOfAccountDeletedSinceBackupStillWorks proves an account deleted after the backup
// is restored with the key its backup holds, so an integration built on that key keeps working.
func TestRestoreBackupSafe_LiveRestore_KeyOfAccountDeletedSinceBackupStillWorks(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	keys := NewAPIKeyService(svc.db, time.Now)
	account := createAccountWithID(t, auth, 6, "deleted-key@example.com")
	key, _, _, err := keys.Generate(account.ID)
	require.NoError(t, err)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	require.NoError(t, svc.db.Delete(&models.User{}, account.ID).Error)

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied)

	authed, err := keys.Authenticate(key)
	require.NoError(t, err)
	assert.Equal(t, account.ID, authed.ID)
}
