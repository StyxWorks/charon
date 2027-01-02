package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy/caddymatchtest"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// This file covers what an apply does when a stored security setting cannot be read: it stops with an error and the
// proxy keeps its configuration, or runs the last saved one when this process has not applied any yet. A missing row,
// key or table is not a failed read.

const (
	// securedHostClient is the only address the access list of the secured host admits.
	securedHostClient = "203.0.113.7"
	// securedHostBlocked is the address of the stored block decision.
	securedHostBlocked = "198.51.100.23"
	// securedTrustedPeer is the only proxy, next to loopback, whose forwarded visitor address is used.
	securedTrustedPeer = "10.0.0.5"
	// cookieDomainKey holds the sign-in cookie domain. The secured host is under that domain.
	cookieDomainKey = "security.forward_auth.cookie_domain"
)

// securedStatic leaves every module off, so only the stored settings switch one on.
var securedStatic = config.SecurityConfig{
	CerberusEnabled: true, WAFMode: "disabled", RateLimitMode: "disabled", ACLMode: "disabled",
}

// openSecuredHostDB opens a database file with one host behind an access list, one block decision, and the WAF, the
// rate limit and the access lists switched on.
func openSecuredHostDB(t *testing.T) (db *gorm.DB, path string) {
	t.Helper()
	db, path = testutil.OpenFileDB(t, testutil.WithModels(
		&models.ProxyHost{}, &models.Location{}, &models.Setting{}, &models.CaddyConfig{},
		&models.SSLCertificate{}, &models.AccessList{}, &models.SecurityHeaderProfile{}, &models.RedirectionHost{},
		&models.DNSProvider{}, &models.SecurityConfig{}, &models.SecurityRuleSet{}, &models.SecurityDecision{},
	))
	require.NoError(t, db.Create(&models.SecurityConfig{
		Name: models.DefaultSecurityConfigName, Enabled: true, AdminWhitelist: "192.0.2.10/32", WAFMode: "block",
		RateLimitMode: "enabled", RateLimitRequests: 77, RateLimitWindowSec: 60, RateLimitBurst: 20,
	}).Error)
	for key, value := range map[string]string{
		models.CerberusFeatureSettingKey:    "true",
		models.SecurityWAFEnabledSettingKey: "true",
		models.SecurityACLEnabledSettingKey: "true",
		models.CrowdSecEnabledSettingKey:    "false",
		cookieDomainKey:                     "example.com",
		security.TrustedProxiesSettingKey:   securedTrustedPeer + "/32",
	} {
		require.NoError(t, db.Create(&models.Setting{Key: key, Value: value, Category: "security", Type: "bool"}).Error)
	}
	ruleSet := models.SecurityRuleSet{UUID: "rs-1", Name: "owasp-crs", Content: testRuleSetContent}
	require.NoError(t, db.Create(&ruleSet).Error)
	decision := models.SecurityDecision{UUID: "sd-1", Source: "manual", Action: "block", IP: securedHostBlocked}
	require.NoError(t, db.Create(&decision).Error)

	list := models.AccessList{
		UUID: "acl-1", Name: "office", Type: "whitelist", Enabled: true,
		IPRules: `[{"cidr":"` + securedHostClient + `/32"}]`,
	}
	require.NoError(t, db.Create(&list).Error)
	host := enforcementTestHost("secured-host", "secured.example.com", false)
	host.AccessListID = &list.ID
	require.NoError(t, db.Create(&host).Error)
	return db, path
}

// newSecuredManager returns a manager over db that writes its files to dir. It reads the sign-in cookie domain from the
// settings, as the route setup does.
func newSecuredManager(client CaddyClient, db *gorm.DB, dir string) *Manager {
	manager := NewManager(client, db, dir, "", false, securedStatic)
	manager.SetForwardAuthCookieDomain(func() (string, error) {
		var rows []models.Setting
		if err := manager.db.Where("key = ?", cookieDomainKey).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
			return "", err
		}
		return rows[0].Value, nil
	})
	return manager
}

