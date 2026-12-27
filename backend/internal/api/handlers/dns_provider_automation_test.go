package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

func TestDNSProviderHandler_GetTypes_ReportsAutomaticCertificates(t *testing.T) {
	router, _ := setupDNSProviderTestRouter()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/dns-providers/types", http.NoBody))
	require.Equal(t, http.StatusOK, w.Code)

	var response struct {
		Types []struct {
			Type      string `json:"type"`
			Automatic *bool  `json:"supports_automatic_certificates"`
		} `json:"types"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	manual := map[string]bool{"manual": true, "script": true, "webhook": true}
	seen := 0
	for _, providerType := range response.Types {
		require.NotNil(t, providerType.Automatic, providerType.Type)
		require.Equal(t, !manual[providerType.Type], *providerType.Automatic, providerType.Type)
		if manual[providerType.Type] {
			seen++
		}
	}
	require.Equal(t, len(manual), seen)
}

func TestDNSProviderHandler_Get_ReturnsConfigIssue(t *testing.T) {
	router, service := setupDNSProviderTestRouter()
	service.On("Get", mock.Anything, uint(1)).Return(&models.DNSProvider{ID: 1, ConfigIssue: "left out", LastError: "test failed"}, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/dns-providers/1", http.NoBody))
	require.Equal(t, http.StatusOK, w.Code)

	var response map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, "left out", response["config_issue"])
	require.Equal(t, "test failed", response["last_error"])
}

// Both host handlers answer the refusal with 400 and the reason.
func TestHostWriteErrors_DNSProviderCannotAutomate(t *testing.T) {
	for name, respond := range map[string]func(*gin.Context, error){
		"proxy host": respondHostWriteError, "redirection host": respondRedirectionHostWriteError,
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			respond(c, services.ErrDNSProviderCannotAutomate)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.True(t, strings.Contains(w.Body.String(), "choose another DNS provider"), w.Body.String())
		})
	}
}
