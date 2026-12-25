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

// credentialRestoreScenario builds a backup holding an emergency token and an agent key. After the backup, the live
// database removes the token and rotates the agent's key. It returns the backup's filename.
func credentialRestoreScenario(t *testing.T, svc *BackupService, auth *AuthService) string {
	t.Helper()
	createAccountWithID(t, auth, 2, "operator@example.com")
	require.NoError(t, svc.db.AutoMigrate(&models.EmergencyToken{}, &models.OrthrusAgent{}))
	creator := uint(2)
	require.NoError(t, svc.db.Create(&models.EmergencyToken{
		TokenHash: "backup-token-hash", ExpirationPolicy: "never", CreatedByUserID: &creator,
	}).Error)
	require.NoError(t, svc.db.Create(&models.OrthrusAgent{UUID: "agent-scenario", Name: "agent-scenario", AuthKeyHash: "backup-key-hash", Status: models.OrthrusStatusOnline}).Error)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	require.NoError(t, svc.db.Where("1=1").Delete(&models.EmergencyToken{}).Error)
	require.NoError(t, svc.db.Model(&models.OrthrusAgent{}).Where("uuid = ?", "agent-scenario").Update("auth_key_hash", "rotated-key-hash").Error)
	return record.Filename
}

// assertCredentialsAfterRestore checks that the restored database holds the current token and agent key state.
func assertCredentialsAfterRestore(t *testing.T, db *gorm.DB) {
	t.Helper()
	var tokens int64
	require.NoError(t, db.Model(&models.EmergencyToken{}).Count(&tokens).Error)
	assert.Zero(t, tokens, "the table holds the current tokens, which are none")

	var agent models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", "agent-scenario").First(&agent).Error)
	assert.Equal(t, "rotated-key-hash", agent.AuthKeyHash, "a key rotated after the backup stays rotated")
	assert.Equal(t, models.OrthrusStatusOffline, agent.Status, "every agent comes back offline until it reconnects")
}

