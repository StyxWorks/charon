package cerberus

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// Callers for the list that seedProtectedInterface chooses, which admits 10.0.0.0/8 only.
const (
	insideCaller  = "10.1.2.3:4242"
	outsideCaller = "192.168.1.1:4242"
	// adminCaller is outside the list and named in the admin allow-list of the default row.
	adminCaller = "203.0.113.5:4242"
)

// staticAllOff is an environment configuration that switches every security module off.
var staticAllOff = config.SecurityConfig{
	CrowdSecMode: "disabled", WAFMode: "disabled", RateLimitMode: "disabled", ACLMode: "disabled",
}

// readFaults makes reads of the settings table and of the security_configs table fail on demand, and counts the reads
// of both tables.
type readFaults struct {
	settings atomic.Bool
	row      atomic.Bool
	reads    atomic.Int64
}

func injectReadFaults(t *testing.T, db *gorm.DB) *readFaults {
	t.Helper()
	f := &readFaults{}
	counted := func(failing *atomic.Bool) func(*gorm.DB) bool {
		return func(*gorm.DB) bool {
			f.reads.Add(1)
			return failing.Load()
		}
	}
	gormfault.Inject(t, db, gormfault.Query, "settings", counted(&f.settings))
	gormfault.Inject(t, db, gormfault.Query, "security_configs", counted(&f.row))
	return f
}

func (f *readFaults) fail(settings, row bool) {
	f.settings.Store(settings)
	f.row.Store(row)
}

// storeSetting writes one setting, replacing a stored value.
func storeSetting(t *testing.T, db *gorm.DB, key, value string) {
	t.Helper()
	setting := models.Setting{Key: key, Value: value, Category: "security", Type: "string"}
	require.NoError(t, db.Where(models.Setting{Key: key}).Assign(setting).FirstOrCreate(&setting).Error)
}

// seedProtectedInterface switches Cerberus and access control on in the settings and chooses one list for Charon's own
// interface. It admits 10.0.0.0/8, and the default row names one admin address.
func seedProtectedInterface(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.AccessList{}, &models.SecurityConfig{}))
	require.NoError(t, db.Create(&models.AccessList{
		UUID: "office", Name: "Office", Type: "whitelist", Enabled: true, IPRules: `[{"cidr":"10.0.0.0/8"}]`,
	}).Error)
	require.NoError(t, db.Create(&models.SecurityConfig{
		Name: models.DefaultSecurityConfigName, UUID: "default-row", Enabled: true, AdminWhitelist: "203.0.113.5/32",
	}).Error)
	storeSetting(t, db, models.CerberusFeatureSettingKey, "true")
	storeSetting(t, db, models.SecurityACLEnabledSettingKey, "true")
	storeSetting(t, db, security.ManagementListsSettingKey, `["office"]`)
}

// newClockedCerberus returns a Cerberus on a test clock, and a router that answers 200 behind its middleware.
func newClockedCerberus(static config.SecurityConfig, db *gorm.DB) (*Cerberus, *testClock, *gin.Engine) {
	clock := newTestClock()
	c := New(static, db)
	c.now = clock.Now
	r := gin.New()
	r.Use(c.Middleware())
	r.GET("/page", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	return c, clock, r
}

func statusFor(r *gin.Engine, caller string) int {
	return serve(r, http.MethodGet, "/page", caller, nil).Code
}

// assertListApplied checks that the chosen list decides: callers outside it are refused, and callers inside it and
// the admin address are allowed.
func assertListApplied(t *testing.T, r *gin.Engine, when string) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, statusFor(r, outsideCaller), "%s: a caller outside the list is refused", when)
	assert.Equal(t, http.StatusOK, statusFor(r, insideCaller), "%s: a caller inside the list is allowed", when)
	assert.Equal(t, http.StatusOK, statusFor(r, adminCaller), "%s: the admin address is allowed", when)
}

