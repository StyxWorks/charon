package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// pingletMessageFor returns the message of the Pinglet validation error, or "" when err is not one.
func pingletMessageFor(err error) string {
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) {
		return validationErr.Message
	}
	return ""
}

// The Pinglet save path uses the real validator here: IP literals are answered without DNS.
func TestNormalizePingletSettings_PrivateServerWithSettingOffNamesTheSetting(t *testing.T) {
	for _, baseURL := range []string{"https://192.168.1.5", "http://192.168.1.5:8080", "http://[fd00::1]:8080"} {
		_, err := normalizePingletSettings(&models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: baseURL}, notifyAddressPolicy{})
		requireValidationField(t, err, "pinglet.base_url")
		assert.Equal(t, privateDestinationDisabledMessage, pingletMessageFor(err), "%s", baseURL)
	}
}

func TestNormalizePingletSettings_PrivateHTTPAcceptedWithSettingOn(t *testing.T) {
	cfg, err := normalizePingletSettings(&models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: "http://192.168.1.5:8080/"}, notifyAddressPolicy{privateNetworks: true})
	require.NoError(t, err)
	assert.Equal(t, "http://192.168.1.5:8080", cfg.BaseURL)
}

func TestNormalizePingletSettings_PublicHTTPRefusedWithSettingOn(t *testing.T) {
	_, err := normalizePingletSettings(&models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: "http://1.1.1.1"}, notifyAddressPolicy{privateNetworks: true})
	requireValidationField(t, err, "pinglet.base_url")
	assert.NotEqual(t, privateDestinationDisabledMessage, pingletMessageFor(err), "a public address is not a private-network case")
}

func TestNormalizePingletSettings_PublicHTTPWithSettingOffKeepsStructuralMessage(t *testing.T) {
	_, err := normalizePingletSettings(&models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: "http://1.1.1.1"}, notifyAddressPolicy{})
	requireValidationField(t, err, "pinglet.base_url")
	assert.Equal(t, "Server URL must be an HTTPS address with a host and no username, query or fragment", pingletMessageFor(err))
}

func TestNormalizePingletSettings_LinkLocalStaysRefusedWithSettingOn(t *testing.T) {
	_, err := normalizePingletSettings(&models.PingletSettings{Namespace: "acme", Topic: "alerts", BaseURL: "https://169.254.1.2"}, notifyAddressPolicy{privateNetworks: true})
	requireValidationField(t, err, "pinglet.base_url")
	assert.NotEqual(t, privateDestinationDisabledMessage, pingletMessageFor(err))
}
