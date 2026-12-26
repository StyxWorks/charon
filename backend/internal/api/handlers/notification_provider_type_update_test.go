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
	"github.com/styxworks/charon/backend/internal/testutil"
)

const (
	providerTypesPath = "/api/v1/notifications/provider-types"
	featureFlagsPath  = "/api/v1/feature-flags"
)

type providerTypeSwitchFixture struct {
	router   *gin.Engine
	db       *gorm.DB
	security *services.SecurityService
}

// setupProviderTypeSwitchRouter serves the provider types, provider creation and the feature flags from one
// database. The caller role comes from the X-Test-Role header (default admin).
func setupProviderTypeSwitchRouter(t *testing.T) providerTypeSwitchFixture {
	t.Helper()
	// The audit log writes in the background, so use the single connection production has.
	db := testutil.OpenMemoryDB(t, testutil.WithProductionPool(),
		testutil.WithModels(&models.NotificationProvider{}, &models.Setting{}, &models.SecurityAudit{}))
	security := services.NewSecurityService(db)
	t.Cleanup(security.Close)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		role := c.GetHeader("X-Test-Role")
		if role == "" {
			role = "admin"
		}
		c.Set("role", role)
		c.Set("userID", uint(1))
		c.Next()
	})
	mountProviderTypeRoutes(router, handlers.NewNotificationProviderHandlerWithDeps(services.NewNotificationService(db, nil), security, t.TempDir()))
	flags := handlers.NewFeatureFlagsHandler(db, nil, nil)
	router.GET(featureFlagsPath, flags.GetFlags)
	router.PUT(featureFlagsPath, flags.UpdateFlags)
	return providerTypeSwitchFixture{router: router, db: db, security: security}
}

func mountProviderTypeRoutes(router *gin.Engine, handler *handlers.NotificationProviderHandler) {
	router.GET(providerTypesPath, handler.ListTypes)
	router.PUT(providerTypesPath+"/:type", handler.UpdateType)
	router.POST(providersPath, handler.Create)
}

func (fx providerTypeSwitchFixture) putType(providerType, role, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, providerTypesPath+"/"+providerType, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "charon-test-agent/1.0")
	req.Header.Set("X-Test-Role", role)
	w := httptest.NewRecorder()
	fx.router.ServeHTTP(w, req)
	return w
}

// enabledTypes returns the switch of every type as GET provider-types reports it.
func (fx providerTypeSwitchFixture) enabledTypes(t *testing.T) map[string]bool {
	t.Helper()
	w := performProviderRequest(t, fx.router, http.MethodGet, providerTypesPath, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	enabled := map[string]bool{}
	for _, item := range decodeBody(t, w)["types"].([]any) {
		info := item.(map[string]any)
		enabled[info["type"].(string)] = info["enabled"].(bool)
	}
	return enabled
}

func (fx providerTypeSwitchFixture) flags(t *testing.T) map[string]any {
	t.Helper()
	w := performProviderRequest(t, fx.router, http.MethodGet, featureFlagsPath, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	return decodeBody(t, w)
}

func (fx providerTypeSwitchFixture) auditRows(t *testing.T) []models.SecurityAudit {
	t.Helper()
	fx.security.Flush()
	var rows []models.SecurityAudit
	require.NoError(t, fx.db.Where("action = ?", "notifications_provider_type").Order("id").Find(&rows).Error)
	return rows
}

func TestNotificationProviderHandler_UpdateType_OnlyAChangeIsAudited(t *testing.T) {
	fx := setupProviderTypeSwitchRouter(t)

	for _, body := range []string{`{"enabled": false}`, `{"enabled": true}`, `{"enabled": true}`, `{"enabled": false}`} {
		w := fx.putType("matrix", "admin", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, map[string]any{"type": "matrix", "enabled": strings.Contains(body, "true")}, decodeBody(t, w))
	}

	rows := fx.auditRows(t)
	require.Len(t, rows, 2, "saving the value a type already has is not audited")
	assert.JSONEq(t, `{"type":"matrix","enabled":true}`, rows[0].Details)
	assert.JSONEq(t, `{"type":"matrix","enabled":false}`, rows[1].Details)
	assert.Equal(t, "user:1", rows[0].Actor)
	assert.Equal(t, "notifications", rows[0].EventCategory)
	assert.Equal(t, "charon-test-agent/1.0", rows[0].UserAgent)
}

func TestNotificationProviderHandler_UpdateType_Refusals(t *testing.T) {
	for name, tt := range map[string]struct {
		providerType, role, body string
		status                   int
		code                     any
	}{
		"missing value": {"gotify", "admin", `{}`, http.StatusBadRequest, "INVALID_REQUEST"},
		"null value":    {"gotify", "admin", `{"enabled": null}`, http.StatusBadRequest, "INVALID_REQUEST"},
		"string value":  {"gotify", "admin", `{"enabled": "false"}`, http.StatusBadRequest, "INVALID_REQUEST"},
		"number value":  {"gotify", "admin", `{"enabled": 0}`, http.StatusBadRequest, "INVALID_REQUEST"},
		"broken body":   {"gotify", "admin", `{"enabled": `, http.StatusBadRequest, "INVALID_REQUEST"},
		"unknown type":  {"nope", "admin", `{"enabled": false}`, http.StatusNotFound, "UNSUPPORTED_PROVIDER_TYPE"},
		"legacy alias":  {"generic", "admin", `{"enabled": false}`, http.StatusNotFound, "UNSUPPORTED_PROVIDER_TYPE"},
		"not an admin":  {"gotify", "user", `{"enabled": false}`, http.StatusForbidden, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fx := setupProviderTypeSwitchRouter(t)
			w := fx.putType(tt.providerType, tt.role, tt.body)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.code != nil {
				assert.Equal(t, tt.code, decodeBody(t, w)["code"])
			}
			var count int64
			require.NoError(t, fx.db.Model(&models.Setting{}).Count(&count).Error)
			assert.Zero(t, count)
			assert.Empty(t, fx.auditRows(t))
		})
	}
}

func TestNotificationProviderHandler_UpdateType_SaveError(t *testing.T) {
	for reason, wantError := range map[string]string{
		"refused": "Failed to save provider type",
		// A read-only database gets the shared permission answer.
		"attempt to write a readonly database": "database is read-only",
	} {
		t.Run(reason, func(t *testing.T) {
			fx := setupProviderTypeSwitchRouter(t)
			require.NoError(t, fx.db.Exec(`CREATE TRIGGER refuse_settings BEFORE INSERT ON settings BEGIN SELECT RAISE(ABORT, '`+reason+`'); END`).Error)
			w := fx.putType("matrix", "admin", `{"enabled": true}`)
			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			assert.Equal(t, wantError, decodeBody(t, w)["error"])
			assert.Empty(t, fx.auditRows(t))
		})
	}
}

// Without an audit service the switch is still saved.
func TestNotificationProviderHandler_UpdateType_WithoutAuditService(t *testing.T) {
	fx := setupProviderTypeSwitchRouter(t)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("role", "admin"); c.Next() })
	mountProviderTypeRoutes(router, handlers.NewNotificationProviderHandler(services.NewNotificationService(fx.db, nil)))
	fx.router = router

	require.Equal(t, http.StatusOK, fx.putType("matrix", "admin", `{"enabled": true}`).Code)
	assert.True(t, fx.enabledTypes(t)["matrix"])
	assert.Empty(t, fx.auditRows(t))
}