// captureWarnings collects the log lines at warning level or above. Tests that use it must not run in parallel: the
// hook is on the global logger.
func captureWarnings(t *testing.T) func() []string {
	t.Helper()
	lg := logger.Log().Logger
	previous := lg.ReplaceHooks(make(logrus.LevelHooks))
	hook := logtest.NewLocal(lg)
	t.Cleanup(func() { lg.ReplaceHooks(previous) })
	return func() []string {
		var messages []string
		for _, entry := range hook.AllEntries() {
			if entry.Level <= logrus.WarnLevel {
				messages = append(messages, entry.Message)
			}
		}
		return messages
	}
}

// TestUnreadableSettings_LastValuesStayInUse: when reads start to fail, the chosen list keeps deciding with the values
// that were read before, whichever table fails and whether or not the cache has expired or was invalidated.
func TestUnreadableSettings_LastValuesStayInUse(t *testing.T) {
	statics := map[string]config.SecurityConfig{
		"static all off":  staticAllOff,
		"static defaults": securityConfigFromEnv(t, nil),
	}
	failures := map[string]struct{ settings, row bool }{
		"settings":         {settings: true},
		"security_configs": {row: true},
		"both":             {settings: true, row: true},
	}
	moments := map[string]func(c *Cerberus, clock *testClock){
		"before the cache expires": func(*Cerberus, *testClock) {},
		"after the cache expires":  func(_ *Cerberus, clock *testClock) { clock.Advance(2 * time.Minute) },
		"after InvalidateCache":    func(c *Cerberus, _ *testClock) { c.InvalidateCache() },
	}
	for staticName, static := range statics {
		for failureName, failure := range failures {
			for momentName, moment := range moments {
				t.Run(staticName+"/"+failureName+"/"+momentName, func(t *testing.T) {
					db := testutil.OpenMemoryDB(t)
					seedProtectedInterface(t, db)
					faults := injectReadFaults(t, db)
					c, clock, r := newClockedCerberus(static, db)
					assertListApplied(t, r, "while reads work")

					faults.fail(failure.settings, failure.row)
					moment(c, clock)
					assertListApplied(t, r, "when reads start to fail")

					for range 5 {
						clock.Advance(time.Minute)
						assertListApplied(t, r, "while reads keep failing")
					}
				})
			}
		}
	}
}

// TestUnreadableSettings_DamagedTable repeats the check with a database file whose settings table cannot be read.
func TestUnreadableSettings_DamagedTable(t *testing.T) {
	db, path := testutil.OpenFileDB(t)
	seedProtectedInterface(t, db)
	c, clock, r := newClockedCerberus(staticAllOff, db)
	assertListApplied(t, r, "before the damage")

	testutil.DamageTable(t, db, path, "settings")
	require.Error(t, db.Find(&[]models.Setting{}).Error, "the settings table must be unreadable for this test")
	require.NoError(t, db.Find(&[]models.AccessList{}).Error, "only the settings table is damaged")

	assertListApplied(t, r, "after the damage")
	c.InvalidateCache()
	assertListApplied(t, r, "after the damage and InvalidateCache")
	clock.Advance(time.Hour)
	assertListApplied(t, r, "an hour after the damage")
}

// TestUnreadableSettings_NeverReadSinceStart: when nothing was ever read, callers reach the next handler, so the
// sign-in page stays usable, and the log says so once and not for every request.
func TestUnreadableSettings_NeverReadSinceStart(t *testing.T) {
	statics := map[string]config.SecurityConfig{
		"static all off":  staticAllOff,
		"static defaults": securityConfigFromEnv(t, nil),
	}
	for name, static := range statics {
		t.Run(name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t)
			seedProtectedInterface(t, db)
			faults := injectReadFaults(t, db)
			faults.fail(true, false)
			_, clock, r := newClockedCerberus(static, db)
			warnings := captureWarnings(t)

			for range 20 {
				assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller))
				clock.Advance(time.Second)
			}
			assert.Equal(t, []string{msgSettingsNeverRead}, warnings())

			faults.fail(false, false)
			clock.Advance(time.Minute)
			assertListApplied(t, r, "once the settings can be read")
		})
	}
}

