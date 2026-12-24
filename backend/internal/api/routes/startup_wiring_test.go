package routes

import (
	"context"
	"io"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestRegisterWithDeps_AssignsUUIDToAccountsWithoutOne proves startup gives an account stored without a UUID one,
// before any session token is checked.
func TestRegisterWithDeps_AssignsUUIDToAccountsWithoutOne(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}))
	require.NoError(t, db.Create(&models.User{Email: "legacy@example.com", Role: models.RoleAdmin, Enabled: true}).Error)
	require.NoError(t, db.Model(&models.User{}).Where("email = ?", "legacy@example.com").Update("uuid", nil).Error)

	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), db, config.Config{JWTSecret: "test-secret"})
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)

	var row models.User
	require.NoError(t, db.Where("email = ?", "legacy@example.com").First(&row).Error)
	assert.NotEmpty(t, row.UUID)
}

// TestRegisterWithDeps_RegistersForwardAuthDecisionReset proves the gateway decision cache is dropped as a restore
// fix-up, since a live restore writes its tables without the hooks that drop cached decisions.
func TestRegisterWithDeps_RegistersForwardAuthDecisionReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}))

	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), db, config.Config{JWTSecret: "test-secret"})
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)

	require.NotNil(t, reg.BackupService)
	assert.Contains(t, reg.BackupService.RestoreFixupNames(), "forward_auth_decisions")
}

// TestRegisterWithDeps_UUIDBackfillFailureDoesNotStopStartup proves a failed UUID assignment is logged and startup
// continues, so the account is retried on the next start instead of blocking the server.
func TestRegisterWithDeps_UUIDBackfillFailureDoesNotStopStartup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}))
	require.NoError(t, db.Create(&models.User{Email: "stuck@example.com", Role: models.RoleAdmin, Enabled: true}).Error)
	require.NoError(t, db.Model(&models.User{}).Where("email = ?", "stuck@example.com").Update("uuid", nil).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER refuse_uuid_writes BEFORE UPDATE OF uuid ON users
		BEGIN SELECT RAISE(ABORT, 'uuid writes refused'); END`).Error)

	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), db, config.Config{JWTSecret: "test-secret"})
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)

	var row models.User
	require.NoError(t, db.Where("email = ?", "stuck@example.com").First(&row).Error)
	assert.Empty(t, row.UUID)
}

// TestRegisterWithDeps_RegistersAgentSessionReset proves a live restore closes the agent sessions connected before it. The
// fix-up is registered whenever the encryption key is configured, which is when the agent server is built.
func TestRegisterWithDeps_RegistersAgentSessionReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}))

	cfg := testConfig(t, config.Config{JWTSecret: "test-secret", EncryptionKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="})
	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), db, cfg)
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)

	require.NotNil(t, reg.BackupService)
	assert.Contains(t, reg.BackupService.RestoreFixupNames(), "orthrus_agent_sessions")
}