// requireProtected checks that conf holds the access list, the WAF, the rate limit, the block decision, the removal of
// the sign-in cookie and the trusted proxy.
func requireProtected(t *testing.T, conf *Config) {
	t.Helper()
	require.NotNil(t, conf)
	raw, err := json.Marshal(conf)
	require.NoError(t, err)
	body := string(raw)
	require.Contains(t, body, securedHostClient, "access list")
	require.Contains(t, body, securedHostBlocked, "block decision")
	require.Contains(t, body, `"handler":"waf"`)
	require.Contains(t, body, `"handler":"rate_limit"`)
	require.Contains(t, body, gatewayCookieStrip, "sign-in cookie removal")
	require.Contains(t, conf.Apps.HTTP.Servers["charon_server"].TrustedProxies.Ranges, securedTrustedPeer+"/32")
}

// readTree returns the content of every file below dir, by path.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path) // #nosec G304 G122 -- test reads back its own temp directory
		files[path] = string(data)
		return readErr
	}))
	return files
}

// changeStoredConfig changes the host and the rule set, so a completed apply would load a new configuration, write a
// snapshot, write a rule set file and delete the old one.
func changeStoredConfig(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Model(&models.ProxyHost{}).Where("uuid = ?", "secured-host").Update("forward_port", 9191).Error)
	require.NoError(t, db.Model(&models.SecurityRuleSet{}).Where("uuid = ?", "rs-1").
		Update("content", testRuleSetContent+"\nSecRule ARGS \"@contains changed\" \"id:4242,deny\"").Error)
}

// unreadableCase makes one of the reads an apply depends on fail. want is the part of the error that names it.
type unreadableCase struct {
	name  string
	table string
	match func(tx *gorm.DB) bool
	setup func(t *testing.T, db *gorm.DB)
	want  string
}

func unreadableCases() []unreadableCase {
	setting := func(key string) unreadableCase {
		return unreadableCase{name: key, table: "settings", match: gormfault.VarIs(key), want: key}
	}
	legacyKey := setting(models.CerberusLegacySettingKey)
	legacyKey.setup = func(t *testing.T, db *gorm.DB) {
		t.Helper()
		// The legacy key is read only while the feature key is absent.
		require.NoError(t, db.Where("key = ?", models.CerberusFeatureSettingKey).Delete(&models.Setting{}).Error)
	}
	return []unreadableCase{
		{name: "default security row", table: "security_configs", want: "read security settings"},
		setting(models.CerberusFeatureSettingKey),
		legacyKey,
		setting(models.SecurityWAFEnabledSettingKey),
		setting(models.SecurityRateLimitEnabledSettingKey),
		setting(models.SecurityACLEnabledSettingKey),
		setting(models.CrowdSecEnabledSettingKey),
		{name: "every setting", table: "settings", want: "read security settings"},
		{name: "rule sets", table: "security_rule_sets", want: "read WAF rule sets"},
		{name: "security decisions", table: "security_decisions", want: "read security decisions"},
		{
			name: "sign-in cookie domain", table: "settings", match: gormfault.VarIs(cookieDomainKey),
			want: "read sign-in cookie domain",
		},
		{
			name: "trusted proxies", table: "settings", match: gormfault.VarIs(security.TrustedProxiesSettingKey),
			want: "read trusted proxies",
		},
	}
}

// TestManager_ApplyConfig_UnreadableSecurityKeepsRunningConfig: after one successful apply, an apply that cannot read a
// security setting returns an error that names it, loads nothing and leaves every file as it was.
func TestManager_ApplyConfig_UnreadableSecurityKeepsRunningConfig(t *testing.T) {
	for _, tc := range unreadableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := openSecuredHostDB(t)
			if tc.setup != nil {
				tc.setup(t, db)
			}
			dir := t.TempDir()
			client := &switchableCaddyClient{}
			manager := newSecuredManager(client, db, dir)
			require.NoError(t, manager.ApplyConfig(context.Background()))
			requireProtected(t, client.last)
			running, filesBefore := client.last, readTree(t, dir)
			require.NotEmpty(t, filesBefore)

			changeStoredConfig(t, db)
			gormfault.Inject(t, db, gormfault.Query, tc.table, tc.match)
			err := manager.ApplyConfig(context.Background())

			require.Error(t, err)
			assert.True(t, gormfault.IsInjected(err), "the read error is kept: %v", err)
			assert.ErrorContains(t, err, tc.want)
			assert.ErrorIs(t, err, ErrDatabaseUnreadable)
			assert.NotErrorIs(t, err, ErrRollbackFailed)
			assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
			assert.Same(t, running, client.last)
			assert.Equal(t, filesBefore, readTree(t, dir), "snapshots and rule set files stay as they were")
			_, applied := manager.LastAppliedReport()
			assert.True(t, applied, "the running configuration is still the applied one")
		})
	}
}

