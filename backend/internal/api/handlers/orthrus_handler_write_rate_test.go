package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/orthrus"
	"github.com/styxworks/charon/backend/internal/services"
)

// provisionWriteRateAgent provisions an agent through the handler and returns its UUID.
func provisionWriteRateAgent(t *testing.T, h *OrthrusHandler, name string) string {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/management/orthrus/agents",
		bytes.NewBufferString(`{"name":"`+name+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	h.Provision(c)
	require.Equal(t, http.StatusCreated, w.Code)
	var provisioned map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provisioned))
	return provisioned["agent"].(map[string]any)["uuid"].(string)
}

// patchAgentJSON sends a PATCH with the given JSON body and returns the recorder.
func patchAgentJSON(t *testing.T, h *OrthrusHandler, agentUUID, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPatch, "/management/orthrus/agents/"+agentUUID, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "uuid", Value: agentUUID}}
	h.Patch(c)
	return w
}

// writeRateAuditEntries returns the write-rate audit entries for one agent.
func writeRateAuditEntries(t *testing.T, securityService *services.SecurityService, agentUUID string) (entries []models.SecurityAudit, total int64) {
	t.Helper()
	securityService.Flush()
	var err error
	entries, total, err = securityService.ListAuditLogs(services.AuditLogFilter{
		EventCategory: "orthrus_write",
		ResourceUUID:  agentUUID,
	}, 1, 50)
	require.NoError(t, err)
	return entries, total
}

// TestOrthrusHandler_PatchAgent_WriteRateValid returns 200 with both stored values.
func TestOrthrusHandler_PatchAgent_WriteRateValid(t *testing.T) {
	h, _ := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-valid")

	w := patchAgentJSON(t, h, agentUUID, `{"write_rate_burst":50,"write_rate_per_minute":60}`)
	require.Equal(t, http.StatusOK, w.Code)
	var resp models.OrthrusAgent
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 50, resp.WriteRateBurst)
	assert.Equal(t, 60, resp.WriteRatePerMinute)
}