// TestProviderTypeSwitch_BothEndpointsAgree changes every type through each endpoint and reads it through both.
func TestProviderTypeSwitch_BothEndpointsAgree(t *testing.T) {
	fx := setupProviderTypeSwitchRouter(t)
	defaults := services.NotificationFeatureFlagDefaults()
	types := services.SupportedNotificationProviderTypes()
	require.Len(t, defaults, len(types))

	for _, providerType := range types {
		t.Run(providerType, func(t *testing.T) {
			key := handlers.ProviderSwitchKey(t, providerType)
			agree := func(want bool) {
				t.Helper()
				assert.Equal(t, want, fx.enabledTypes(t)[providerType], "provider-types")
				assert.Equal(t, want, fx.flags(t)[key], "feature-flags")
			}
			agree(defaults[key])

			for _, value := range []bool{false, true} {
				body := map[string]any{"enabled": value}
				require.Equal(t, http.StatusOK, performProviderRequest(t, fx.router, http.MethodPut, providerTypesPath+"/"+providerType, body).Code)
				agree(value)
				require.Equal(t, http.StatusOK, performProviderRequest(t, fx.router, http.MethodPut, featureFlagsPath, map[string]any{key: !value}).Code)
				agree(!value)
			}
		})
	}
}

// TestProviderTypeSwitch_DecidesCreation checks that the switch and the create refusal read the same value.
func TestProviderTypeSwitch_DecidesCreation(t *testing.T) {
	for providerType, settings := range providerSettingsCases {
		t.Run(providerType, func(t *testing.T) {
			fx := setupProviderTypeSwitchRouter(t)

			require.Equal(t, http.StatusOK, fx.putType(providerType, "admin", `{"enabled": false}`).Code)
			refused := performProviderRequest(t, fx.router, http.MethodPost, providersPath, settingsBody(providerType, settings))
			require.Equal(t, http.StatusBadRequest, refused.Code, refused.Body.String())
			assert.Equal(t, "PROVIDER_TYPE_DISABLED", decodeBody(t, refused)["code"])

			require.Equal(t, http.StatusOK, fx.putType(providerType, "admin", `{"enabled": true}`).Code)
			created := performProviderRequest(t, fx.router, http.MethodPost, providersPath, settingsBody(providerType, settings))
			require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		})
	}
}

// An "off" row that an older release stored under Discord's former key must not switch Discord off anywhere.
func TestProviderTypeSwitch_OldDiscordRowIsIgnored(t *testing.T) {
	const oldKey = "feature.notifications.service.discord.enabled"
	fx := setupProviderTypeSwitchRouter(t)
	require.NoError(t, fx.db.Create(&models.Setting{Key: oldKey, Value: "false", Type: "bool", Category: "feature"}).Error)

	assert.True(t, fx.enabledTypes(t)["discord"])
	flags := fx.flags(t)
	assert.Equal(t, true, flags["feature.notifications.provider_type.discord.enabled"])
	assert.NotContains(t, flags, oldKey)
}
