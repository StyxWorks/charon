package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
)

// stubProviderDestinationCheck replaces providerDestinationNetworkCheck for one test. It returns the URLs the stub
// was asked to check, so tests can assert what reached the network check.
func stubProviderDestinationCheck(t *testing.T, result error) *[]string {
	t.Helper()
	var checked []string
	original := providerDestinationNetworkCheck
	providerDestinationNetworkCheck = func(rawURL string, _ notifyAddressPolicy) error {
		checked = append(checked, rawURL)
		return result
	}
	t.Cleanup(func() { providerDestinationNetworkCheck = original })
	return &checked
}

func TestValidateProviderDestination_StructuralRefusalsSkipTheNetworkCheck(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "blank", raw: "  ", want: providerDestinationBlankMessage},
		{name: "no host", raw: "https:///hook", want: providerDestinationShapeMessage},
		{name: "no scheme", raw: "hooks.example.com/x", want: providerDestinationShapeMessage},
		{name: "userinfo", raw: "https://user:pw@example.com/hook", want: providerDestinationShapeMessage}, //nolint:gosec // G101: test fixture URL, not a credential
		{name: "fragment", raw: "https://93.184.216.34/hook#frag", want: providerDestinationFragmentMessage},
		{name: "token key", raw: "https://93.184.216.34/hook?token=x", want: providerDestinationCredentialQueryMessage},
		{name: "auth key", raw: "https://93.184.216.34/hook?auth=x", want: providerDestinationCredentialQueryMessage},
		{name: "apikey key", raw: "https://93.184.216.34/hook?apikey=x", want: providerDestinationCredentialQueryMessage},
		{name: "api_key key", raw: "https://93.184.216.34/hook?api_key=x", want: providerDestinationCredentialQueryMessage},
		{name: "credential key in other case", raw: "https://93.184.216.34/hook?API_KEY=x", want: providerDestinationCredentialQueryMessage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checked := stubProviderDestinationCheck(t, nil)

			err := validateProviderDestination(tt.raw, notifyAddressPolicy{})

			requireValidationField(t, err, providerURLField)
			var validationErr *ProviderValidationError
			require.ErrorAs(t, err, &validationErr)
			assert.Equal(t, tt.want, validationErr.Message)
			assert.Empty(t, *checked, "a structural refusal must not reach the network check")
		})
	}
}

func TestValidateProviderDestination_AcceptsQueryStringsWithoutCredentialKeys(t *testing.T) {
	checked := stubProviderDestinationCheck(t, nil)

	require.NoError(t, validateProviderDestination(" https://93.184.216.34/hook?room=alerts&format=json ", notifyAddressPolicy{}))
	assert.Equal(t, []string{"https://93.184.216.34/hook?room=alerts&format=json"}, *checked)
}

func TestValidateProviderDestination_NetworkFailureIsAGenericUrlError(t *testing.T) {
	stubProviderDestinationCheck(t, errors.New("lookup failed"))

	err := validateProviderDestination("https://93.184.216.34/hook", notifyAddressPolicy{})

	requireValidationField(t, err, providerURLField)
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, providerDestinationRefusedMessage, validationErr.Message)
}

// stubPrivateAddressRefusal makes the network check refuse every address unless the private-network setting is on,
// as the real check does for private addresses.
func stubPrivateAddressRefusal(t *testing.T) {
	t.Helper()
	original := providerDestinationNetworkCheck
	providerDestinationNetworkCheck = func(_ string, policy notifyAddressPolicy) error {
		if policy.privateNetworks {
			return nil
		}
		return errors.New("private address")
	}
	t.Cleanup(func() { providerDestinationNetworkCheck = original })
}

// A private address refused only because the opt-in is off names the private-network setting (E2.5).
func TestValidateProviderDestination_PrivateRefusalNamesTheSetting(t *testing.T) {
	stubPrivateAddressRefusal(t)

	err := validateProviderDestination("https://10.1.2.3/hook", notifyAddressPolicy{})

	requireValidationField(t, err, providerURLField)
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, privateDestinationDisabledMessage, validationErr.Message)
}

func TestValidateProviderDestination_PrivateAddressAllowedWhenOptedIn(t *testing.T) {
	stubProviderDestinationCheck(t, nil)

	require.NoError(t, validateProviderDestination("https://10.1.2.3/hook", notifyAddressPolicy{privateNetworks: true}))
}