// TestManager_ApplyConfig_UnreadableSecurityAtStartLoadsLastSaved: before any apply succeeded in this process the proxy
// runs an empty configuration, so the last saved one is loaded and the apply still reports the failed read.
func TestManager_ApplyConfig_UnreadableSecurityAtStartLoadsLastSaved(t *testing.T) {
	for _, tc := range unreadableCases() {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := openSecuredHostDB(t)
			if tc.setup != nil {
				tc.setup(t, db)
			}
			dir := t.TempDir()
			require.NoError(t, newSecuredManager(&switchableCaddyClient{}, db, dir).ApplyConfig(context.Background()))
			filesBefore := readTree(t, dir)

			changeStoredConfig(t, db)
			gormfault.Inject(t, db, gormfault.Query, tc.table, tc.match)
			logs := captureLogs(t)
			client := &switchableCaddyClient{}
			restarted := newSecuredManager(client, db, dir)
			err := restarted.ApplyConfig(context.Background())

			require.Error(t, err)
			assert.True(t, gormfault.IsInjected(err), "the read error is kept: %v", err)
			assert.ErrorContains(t, err, tc.want)
			assert.ErrorIs(t, err, ErrDatabaseUnreadable)
			assert.NotErrorIs(t, err, ErrRollbackFailed)
			assert.Equal(t, 1, client.loads)
			requireProtected(t, client.last)
			assert.Equal(t, filesBefore, readTree(t, dir))
			assert.Contains(t, logs.String(), "the last saved proxy configuration is in use")
			_, applied := restarted.LastAppliedReport()
			assert.False(t, applied, "the saved configuration is not an apply of the current settings")
		})
	}
}

// TestManager_ApplyConfig_UnreadableSecurityAtStartWithoutSaved: with no saved configuration nothing is loaded. The
// error wraps ErrRollbackFailed, so a handler tries once more after it restored its change.
func TestManager_ApplyConfig_UnreadableSecurityAtStartWithoutSaved(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	failSettingsQueries(db)
	logs := captureLogs(t)
	dir := t.TempDir()
	client := &switchableCaddyClient{}

	err := newSecuredManager(client, db, dir).ApplyConfig(context.Background())

	require.ErrorIs(t, err, ErrRollbackFailed)
	assert.ErrorContains(t, err, "read security settings")
	assert.ErrorContains(t, err, "no snapshots available")
	assert.Zero(t, client.loads)
	assert.Empty(t, readTree(t, dir))
	assert.Contains(t, logs.String(), "no saved proxy configuration could be loaded")
}

// TestManager_ApplyConfig_UnreadableSecurityAtStartSavedRefused: a saved configuration the proxy refuses is reported
// together with the failed read.
func TestManager_ApplyConfig_UnreadableSecurityAtStartSavedRefused(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	dir := t.TempDir()
	require.NoError(t, newSecuredManager(&switchableCaddyClient{}, db, dir).ApplyConfig(context.Background()))
	failSettingsQueries(db)

	client := &switchableCaddyClient{loadErr: errors.New("refused by the proxy")}
	err := newSecuredManager(client, db, dir).ApplyConfig(context.Background())

	require.ErrorIs(t, err, ErrRollbackFailed)
	assert.ErrorContains(t, err, "read security settings")
	assert.ErrorContains(t, err, "refused by the proxy")
	assert.Equal(t, 1, client.loads)
}

