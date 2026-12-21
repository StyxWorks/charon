package handlers_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

// networkSettingsStore is the service surface the handler needs; the handler accepts any implementation.
type networkSettingsStore interface {
	NotificationNetworkSettings() (services.NotificationNetworkSettings, error)
	UpdateNotificationNetworkSettings(services.NotificationNetworkSettings) (bool, error)
}

const networkSettingsPath = "/api/v1/notifications/settings/network"

// fakeNetworkSettingsService lets the error paths run without a broken database.
type fakeNetworkSettingsService struct {
	getErr    error
	updateErr error
}

func (f *fakeNetworkSettingsService) NotificationNetworkSettings() (services.NotificationNetworkSettings, error) {
	return services.NotificationNetworkSettings{}, f.getErr
}

func (f *fakeNetworkSettingsService) UpdateNotificationNetworkSettings(services.NotificationNetworkSettings) (bool, error) {
	return false, f.updateErr
}

type networkSettingsFixture struct {
	router   *gin.Engine
	db       *gorm.DB
	security *services.SecurityService
}

// setupNetworkSettingsRouter mounts the handler the way routes.go does: GET for every management role, PUT
// behind the admin role check. The caller role comes from the request header so tests can act as admin or user.
func setupNetworkSettingsRouter(t *testing.T, svc networkSettingsStore) networkSettingsFixture {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.SecurityAudit{}))
	security := services.NewSecurityService(db)
	t.Cleanup(security.Close)

	if svc == nil {
		svc = services.NewNotificationService(db, nil)
	}
	handler := handlers.NewNotificationSettingsHandler(svc, security, t.TempDir())
	return networkSettingsFixture{router: mountNetworkSettingsRouter(handler), db: db, security: security}
}

// mountNetworkSettingsRouter registers the handler routes on a fresh gin engine. The caller role comes from the
// X-Test-Role header (default admin).
func mountNetworkSettingsRouter(handler *handlers.NotificationSettingsHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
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
	api := router.Group("/api/v1")
	api.GET("/notifications/settings/network", handler.GetNetworkSettings)
	api.PUT("/notifications/settings/network", handler.UpdateNetworkSettings)
	return router
}

func doNetworkSettingsRequest(t *testing.T, router *gin.Engine, method, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, networkSettingsPath, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "charon-test-agent/1.0")
	if role != "" {
		req.Header.Set("X-Test-Role", role)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func decodeJSONMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body
}

func loadNetworkAuditRows(t *testing.T, fx networkSettingsFixture) []models.SecurityAudit {
	t.Helper()
	fx.security.Flush()
	var rows []models.SecurityAudit
	require.NoError(t, fx.db.Where("action = ?", "notifications_private_destinations").Find(&rows).Error)
	return rows
}

func TestNotificationSettingsHandler_GetNetworkSettings_DefaultOff(t *testing.T) {
	for _, role := range []string{"admin", "user"} {
		t.Run(role, func(t *testing.T) {
			fx := setupNetworkSettingsRouter(t, nil)

			w := doNetworkSettingsRequest(t, fx.router, http.MethodGet, role, "")

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, map[string]any{"allow_private_destinations": false}, decodeJSONMap(t, w))
		})
	}
}

func TestNotificationSettingsHandler_GetNetworkSettings_ReflectsStoredValue(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, nil)
	require.NoError(t, fx.db.Create(&models.Setting{
		Key: services.NotificationAllowPrivateDestinationsKey, Value: "true", Type: "bool", Category: "notifications",
	}).Error)

	w := doNetworkSettingsRequest(t, fx.router, http.MethodGet, "user", "")

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, map[string]any{"allow_private_destinations": true}, decodeJSONMap(t, w))
}

func TestNotificationSettingsHandler_GetNetworkSettings_ReadError(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, &fakeNetworkSettingsService{getErr: errors.New("db down")})

	w := doNetworkSettingsRequest(t, fx.router, http.MethodGet, "admin", "")

	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed to read notification network settings", decodeJSONMap(t, w)["error"])
}