// TestUnreadableSettings_PartNeverReadSinceStart: the lists apply only once the whole stored state was read. While a
// part of it is missing, no request is judged by the other parts together with the static configuration, also when a
// part was read once and fails again.
func TestUnreadableSettings_PartNeverReadSinceStart(t *testing.T) {
	statics := map[string]config.SecurityConfig{
		"static all off":  staticAllOff,
		"static defaults": securityConfigFromEnv(t, nil),
	}
	parts := map[string]func(c *Cerberus){
		"only the row was read":       func(c *Cerberus) { c.row.current() },
		"only the switch was read":    func(c *Cerberus) { c.cerberusSwitch.current() },
		"only the settings were read": func(c *Cerberus) { c.RateLimitEnabled() },
		"only the row is missing": func(c *Cerberus) {
			c.cerberusSwitch.current()
			c.settings.current()
		},
		"only the switch is missing": func(c *Cerberus) {
			c.row.current()
			c.settings.current()
		},
		"only the settings are missing": func(c *Cerberus) {
			c.row.current()
			c.cerberusSwitch.current()
		},
	}
	for staticName, static := range statics {
		for partName, readOnce := range parts {
			t.Run(staticName+"/"+partName, func(t *testing.T) {
				db := testutil.OpenMemoryDB(t)
				seedProtectedInterface(t, db)
				faults := injectReadFaults(t, db)
				c, clock, r := newClockedCerberus(static, db)
				readOnce(c)
				faults.fail(true, true)
				warnings := captureWarnings(t)

				for range 20 {
					assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller), "a caller outside the list")
					assert.Equal(t, http.StatusOK, statusFor(r, adminCaller), "the admin address")
					clock.Advance(time.Second)
				}
				assert.Equal(t, []string{msgSettingsNeverRead}, warnings())

				faults.fail(false, false)
				clock.Advance(time.Minute)
				assertListApplied(t, r, "once everything was read")
				faults.fail(true, true)
				clock.Advance(time.Minute)
				assertListApplied(t, r, "when reads fail again")
			})
		}
	}
}

// TestReadStoredState: after it, requests are judged by the stored state although no request has read it yet.
func TestReadStoredState(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	faults := injectReadFaults(t, db)
	c, _, r := newClockedCerberus(staticAllOff, db)

	faults.fail(true, true)
	assert.False(t, c.ReadStoredState(), "nothing can be read")
	c.InvalidateCache()
	faults.fail(true, false)
	assert.False(t, c.ReadStoredState(), "only the row can be read")
	c.InvalidateCache()
	faults.fail(false, false)
	assert.True(t, c.ReadStoredState())

	faults.fail(true, true)
	assertListApplied(t, r, "when reads fail before the first request")
	assert.False(t, New(staticAllOff, nil).ReadStoredState(), "without a database there is no stored state")
}

// TestUnreadableSettings_LastValuesAreLoggedOnce: one warning covers all the reads that fail together, and a long
// failure is repeated at most once a minute.
func TestUnreadableSettings_LastValuesAreLoggedOnce(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	faults := injectReadFaults(t, db)
	_, clock, r := newClockedCerberus(staticAllOff, db)
	assertListApplied(t, r, "while reads work")

	warnings := captureWarnings(t)
	faults.fail(true, true)
	clock.Advance(2 * time.Minute)
	for range 30 {
		assertListApplied(t, r, "while reads fail")
		clock.Advance(time.Second)
	}
	assert.Equal(t, []string{msgLastValuesInUse}, warnings())

	clock.Advance(time.Minute)
	assertListApplied(t, r, "while reads still fail")
	assert.Equal(t, []string{msgLastValuesInUse, msgLastValuesInUse}, warnings())
}

// TestUnreadableSettings_RecoversByItself: once reads work again, the values stored meanwhile apply without a restart
// and without InvalidateCache.
func TestUnreadableSettings_RecoversByItself(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	faults := injectReadFaults(t, db)
	_, clock, r := newClockedCerberus(staticAllOff, db)
	assertListApplied(t, r, "while reads work")

	clock.Advance(2 * time.Minute)
	faults.fail(true, true)
	assertListApplied(t, r, "while reads fail")

	faults.fail(false, false)
	storeSetting(t, db, security.ManagementListsSettingKey, `[]`)
	clock.Advance(5*time.Second - time.Nanosecond)
	assertListApplied(t, r, "before the next try")

	clock.Advance(time.Nanosecond)
	assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller), "the cleared choice applies at the next try, after 5 seconds")
}