// TestManager_ApplyConfig_ReadableAgainAppliesCurrentSettings: once the read works, the next apply builds the
// configuration from the current settings, whether the process kept its configuration or started on the saved one.
func TestManager_ApplyConfig_ReadableAgainAppliesCurrentSettings(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	dir := t.TempDir()
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, dir)
	require.NoError(t, manager.ApplyConfig(context.Background()))

	changeStoredConfig(t, db)
	unreadable := true
	gormfault.Inject(t, db, gormfault.Query, "settings", func(*gorm.DB) bool { return unreadable })
	require.Error(t, manager.ApplyConfig(context.Background()))
	restartedClient := &switchableCaddyClient{}
	restarted := newSecuredManager(restartedClient, db, dir)
	require.Error(t, restarted.ApplyConfig(context.Background()))

	unreadable = false
	for proxy, applied := range map[*Manager]*switchableCaddyClient{manager: client, restarted: restartedClient} {
		require.NoError(t, proxy.ApplyConfig(context.Background()))
		assert.Equal(t, 2, applied.loads)
		requireProtected(t, applied.last)
		raw, err := json.Marshal(applied.last)
		require.NoError(t, err)
		assert.Contains(t, string(raw), "upstream.internal:9191", "the changed host is in use")
	}
}

// TestManager_ApplyConfig_RepeatedRefusalAtStartLogsOnce: start-up tries an apply several times. Each try loads the
// saved configuration, and only the first one logs that it is in use.
func TestManager_ApplyConfig_RepeatedRefusalAtStartLogsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		saved bool
		want  string
	}{
		"saved configuration":    {saved: true, want: "the last saved proxy configuration is in use"},
		"no saved configuration": {want: "no saved proxy configuration could be loaded"},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := openSecuredHostDB(t)
			dir := t.TempDir()
			if tc.saved {
				require.NoError(t, newSecuredManager(&switchableCaddyClient{}, db, dir).ApplyConfig(context.Background()))
			}
			failSettingsQueries(db)
			logs := captureLogs(t)
			manager := newSecuredManager(&switchableCaddyClient{}, db, dir)
			for range 3 {
				require.ErrorIs(t, manager.ApplyConfig(context.Background()), ErrDatabaseUnreadable)
			}
			assert.Equal(t, 1, strings.Count(logs.String(), tc.want))
		})
	}
}

// TestManager_ApplyConfig_RefusedByProxyIsNotUnreadable: a configuration that Caddy refuses is no failed read.
func TestManager_ApplyConfig_RefusedByProxyIsNotUnreadable(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	client := &switchableCaddyClient{loadErr: errors.New("refused by the proxy")}
	err := newSecuredManager(client, db, t.TempDir()).ApplyConfig(context.Background())
	require.ErrorContains(t, err, "refused by the proxy")
	assert.NotErrorIs(t, err, ErrDatabaseUnreadable)
}

// TestManager_ApplyConfig_OtherFailedReadsAreUnreadable: the reads outside the security state use the same error.
func TestManager_ApplyConfig_OtherFailedReadsAreUnreadable(t *testing.T) {
	t.Run("proxy hosts", func(t *testing.T) {
		db, _ := openSecuredHostDB(t)
		gormfault.Inject(t, db, gormfault.Query, "proxy_hosts", nil)
		err := newSecuredManager(&switchableCaddyClient{}, db, t.TempDir()).ApplyConfig(context.Background())
		require.ErrorContains(t, err, "fetch proxy hosts")
		assert.ErrorIs(t, err, ErrDatabaseUnreadable)
	})
	t.Run("forward target check", func(t *testing.T) {
		db, _ := openSecuredHostDB(t)
		manager := newSecuredManager(&switchableCaddyClient{}, db, t.TempDir())
		manager.SetForwardTargetGuard(&recordingGuard{err: errors.New("store unavailable")})
		err := manager.ApplyConfig(context.Background())
		require.ErrorContains(t, err, "store unavailable")
		assert.ErrorIs(t, err, ErrDatabaseUnreadable)
	})
	t.Run("reserved ports", func(t *testing.T) {
		db, _ := openSecuredHostDB(t)
		client := &switchableCaddyClient{}
		manager := newSecuredManager(client, db, t.TempDir())
		manager.SetForwardTargetGuard(portGuard{err: errors.New("store unavailable")})
		manager.SetUpstreamResolver(testResolver)
		err := manager.ApplyConfig(context.Background())
		require.ErrorContains(t, err, "read reserved ports")
		assert.ErrorIs(t, err, ErrDatabaseUnreadable)
		assert.Zero(t, client.loads)
	})
}