func TestNotificationSettingsHandler_PutNetworkSettings_AdminChangeIsAudited(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, nil)

	w := doNetworkSettingsRequest(t, fx.router, http.MethodPut, "admin", `{"allow_private_destinations": true}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, map[string]any{"allow_private_destinations": true}, decodeJSONMap(t, w))

	var stored models.Setting
	require.NoError(t, fx.db.Where("key = ?", services.NotificationAllowPrivateDestinationsKey).First(&stored).Error)
	assert.Equal(t, "true", stored.Value)
	assert.Equal(t, "bool", stored.Type)
	assert.Equal(t, "notifications", stored.Category)

	rows := loadNetworkAuditRows(t, fx)
	require.Len(t, rows, 1)
	assert.Equal(t, "user:1", rows[0].Actor)
	assert.Equal(t, "notifications", rows[0].EventCategory)
	assert.Equal(t, `{"allow_private_destinations":true}`, rows[0].Details)
	assert.NotEmpty(t, rows[0].IPAddress)
	assert.Equal(t, "charon-test-agent/1.0", rows[0].UserAgent)
}

func TestNotificationSettingsHandler_PutNetworkSettings_NoOpWritesNoAudit(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, nil)

	w := doNetworkSettingsRequest(t, fx.router, http.MethodPut, "admin", `{"allow_private_destinations": false}`)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, loadNetworkAuditRows(t, fx))
}

func TestNotificationSettingsHandler_PutNetworkSettings_NonAdminForbidden(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, nil)

	w := doNetworkSettingsRequest(t, fx.router, http.MethodPut, "user", `{"allow_private_destinations": true}`)

	require.Equal(t, http.StatusForbidden, w.Code)
	var count int64
	require.NoError(t, fx.db.Model(&models.Setting{}).Where("key = ?", services.NotificationAllowPrivateDestinationsKey).Count(&count).Error)
	assert.Zero(t, count)
	assert.Empty(t, loadNetworkAuditRows(t, fx))
}

func TestNotificationSettingsHandler_PutNetworkSettings_InvalidBody(t *testing.T) {
	cases := map[string]string{
		"missing field":  `{}`,
		"string value":   `{"allow_private_destinations": "true"}`,
		"number value":   `{"allow_private_destinations": 1}`,
		"malformed JSON": `{"allow_private_destinations": `,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			fx := setupNetworkSettingsRouter(t, nil)

			w := doNetworkSettingsRequest(t, fx.router, http.MethodPut, "admin", body)

			require.Equal(t, http.StatusBadRequest, w.Code)
			resp := decodeJSONMap(t, w)
			assert.Equal(t, "allow_private_destinations must be true or false", resp["error"])
			assert.Equal(t, "invalid_notification_network_setting", resp["error_code"])
		})
	}
}

func TestNotificationSettingsHandler_PutNetworkSettings_WriteError(t *testing.T) {
	fx := setupNetworkSettingsRouter(t, &fakeNetworkSettingsService{updateErr: errors.New("disk full")})

	w := doNetworkSettingsRequest(t, fx.router, http.MethodPut, "admin", `{"allow_private_destinations": true}`)

	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed to save notification network settings", decodeJSONMap(t, w)["error"])
}

// A nil audit service must not panic: the setting is still saved and the response is unchanged, only the audit
// entry is skipped.
func TestNotificationSettingsHandler_PutNetworkSettings_NilSecurityServiceSkipsAudit(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.SecurityAudit{}))
	svc := services.NewNotificationService(db, nil)
	handler := handlers.NewNotificationSettingsHandler(svc, nil, t.TempDir())
	router := mountNetworkSettingsRouter(handler)

	var w *httptest.ResponseRecorder
	require.NotPanics(t, func() {
		w = doNetworkSettingsRequest(t, router, http.MethodPut, "admin", `{"allow_private_destinations": true}`)
	})

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, map[string]any{"allow_private_destinations": true}, decodeJSONMap(t, w))

	var stored models.Setting
	require.NoError(t, db.Where("key = ?", services.NotificationAllowPrivateDestinationsKey).First(&stored).Error)
	assert.Equal(t, "true", stored.Value)

	var audits []models.SecurityAudit
	require.NoError(t, db.Where("action = ?", "notifications_private_destinations").Find(&audits).Error)
	assert.Empty(t, audits)
}
