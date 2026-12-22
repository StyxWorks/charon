package services

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// stubAppriseBaseURLValidator replaces the network check so unit tests never resolve DNS. It returns the
// slice of URLs the check was called with.
func stubAppriseBaseURLValidator(t *testing.T, result error) *[]string {
	t.Helper()
	var calls []string
	previous := validateAppriseBaseURLFunc
	validateAppriseBaseURLFunc = func(rawURL string, _ notifyAddressPolicy) error {
		calls = append(calls, rawURL)
		return result
	}
	t.Cleanup(func() { validateAppriseBaseURLFunc = previous })
	return &calls
}

func validAppriseSettings() *models.AppriseSettings {
	return &models.AppriseSettings{BaseURL: "http://apprise:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "markdown"}
}

func TestNormalizeAppriseSettings_StoresCanonicalForm(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	settings := &models.AppriseSettings{
		BaseURL:    "  http://apprise:8000/ ",
		ConfigKey:  " Charon_1 ",
		Tag:        " ops ",
		NotifyType: " Warning ",
		Format:     "MARKDOWN",
	}
	cfg, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.Equal(t, appriseServiceConfig{
		BaseURL:    "http://apprise:8000",
		ConfigKey:  "Charon_1",
		Tag:        "ops",
		NotifyType: "warning",
		Format:     "markdown",
	}, cfg)
}

func TestNormalizeAppriseSettings_NilSettingsNamesApprise(t *testing.T) {
	_, err := normalizeAppriseSettings(nil, notifyAddressPolicy{})
	requireValidationField(t, err, "apprise")
}

func TestNormalizeAppriseSettings_BlankBaseURLIsRequired(t *testing.T) {
	calls := stubAppriseBaseURLValidator(t, nil)
	for _, baseURL := range []string{"", "   "} {
		settings := validAppriseSettings()
		settings.BaseURL = baseURL
		_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
		requireValidationField(t, err, "apprise.base_url")
		assert.Equal(t, "Server URL is required", appriseMessageFor(err))
	}
	assert.Empty(t, *calls, "a blank URL never reaches the network check")
}

func TestNormalizeAppriseSettings_BaseURLStructuralAndNetworkRules(t *testing.T) {
	calls := stubAppriseBaseURLValidator(t, nil)
	_, err := normalizeAppriseSettings(&models.AppriseSettings{BaseURL: "http://apprise:8000?x=1", ConfigKey: "charon"}, notifyAddressPolicy{})
	requireValidationField(t, err, "apprise.base_url")
	assert.Empty(t, *calls, "a structurally invalid URL never reaches the network check")

	stubAppriseBaseURLValidator(t, errors.New("refused"))
	_, err = normalizeAppriseSettings(validAppriseSettings(), notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "apprise.base_url")
	assert.Equal(t, "Server URL could not be resolved or is not allowed", appriseMessageFor(err))
}

func TestNormalizeAppriseSettings_ConfigKeyRules(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	valid := strings.Repeat("a", 128)
	for _, key := range []string{"charon", "A-b_9", valid} {
		settings := validAppriseSettings()
		settings.ConfigKey = key
		_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
		require.NoError(t, err, key)
	}
	for _, key := range []string{"", "   ", "has space", "dot.key", "slash/key", strings.Repeat("a", 129), "ключ"} {
		settings := validAppriseSettings()
		settings.ConfigKey = key
		_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
		requireValidationField(t, err, "apprise.config_key")
		if key != "" {
			assert.NotContains(t, appriseMessageFor(err), key, "the message never echoes the value")
		}
	}
}

func TestNormalizeAppriseSettings_TagRules(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	settings := validAppriseSettings()
	settings.Tag = ""
	cfg, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.Empty(t, cfg.Tag, "a blank tag is optional")

	settings.Tag = "dev && (ops || !noisy)"
	cfg, err = normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.Equal(t, "dev && (ops || !noisy)", cfg.Tag, "tag expressions are passed verbatim")

	settings.Tag = strings.Repeat("t", appriseTagMaxLength)
	_, err = normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)

	settings.Tag = strings.Repeat("t", appriseTagMaxLength+1)
	_, err = normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "apprise.tag")

	settings.Tag = "ops\x00"
	_, err = normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "apprise.tag")
}

func TestNormalizeAppriseSettings_NotifyTypeAndFormatEnums(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	settings := validAppriseSettings()
	settings.NotifyType = "loud"
	_, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "apprise.notify_type")

	settings = validAppriseSettings()
	settings.Format = "pdf"
	_, err = normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "apprise.format")

	settings = validAppriseSettings()
	settings.NotifyType, settings.Format = "", ""
	cfg, err := normalizeAppriseSettings(settings, notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.Empty(t, cfg.NotifyType)
	assert.Empty(t, cfg.Format)
}

