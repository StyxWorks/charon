package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// resetAllowedClient is the only address the access list of the host in these tests admits.
const resetAllowedClient = "203.0.113.7"

// resetProxyClient keeps the last configuration the proxy accepted.
type resetProxyClient struct{ running string }

func (c *resetProxyClient) Load(_ context.Context, conf *caddy.Config) error {
	raw, err := json.Marshal(conf)
	c.running = string(raw)
	return err
}

func (c *resetProxyClient) Ping(context.Context) error { return nil }

// resetReply is the body of a successful emergency reset.
type resetReply struct {
	Success         bool     `json:"success"`
	Message         string   `json:"message"`
	DisabledModules []string `json:"disabled_modules"`
	ProxyApplied    *bool    `json:"proxy_applied"`
}

// openResetDB opens a database with one host behind an access list and the WAF and the access lists switched on.
func openResetDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupEmergencyTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&models.ProxyHost{}, &models.Location{}, &models.AccessList{}, &models.SSLCertificate{}, &models.DNSProvider{},
		&models.SecurityHeaderProfile{}, &models.RedirectionHost{}, &models.CaddyConfig{}, &models.SecurityRuleSet{},
	))
	require.NoError(t, db.Create(&models.SecurityConfig{Name: models.DefaultSecurityConfigName, Enabled: true}).Error)
	for _, key := range []string{
		models.CerberusFeatureSettingKey, models.SecurityACLEnabledSettingKey, models.SecurityWAFEnabledSettingKey,
	} {
		setHandlerTestSetting(t, db, key, "true")
	}
	require.NoError(t, db.Create(&models.SecurityRuleSet{
		UUID: "rs-1", Name: "owasp-crs", Content: `SecRule ARGS "@contains x" "id:1,deny"`,
	}).Error)
	list := models.AccessList{
		UUID: "acl-1", Name: "office", Type: "whitelist", Enabled: true,
		IPRules: `[{"cidr":"` + resetAllowedClient + `/32"}]`,
	}
	require.NoError(t, db.Create(&list).Error)
	require.NoError(t, db.Create(&models.ProxyHost{
		UUID: "host-1", Name: "app", DomainNames: "app.example.com", ForwardScheme: "http", ForwardHost: "app.internal",
		ForwardPort: 8000, Enabled: true, AccessListID: &list.ID,
	}).Error)
	return db
}

// runResetRequest sends one authorized reset and returns its reply, the raw body and the last audit row.
func runResetRequest(
	t *testing.T, db *gorm.DB, handler *EmergencyHandler,
) (reply resetReply, body string, audit models.SecurityAudit) {
	t.Helper()
	const resetToken = "this-is-a-valid-emergency-token-with-32-chars-minimum"
	t.Setenv(EmergencyTokenEnvVar, resetToken)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/emergency/security-reset", http.NoBody)
	req.Header.Set(EmergencyTokenHeader, resetToken)
	w := httptest.NewRecorder()
	setupEmergencyRouter(handler).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	handler.securityService.Flush()
	require.NoError(t, db.Order("id desc").First(&audit).Error)
	return reply, w.Body.String(), audit
}

// TestEmergencySecurityReset_ReportsWhetherTheProxyWasUpdated: the reply, the audit entry and the log say whether the
// proxy took over the reset. Unreadable rule sets do not hold it up, because the reset switches the WAF off.
func TestEmergencySecurityReset_ReportsWhetherTheProxyWasUpdated(t *testing.T) {
	for name, tc := range map[string]struct {
		unreadable string
		applied    bool
	}{
		"everything is readable":     {applied: true},
		"rule sets are unreadable":   {unreadable: "security_rule_sets", applied: true},
		"decisions are not readable": {unreadable: "security_decisions"},
	} {
		t.Run(name, func(t *testing.T) {
			db := openResetDB(t)
			client := &resetProxyClient{}
			manager := caddy.NewManager(client, db, t.TempDir(), "", false, config.SecurityConfig{CerberusEnabled: true})
			require.NoError(t, manager.ApplyConfig(context.Background()))
			require.Contains(t, client.running, resetAllowedClient)
			if tc.unreadable != "" {
				gormfault.Inject(t, db, gormfault.Query, tc.unreadable, nil)
			}
			handler := NewEmergencyHandlerWithDeps(db, manager, nil)
			t.Cleanup(handler.Close)
			logs := captureLogs(t)

			reply, body, audit := runResetRequest(t, db, handler)

			assert.True(t, reply.Success)
			assert.Len(t, reply.DisabledModules, 4)
			require.NotNil(t, reply.ProxyApplied, "every successful reply says whether the proxy was updated")
			assert.Equal(t, tc.applied, *reply.ProxyApplied)
			assert.Equal(t, !tc.applied, strings.Contains(client.running, resetAllowedClient), "access list of the proxy")
			assert.NotContains(t, body, "injected", "the reply holds no error detail")
			if tc.applied {
				assert.Equal(t, "All security modules have been disabled. Please reconfigure security settings.", reply.Message)
				assert.Equal(t, "emergency_reset_success", audit.Action)
				assert.Contains(t, audit.Details, "result=success")
				assert.Contains(t, logs.String(), "EMERGENCY SECURITY RESET: All security modules disabled")
				return
			}
			assert.Equal(t, "The security modules are switched off in the settings, but the proxy could not be updated. "+
				"Existing restrictions may still apply. Check the server logs.", reply.Message)
			assert.Equal(t, "emergency_reset_proxy_not_updated", audit.Action)
			assert.Contains(t, audit.Details, "the proxy could not be updated")
			assert.Contains(t, audit.Details, "security.acl.enabled", "the audit entry names the switched-off modules")
			assert.NotContains(t, audit.Details, "result=success")
			assert.Contains(t, logs.String(), "the proxy could not be updated")
			assert.Contains(t, logs.String(), "read security decisions", "the log holds the reason")
			assert.NotContains(t, logs.String(), "All security modules disabled")
		})
	}
}

// TestEmergencySecurityReset_WithoutProxyManager: a handler that cannot reach the proxy does not say it was updated.
func TestEmergencySecurityReset_WithoutProxyManager(t *testing.T) {
	db := openResetDB(t)
	handler := NewEmergencyHandler(db)
	t.Cleanup(handler.Close)

	reply, _, audit := runResetRequest(t, db, handler)

	assert.True(t, reply.Success)
	require.NotNil(t, reply.ProxyApplied)
	assert.False(t, *reply.ProxyApplied)
	assert.Contains(t, reply.Message, "the proxy could not be updated")
	assert.Equal(t, "emergency_reset_proxy_not_updated", audit.Action)
}