// TestOrthrusHandler_PatchAgent_WriteRateInvalid returns 400 with the fixed message and error code, and saves nothing.
func TestOrthrusHandler_PatchAgent_WriteRateInvalid(t *testing.T) {
	h, _ := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-invalid")

	w := patchAgentJSON(t, h, agentUUID, `{"name":"renamed-with-bad-rate","write_rate_burst":101}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "orthrus_write_rate_invalid", resp["error_code"])
	assert.Equal(t, "Write limits must be whole numbers: burst 1 to 100, and 1 to 120 requests per minute", resp["error"])

	w = patchAgentJSON(t, h, agentUUID, `{"write_rate_per_minute":0}`)
	require.Equal(t, http.StatusBadRequest, w.Code)

	stored, err := h.svc.Get(agentUUID)
	require.NoError(t, err)
	assert.Equal(t, "rate-invalid", stored.Name, "a rejected request saves none of its fields")
	assert.Equal(t, orthrus.DefaultWriteBurst, stored.WriteRateBurst)
	assert.Equal(t, orthrus.DefaultWritePerMinute, stored.WriteRatePerMinute)
}

// TestOrthrusHandler_PatchAgent_WriteRateNotAnInteger returns 400 from the request binding.
func TestOrthrusHandler_PatchAgent_WriteRateNotAnInteger(t *testing.T) {
	h, _ := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-not-int")

	w := patchAgentJSON(t, h, agentUUID, `{"write_rate_burst":"lots"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// TestOrthrusHandler_PatchAgent_WriteRateUnknownAgentIsNotFound returns 404 even when the rate is out of range.
func TestOrthrusHandler_PatchAgent_WriteRateUnknownAgentIsNotFound(t *testing.T) {
	h, _ := newOrthrusTestSetupWithSecurity(t)

	w := patchAgentJSON(t, h, "00000000-0000-0000-0000-000000000000", `{"write_rate_burst":500}`)
	require.Equal(t, http.StatusNotFound, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "agent not found", resp["error"])
}

// TestOrthrusHandler_PatchAgent_WriteRateChangeAudited writes one entry with the old and new values.
func TestOrthrusHandler_PatchAgent_WriteRateChangeAudited(t *testing.T) {
	h, securityService := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-audit")

	w := patchAgentJSON(t, h, agentUUID, `{"write_rate_burst":50,"write_rate_per_minute":60}`)
	require.Equal(t, http.StatusOK, w.Code)

	entries, total := writeRateAuditEntries(t, securityService, agentUUID)
	require.EqualValues(t, 1, total)
	assert.Equal(t, "orthrus_write_rate_changed", entries[0].Action)
	assert.Equal(t, "orthrus_write", entries[0].EventCategory)
	assert.Equal(t, agentUUID, entries[0].ResourceUUID)

	var details map[string]any
	require.NoError(t, json.Unmarshal([]byte(entries[0].Details), &details))
	assert.Equal(t, "rate-audit", details["agent_name"])
	assert.Equal(t, float64(orthrus.DefaultWriteBurst), details["old_burst"])
	assert.Equal(t, float64(50), details["new_burst"])
	assert.Equal(t, float64(orthrus.DefaultWritePerMinute), details["old_per_minute"])
	assert.Equal(t, float64(60), details["new_per_minute"])
}

// TestOrthrusHandler_PatchAgent_WriteRateUnchangedNotAudited writes no entry when the stored values are sent again.
func TestOrthrusHandler_PatchAgent_WriteRateUnchangedNotAudited(t *testing.T) {
	h, securityService := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-same")

	w := patchAgentJSON(t, h, agentUUID, `{"write_rate_burst":5,"write_rate_per_minute":30}`)
	require.Equal(t, http.StatusOK, w.Code)

	_, total := writeRateAuditEntries(t, securityService, agentUUID)
	assert.EqualValues(t, 0, total)
}

// TestOrthrusHandler_PatchAgent_WriteRateRejectedNotAudited writes no entry for a rejected change.
func TestOrthrusHandler_PatchAgent_WriteRateRejectedNotAudited(t *testing.T) {
	h, securityService := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-rejected")

	w := patchAgentJSON(t, h, agentUUID, `{"write_rate_burst":0}`)
	require.Equal(t, http.StatusBadRequest, w.Code)

	_, total := writeRateAuditEntries(t, securityService, agentUUID)
	assert.EqualValues(t, 0, total)
}

// TestOrthrusHandler_PatchAgent_WriteEnableAndRateWriteTwoEntries writes one entry per concern.
func TestOrthrusHandler_PatchAgent_WriteEnableAndRateWriteTwoEntries(t *testing.T) {
	h, securityService := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-and-enable")

	w := patchAgentJSON(t, h, agentUUID, `{"write_enabled":true,"write_rate_burst":20}`)
	require.Equal(t, http.StatusOK, w.Code)

	entries, total := writeRateAuditEntries(t, securityService, agentUUID)
	require.EqualValues(t, 2, total)
	actions := map[string]bool{}
	for _, e := range entries {
		actions[e.Action] = true
	}
	assert.True(t, actions["orthrus_write_enabled"])
	assert.True(t, actions["orthrus_write_rate_changed"])
}

// TestOrthrusHandler_GetProxyStatus_WriteRateConfiguredAndActive reports the stored limits, and the live limits only
// while the session is connected with write access.
func TestOrthrusHandler_GetProxyStatus_WriteRateConfiguredAndActive(t *testing.T) {
	h, _ := newOrthrusTestSetupWithSecurity(t)
	agentUUID := provisionWriteRateAgent(t, h, "rate-status")
	require.Equal(t, http.StatusOK, patchAgentJSON(t, h, agentUUID, `{"write_enabled":true,"write_rate_burst":50,"write_rate_per_minute":60}`).Code)

	getStatus := func() map[string]any {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/management/orthrus/agents/"+agentUUID+"/proxy-status", http.NoBody)
		c.Params = gin.Params{{Key: "uuid", Value: agentUUID}}
		h.GetProxyStatus(c)
		require.Equal(t, http.StatusOK, w.Code)
		var resp map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		return resp
	}

	offline := getStatus()
	assert.Equal(t, float64(50), offline["configured_write_rate_burst"])
	assert.Equal(t, float64(60), offline["configured_write_rate_per_minute"])
	assert.Equal(t, float64(0), offline["active_write_rate_burst"], "offline agents have no active limit")
	assert.Equal(t, float64(0), offline["active_write_rate_per_minute"], "offline agents have no active limit")

	h.SetProxyResolver(&mockProxyResolver{ok: true, status: orthrus.ExternalProxyStatus{
		Active: true, WriteEnabled: true, WriteRateBurst: 5, WriteRatePerMinute: 30,
	}})
	live := getStatus()
	assert.Equal(t, float64(5), live["active_write_rate_burst"], "the live session reports the limit it enforces")
	assert.Equal(t, float64(30), live["active_write_rate_per_minute"])
	assert.Equal(t, float64(50), live["configured_write_rate_burst"], "configured values come from the stored row")
}