// TestSettingsAreKeptForAMinute: a changed setting applies without InvalidateCache when the cached ones are 60 seconds
// old.
func TestSettingsAreKeptForAMinute(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	_, clock, r := newClockedCerberus(staticAllOff, db)
	assertListApplied(t, r, "before the change")

	storeSetting(t, db, security.ManagementListsSettingKey, `[]`)
	clock.Advance(60*time.Second - time.Nanosecond)
	assertListApplied(t, r, "while the settings are cached")
	clock.Advance(time.Nanosecond)
	assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller))
}

// TestUnreadableSettings_InvalidateCacheReadsAtOnce: after InvalidateCache the next request reads every part of the
// stored state again, without waiting for the next try.
func TestUnreadableSettings_InvalidateCacheReadsAtOnce(t *testing.T) {
	changes := map[string]func(t *testing.T, db *gorm.DB){
		"settings": func(t *testing.T, db *gorm.DB) { storeSetting(t, db, models.SecurityACLEnabledSettingKey, "false") },
		"switch":   func(t *testing.T, db *gorm.DB) { storeSetting(t, db, models.CerberusFeatureSettingKey, "false") },
		"row": func(t *testing.T, db *gorm.DB) {
			require.NoError(t, db.Model(&models.SecurityConfig{}).Where("name = ?", models.DefaultSecurityConfigName).Update("enabled", false).Error)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t)
			seedProtectedInterface(t, db)
			faults := injectReadFaults(t, db)
			c, clock, r := newClockedCerberus(staticAllOff, db)
			assertListApplied(t, r, "while reads work")
			clock.Advance(2 * time.Minute)
			faults.fail(true, true)
			assertListApplied(t, r, "while reads fail")

			faults.fail(false, false)
			change(t, db)
			assertListApplied(t, r, "while waiting for the next try")
			c.InvalidateCache()
			assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller))
		})
	}
}

// TestSwitchingOffTakesEffectAtOnce: a switch that is stored as off, or removed, is not held back by the values read
// before. The Cerberus switches need no InvalidateCache: they are read for every request.
func TestSwitchingOffTakesEffectAtOnce(t *testing.T) {
	cases := map[string]struct {
		write      func(t *testing.T, db *gorm.DB)
		invalidate bool
	}{
		"access control switched off": {
			write:      func(t *testing.T, db *gorm.DB) { storeSetting(t, db, models.SecurityACLEnabledSettingKey, "false") },
			invalidate: true,
		},
		"access control switch removed": {
			write: func(t *testing.T, db *gorm.DB) {
				require.NoError(t, db.Where("key = ?", models.SecurityACLEnabledSettingKey).Delete(&models.Setting{}).Error)
			},
			invalidate: true,
		},
		"no list chosen": {
			write:      func(t *testing.T, db *gorm.DB) { storeSetting(t, db, security.ManagementListsSettingKey, "[]") },
			invalidate: true,
		},
		"Cerberus switched off": {
			write: func(t *testing.T, db *gorm.DB) { storeSetting(t, db, models.CerberusFeatureSettingKey, "false") },
		},
		"Cerberus switch removed": {
			write: func(t *testing.T, db *gorm.DB) {
				require.NoError(t, db.Where("key = ?", models.CerberusFeatureSettingKey).Delete(&models.Setting{}).Error)
			},
		},
		"default row disabled": {
			write: func(t *testing.T, db *gorm.DB) {
				require.NoError(t, db.Model(&models.SecurityConfig{}).Where("name = ?", models.DefaultSecurityConfigName).Update("enabled", false).Error)
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t)
			seedProtectedInterface(t, db)
			c, _, r := newClockedCerberus(staticAllOff, db)
			assertListApplied(t, r, "before the change")

			tc.write(t, db)
			if tc.invalidate {
				c.InvalidateCache()
			}
			assert.Equal(t, http.StatusOK, statusFor(r, outsideCaller))
		})
	}
}

