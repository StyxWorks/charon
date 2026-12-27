package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

const providersPath = "/api/v1/notifications/providers"

// setupProviderSettingsRouter serves every provider endpoint as an admin, and returns the database behind it.
func setupProviderSettingsRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	db := handlers.OpenTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}, &models.Notification{}, &models.NotificationTemplate{}, &models.Setting{}))
	for _, providerType := range []string{"matrix", "notifiarr"} { // switched off until an admin switches them on
		require.NoError(t, db.Create(&models.Setting{Key: "feature.notifications.provider_type." + providerType + ".enabled", Value: "true"}).Error)
	}
	handler := handlers.NewNotificationProviderHandler(services.NewNotificationService(db, nil))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("userID", uint(1))
		c.Next()
	})
	r.GET("/api/v1/notifications/provider-types", handler.ListTypes)
	providers := r.Group(providersPath)
	providers.GET("", handler.List)
	providers.POST("", handler.Create)
	providers.PUT("/:id", handler.Update)
	providers.POST("/preview", handler.Preview)
	providers.POST("/test", handler.Test)
	return r, db
}

// providerSettingsCases are settings for every generated type of this build, with "fake" in each secret value.
// #nosec G101 -- test fixtures, not credentials
var providerSettingsCases = map[string]map[string]any{
	"discord":   {"webhook_url": "https://discord.com/api/webhooks/123456/fake-discord"},
	"slack":     {"webhook_url": "https://hooks.slack.com/services/T00000000/B00000000/FAKESLACK"},
	"gotify":    {"base_url": "https://93.184.216.34", "token": "fake-gotify"},
	"webhook":   {"url": "https://93.184.216.34/fake-webhook"},
	"telegram":  {"bot_token": "123456:fake-telegram", "chat_id": "987654321"},
	"pushover":  {"user_key": "fake-user", "api_token": "fake-pushover"},
	"ntfy":      {"url": "https://93.184.216.34/fake-topic", "token": "fake-ntfy"},
	"matrix":    {"base_url": "https://93.184.216.34", "room_id": "!room:example.test", "access_token": "fake-matrix"},
	"notifiarr": {"api_key": "00000000-fake-0000-fake-000000000000", "channel_id": "123456789012345678"},
}

func settingsBody(providerType string, settings map[string]any) map[string]any {
	return map[string]any{"name": providerType, "type": providerType, "template": "minimal", "enabled": true, "settings": settings}
}

// assertNoProviderSecret checks a response of a generated type: no secret value and no filled raw column.
func assertNoProviderSecret(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	assert.NotContains(t, strings.ToLower(w.Body.String()), "fake")
	assert.NotContains(t, w.Body.String(), "service_config")
	assert.NotContains(t, w.Body.String(), "legacy_url")
	assert.Contains(t, w.Body.String(), `"url":""`)
	assert.Contains(t, w.Body.String(), `"has_token":true`)
	assert.Contains(t, w.Body.String(), `"stored_secrets":[`)
}

func TestNotificationProviderHandler_SettingsResponsesHoldNoSecret(t *testing.T) {
	for providerType, settings := range providerSettingsCases {
		t.Run(providerType, func(t *testing.T) {
			r, _ := setupProviderSettingsRouter(t)
			created := performProviderRequest(t, r, http.MethodPost, providersPath, settingsBody(providerType, settings))
			require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
			assertNoProviderSecret(t, created)
			answer := decodeBody(t, created)

			updated := performProviderRequest(t, r, http.MethodPut, providersPath+"/"+answer["id"].(string), settingsBody(providerType, settings))
			require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
			assertNoProviderSecret(t, updated)
			assert.Equal(t, answer["settings"], decodeBody(t, updated)["settings"])
			assert.Equal(t, answer["stored_secrets"], decodeBody(t, updated)["stored_secrets"])

			assertNoProviderSecret(t, performProviderRequest(t, r, http.MethodGet, providersPath, nil))
		})
	}
}

