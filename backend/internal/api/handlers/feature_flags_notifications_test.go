package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

const (
	discordSwitchKey  = "feature.notifications.service.discord.enabled"
	notifyV1SwitchKey = "feature.notifications.engine.notify_v1.enabled"
)

// ProviderSwitchKey finds the flag key of a provider type among the keys the catalogue publishes.
func ProviderSwitchKey(t *testing.T, providerType string) string {
	t.Helper()
	for key := range services.NotificationFeatureFlagDefaults() {
		if strings.HasSuffix(key, "."+providerType+".enabled") {
			return key
		}
	}
	require.Failf(t, "no switch", "provider type %q", providerType)
	return ""
}

// switchEnvNames returns the two environment variables the old fallback read for a flag key.
func switchEnvNames(key string) []string {
	short := strings.TrimPrefix(key, "feature.")
	return []string{
		strings.ToUpper(strings.ReplaceAll(key, ".", "_")),
		strings.ToUpper(strings.ReplaceAll(short, ".", "_")),
	}
}

func newFlagsRouter(db *gorm.DB) *gin.Engine {
	h := NewFeatureFlagsHandler(db, nil, nil)
	r := gin.New()
	r.GET("/api/v1/feature-flags", h.GetFlags)
	r.PUT("/api/v1/feature-flags", h.UpdateFlags)
	return r
}

func getFlagsForTest(t *testing.T, r *gin.Engine) map[string]bool {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/feature-flags", http.NoBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var flags map[string]bool
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &flags))
	return flags
}

func putFlagsForTest(t *testing.T, r *gin.Engine, payload map[string]bool) {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/feature-flags", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

// sendingSwitchedOn reports whether the switch that sending reads lets providerType send.
func sendingSwitchedOn(svc *services.NotificationService, providerType string) bool {
	return svc.CheckProviderTypeSwitch(providerType) == nil
}

func TestFeatureFlags_ProviderSwitchesListedWithSendingDefaults(t *testing.T) {
	db := setupFlagsDB(t)
	flags := getFlagsForTest(t, newFlagsRouter(db))

	for key, want := range services.NotificationFeatureFlagDefaults() {
		got, ok := flags[key]
		require.True(t, ok, "expected provider switch %s to be listed", key)
		assert.Equal(t, want, got, key)
	}
	assert.NotContains(t, flags, discordSwitchKey)
	assert.NotContains(t, flags, notifyV1SwitchKey)
}

func TestFeatureFlags_EndpointAgreesWithDispatchWhenEnvFalseAndNoRow(t *testing.T) {
	for key := range services.NotificationFeatureFlagDefaults() {
		for _, name := range switchEnvNames(key) {
			t.Setenv(name, "false")
		}
	}
	db := setupFlagsDB(t)
	flags := getFlagsForTest(t, newFlagsRouter(db))
	svc := services.NewNotificationService(db, nil)

	defaults := services.NotificationFeatureFlagDefaults()
	for _, providerType := range services.SupportedNotificationProviderTypes() {
		key := ProviderSwitchKey(t, providerType)
		require.Contains(t, flags, key)
		dispatch := sendingSwitchedOn(svc, providerType)
		assert.Equal(t, defaults[key], dispatch, "%s: environment variables must not change sending", providerType)
		assert.Equal(t, dispatch, flags[key], "%s: endpoint and sending disagree", providerType)
	}
}

func TestFeatureFlags_PutStoresListedProviderSwitch(t *testing.T) {
	db := setupFlagsDB(t)
	r := newFlagsRouter(db)

	putFlagsForTest(t, r, map[string]bool{ProviderSwitchKey(t, "slack"): false})

	assert.False(t, getFlagsForTest(t, r)[ProviderSwitchKey(t, "slack")])
	assert.False(t, sendingSwitchedOn(services.NewNotificationService(db, nil), "slack"))
}

func TestFeatureFlags_RemovedSwitchesAreNotStoredOrListed(t *testing.T) {
	db := setupFlagsDB(t)
	r := newFlagsRouter(db)
	// A row left behind by an older release must not change the endpoint or sending.
	require.NoError(t, db.Create(&models.Setting{Key: discordSwitchKey, Value: "false", Type: "bool", Category: "feature"}).Error)

	putFlagsForTest(t, r, map[string]bool{notifyV1SwitchKey: true, discordSwitchKey: true})

	var count int64
	require.NoError(t, db.Model(&models.Setting{}).Where("key = ?", notifyV1SwitchKey).Count(&count).Error)
	assert.Zero(t, count, "removed key must not be stored")

	flags := getFlagsForTest(t, r)
	assert.NotContains(t, flags, discordSwitchKey)
	assert.NotContains(t, flags, notifyV1SwitchKey)
	assert.True(t, sendingSwitchedOn(services.NewNotificationService(db, nil), "discord"))
}
