package routes

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/cerberus"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/dbmaint"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/server"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestRegisterWithDeps_WebPushPruneFailureIsLoggedAndStartupContinues makes the start-up prune's delete fail. Start-up
// must still complete, the failure must be logged, and the orphaned row must remain for the next boot.
func TestRegisterWithDeps_WebPushPruneFailureIsLoggedAndStartupContinues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logs := &bytes.Buffer{}
	logger.Init(false, logs)
	t.Cleanup(func() { logger.Init(false, io.Discard) })

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.WebPushSubscription{}))
	require.NoError(t, db.Create(&models.User{ID: 1, UUID: "prune-failure-owner", Email: "prune-failure-owner@example.com", Role: models.RoleUser}).Error)
	orphaned := models.WebPushSubscription{ProviderID: "webpush-provider", UserID: "42", Endpoint: "https://push.example.net/prune-failure", P256dh: "p", LegacyAuth: "a"}
	require.NoError(t, db.Create(&orphaned).Error)

	failure := errors.New("forced prune delete failure")
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:fail_prune_delete", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "WebPushSubscription" {
			_ = tx.AddError(failure)
		}
	}))

	frontend := t.TempDir()
	cfg := testConfig(t, config.Config{JWTSecret: "test-secret", FrontendDir: frontend})
	router := server.NewRouter(frontend, "", nil)
	caddyManager := caddy.NewManager(caddy.NewClient(cfg.CaddyAdminAPI), db, cfg.CaddyConfigDir, cfg.FrontendDir, cfg.ACMEStaging, cfg.Security)
	cerb := cerberus.New(cfg.Security, db)
	RegisterWithDepsForTest(t, router, db, cfg, caddyManager, cerb, dbmaint.NewGate(), nil)

	assert.Contains(t, logs.String(), "Failed to remove Web Push subscriptions of missing users")
	var remaining int64
	require.NoError(t, db.Model(&models.WebPushSubscription{}).Count(&remaining).Error)
	assert.Equal(t, int64(1), remaining, "a failed prune must not remove the orphaned row")
}
