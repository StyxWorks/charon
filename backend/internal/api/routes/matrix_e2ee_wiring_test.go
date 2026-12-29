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

// A live restore replaces the encryption data, so the cached encryptors are dropped as a restore fix-up.
func TestRegisterWithDeps_RegistersMatrixEncryptionReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}))

	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), db, config.Config{JWTSecret: "test-secret"})
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)

	require.NotNil(t, reg.BackupService)
	assert.Contains(t, reg.BackupService.RestoreFixupNames(), "matrix_e2ee_cache")
}