// switchOff stores "false" for a module switch.
func switchOff(t *testing.T, db *gorm.DB, key string) {
	t.Helper()
	require.NoError(t, db.Model(&models.Setting{}).Where("key = ?", key).Update("value", "false").Error)
}

// TestManager_ApplyConfig_UnreadableRuleSetsWithWAFOff: while the WAF is off nothing uses the rule sets, so the apply
// carries on without them, says so once, and leaves the rule set files on disk.
func TestManager_ApplyConfig_UnreadableRuleSetsWithWAFOff(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	dir := t.TempDir()
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, dir)
	require.NoError(t, manager.ApplyConfig(context.Background()))
	ruleFiles := readTree(t, filepath.Join(dir, "coraza"))
	require.NotEmpty(t, ruleFiles)

	changeStoredConfig(t, db)
	switchOff(t, db, models.SecurityWAFEnabledSettingKey)
	switchOff(t, db, models.SecurityACLEnabledSettingKey)
	gormfault.Inject(t, db, gormfault.Query, "security_rule_sets", nil)
	logs := captureLogs(t)
	require.NoError(t, manager.ApplyConfig(context.Background()))

	assert.Equal(t, 2, client.loads)
	raw, err := json.Marshal(client.last)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "upstream.internal:9191", "the current settings are in use")
	assert.NotContains(t, string(raw), securedHostClient, "the access lists are switched off")
	assert.Equal(t, ruleFiles, readTree(t, filepath.Join(dir, "coraza")))
	assert.Equal(t, 1, strings.Count(logs.String(), "WAF rule sets could not be read"))
}

// TestManager_ApplyConfig_UnreadableRuleSetsNamedByHost: the WAF switch does not govern a WAF handler in a host's own
// advanced configuration. When an enabled host names a rule set there, the rule sets are needed with the WAF off too.
func TestManager_ApplyConfig_UnreadableRuleSetsNamedByHost(t *testing.T) {
	for name, tc := range map[string]struct {
		advanced string
		enabled  bool
		stops    bool
	}{
		"handler":              {advanced: `{"handler":"waf","ruleset_name":"owasp-crs"}`, enabled: true, stops: true},
		"list of handlers":     {advanced: `[{"handler":"waf","ruleset_name":"owasp-crs"}]`, enabled: true, stops: true},
		"disabled host":        {advanced: `{"handler":"waf","ruleset_name":"owasp-crs"}`},
		"no rule set is named": {advanced: `{"handler":"headers"}`, enabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := openSecuredHostDB(t)
			switchOff(t, db, models.SecurityWAFEnabledSettingKey)
			require.NoError(t, db.Model(&models.ProxyHost{}).Where("uuid = ?", "secured-host").
				Updates(map[string]any{"advanced_config": tc.advanced, "enabled": tc.enabled}).Error)
			client := &switchableCaddyClient{}
			manager := newSecuredManager(client, db, t.TempDir())
			require.NoError(t, manager.ApplyConfig(context.Background()))

			gormfault.Inject(t, db, gormfault.Query, "security_rule_sets", nil)
			err := manager.ApplyConfig(context.Background())

			if tc.stops {
				require.ErrorContains(t, err, "read WAF rule sets")
				assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 2, client.loads)
		})
	}
}

// TestManager_ApplyConfig_UnreadableDecisionsStopWithModulesOff: the stored decisions apply whatever the module
// switches say, so a failed read of them stops the apply while every module is off.
func TestManager_ApplyConfig_UnreadableDecisionsStopWithModulesOff(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	switchOff(t, db, models.CerberusFeatureSettingKey)
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, t.TempDir())
	require.NoError(t, manager.ApplyConfig(context.Background()))
	raw, err := json.Marshal(client.last)
	require.NoError(t, err)
	require.Contains(t, string(raw), securedHostBlocked)

	gormfault.Inject(t, db, gormfault.Query, "security_decisions", nil)
	require.ErrorContains(t, manager.ApplyConfig(context.Background()), "read security decisions")
	assert.Equal(t, 1, client.loads)
}

