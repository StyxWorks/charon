package handlers_test

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestSettingsHandler_UpdateSMTPConfig_HostValidationAndTrim(t *testing.T) {
	handler, db := setupSettingsHandlerWithMail(t)

	router := newAdminRouter()
	router.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Next()
	})
	router.POST("/settings/smtp", handler.UpdateSMTPConfig)

	invalidHosts := []string{
		"   ",
		"smtp.example.com\r\nQUIT",
		"smtp example.com",
		"smtp.example.com/path",
		"[smtp.example.com]",
	}
	for _, host := range invalidHosts {
		body, _ := json.Marshal(map[string]any{
			"host":         host,
			"port":         587,
			"from_address": "noreply@example.com",
			"encryption":   "starttls",
		})
		req, _ := http.NewRequest("POST", "/settings/smtp", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code, "host=%q", host)
	}

	body, _ := json.Marshal(map[string]any{
		"host":         "  smtp.example.com  ",
		"port":         587,
		"from_address": "noreply@example.com",
		"encryption":   "starttls",
	})
	req, _ := http.NewRequest("POST", "/settings/smtp", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var stored models.Setting
	require.NoError(t, db.Where("key = ?", "smtp_host").First(&stored).Error)
	assert.Equal(t, "smtp.example.com", stored.Value)
}

func TestSettingsHandler_TestSMTPConfig_BlocksDisallowedDestinationsWithoutLeakingAddress(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		wantText string
	}{
		{name: "loopback", host: "127.0.0.1", wantText: "SMTP server address is not allowed"},
		{name: "metadata", host: "169.254.169.254", wantText: "SMTP server address is not allowed"},
		{name: "private_opt_in_off", host: "192.168.1.50", wantText: "Allow private network destinations"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CHARON_ENV", "production")
			handler, db := setupSettingsHandlerWithMail(t)
			db.Create(&models.Setting{Key: "smtp_host", Value: tc.host, Category: "smtp", Type: "string"})
			db.Create(&models.Setting{Key: "smtp_port", Value: "2525", Category: "smtp", Type: "number"})
			db.Create(&models.Setting{Key: "smtp_from_address", Value: "noreply@example.com", Category: "smtp", Type: "string"})
			db.Create(&models.Setting{Key: "smtp_encryption", Value: "none", Category: "smtp", Type: "string"})

			router := newAdminRouter()
			router.Use(func(c *gin.Context) {
				c.Set("role", "admin")
				c.Next()
			})
			router.POST("/settings/smtp/test", handler.TestSMTPConfig)

			req, _ := http.NewRequest("POST", "/settings/smtp/test", http.NoBody)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, http.StatusBadRequest, w.Code)
			var resp map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, false, resp["success"])
			errMsg, _ := resp["error"].(string)
			assert.Contains(t, errMsg, tc.wantText)
			assert.NotContains(t, errMsg, tc.host)
			assert.NotContains(t, errMsg, "2525")
		})
	}
}

func TestSettingsHandler_SendTestEmail_BlocksMetadataWithoutLeakingAddress(t *testing.T) {
	t.Setenv("CHARON_ENV", "production")
	handler, db := setupSettingsHandlerWithMail(t)
	db.Create(&models.Setting{Key: "smtp_host", Value: "169.254.169.254", Category: "smtp", Type: "string"})
	db.Create(&models.Setting{Key: "smtp_port", Value: "2525", Category: "smtp", Type: "number"})
	db.Create(&models.Setting{Key: "smtp_from_address", Value: "noreply@example.com", Category: "smtp", Type: "string"})
	db.Create(&models.Setting{Key: "smtp_encryption", Value: "none", Category: "smtp", Type: "string"})

	router := newAdminRouter()
	router.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Next()
	})
	router.POST("/settings/smtp/test-email", handler.SendTestEmail)

	body, _ := json.Marshal(map[string]string{"to": "test@example.com"})
	req, _ := http.NewRequest("POST", "/settings/smtp/test-email", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["success"])
	assert.Equal(t, "SMTP server address is not allowed", resp["error"])
}

func TestSettingsHandler_SanitizesSMTPDialErrors(t *testing.T) {
	t.Setenv("CHARON_ENV", "test")

	// Allocate and immediately close a local port so dialing gets connection refused.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	_, portStr, err := net.SplitHostPort(addr)
	require.NoError(t, err)

	handler, db := setupSettingsHandlerWithMail(t)
	db.Create(&models.Setting{Key: "smtp_host", Value: "127.0.0.1", Category: "smtp", Type: "string"})
	db.Create(&models.Setting{Key: "smtp_port", Value: portStr, Category: "smtp", Type: "number"})
	db.Create(&models.Setting{Key: "smtp_from_address", Value: "noreply@example.com", Category: "smtp", Type: "string"})
	db.Create(&models.Setting{Key: "smtp_encryption", Value: "none", Category: "smtp", Type: "string"})

	router := newAdminRouter()
	router.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Next()
	})
	router.POST("/settings/smtp/test", handler.TestSMTPConfig)
	router.POST("/settings/smtp/test-email", handler.SendTestEmail)

	// TestConnection
	req, _ := http.NewRequest("POST", "/settings/smtp/test", http.NoBody)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "127.0.0.1")
	assert.NotContains(t, w.Body.String(), portStr)
	assert.NotContains(t, w.Body.String(), "connection refused")
	assert.Contains(t, w.Body.String(), "Failed to connect to SMTP server")

	// SendTestEmail
	body, _ := json.Marshal(map[string]string{"to": "test@example.com"})
	req, _ = http.NewRequest("POST", "/settings/smtp/test-email", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "127.0.0.1")
	assert.NotContains(t, w.Body.String(), portStr)
	assert.NotContains(t, w.Body.String(), "connection refused")
	assert.Contains(t, w.Body.String(), "Failed to send test email")
}