func TestNotificationProviderHandler_UnmigratedRowsHoldNoSecretInTheList(t *testing.T) {
	columns := map[string][2]string{ // url and token of each type that had rows before settings were sealed
		"discord":  {"https://discord.com/api/webhooks/123456/fake-discord", ""},
		"slack":    {"#fake-channel", "https://hooks.slack.com/services/T00000000/B00000000/FAKESLACK"},
		"gotify":   {"https://93.184.216.34", "fake-gotify"},
		"webhook":  {"https://93.184.216.34/fake-webhook", ""},
		"telegram": {"987654321", "123456:fake-telegram"},
		"pushover": {"fake-user", "fake-pushover"},
		"ntfy":     {"https://93.184.216.34/fake-topic", "fake-ntfy"},
	}
	for providerType, column := range columns {
		t.Run(providerType, func(t *testing.T) {
			r, db := setupProviderSettingsRouter(t)
			require.NoError(t, db.Create(&models.NotificationProvider{Name: "old", Type: providerType, URL: column[0], LegacyURL: column[0], LegacyToken: column[1]}).Error)
			assertNoProviderSecret(t, performProviderRequest(t, r, http.MethodGet, providersPath, nil))
		})
	}
}

func TestNotificationProviderHandler_SettingsErrorsNameTheirField(t *testing.T) {
	r, _ := setupProviderSettingsRouter(t)
	for name, tt := range map[string]struct {
		body  map[string]any
		field string
	}{
		"unknown key":      {settingsBody("gotify", map[string]any{"nope": "x"}), "settings.nope"},
		"address refused":  {settingsBody("gotify", map[string]any{"base_url": "https://127.0.0.1"}), "settings.base_url"},
		"required missing": {settingsBody("telegram", map[string]any{"chat_id": "1"}), "settings.bot_token"},
	} {
		t.Run(name, func(t *testing.T) {
			w := performProviderRequest(t, r, http.MethodPost, providersPath, tt.body)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "PROVIDER_VALIDATION_FAILED", decodeBody(t, w)["code"])
			assert.Equal(t, tt.field, decodeBody(t, w)["field"])
		})
	}
	both := settingsBody("gotify", providerSettingsCases["gotify"])
	both["url"] = "https://93.184.216.34"
	w := performProviderRequest(t, r, http.MethodPost, providersPath, both)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "settings", decodeBody(t, w)["field"])
}

func TestNotificationProviderHandler_ClearSettings(t *testing.T) {
	r, _ := setupProviderSettingsRouter(t)
	created := performProviderRequest(t, r, http.MethodPost, providersPath, settingsBody("gotify", providerSettingsCases["gotify"]))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	body := settingsBody("gotify", map[string]any{"base_url": "https://93.184.216.34"})
	body["clear_settings"] = []string{"token"}
	w := performProviderRequest(t, r, http.MethodPut, providersPath+"/"+decodeBody(t, created)["id"].(string), body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, false, decodeBody(t, w)["has_token"])
	assert.NotContains(t, decodeBody(t, w), "stored_secrets")
	assert.Equal(t, map[string]any{"base_url": "https://93.184.216.34"}, decodeBody(t, w)["settings"])
}

func TestNotificationProviderHandler_CreateOfASwitchedOffTypeIsRefused(t *testing.T) {
	r, db := setupProviderSettingsRouter(t)
	require.NoError(t, db.Create(&models.Setting{Key: services.FlagGotifyServiceEnabled, Value: "false"}).Error)
	w := performProviderRequest(t, r, http.MethodPost, providersPath, settingsBody("gotify", providerSettingsCases["gotify"]))
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "PROVIDER_TYPE_DISABLED", decodeBody(t, w)["code"])
	assert.Contains(t, decodeBody(t, w)["error"], "Settings > Notifications > Provider types")
}

