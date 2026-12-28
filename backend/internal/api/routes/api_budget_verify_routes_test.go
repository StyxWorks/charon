package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/security/forwardauth"
	"github.com/styxworks/charon/backend/internal/security/selfhop"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestRegister_APIBudgetVerifyBurstNotCounted is the bug behind GitHub #1395's follow-up: a sign-in-gateway host's
// page load fires one Verify sub-request per asset file (every script and stylesheet), all within the same instant.
// The management API budget must not count any of them, or a real app's asset bundle trips it on its own and the
// app never renders, however generous the budget. The gateway cookie already has its own dedicated, uncounted
// throttle (middleware.AuthRateLimitVerify); this test pins /api/v1/auth/verify into the Cerberus exemption list
// that keeps the two from stacking.
func TestRegister_APIBudgetVerifyBurstNotCounted(t *testing.T) {
	secret, err := selfhop.NewSecret()
	require.NoError(t, err)
	instance, err := selfhop.NewInstanceID()
	require.NoError(t, err)

	cfg := withAuthBudget(100, 100)
	cfg.JWTSecret = "test-secret"
	cfg = testConfig(t, cfg)

	db := testutil.OpenMemoryDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.Use(middleware.BaseChain(secret, instance, security.TrustedProxyMatcher{}, false)...)
	RegisterForTest(t, router, db, cfg)

	// The strictest possible management API budget (one request per day), the way an admin can save it on the Rate
	// Limiting page.
	for _, row := range []models.Setting{
		{Key: models.SecurityRateLimitEnabledSettingKey, Value: "true", Type: "bool", Category: "security"},
		{Key: models.SecurityRateLimitRequestsSettingKey, Value: "1", Type: "int", Category: "security"},
		{Key: models.SecurityRateLimitWindowSettingKey, Value: "86400", Type: "int", Category: "security"},
		{Key: models.SecurityRateLimitBurstSettingKey, Value: "1", Type: "int", Category: "security"},
	} {
		require.NoError(t, db.Create(&row).Error)
	}
	require.NoError(t, db.Create(&models.Setting{
		Key: services.ForwardAuthCookieDomainKey, Value: "example.test", Category: "security", Type: "string",
	}).Error)
	require.NoError(t, db.Create(&models.ProxyHost{
		UUID: uuid.NewString(), Name: "app", DomainNames: "app.example.test", ForwardAuthEnabled: true, Enabled: true,
	}).Error)

	admin := &models.User{UUID: uuid.NewString(), Email: uuid.NewString() + "@example.com", Role: models.RoleAdmin, Enabled: true}
	require.NoError(t, admin.SetPassword("correct-password"))
	require.NoError(t, db.Create(admin).Error)

	auth := services.NewAuthService(db, cfg)
	fwdToken, err := auth.GenerateForwardAuthToken(admin, "example.test")
	require.NoError(t, err)

	verify := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/verify", http.NoBody)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set(selfhop.HeaderSecret, secret.Reveal())
		req.Header.Set(selfhop.HeaderClient, "203.0.113.20")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-Host", "app.example.test")
		req.Header.Set("X-Forwarded-Uri", "/assets/app.js")
		req.Header.Set("X-Forwarded-Method", http.MethodGet)
		req.Header.Set(selfhop.HeaderPeer, "198.51.100.7")
		req.AddCookie(&http.Cookie{Name: forwardauth.CookieName, Value: fwdToken, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// A real asset bundle fires dozens of these at once; a handful is enough to trip a one-per-day budget if the
	// route were not exempt.
	for i := 0; i < 5; i++ {
		w := verify()
		assert.Equal(t, http.StatusOK, w.Code, "verify call %d must not spend the management API budget: %s", i, w.Body.String())
	}

	sessToken, err := auth.GenerateToken(admin)
	require.NoError(t, err)
	ordinary := httptest.NewRequest(http.MethodGet, "/api/v1/changelog/status", http.NoBody)
	ordinary.RemoteAddr = "198.51.100.7:4000"
	ordinary.Header.Set("Authorization", "Bearer "+sessToken)
	ow := httptest.NewRecorder()
	router.ServeHTTP(ow, ordinary)
	assert.Equal(t, http.StatusOK, ow.Code, "the first ordinary call still uses the one allowed request: %s", ow.Body.String())

	ordinary2 := httptest.NewRequest(http.MethodGet, "/api/v1/changelog/status", http.NoBody)
	ordinary2.RemoteAddr = "198.51.100.7:4000"
	ordinary2.Header.Set("Authorization", "Bearer "+sessToken)
	ow2 := httptest.NewRecorder()
	router.ServeHTTP(ow2, ordinary2)
	assertGeneric429(t, ow2)
}
