package routes

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/database"
	"github.com/styxworks/charon/backend/internal/dbmaint"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/server"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// Callers for the list that seedStoredSecurityState chooses, which admits 10.0.0.0/8 only. stateAdminCaller is outside
// it and named in the admin allow-list.
const (
	stateOutsideCaller = "192.168.1.1:4242"
	stateAdminCaller   = "203.0.113.5:4242"
)

// stateEnvironmentOff is an environment configuration that switches every security module off.
var stateEnvironmentOff = config.SecurityConfig{
	CrowdSecMode: "disabled", WAFMode: "disabled", RateLimitMode: "disabled", ACLMode: "disabled",
}

func storeStateSetting(t *testing.T, db *gorm.DB, key, value string) {
	t.Helper()
	setting := models.Setting{Key: key, Value: value, Category: "security", Type: "string"}
	require.NoError(t, db.Where(models.Setting{Key: key}).Assign(setting).FirstOrCreate(&setting).Error)
}

// seedStoredSecurityState stores what an installation holds before it starts: one list chosen for Charon's own
// interface, access control on, an admin address, and Cerberus on or off.
func seedStoredSecurityState(t *testing.T, db *gorm.DB, cerberusOn string, rowEnabled bool) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.AccessList{}, &models.SecurityConfig{}))
	require.NoError(t, db.Create(&models.AccessList{
		UUID: "office", Name: "Office", Type: "whitelist", Enabled: true, IPRules: `[{"cidr":"10.0.0.0/8"}]`,
	}).Error)
	require.NoError(t, db.Create(&models.SecurityConfig{
		Name: models.DefaultSecurityConfigName, UUID: "default-row", Enabled: true, AdminWhitelist: "203.0.113.5/32",
	}).Error)
	require.NoError(t, db.Model(&models.SecurityConfig{}).Where("name = ?", models.DefaultSecurityConfigName).Update("enabled", rowEnabled).Error)
	storeStateSetting(t, db, models.CerberusFeatureSettingKey, cerberusOn)
	storeStateSetting(t, db, models.SecurityACLEnabledSettingKey, "true")
	storeStateSetting(t, db, security.ManagementListsSettingKey, `["office"]`)
}

// registerOnStoredState registers the real routes on a database that already holds a stored state.
func registerOnStoredState(t *testing.T, db *gorm.DB, cfg config.Config) (*gin.Engine, Registered) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg.JWTSecret, cfg.FrontendDir = "test-secret", t.TempDir()
	router := server.NewRouter(cfg.FrontendDir, "", nil)
	registered, _ := RegisterWithDepsForTest(t, router, db, testConfig(t, cfg), nil, nil, dbmaint.NewGate(), nil)
	return router, registered
}

func stateRequest(router *gin.Engine, method, path, body, caller string) int {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = caller
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w.Code
}

// signInStatus sends a sign-in with a wrong password: 401 means the caller reached the sign-in, 403 that it was refused
// before.
func signInStatus(router *gin.Engine, caller string) int {
	return stateRequest(router, http.MethodPost, "/api/v1/auth/login", `{"email":"nobody@example.test","password":"wrong"}`, caller)
}

// TestStoredSecurityState_KnownBeforeTheFirstRequest: the whole stored state is read at the start. When only health
// checks ran before the database stops answering, requests are judged by what is stored, not by a part of it mixed with
// the environment.
func TestStoredSecurityState_KnownBeforeTheFirstRequest(t *testing.T) {
	cases := map[string]struct {
		static       config.SecurityConfig
		cerberusOn   string
		rowEnabled   bool
		wantOutside  int
		wantForAdmin int
	}{
		"Cerberus off": {
			cerberusOn: "false", rowEnabled: true, wantOutside: http.StatusUnauthorized, wantForAdmin: http.StatusUnauthorized,
		},
		"Cerberus off in the default row too": {
			cerberusOn: "false", rowEnabled: false, wantOutside: http.StatusUnauthorized, wantForAdmin: http.StatusUnauthorized,
		},
		"Cerberus on": {
			cerberusOn: "true", rowEnabled: true, wantOutside: http.StatusForbidden, wantForAdmin: http.StatusUnauthorized,
		},
		"Cerberus on, environment off": {
			static: stateEnvironmentOff, cerberusOn: "true", rowEnabled: true,
			wantOutside: http.StatusForbidden, wantForAdmin: http.StatusUnauthorized,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t)
			seedStoredSecurityState(t, db, tc.cerberusOn, tc.rowEnabled)
			var unreadable atomic.Bool
			fail := func(*gorm.DB) bool { return unreadable.Load() }
			gormfault.Inject(t, db, gormfault.Query, "settings", fail)
			gormfault.Inject(t, db, gormfault.Query, "security_configs", fail)
			router, _ := registerOnStoredState(t, db, config.Config{Security: tc.static})

			require.Equal(t, http.StatusOK, stateRequest(router, http.MethodGet, "/api/v1/health", "", stateOutsideCaller))
			unreadable.Store(true)
			assert.Equal(t, tc.wantOutside, signInStatus(router, stateOutsideCaller), "a caller outside the list")
			assert.Equal(t, tc.wantForAdmin, signInStatus(router, stateAdminCaller), "the admin address")
		})
	}
}