func TestAppriseDisplayURL_EscapesTheConfigKey(t *testing.T) {
	assert.Equal(t, "http://apprise:8000/notify/charon", appriseDisplayURL(appriseServiceConfig{BaseURL: "http://apprise:8000", ConfigKey: "charon"}))
	assert.Equal(t, "https://apprise.lan/notify/a%20b", appriseDisplayURL(appriseServiceConfig{BaseURL: "https://apprise.lan", ConfigKey: "a b"}))
}

func TestParseAppriseServiceConfig(t *testing.T) {
	cfg, err := parseAppriseServiceConfig(`{"base_url":"http://apprise:8000","config_key":"charon","tag":"ops","notify_type":"warning","format":"text"}`)
	require.NoError(t, err)
	assert.Equal(t, appriseServiceConfig{BaseURL: "http://apprise:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "text"}, cfg)

	_, err = parseAppriseServiceConfig("")
	require.Error(t, err, "empty config fails closed")
	_, err = parseAppriseServiceConfig("{not json")
	require.Error(t, err, "invalid JSON fails closed")
}

func TestAppriseSettingsView(t *testing.T) {
	view := AppriseSettingsView(`{"base_url":"http://apprise:8000","config_key":"charon","tag":"ops","notify_type":"warning","format":"text"}`)
	require.NotNil(t, view)
	assert.Equal(t, &models.AppriseSettings{BaseURL: "http://apprise:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "text"}, view)
	assert.False(t, view.ClearBasicAuth, "responses never set clear_basic_auth")
	assert.Nil(t, AppriseSettingsView("{not json"))
}

func TestParseAppriseBasicAuth(t *testing.T) {
	user, pass, err := parseAppriseBasicAuth("")
	require.NoError(t, err)
	assert.Empty(t, user)
	assert.Empty(t, pass)

	user, pass, err = parseAppriseBasicAuth("charon:s3cret pass")
	require.NoError(t, err)
	assert.Equal(t, "charon", user)
	assert.Equal(t, "s3cret pass", pass)

	_, pass, err = parseAppriseBasicAuth("charon:pa:ss")
	require.NoError(t, err)
	assert.Equal(t, "pa:ss", pass, "the split is on the first colon, so the password may contain colons")

	for _, token := range []string{
		"nocolon",
		":password",
		"user:",
		strings.Repeat("u", 129) + ":pass",
		"user:" + strings.Repeat("p", 257),
		"us\ter:pass",
		"user:pa\x01ss",
		"user :pass",
		"user: pass",
	} {
		_, _, err = parseAppriseBasicAuth(token)
		requireValidationField(t, err, "token")
	}

	_, _, err = parseAppriseBasicAuth("user:" + strings.Repeat("p", 256))
	require.NoError(t, err, "the 256-character password limit is inclusive")
	_, _, err = parseAppriseBasicAuth(strings.Repeat("u", 128) + ":pass")
	require.NoError(t, err, "the 128-character username limit is inclusive")
}

func TestParseAppriseBasicAuth_ErrorDoesNotEchoTheCredential(t *testing.T) {
	_, _, err := parseAppriseBasicAuth("supersecretuser")
	assert.NotContains(t, appriseMessageFor(err), "supersecretuser")
}

func TestValidateApprisePayload_AcceptsBodyAndAllowedKeys(t *testing.T) {
	require.NoError(t, validateApprisePayload(`{"body":"Preview"}`))
	require.NoError(t, validateApprisePayload(`{"body":"Preview","title":"T","type":"warning","format":"markdown","tag":"ops"}`))
}

func TestValidateApprisePayload_AcceptsTemplateObjects(t *testing.T) {
	require.NoError(t, validateApprisePayload(`{"body":"Preview","template":{}}`))
	require.NoError(t, validateApprisePayload(`{"body":"Preview","template":{"NAME":"value","OTHER":"x"}}`))
}

func TestValidateApprisePayload_RefusesTemplateThatIsNotAnObject(t *testing.T) {
	for _, rendered := range []string{
		`{"body":"x","template":null}`,
		`{"body":"x","template":"NAME=value"}`,
		`{"body":"x","template":["NAME"]}`,
		`{"body":"x","template":3}`,
		`{"body":"x","template":true}`,
	} {
		err := validateApprisePayload(rendered)
		requireValidationField(t, err, "config")
		assert.Equal(t, `Custom template field "template" must be an object of names and values`, appriseMessageFor(err), rendered)
	}
}

func TestValidateApprisePayload_RejectsNonObjectsAndMissingBody(t *testing.T) {
	for _, rendered := range []string{`not json`, `["body"]`, `null`, `{}`, `{"body":""}`, `{"body":3}`, `{"title":"x"}`} {
		requireValidationField(t, validateApprisePayload(rendered), "config")
	}
}

func TestValidateApprisePayload_RejectsDisallowedKeys(t *testing.T) {
	for _, rendered := range []string{
		`{"body":"x","urls":["json://evil"]}`,
		`{"body":"x","attach":"http://x/y"}`,
		`{"body":"x","\u0075rls":["json://evil"]}`,
		`{"body":"x","BODY2":"y"}`,
	} {
		err := validateApprisePayload(rendered)
		requireValidationField(t, err, "config")
		assert.Equal(t, "Custom template may only set body, title, type, format, tag and template", appriseMessageFor(err), rendered)
	}
}

func TestValidateApprisePayload_EnumsAreCaseSensitive(t *testing.T) {
	require.NoError(t, validateApprisePayload(`{"body":"x","type":"failure","format":"html"}`))
	requireValidationField(t, validateApprisePayload(`{"body":"x","type":"Warning"}`), "config")
	requireValidationField(t, validateApprisePayload(`{"body":"x","format":"MARKDOWN"}`), "config")
	requireValidationField(t, validateApprisePayload(`{"body":"x","type":7}`), "config")
}

func TestValidateAppriseTemplate_CanonicalizesTheSelector(t *testing.T) {
	cases := []struct {
		name     string
		template string
		config   string
		want     string
	}{
		{"blank with no config is minimal", "", "", "minimal"},
		{"blank with whitespace config is minimal", "  ", "   ", "minimal"},
		{"blank with a config is custom", "", `{"body":"x"}`, "custom"},
		{"upper-case minimal", " MINIMAL ", "", "minimal"},
		{"detailed passes through", "Detailed", "", "detailed"},
		{"custom passes through", "CUSTOM", `{"body":"x"}`, "custom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := models.NotificationProvider{Type: appriseProviderType, Template: tc.template, Config: tc.config}
			require.NoError(t, validateAppriseTemplate(&provider))
			assert.Equal(t, tc.want, provider.Template)
		})
	}
}

func TestValidateAppriseTemplate_RejectsUnknownSelector(t *testing.T) {
	provider := models.NotificationProvider{Type: appriseProviderType, Template: "bogus", Config: `{"body":"x"}`}
	err := validateAppriseTemplate(&provider)
	requireValidationField(t, err, "template")
	assert.Equal(t, "Template must be minimal, detailed or custom", appriseMessageFor(err))
}

func TestValidateAppriseTemplate_CustomNeedsANonBlankConfig(t *testing.T) {
	for _, config := range []string{"", "   "} {
		provider := models.NotificationProvider{Type: appriseProviderType, Template: "custom", Config: config}
		err := validateAppriseTemplate(&provider)
		requireValidationField(t, err, "config")
		assert.Equal(t, "Custom template is required when the template is custom", appriseMessageFor(err))
	}
}

func TestValidateAppriseTemplate_ChecksTheRenderedPayloadWhenHermesUsesIt(t *testing.T) {
	provider := models.NotificationProvider{Type: appriseProviderType, Template: "custom", Config: `{"body": {{toJSON .Message}}}`}
	require.NoError(t, validateAppriseTemplate(&provider))

	provider = models.NotificationProvider{Type: appriseProviderType, Template: "custom", Config: `{"urls": ["json://evil"], "body": "x"}`}
	requireValidationField(t, validateAppriseTemplate(&provider), "config")
	provider = models.NotificationProvider{Type: appriseProviderType, Template: "custom", Config: `{"body": {{toJSON .Message}`}
	require.Error(t, validateAppriseTemplate(&provider), "an unparseable template is rejected")
}

func TestValidateAppriseTemplate_MinimalIgnoresTheConfigText(t *testing.T) {
	// Hermes uses the built-in for minimal, so a config that would be rejected is not checked.
	provider := models.NotificationProvider{Type: appriseProviderType, Template: "minimal", Config: `{"urls": ["json://evil"]}`}
	require.NoError(t, validateAppriseTemplate(&provider))
	assert.Equal(t, "minimal", provider.Template)
}

func TestPrepareAppriseUpdate_ClearRemovesCredentialsOnly(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := storedAppriseProvider(t, "http://apprise:8000")
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
	provider.Apprise.BaseURL = "http://other:8000"
	provider.Apprise.ClearBasicAuth = true

	clearCredential, err := prepareAppriseUpdate(&provider, existing, false, "", notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.True(t, clearCredential, "a host change needs no re-entry when the credentials are being removed")
	assert.Contains(t, provider.ServiceConfig, "http://other:8000")
}

func TestPrepareAppriseUpdate_ClearAndNewTokenConflict(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := storedAppriseProvider(t, "http://apprise:8000")
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
	provider.Apprise.ClearBasicAuth = true

	_, err := prepareAppriseUpdate(&provider, existing, true, "user:pass", notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "token")
}

func TestPrepareAppriseUpdate_ReplacementTokenIsValidated(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := storedAppriseProvider(t, "http://apprise:8000")
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}

	clearCredential, err := prepareAppriseUpdate(&provider, existing, true, "user:pass", notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.False(t, clearCredential)

	_, err = prepareAppriseUpdate(&provider, existing, true, "nocolon", notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "token")
}

func TestPrepareAppriseUpdate_KeepsCredentialsWhenOriginUnchanged(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := storedAppriseProvider(t, "https://APPRISE.lan:443")
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
	provider.Apprise.BaseURL = "https://apprise.lan/"

	clearCredential, err := prepareAppriseUpdate(&provider, existing, false, "", notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.False(t, clearCredential)
}

func TestPrepareAppriseUpdate_OriginChangeRequiresReentry(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := storedAppriseProvider(t, "https://apprise.lan")
	for _, baseURL := range []string{"http://apprise.lan", "https://apprise.other", "https://apprise.lan:8443"} {
		provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
		provider.Apprise.BaseURL = baseURL
		_, err := prepareAppriseUpdate(&provider, existing, false, "", notifyAddressPolicy{envAllowHTTP: true, privateNetworks: true})
		requireValidationField(t, err, "token")
		assert.Equal(t, "Enter the Basic Auth credentials again, or remove them, when changing the server URL", appriseMessageFor(err), baseURL)
	}
}

func TestPrepareAppriseUpdate_UnreadableStoredConfigCountsAsChanged(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := models.NotificationProvider{Type: appriseProviderType, ServiceConfig: "{broken", TokenEnc: "sealed"}
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
	_, err := prepareAppriseUpdate(&provider, existing, false, "", notifyAddressPolicy{envAllowHTTP: true})
	requireValidationField(t, err, "token")
}

func TestPrepareAppriseUpdate_NoStoredCredentialsNeedsNoReentry(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	existing := models.NotificationProvider{Type: appriseProviderType, ServiceConfig: `{"base_url":"https://old.lan","config_key":"charon"}`}
	provider := models.NotificationProvider{Type: appriseProviderType, Apprise: validAppriseSettings()}
	provider.Apprise.BaseURL = "https://new.lan"
	clearCredential, err := prepareAppriseUpdate(&provider, existing, false, "", notifyAddressPolicy{envAllowHTTP: true})
	require.NoError(t, err)
	assert.False(t, clearCredential)
}

func TestPrepareAppriseUpdate_InvalidSettingsFailFirst(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	provider := models.NotificationProvider{Type: appriseProviderType}
	_, err := prepareAppriseUpdate(&provider, models.NotificationProvider{}, false, "", notifyAddressPolicy{})
	requireValidationField(t, err, "apprise")
}

func TestStoreAppriseSettings_WritesConfigAndDisplayURL(t *testing.T) {
	provider := models.NotificationProvider{Type: appriseProviderType, URL: "stale"}
	cfg := appriseServiceConfig{BaseURL: "http://apprise:8000", ConfigKey: "charon", Tag: "ops"}
	require.NoError(t, storeAppriseSettings(&provider, cfg))
	assert.Equal(t, "http://apprise:8000/notify/charon", provider.URL)
	assert.JSONEq(t, `{"base_url":"http://apprise:8000","config_key":"charon","tag":"ops"}`, provider.ServiceConfig)
}

// storedAppriseProvider returns a stored Apprise provider that has Basic Auth and the given base URL.
func storedAppriseProvider(t *testing.T, baseURL string) models.NotificationProvider {
	t.Helper()
	raw, err := json.Marshal(appriseServiceConfig{BaseURL: baseURL, ConfigKey: "charon"})
	require.NoError(t, err)
	return models.NotificationProvider{Type: appriseProviderType, ServiceConfig: string(raw), LegacyToken: "charon:pass"}
}

// appriseMessageFor returns the message of an Apprise validation error, or "" when err is not one.
func appriseMessageFor(err error) string {
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) {
		return validationErr.Message
	}
	return ""
}
