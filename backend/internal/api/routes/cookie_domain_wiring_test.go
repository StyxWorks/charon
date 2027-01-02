package routes

import (
	"context"
	"errors"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/cerberus"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/dbmaint"
	"github.com/styxworks/charon/backend/internal/server"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// loadOnlyCaddyClient accepts every configuration but never answers a ping, so the start-up apply keeps waiting and
// only the test applies.
type loadOnlyCaddyClient struct {
	loads int
}

func (c *loadOnlyCaddyClient) Load(context.Context, *caddy.Config) error {
	c.loads++
	return nil
}

func (c *loadOnlyCaddyClient) Ping(context.Context) error { return errors.New("not ready") }

// TestRegisterWithDeps_UnreadableCookieDomainStopsApply: the sign-in cookie domain source reports a failed read to the
// proxy manager, which then loads nothing.
func TestRegisterWithDeps_UnreadableCookieDomainStopsApply(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.OpenMemoryDB(t)
	gormfault.Inject(t, db, gormfault.Query, "settings", gormfault.VarIs(services.ForwardAuthCookieDomainKey))

	frontend := t.TempDir()
	cfg := testConfig(t, config.Config{JWTSecret: "test-secret", FrontendDir: frontend})
	client := &loadOnlyCaddyClient{}
	caddyManager := caddy.NewManager(client, db, t.TempDir(), cfg.FrontendDir, cfg.ACMEStaging, cfg.Security)
	RegisterWithDepsForTest(t, server.NewRouter(frontend, "", nil), db, cfg, caddyManager, cerberus.New(cfg.Security, db),
		dbmaint.NewGate(), nil)

	err := caddyManager.ApplyConfig(context.Background())

	require.ErrorContains(t, err, "read sign-in cookie domain")
	assert.True(t, gormfault.IsInjected(err), "the read error is kept: %v", err)
	assert.Zero(t, client.loads, "nothing is sent to the proxy")
}
