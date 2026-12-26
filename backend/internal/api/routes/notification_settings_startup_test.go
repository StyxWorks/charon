package routes

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
)

// TestRegister_MovesNotificationSettingsAtStartUp starts on a database of an earlier release, which has no
// settings_version column, and expects its provider in the sealed form afterwards.
func TestRegister_MovesNotificationSettingsAtStartUp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newMigratedDB(t)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "upgraded", Name: "Hook", Type: "webhook", URL: "https://hook.example.test/a", Enabled: true}).Error)
	require.NoError(t, db.Exec("ALTER TABLE notification_providers DROP COLUMN settings_version").Error)

	RegisterForTest(t, gin.New(), db, testConfig(t, config.Config{JWTSecret: "test-secret"}))

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "id = ?", "upgraded").Error)
	assert.Equal(t, 1, stored.SettingsVersion)
	assert.Empty(t, stored.URL)
	assert.Empty(t, stored.LegacyURL)
	assert.True(t, stored.Enabled)
	assert.JSONEq(t, `{"v":1,"settings":{"url":"https://hook.example.test/a"}}`, stored.LegacyToken)
}