// TestStoredSecurityState_LiveRestoreAppliesAtOnce: the request after a live restore is judged by the restored
// settings, not by the ones cached before it.
func TestStoredSecurityState_LiveRestoreAppliesAtOnce(t *testing.T) {
	db, path := testutil.OpenFileDB(t)
	seedStoredSecurityState(t, db, "true", true)
	storeStateSetting(t, db, models.SecurityACLEnabledSettingKey, "false")
	router, registered := registerOnStoredState(t, db, config.Config{DatabasePath: path})
	backup, err := registered.BackupService.CreateBackupWithOptions(services.BackupOptions{Type: "manual"})
	require.NoError(t, err)

	storeStateSetting(t, db, models.SecurityACLEnabledSettingKey, "true")
	require.Equal(t, http.StatusForbidden, signInStatus(router, stateOutsideCaller), "the list applies before the restore")

	result, err := registered.BackupService.RestoreBackupSafe(backup.Filename, "")
	require.NoError(t, err)
	require.True(t, result.LiveRehydrateApplied, "the database must be replaced while Charon runs")
	assert.Equal(t, http.StatusUnauthorized, signInStatus(router, stateOutsideCaller), "access control is off in the backup")

	names := registered.BackupService.RestoreFixupNames()
	assert.Greater(t, slices.Index(names, "security_settings_cache"), slices.Index(names, "console_enrollment_key"),
		"it comes after the fix-ups that can write settings")
}

// TestStartOnDamagedTable_SignInStaysReachable restarts on a database file with one damaged table, through the steps of
// cmd/api that end the process when they fail. The chosen list refuses the caller before the damage. After the restart
// no list can be applied, so the caller reaches the sign-in.
func TestStartOnDamagedTable_SignInStaysReachable(t *testing.T) {
	for _, table := range []string{"settings", "security_configs"} {
		t.Run(table, func(t *testing.T) {
			db, path := testutil.OpenFileDB(t)
			require.NoError(t, MigrateSchema(db))
			seedStoredSecurityState(t, db, "true", true)
			// A subtest, so that everything this first start runs in the background has ended before the damage.
			require.True(t, t.Run("before the damage", func(t *testing.T) {
				router, _ := registerOnStoredState(t, db, config.Config{DatabasePath: path})
				require.Equal(t, http.StatusForbidden, signInStatus(router, stateOutsideCaller))
			}))
			testutil.DamageTable(t, db, path, table)
			testutil.CloseDB(t, db)

			db, err := database.Connect(path)
			require.NoError(t, err)
			t.Cleanup(func() { testutil.CloseDB(t, db) })
			checked, _ := database.QuickCheckStatus(path)
			t.Cleanup(func() { <-checked })
			require.NoError(t, MigrateSchema(db))
			_, err = models.RetireCrowdSecModeSetting(db)
			require.NoError(t, err)
			router, _ := registerOnStoredState(t, db, config.Config{DatabasePath: path})

			require.Error(t, db.Table(table).Find(&[]map[string]any{}).Error, "the table must still be unreadable")
			assert.Equal(t, http.StatusUnauthorized, signInStatus(router, stateOutsideCaller))
		})
	}
}
