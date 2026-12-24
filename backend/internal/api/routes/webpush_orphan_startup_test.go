package routes

import (
	"bytes"
	"io"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/cerberus"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/dbmaint"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/server"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestRegisterWithDeps_RemovesWebPushSubscriptionsOfMissingUsers seeds one subscription owned by an existing user and
// one whose owner does not exist. Start-up registration must leave only the owned row and log the count.
func TestRegisterWithDeps_RemovesWebPushSubscriptionsOfMissingUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logs := &bytes.Buffer{}
	logger.Init(false, logs)
	t.Cleanup(func() { logger.Init(false, io.Discard) })

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.User{}, &models.WebPushSubscription{}))
	owner := models.User{ID: 1, UUID: "webpush-owner", Email: "webpush-owner@example.com", Role: models.RoleUser}
	require.NoError(t, db.Create(&owner).Error)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", owner.ID).Update("enabled", true).Error)

	owned := models.WebPushSubscription{ProviderID: "webpush-provider", UserID: "1", Endpoint: "https://push.example.net/owned", P256dh: "p", LegacyAuth: "a"}
	orphaned := models.WebPushSubscription{ProviderID: "webpush-provider", UserID: "42", Endpoint: "https://push.example.net/orphaned", P256dh: "p", LegacyAuth: "a"}
	require.NoError(t, db.Create(&owned).Error)
	require.NoError(t, db.Create(&orphaned).Error)

	frontend := t.TempDir()
	cfg := testConfig(t, config.Config{JWTSecret: "test-secret", FrontendDir: frontend})
	router := server.NewRouter(frontend, "", nil)
	caddyManager := caddy.NewManager(caddy.NewClient(cfg.CaddyAdminAPI), db, cfg.CaddyConfigDir, cfg.FrontendDir, cfg.ACMEStaging, cfg.Security)
	cerb := cerberus.New(cfg.Security, db)
	RegisterWithDepsForTest(t, router, db, cfg, caddyManager, cerb, dbmaint.NewGate(), nil)

	var remaining []models.WebPushSubscription
	require.NoError(t, db.Find(&remaining).Error)
	require.Len(t, remaining, 1)
	assert.Equal(t, owned.ID, remaining[0].ID)
	assert.Contains(t, logs.String(), `"count":1`)
	assert.Contains(t, logs.String(), "Removed Web Push subscriptions whose user no longer exists")
}
