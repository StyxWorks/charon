package routes

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// TestSeedManagementLists_UnreadableSwitchWaitsForNextStart: when the access control switch cannot be read, the
// one-time choice is not made and not marked as done. The next start makes it with the stored switch.
func TestSeedManagementLists_UnreadableSwitchWaitsForNextStart(t *testing.T) {
	db := testutil.OpenMemoryDB(t, testutil.WithModels(&models.Setting{}, &models.AccessList{}))
	require.NoError(t, db.Create(&models.AccessList{UUID: "office", Name: "Office", Type: "whitelist", Enabled: true}).Error)
	require.NoError(t, db.Create(&models.Setting{Key: models.SecurityACLEnabledSettingKey, Value: "true"}).Error)

	var unreadable atomic.Bool
	unreadable.Store(true)
	switchRead := gormfault.VarIs(models.SecurityACLEnabledSettingKey)
	gormfault.Inject(t, db, gormfault.Query, "settings", func(tx *gorm.DB) bool { return unreadable.Load() && switchRead(tx) })

	require.Error(t, seedManagementLists(db, config.SecurityConfig{}))
	var stored int64
	require.NoError(t, db.Model(&models.Setting{}).Where("key = ?", security.ManagementListsSettingKey).Count(&stored).Error)
	assert.Zero(t, stored, "nothing is stored, so the next start chooses")

	unreadable.Store(false)
	require.NoError(t, seedManagementLists(db, config.SecurityConfig{}))
	chosen, err := services.ManagementListUUIDs(db)
	require.NoError(t, err)
	assert.Equal(t, []string{"office"}, chosen)
}
