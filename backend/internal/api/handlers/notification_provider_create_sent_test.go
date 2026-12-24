package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// Event-box keys as the create request names them. The five proxy/remote/domain/cert/uptime boxes default to true;
// the security boxes default to false.
var (
	defaultTrueEventKeys = []string{
		"notify_proxy_hosts",
		"notify_remote_servers",
		"notify_domains",
		"notify_certs",
		"notify_uptime",
	}
	defaultFalseEventKeys = []string{
		"notify_security_waf_blocks",
		"notify_security_acl_denies",
		"notify_security_rate_limit_hits",
		"notify_security_crowdsec_decisions",
	}
)

// postProviderBody posts a raw JSON create body and returns the decoded response object.
func postProviderBody(t *testing.T, r http.Handler, body map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, "/api/v1/notifications/providers", bytes.NewBuffer(raw))
	require.NoError(t, err)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

// TestNotificationProviderCreate_ExplicitFalseEventBoxesAreStoredAsSent describes E2.1: a create that sends every
// event box as false stores and returns false for every box, not the column default.
func TestNotificationProviderCreate_ExplicitFalseEventBoxesAreStoredAsSent(t *testing.T) {
	r, db := setupNotificationProviderTest(t)

	body := map[string]any{
		"name": "All Unticked",
		"type": "webhook",
		"url":  "https://93.184.216.34/hooks/charon",
	}
	for _, key := range append(append([]string{}, defaultTrueEventKeys...), defaultFalseEventKeys...) {
		body[key] = false
	}

	resp := postProviderBody(t, r, body)
	for _, key := range append(append([]string{}, defaultTrueEventKeys...), defaultFalseEventKeys...) {
		assert.Equal(t, false, resp[key], "response %s", key)
	}

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "name = ?", "All Unticked").Error)
	assert.False(t, stored.NotifyProxyHosts)
	assert.False(t, stored.NotifyRemoteServers)
	assert.False(t, stored.NotifyDomains)
	assert.False(t, stored.NotifyCerts)
	assert.False(t, stored.NotifyUptime)
	assert.False(t, stored.NotifySecurityWAFBlocks)
	assert.False(t, stored.NotifySecurityACLDenies)
	assert.False(t, stored.NotifySecurityRateLimitHits)
	assert.False(t, stored.NotifySecurityCrowdSecDecisions)
}

// TestNotificationProviderCreate_OmittedEventBoxesGetDefaults describes E2.1: an explicit false is stored as false, and
// a box the client omits keeps its column default.
func TestNotificationProviderCreate_OmittedEventBoxesGetDefaults(t *testing.T) {
	r, db := setupNotificationProviderTest(t)

	body := map[string]any{
		"name":                       "Partly Unticked",
		"type":                       "webhook",
		"url":                        "https://93.184.216.34/hooks/charon",
		"notify_proxy_hosts":         false,
		"notify_security_waf_blocks": true,
	}
	resp := postProviderBody(t, r, body)
	assert.Equal(t, false, resp["notify_proxy_hosts"])
	assert.Equal(t, true, resp["notify_security_waf_blocks"])
	// Omitted boxes take their defaults: true for the five general boxes, false for the security boxes.
	assert.Equal(t, true, resp["notify_remote_servers"])
	assert.Equal(t, true, resp["notify_uptime"])
	assert.Equal(t, false, resp["notify_security_acl_denies"])

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "name = ?", "Partly Unticked").Error)
	assert.False(t, stored.NotifyProxyHosts)
	assert.True(t, stored.NotifyRemoteServers)
	assert.True(t, stored.NotifyCerts)
	assert.True(t, stored.NotifyUptime)
	assert.True(t, stored.NotifySecurityWAFBlocks)
	assert.False(t, stored.NotifySecurityACLDenies)
}

// TestNotificationProviderCreate_MalformedBodyIsRejected describes the raw-body decode: a body that is not a JSON
// object is refused with 400 and nothing is stored.
func TestNotificationProviderCreate_MalformedBodyIsRejected(t *testing.T) {
	r, db := setupNotificationProviderTest(t)

	req, err := http.NewRequest(http.MethodPost, "/api/v1/notifications/providers", bytes.NewBufferString("[not json"))
	require.NoError(t, err)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var count int64
	require.NoError(t, db.Model(&models.NotificationProvider{}).Count(&count).Error)
	assert.Zero(t, count)
}