// TestRestoreBackupSafe_LiveRestore_KeepsCurrentCredentials proves a live restore keeps the current emergency token and
// agent key state.
func TestRestoreBackupSafe_LiveRestore_KeepsCurrentCredentials(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	filename := credentialRestoreScenario(t, svc, auth)

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	assertCredentialsAfterRestore(t, svc.db)
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsCurrentCredentials proves the boot-time path keeps the same credentials.
func TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsCurrentCredentials(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	filename := credentialRestoreScenario(t, svc, auth)

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	assertCredentialsAfterRestore(t, testutil.OpenFileDBAt(t, dbPath))
}

// TestRestoreBackupSafe_LiveRestore_KeepsCurrentTokenRow proves a live restore keeps an emergency token the live database
// holds when the restore runs, and does not fail on that row.
func TestRestoreBackupSafe_LiveRestore_KeepsCurrentTokenRow(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	auth := NewAuthService(svc.db, config.Config{JWTSecret: forwardAuthTestSecret})
	createAccountWithID(t, auth, 2, "operator@example.com")
	require.NoError(t, svc.db.AutoMigrate(&models.EmergencyToken{}))

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	creator := uint(2)
	require.NoError(t, svc.db.Where("1=1").Delete(&models.EmergencyToken{}).Error)
	require.NoError(t, svc.db.Create(&models.EmergencyToken{
		TokenHash: "current-token-hash", ExpirationPolicy: "never", CreatedByUserID: &creator,
	}).Error)

	result, err := svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	var tokens []models.EmergencyToken
	require.NoError(t, svc.db.Find(&tokens).Error)
	require.Len(t, tokens, 1)
	assert.Equal(t, "current-token-hash", tokens[0].TokenHash)
}

// agentAccessRestoreScenario builds a backup in which the agent has write access and an external proxy listener. After
// the backup, the live database turns both off. It returns the backup's filename.
func agentAccessRestoreScenario(t *testing.T, svc *BackupService) string {
	t.Helper()
	require.NoError(t, svc.db.AutoMigrate(&models.OrthrusAgent{}))
	require.NoError(t, svc.db.Create(&models.OrthrusAgent{
		UUID: "agent-access", Name: "agent-access", AuthKeyHash: "access-key-hash", Status: models.OrthrusStatusOnline,
		WriteEnabled: true, ExternalProxyPort: 2222, ExternalProxyBind: "127.0.0.1",
	}).Error)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	require.NoError(t, svc.db.Model(&models.OrthrusAgent{}).Where("uuid = ?", "agent-access").Updates(map[string]any{
		"write_enabled":       false,
		"external_proxy_port": 0,
	}).Error)
	return record.Filename
}

// assertAgentAccessAfterRestore checks that the agent keeps the access the live database holds, not the backup's.
func assertAgentAccessAfterRestore(t *testing.T, db *gorm.DB) {
	t.Helper()
	var agent models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", "agent-access").First(&agent).Error)
	assert.False(t, agent.WriteEnabled, "write access turned off since the backup stays off")
	assert.Zero(t, agent.ExternalProxyPort, "an external proxy turned off since the backup stays off")
	assert.Equal(t, models.OrthrusStatusOffline, agent.Status)
}

// TestRestoreBackupSafe_LiveRestore_KeepsAgentAccessOff proves a live restore keeps the current agent access settings.
func TestRestoreBackupSafe_LiveRestore_KeepsAgentAccessOff(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	filename := agentAccessRestoreScenario(t, svc)

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	assertAgentAccessAfterRestore(t, svc.db)
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsAgentAccessOff proves the boot-time path keeps the same agent access.
func TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsAgentAccessOff(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	filename := agentAccessRestoreScenario(t, svc)

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	assertAgentAccessAfterRestore(t, testutil.OpenFileDBAt(t, dbPath))
}

// writeRateRestoreScenario builds a backup in which the agent has a raised write request limit. After the backup, the
// live database lowers it. It returns the backup's filename.
func writeRateRestoreScenario(t *testing.T, svc *BackupService) string {
	t.Helper()
	require.NoError(t, svc.db.AutoMigrate(&models.OrthrusAgent{}))
	require.NoError(t, svc.db.Create(&models.OrthrusAgent{
		UUID: "agent-rate", Name: "agent-rate", AuthKeyHash: "rate-key-hash", Status: models.OrthrusStatusOnline,
		WriteEnabled: true, WriteRateBurst: 90, WriteRatePerMinute: 110,
	}).Error)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	require.NoError(t, svc.db.Model(&models.OrthrusAgent{}).Where("uuid = ?", "agent-rate").Updates(map[string]any{
		"write_rate_burst":      40,
		"write_rate_per_minute": 70,
	}).Error)
	return record.Filename
}

// assertWriteRateAfterRestore checks that the agent keeps the write request limit the live database holds, not the backup's.
func assertWriteRateAfterRestore(t *testing.T, db *gorm.DB) {
	t.Helper()
	var agent models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", "agent-rate").First(&agent).Error)
	assert.Equal(t, 40, agent.WriteRateBurst, "a limit lowered since the backup stays lowered")
	assert.Equal(t, 70, agent.WriteRatePerMinute, "a limit lowered since the backup stays lowered")
	assert.True(t, agent.WriteEnabled, "write access is carried as it is today")
}

// TestRestoreBackupSafe_LiveRestore_KeepsWriteRate proves a live restore keeps the current write request limit.
func TestRestoreBackupSafe_LiveRestore_KeepsWriteRate(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	filename := writeRateRestoreScenario(t, svc)

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "precondition: the live database was rehydrated in-process")

	assertWriteRateAfterRestore(t, svc.db)
}

// TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsWriteRate proves the boot-time path keeps the same write request limit.
func TestRestoreBackupSafe_PendingRestoreAtBoot_KeepsWriteRate(t *testing.T) {
	svc := newLiveDBHardeningTestService(t)
	filename := writeRateRestoreScenario(t, svc)

	sqlDB, err := svc.db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	result, err := svc.RestoreBackupSafe(filename, "")
	require.NoError(t, err)
	require.True(t, result.DatabaseSwapPending, "precondition: the restore was staged for the next boot")

	dbPath := filepath.Join(svc.DataDir, svc.DatabaseName)
	require.NoError(t, database.ApplyPendingRestore(dbPath))

	assertWriteRateAfterRestore(t, testutil.OpenFileDBAt(t, dbPath))
}
