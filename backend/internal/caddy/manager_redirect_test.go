package caddy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// TestManager_ApplyConfig_NoRedirectionHostTable confirms ApplyConfig still
// works against a DB that has never migrated RedirectionHost (e.g. every
// pre-existing manager_test.go/manager_additional_test.go setup): a missing
// table reads as one without rows, not as an error.
func TestManager_ApplyConfig_NoRedirectionHostTable(t *testing.T) {
	caddyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer caddyServer.Close()

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}, &models.Location{}, &models.Setting{}, &models.CaddyConfig{}, &models.SSLCertificate{}))

	tmpDir := t.TempDir()
	client := newTestClient(t, caddyServer.URL)
	manager := NewManager(client, db, tmpDir, "", false, config.SecurityConfig{})

	require.NoError(t, db.Create(&models.ProxyHost{
		DomainNames: "example.com",
		ForwardHost: "127.0.0.1",
		ForwardPort: 8080,
	}).Error)

	assert.NoError(t, manager.ApplyConfig(context.Background()))
}

// TestManager_ApplyConfig_FetchesAndAppliesRedirectionHosts confirms
// ApplyConfig fetches RedirectionHost rows and passes them through to
// GenerateConfig, ending up in the applied Caddy config as a
// static_response route (docs/plans/archive/2026-09-23_redirection-hosts-1367_spec.md §4.2/§6).
func TestManager_ApplyConfig_FetchesAndAppliesRedirectionHosts(t *testing.T) {
	var capturedConfig Config
	caddyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/load" && r.Method == http.MethodPost {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&capturedConfig))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer caddyServer.Close()

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}, &models.Location{}, &models.Setting{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.RedirectionHost{}, &models.DNSProvider{}))

	tmpDir := t.TempDir()
	client := newTestClient(t, caddyServer.URL)
	manager := NewManager(client, db, tmpDir, "", false, config.SecurityConfig{})

	require.NoError(t, db.Create(&models.RedirectionHost{
		DomainNames: "old.example.com",
		TargetURL:   "https://new.example.com",
		StatusCode:  301,
		Enabled:     true,
	}).Error)

	require.NoError(t, manager.ApplyConfig(context.Background()))

	server := capturedConfig.Apps.HTTP.Servers["charon_server"]
	require.NotNil(t, server)
	require.NotEmpty(t, siteRoutes(server))
	assert.Equal(t, []string{"old.example.com"}, siteRoutes(server)[0].Match[0].Host)
	assert.Equal(t, "static_response", siteRoutes(server)[0].Handle[0]["handler"])

	var caddyConfig models.CaddyConfig
	require.NoError(t, db.First(&caddyConfig).Error)
	assert.True(t, caddyConfig.Success)
}

// TestManager_ApplyConfig_RedirectionHostsFetchError confirms ApplyConfig
// surfaces a wrapped "fetch redirection hosts" error (rather than silently
// proceeding with an empty/partial list) when the RedirectionHost table
// exists but the Preload("DNSProvider") query it runs against a row with a
// non-nil DNSProviderID fails — simulated here by dropping the DNS provider
// table out from under an already-inserted row.
func TestManager_ApplyConfig_RedirectionHostsFetchError(t *testing.T) {
	caddyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer caddyServer.Close()

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}, &models.Location{}, &models.Setting{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.RedirectionHost{}, &models.DNSProvider{}))

	provider := models.DNSProvider{UUID: "dns-fetch-err", Name: "Test DNS", ProviderType: "cloudflare"}
	require.NoError(t, db.Create(&provider).Error)

	require.NoError(t, db.Create(&models.RedirectionHost{
		DomainNames:   "fetcherr.example.com",
		TargetURL:     "https://target.example.com",
		StatusCode:    301,
		Enabled:       true,
		DNSProviderID: &provider.ID,
	}).Error)

	// Drop the DNS provider table AFTER inserting the row so
	// Preload("DNSProvider") has a non-nil foreign key to look up but no
	// table left to satisfy the lookup.
	require.NoError(t, db.Migrator().DropTable(&models.DNSProvider{}))

	tmpDir := t.TempDir()
	client := newTestClient(t, caddyServer.URL)
	manager := NewManager(client, db, tmpDir, "", false, config.SecurityConfig{})

	err := manager.ApplyConfig(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch redirection hosts")
}

// TestManager_ApplyConfig_UnreadableRedirectionHostsStopsApply: when the redirects cannot be read, the apply returns an
// error and the running configuration, which holds the redirect, stays in use.
func TestManager_ApplyConfig_UnreadableRedirectionHostsStopsApply(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	require.NoError(t, db.Create(&models.RedirectionHost{
		DomainNames: "old.example.com", TargetURL: "https://new.example.com", StatusCode: 301, Enabled: true,
	}).Error)
	dir := t.TempDir()
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, dir)
	require.NoError(t, manager.ApplyConfig(context.Background()))
	running, filesBefore := client.last, readTree(t, dir)
	require.NotEmpty(t, routesFor(running, "old.example.com"))

	changeStoredConfig(t, db)
	gormfault.FailTableLookups(t, db)
	gormfault.Inject(t, db, gormfault.Query, "redirection_hosts", nil)
	err := manager.ApplyConfig(context.Background())

	require.ErrorContains(t, err, "fetch redirection hosts")
	require.ErrorIs(t, err, ErrDatabaseUnreadable)
	assert.True(t, gormfault.IsInjected(err), "the read error is kept: %v", err)
	assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
	assert.Same(t, running, client.last)
	assert.Equal(t, filesBefore, readTree(t, dir))
}