func TestValidateProviderDestination_PlainHTTPToPrivateHostNamesTheSettingWhenOff(t *testing.T) {
	stubPrivateAddressRefusal(t)

	err := validateProviderDestination("http://10.1.2.3/hook", notifyAddressPolicy{})

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, privateDestinationDisabledMessage, validationErr.Message)
}

func TestProviderChecksDestinationOnSave(t *testing.T) {
	for _, providerType := range []string{"webhook", "gotify", "ntfy", " Gotify "} {
		assert.True(t, providerChecksDestinationOnSave(providerType), providerType)
	}
	for _, providerType := range []string{"pinglet", "apprise", "telegram", "slack", "pushover", "webpush", "discord", "email"} {
		assert.False(t, providerChecksDestinationOnSave(providerType), providerType)
	}
}

func newDestinationTestService(t *testing.T) (*NotificationService, *models.NotificationProvider) {
	t.Helper()
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{
		Name: "hook", Type: "webhook", URL: "https://93.184.216.34/hook", Template: "minimal", Enabled: true,
	}
	require.NoError(t, svc.CreateProvider(&provider))
	return svc, &provider
}

func TestCreateProvider_ChecksAddressOfAddressBasedTypes(t *testing.T) {
	for _, providerType := range []string{"webhook", "gotify", "ntfy"} {
		t.Run(providerType, func(t *testing.T) {
			checked := stubProviderDestinationCheck(t, errors.New("lookup failed"))
			svc := NewNotificationService(setupNotificationTestDB(t), nil)
			provider := models.NotificationProvider{
				Name: "hook", Type: providerType, URL: "https://charon-destination.invalid/hook", Template: "minimal", Enabled: true,
			}

			requireValidationField(t, svc.CreateProvider(&provider), providerURLField)
			assert.Contains(t, *checked, "https://charon-destination.invalid/hook")
		})
	}
}

func TestCreateProvider_BlankAddressIsAUrlFieldError(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "hook", Type: "gotify", URL: "  ", Template: "minimal", Enabled: true}

	requireValidationField(t, svc.CreateProvider(&provider), providerURLField)
}

// An update that leaves the address unchanged is not re-checked, so a provider whose address has since become
// refused can still be renamed or switched off (E2.4).
func TestUpdateProvider_UnchangedAddressIsNotRechecked(t *testing.T) {
	svc, provider := newDestinationTestService(t)
	checked := stubProviderDestinationCheck(t, errors.New("now unreachable"))

	provider.Name = "renamed"
	provider.Enabled = false
	require.NoError(t, svc.UpdateProvider(provider))

	assert.Empty(t, *checked)
	var stored models.NotificationProvider
	require.NoError(t, svc.DB.First(&stored, "id = ?", provider.ID).Error)
	assert.Equal(t, "renamed", stored.Name)
}

func TestUpdateProvider_ChangedAddressIsChecked(t *testing.T) {
	svc, provider := newDestinationTestService(t)
	checked := stubProviderDestinationCheck(t, errors.New("lookup failed"))

	provider.URL = "https://charon-destination.invalid/hook"
	requireValidationField(t, svc.UpdateProvider(provider), providerURLField)

	assert.Contains(t, *checked, "https://charon-destination.invalid/hook")
	var stored models.NotificationProvider
	require.NoError(t, svc.DB.First(&stored, "id = ?", provider.ID).Error)
	assert.Equal(t, "https://93.184.216.34/hook", stored.URL, "a refused address must not be stored")
}

// Pinglet and Apprise keep their own save-time checks and never reach the address check added for webhook, Gotify
// and ntfy.
func TestCreateProvider_PingletDoesNotUseTheDestinationCheck(t *testing.T) {
	checked := stubProviderDestinationCheck(t, errors.New("must not be called"))
	stubPingletBaseURLValidator(t, nil)
	svc := NewNotificationService(setupNotificationTestDB(t), nil, WithSecretCipher(storedSecretCipher(t)))

	provider := pingletProviderInput("alerts")
	require.NoError(t, svc.CreateProvider(&provider))

	assert.Empty(t, *checked)
}

func TestValidateProviderDestination_PublicPlainHTTPIsRefused(t *testing.T) {
	stubProviderDestinationCheck(t, nil)

	err := validateProviderDestination("http://example.com/hook", notifyAddressPolicy{})

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, providerDestinationSchemeMessage, validationErr.Message)
}