// TestManager_ApplyConfig_NoSettingsTableWithCookieSource: a missing settings table means no sign-in cookie domain is
// set, as it does for every other setting.
func TestManager_ApplyConfig_NoSettingsTableWithCookieSource(t *testing.T) {
	db := testutil.OpenMemoryDB(t, testutil.WithModels(
		&models.ProxyHost{}, &models.Location{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.AccessList{},
	))
	client := &switchableCaddyClient{}
	require.NoError(t, newSecuredManager(client, db, t.TempDir()).ApplyConfig(context.Background()))
	assert.Equal(t, 1, client.loads)
}

// damageTables closes db, overwrites the root page of each table in the database file, and opens the file again.
func damageTables(t *testing.T, db *gorm.DB, path string, tables ...string) *gorm.DB {
	t.Helper()
	var pageSize int64
	require.NoError(t, db.Raw("PRAGMA page_size").Scan(&pageSize).Error)
	offsets := make([]int64, 0, len(tables))
	for _, table := range tables {
		var rootPage int64
		query := db.Raw("SELECT rootpage FROM sqlite_master WHERE type = 'table' AND name = ?", table)
		require.NoError(t, query.Scan(&rootPage).Error)
		require.Greater(t, rootPage, int64(1), "root page of %s", table)
		offsets = append(offsets, (rootPage-1)*pageSize)
	}
	testutil.CloseDB(t, db)

	file, err := os.OpenFile(path, os.O_WRONLY, 0o600) // #nosec G304 -- database file the test created
	require.NoError(t, err)
	for _, offset := range offsets {
		_, err = file.WriteAt(bytes.Repeat([]byte{0xFF}, int(pageSize)), offset)
		require.NoError(t, err)
	}
	require.NoError(t, file.Close())
	return testutil.OpenFileDBAt(t, path)
}

// TestManager_ApplyConfig_DamagedDatabaseKeepsProtections uses real damage in the database file instead of an injected
// error: a running process keeps its configuration, and a started one loads the last saved one.
func TestManager_ApplyConfig_DamagedDatabaseKeepsProtections(t *testing.T) {
	for name, tables := range map[string][]string{
		"settings":         {"settings"},
		"security_configs": {"security_configs"},
		"both":             {"settings", "security_configs"},
		"rule sets":        {"security_rule_sets"},
		"decisions":        {"security_decisions"},
	} {
		t.Run(name, func(t *testing.T) {
			db, path := openSecuredHostDB(t)
			dir := t.TempDir()
			client := &switchableCaddyClient{}
			manager := newSecuredManager(client, db, dir)
			require.NoError(t, manager.ApplyConfig(context.Background()))
			filesBefore := readTree(t, dir)

			manager.db = damageTables(t, db, path, tables...)
			err := manager.ApplyConfig(context.Background())
			require.ErrorContains(t, err, "malformed")
			assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
			requireProtected(t, client.last)

			restartedClient := &switchableCaddyClient{}
			err = newSecuredManager(restartedClient, manager.db, dir).ApplyConfig(context.Background())
			require.ErrorContains(t, err, "malformed")
			assert.Equal(t, 1, restartedClient.loads)
			requireProtected(t, restartedClient.last)
			assert.Equal(t, filesBefore, readTree(t, dir))
		})
	}
}

// TestManager_ApplyConfig_MissingSecurityValuesFallBack: a missing table, a missing row and an absent key are not
// failed reads. The apply succeeds and the next source decides for every module: the row when there is one, else the
// static configuration.
func TestManager_ApplyConfig_MissingSecurityValuesFallBack(t *testing.T) {
	static := config.SecurityConfig{
		CerberusEnabled: true, WAFMode: "block", RateLimitMode: "enabled", ACLMode: "enabled", CrowdSecMode: "local",
	}
	allOn := moduleFlags{Cerberus: true, ACL: true, WAF: true, RateLimit: true, CrowdSec: true}
	hostTables := []any{
		&models.ProxyHost{}, &models.Location{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.AccessList{},
	}
	securityTables := []any{
		&models.Setting{}, &models.SecurityConfig{}, &models.SecurityRuleSet{}, &models.SecurityDecision{},
	}

	for _, tc := range []struct {
		name   string
		tables []any
		row    *models.SecurityConfig
		static config.SecurityConfig
		want   moduleFlags
	}{
		{name: "no tables, static on", static: static, want: allOn},
		{name: "no tables, static off", static: securedStatic, want: moduleFlags{Cerberus: true}},
		{name: "no rows, static on", tables: securityTables, static: static, want: allOn},
		{name: "no rows, static off", tables: securityTables, static: securedStatic, want: moduleFlags{Cerberus: true}},
		{
			name: "no keys, row on", tables: securityTables, static: securedStatic,
			row:  &models.SecurityConfig{Enabled: true, WAFMode: "block", RateLimitMode: "enabled", CrowdSecMode: "local"},
			want: moduleFlags{Cerberus: true, WAF: true, RateLimit: true, CrowdSec: true},
		},
		{
			name: "no keys, row off", tables: securityTables, static: static,
			row: &models.SecurityConfig{
				Enabled: true, WAFMode: "disabled", RateLimitMode: "disabled", CrowdSecMode: "disabled",
			},
			want: moduleFlags{Cerberus: true, ACL: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.OpenMemoryDB(t, testutil.WithModels(hostTables...), testutil.WithModels(tc.tables...))
			if tc.row != nil {
				tc.row.Name = models.DefaultSecurityConfigName
				require.NoError(t, db.Create(tc.row).Error)
			}
			client := &switchableCaddyClient{}
			manager := NewManager(client, db, t.TempDir(), "", false, tc.static)

			assert.Equal(t, tc.want, storedFlags(t, manager))
			require.NoError(t, manager.ApplyConfig(context.Background()))
			assert.Equal(t, 1, client.loads)
		})
	}
}

// TestManager_ApplyConfig_UnreadableTrustedProxiesKeepsBlockList: behind a trusted proxy the block list judges the
// visitor, not the proxy. When only the trust list cannot be read, nothing is loaded and the list keeps doing so.
func TestManager_ApplyConfig_UnreadableTrustedProxiesKeepsBlockList(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	require.NoError(t, db.Model(&models.AccessList{}).Where("uuid = ?", "acl-1").Updates(map[string]any{
		"type": "blacklist", "ip_rules": `[{"cidr":"192.0.2.0/24"}]`,
	}).Error)
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, t.TempDir())
	blockedVisitor := caddymatchtest.Probe{
		Addr: netip.MustParseAddr(securedTrustedPeer), Client: netip.MustParseAddr("192.0.2.44"),
	}
	requireBlocked := func() {
		t.Helper()
		ranges := client.last.Apps.HTTP.Servers["charon_server"].TrustedProxies.Ranges
		require.Contains(t, ranges, securedTrustedPeer+"/32", "the visitor address comes from the trusted proxy")
		raw, err := json.Marshal(client.last)
		require.NoError(t, err)
		require.True(t, caddymatchtest.HostRefuses(t, raw, "secured.example.com", blockedVisitor))
	}
	require.NoError(t, manager.ApplyConfig(context.Background()))
	requireBlocked()

	gormfault.Inject(t, db, gormfault.Query, "settings", gormfault.VarIs(security.TrustedProxiesSettingKey))
	err := manager.ApplyConfig(context.Background())

	require.ErrorContains(t, err, "read trusted proxies")
	assert.True(t, gormfault.IsInjected(err), "the read error is kept: %v", err)
	assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
	requireBlocked()
}

// TestManager_ApplyConfig_CookieDomainSource: without a source, or with an unset domain, no host removes the sign-in
// cookie. A set domain is read once per apply.
func TestManager_ApplyConfig_CookieDomainSource(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	apply := func(source func() (string, error)) string {
		client := &switchableCaddyClient{}
		manager := NewManager(client, db, t.TempDir(), "", false, securedStatic)
		if source != nil {
			manager.SetForwardAuthCookieDomain(source)
		}
		require.NoError(t, manager.ApplyConfig(context.Background()))
		raw, err := json.Marshal(client.last)
		require.NoError(t, err)
		return string(raw)
	}

	assert.NotContains(t, apply(nil), gatewayCookieStrip, "no source")
	assert.NotContains(t, apply(func() (string, error) { return "", nil }), gatewayCookieStrip, "domain not set")

	reads := 0
	conf := apply(func() (string, error) {
		reads++
		return "example.com", nil
	})
	assert.Contains(t, conf, gatewayCookieStrip)
	assert.Equal(t, 1, reads)
}