func TestWebPushHandler_Provision_SwitchedOffIsRefused(t *testing.T) {
	r, db := setupWebPushHandlerTest(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	require.NoError(t, db.Create(&models.Setting{Key: services.FlagWebPushServiceEnabled, Value: "false"}).Error)
	w := doJSONRequest(t, r, http.MethodPost, providersPath+"/webpush/provision", map[string]any{"name": "Browser Push", "vapid_subject": "mailto:ops@example.com"}, nil)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "PROVIDER_TYPE_DISABLED", decodeBody(t, w)["code"])
	var count int64
	require.NoError(t, db.Model(&models.NotificationProvider{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestNotificationProviderHandler_ListTypes(t *testing.T) {
	r, db := setupProviderSettingsRouter(t)
	created := performProviderRequest(t, r, http.MethodPost, providersPath, settingsBody("gotify", providerSettingsCases["gotify"]))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())

	w := performProviderRequest(t, r, http.MethodGet, "/api/v1/notifications/provider-types", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "fake-gotify")
	types := decodeBody(t, w)["types"].([]any)
	assert.Len(t, types, len(services.SupportedNotificationProviderTypes()))
	for _, item := range types {
		info := item.(map[string]any)
		for _, key := range []string{"type", "display_name", "categories", "form", "enabled", "saved_count", "self_hosted", "supports_templates", "legacy_detailed", "settings", "exactly_one"} {
			assert.Contains(t, info, key, info["type"])
		}
		assert.NotNil(t, info["settings"], "an empty list, never null")
		assert.NotNil(t, info["exactly_one"], "an empty list, never null")
		if info["type"] != "gotify" {
			continue
		}
		assert.EqualValues(t, 1, info["saved_count"])
		assert.Equal(t, true, info["enabled"])
		first := info["settings"].([]any)[0].(map[string]any)
		for _, key := range []string{"key", "label", "type", "required", "secret", "destination", "advanced", "help", "example", "default", "choices"} {
			assert.Contains(t, first, key)
		}
	}

	require.NoError(t, db.Migrator().DropTable(&models.NotificationProvider{}))
	assert.Equal(t, http.StatusInternalServerError, performProviderRequest(t, r, http.MethodGet, "/api/v1/notifications/provider-types", nil).Code)
}

func TestNotificationProviderHandler_PreviewAndTestSettings(t *testing.T) {
	r, db := setupProviderSettingsRouter(t)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "saved", Name: "saved", Type: "gotify", URL: "https://93.184.216.34"}).Error)
	preview, test := providersPath+"/preview", providersPath+"/test"
	for name, tt := range map[string]struct {
		path, code, field string
		body              map[string]any
	}{
		"preview secret":                     {preview, "TOKEN_WRITE_ONLY", "", map[string]any{"type": "gotify", "settings": map[string]any{"token": "fake"}}},
		"test secret":                        {test, "TOKEN_WRITE_ONLY", "", map[string]any{"id": "saved", "type": "gotify", "settings": map[string]any{"token": "fake"}}},
		"preview settings of unknown type":   {preview, "TOKEN_WRITE_ONLY", "", map[string]any{"type": "nope", "settings": map[string]any{"a": "fake"}}},
		"preview settings of another shape":  {preview, "INVALID_REQUEST", "", map[string]any{"type": "gotify", "settings": "fake"}},
		"preview of another type than saved": {preview, "TEMPLATE_PREVIEW_FAILED", "type", map[string]any{"id": "saved", "type": "ntfy", "template": "minimal"}},
		"preview of an unknown setting":      {preview, "TEMPLATE_PREVIEW_FAILED", "settings.nope", map[string]any{"type": "gotify", "template": "minimal", "settings": map[string]any{"nope": "fake"}}},
	} {
		t.Run(name, func(t *testing.T) {
			w := performProviderRequest(t, r, http.MethodPost, tt.path, tt.body)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			body := decodeBody(t, w)
			assert.Equal(t, tt.code, body["code"])
			if tt.field != "" {
				assert.Equal(t, tt.field, body["field"])
			}
			assert.NotContains(t, w.Body.String(), "fake")
		})
	}

	// The address of ntfy is a secret but never dialled here, and its topic is part of the body.
	w := performProviderRequest(t, r, http.MethodPost, preview, map[string]any{"type": "ntfy", "template": "minimal", "settings": map[string]any{"url": "https://ntfy.example.test/typed-topic"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "typed-topic", decodeBody(t, w)["parsed"].(map[string]any)["topic"])
}

func TestNotificationProviderHandler_TestNeedsEveryRequiredSetting(t *testing.T) {
	r, db := setupProviderSettingsRouter(t)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "half", Name: "half", Type: "telegram", LegacyToken: "123456:fake", Enabled: true}).Error)
	w := performProviderRequest(t, r, http.MethodPost, providersPath+"/test", map[string]any{"id": "half", "type": "telegram"})
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "PROVIDER_CONFIG_MISSING", decodeBody(t, w)["code"])
}
