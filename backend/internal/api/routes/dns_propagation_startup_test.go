package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/cerberus"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/dbmaint"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/server"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/builtin" // Auto-register DNS providers
)

// startupTimeout registers the routes on a database whose Route 53 provider holds the old 120 s default, and returns the
// timeout stored afterwards.
func startupTimeout(t *testing.T, prepare func(db *gorm.DB)) int {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.DNSProvider{}, &models.DNSProviderCredential{}, &models.Setting{}))
	provider := models.DNSProvider{UUID: "p", Name: "p", ProviderType: "route53", PropagationTimeout: 120}
	require.NoError(t, db.Create(&provider).Error)
	prepare(db)

	frontend := t.TempDir()
	cfg := testConfig(t, config.Config{JWTSecret: "test-secret", FrontendDir: frontend})
	caddyManager := caddy.NewManager(caddy.NewClient(cfg.CaddyAdminAPI), db, cfg.CaddyConfigDir, cfg.FrontendDir, cfg.ACMEStaging, cfg.Security)
	RegisterWithDepsForTest(t, server.NewRouter(frontend, "", nil), db, cfg, caddyManager, cerberus.New(cfg.Security, db), dbmaint.NewGate(), nil)

	require.NoError(t, db.First(&provider, provider.ID).Error)
	return provider.PropagationTimeout
}

// TestRegisterWithDeps_RaisesStoredPropagationTimeouts covers the start-up run of the one-time migration (GitHub #2490).
func TestRegisterWithDeps_RaisesStoredPropagationTimeouts(t *testing.T) {
	assert.Equal(t, 180, startupTimeout(t, func(*gorm.DB) {}))
}

// A failed migration does not stop the start, and the next start tries again.
func TestRegisterWithDeps_StartsWhenPropagationTimeoutsCannotBeRaised(t *testing.T) {
	assert.Equal(t, 120, startupTimeout(t, func(db *gorm.DB) {
		gormfault.Inject(t, db, gormfault.Update, "dns_provider_credentials", nil)
	}))
}
