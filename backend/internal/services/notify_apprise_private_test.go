package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// The Apprise save path uses the real network validator here: IP literals are answered without DNS.
func TestNormalizeAppriseSettings_PrivateServerWithSettingOffNamesTheSetting(t *testing.T) {
	for _, baseURL := range []string{"https://192.168.1.5", "http://192.168.1.5:8000", "http://[fd00::1]:8000"} {
		settings := &models.AppriseSettings{BaseURL: baseURL, ConfigKey: "charon"}
		_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{})
		requireValidationField(t, err, "apprise.base_url")
		assert.Equal(t, privateDestinationDisabledMessage, appriseMessageFor(err), baseURL)
	}
}

func TestNormalizeAppriseSettings_PrivateHTTPAcceptedWithSettingOn(t *testing.T) {
	settings := &models.AppriseSettings{BaseURL: "http://192.168.1.5:8000/", ConfigKey: "charon"}
	cfg, err := normalizeAppriseSettings(settings, notifyAddressPolicy{privateNetworks: true})
	require.NoError(t, err)
	assert.Equal(t, "http://192.168.1.5:8000", cfg.BaseURL)
}

func TestNormalizeAppriseSettings_PublicHTTPRefusedWithSettingOn(t *testing.T) {
	settings := &models.AppriseSettings{BaseURL: "http://1.1.1.1", ConfigKey: "charon"}
	_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{privateNetworks: true})
	requireValidationField(t, err, "apprise.base_url")
	assert.NotEqual(t, privateDestinationDisabledMessage, appriseMessageFor(err))
}

func TestNormalizeAppriseSettings_LinkLocalStaysRefusedWithSettingOn(t *testing.T) {
	settings := &models.AppriseSettings{BaseURL: "https://169.254.1.2", ConfigKey: "charon"}
	_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{privateNetworks: true})
	requireValidationField(t, err, "apprise.base_url")
	assert.NotEqual(t, privateDestinationDisabledMessage, appriseMessageFor(err))
}

func TestValidateAppriseBaseURLFunc_RealCheckBlocksPrivateAddressLiterals(t *testing.T) {
	require.Error(t, validateAppriseBaseURLFunc("https://169.254.1.2", notifyAddressPolicy{privateNetworks: true}))
}
