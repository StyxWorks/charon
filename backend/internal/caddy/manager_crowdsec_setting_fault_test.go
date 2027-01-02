package caddy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// TestManager_ApplyConfig_UnreadableCrowdSecSettingStopsApply: when the enabled setting cannot be read, the apply stops
// with an error that names it. The default row, here local mode, does not decide in its place.
func TestManager_ApplyConfig_UnreadableCrowdSecSettingStopsApply(t *testing.T) {
	withTestBouncerKey(t)
	db := newCrowdSecLookupDB(t)
	require.NoError(t, db.Create(&models.SecurityConfig{UUID: "sc-default", Name: models.DefaultSecurityConfigName, Enabled: true, CrowdSecMode: "local"}).Error)
	require.NoError(t, db.Create(&models.Setting{Key: "security.crowdsec.enabled", Value: "false", Category: "security", Type: "bool"}).Error)
	gormfault.Inject(t, db, gormfault.Query, "settings", gormfault.VarIs("security.crowdsec.enabled"))

	client := &switchableCaddyClient{}
	manager := NewManager(client, db, t.TempDir(), "", false, config.SecurityConfig{CerberusEnabled: true, CrowdSecMode: "disabled"})
	err := manager.ApplyConfig(context.Background())

	require.ErrorContains(t, err, "security.crowdsec.enabled")
	assert.True(t, gormfault.IsInjected(err))
	assert.Zero(t, client.loads, "no configuration is built from the row")
}
