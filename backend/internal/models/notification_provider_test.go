package models_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

func TestNotificationProvider_BeforeCreate(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))

	provider := models.NotificationProvider{
		Name: "Test",
	}
	err := db.Create(&provider).Error
	require.NoError(t, err)

	assert.NotEmpty(t, provider.ID)
	// Check default template is minimal if Config is empty
	assert.Equal(t, "minimal", provider.Template)

	// If Config is present, Template default should be 'custom'
	provider2 := models.NotificationProvider{
		Name:   "Test2",
		Config: `{"custom":"ok"}`,
	}
	err = db.Create(&provider2).Error
	require.NoError(t, err)
	assert.Equal(t, "custom", provider2.Template)
}

func TestNotificationProvider_PingletIsComputedAndNotPersisted(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))

	assert.False(t, db.Migrator().HasColumn(&models.NotificationProvider{}, "Pinglet"),
		"pinglet is a computed view of service_config and must not be a column")
}

func TestNotificationProvider_PingletJSONUsesSnakeCaseTags(t *testing.T) {
	provider := models.NotificationProvider{
		Type:    "pinglet",
		Pinglet: &models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: "https://p.example", Priority: "urgent", Level: "info"},
	}

	body, err := json.Marshal(provider)
	require.NoError(t, err)

	var decoded struct {
		Pinglet map[string]any `json:"pinglet"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	assert.Equal(t, map[string]any{
		"namespace": "acme",
		"topic":     "alerts",
		"base_url":  "https://p.example",
		"priority":  "urgent",
		"level":     "info",
	}, decoded.Pinglet)
}

func TestNotificationProvider_PingletOmittedWhenAbsent(t *testing.T) {
	body, err := json.Marshal(models.NotificationProvider{Type: "discord"})
	require.NoError(t, err)
	assert.NotContains(t, string(body), `"pinglet"`)
}

func TestNotificationProvider_AppriseIsComputedAndNotPersisted(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))

	assert.False(t, db.Migrator().HasColumn(&models.NotificationProvider{}, "Apprise"),
		"apprise is a computed view of service_config and must not be a column")
}

func TestNotificationProvider_AppriseJSONUsesSnakeCaseTags(t *testing.T) {
	provider := models.NotificationProvider{
		Type:    "apprise",
		Apprise: &models.AppriseSettings{BaseURL: "http://apprise:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "markdown"},
	}

	body, err := json.Marshal(provider)
	require.NoError(t, err)

	var decoded struct {
		Apprise map[string]any `json:"apprise"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	assert.Equal(t, map[string]any{
		"base_url":    "http://apprise:8000",
		"config_key":  "charon",
		"tag":         "ops",
		"notify_type": "warning",
		"format":      "markdown",
	}, decoded.Apprise, "clear_basic_auth is omitted when false")
}

func TestAppriseSettings_ClearBasicAuthWireFormat(t *testing.T) {
	var settings models.AppriseSettings
	require.NoError(t, json.Unmarshal([]byte(`{"base_url":"http://apprise:8000","config_key":"charon","clear_basic_auth":true}`), &settings))
	assert.True(t, settings.ClearBasicAuth)

	body, err := json.Marshal(models.AppriseSettings{BaseURL: "http://apprise:8000", ConfigKey: "charon", ClearBasicAuth: true})
	require.NoError(t, err)
	assert.Contains(t, string(body), `"clear_basic_auth":true`)
}