// TestUnreadableSettings_DisabledCerberusStaysOff: with Cerberus switched off in the default row, failing reads do not
// switch it on through the static configuration.
func TestUnreadableSettings_DisabledCerberusStaysOff(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	require.NoError(t, db.Model(&models.SecurityConfig{}).Where("name = ?", models.DefaultSecurityConfigName).Update("enabled", false).Error)
	faults := injectReadFaults(t, db)
	c, clock, _ := newClockedCerberus(config.SecurityConfig{CerberusEnabled: true, ACLMode: "enabled"}, db)
	require.False(t, c.IsEnabled())

	faults.fail(true, true)
	assert.False(t, c.IsEnabled())
	clock.Advance(time.Hour)
	c.InvalidateCache()
	assert.False(t, c.IsEnabled())
}

// TestUnreadableSettings_RateLimitKeepsLastValues: the API limit keeps the switch and the budget that were read before.
func TestUnreadableSettings_RateLimitKeepsLastValues(t *testing.T) {
	db := setupRateLimitTestDB(t)
	storeSetting(t, db, models.SecurityRateLimitEnabledSettingKey, "true")
	storeSetting(t, db, models.SecurityRateLimitRequestsSettingKey, "7")
	faults := injectReadFaults(t, db)
	c, clock, _ := newClockedCerberus(staticAllOff, db)
	require.True(t, c.RateLimitEnabled())
	budget := c.EffectiveAPIRateLimit()
	require.Equal(t, 7, budget.Requests)

	faults.fail(true, false)
	clock.Advance(2 * time.Minute)
	assert.True(t, c.RateLimitEnabled())
	assert.Equal(t, budget, c.EffectiveAPIRateLimit())
	c.InvalidateCache()
	assert.True(t, c.RateLimitEnabled())
	assert.Equal(t, budget, c.EffectiveAPIRateLimit())
}

// TestUnreadableSettings_ReadsStayBounded: while reads fail, requests share one try per interval and source instead of
// reading the database each time.
func TestUnreadableSettings_ReadsStayBounded(t *testing.T) {
	const sources = 3 // the default row, the Cerberus switch and the cached settings
	for name, warm := range map[string]bool{"after a successful read": true, "never read since start": false} {
		t.Run(name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t)
			seedProtectedInterface(t, db)
			faults := injectReadFaults(t, db)
			_, clock, r := newClockedCerberus(securityConfigFromEnv(t, nil), db)
			if warm {
				assertListApplied(t, r, "while reads work")
			}
			faults.fail(true, true)
			clock.Advance(2 * time.Minute)

			for range 3 {
				before := faults.reads.Load()
				for range 50 {
					statusFor(r, insideCaller)
				}
				assert.LessOrEqual(t, faults.reads.Load()-before, int64(sources))
				clock.Advance(5 * time.Second)
			}
		})
	}
}

// TestUnreadableSettings_ParallelRequests runs requests while reads start and stop failing and the cache is
// invalidated. The list decides the same way throughout.
func TestUnreadableSettings_ParallelRequests(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	seedProtectedInterface(t, db)
	faults := injectReadFaults(t, db)
	c, clock, r := newClockedCerberus(staticAllOff, db)
	assertListApplied(t, r, "while reads work")

	var requests, control sync.WaitGroup
	stop := make(chan struct{})
	control.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				faults.fail(i%2 == 0, i%3 == 0)
				clock.Advance(time.Second)
				c.InvalidateCache()
			}
		}
	})
	for caller, want := range map[string]int{
		outsideCaller: http.StatusForbidden, insideCaller: http.StatusOK, adminCaller: http.StatusOK,
	} {
		for range 4 {
			requests.Go(func() {
				for range 50 {
					assert.Equal(t, want, statusFor(r, caller), "caller %s", caller)
				}
			})
		}
	}
	requests.Wait()
	close(stop)
	control.Wait()
}
