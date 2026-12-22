package services

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type urlOriginVector struct {
	Input  string `json:"input"`
	Origin string `json:"origin"`
}

func TestURLOrigin_Vectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/url_origin_vectors.json")
	require.NoError(t, err)

	var rows []urlOriginVector
	require.NoError(t, json.Unmarshal(raw, &rows))
	require.NotEmpty(t, rows)

	for _, row := range rows {
		assert.Equal(t, row.Origin, urlOrigin(row.Input), "input %q", row.Input)
	}
}

// stubBaseURLValidator fails unless the policy allows private networks, which is enough to drive every
// branch of normalizeProviderBaseURL without DNS.
func stubBaseURLValidator(t *testing.T, failure error) func(string, notifyAddressPolicy) error {
	t.Helper()
	return func(_ string, policy notifyAddressPolicy) error {
		if failure != nil {
			return failure
		}
		if policy.privateNetworks {
			return nil
		}
		return errors.New("not allowed")
	}
}

func TestNormalizeProviderBaseURL_Blank(t *testing.T) {
	validate := func(string, notifyAddressPolicy) error {
		t.Fatal("validate must not run for blank input")
		return nil
	}
	got, err := normalizeProviderBaseURL("   ", notifyAddressPolicy{}, "svc.base_url", validate)
	require.NoError(t, err)
	assert.Equal(t, "", got)
}

func TestNormalizeProviderBaseURL_TrimsTrailingSlash(t *testing.T) {
	var seen string
	validate := func(raw string, _ notifyAddressPolicy) error {
		seen = raw
		return nil
	}
	got, err := normalizeProviderBaseURL(" https://srv.example/ ", notifyAddressPolicy{}, "svc.base_url", validate)
	require.NoError(t, err)
	assert.Equal(t, "https://srv.example", got)
	assert.Equal(t, "https://srv.example", seen, "validate receives the normalized URL")
}

func TestNormalizeProviderBaseURL_ShapeErrors(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		policy  notifyAddressPolicy
		message string
	}{
		{"plain http without opt-in", "http://srv.example", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"unparseable", "https://[::1", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"no host", "https:///path", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"user info", "https://user@srv.example", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"query", "https://srv.example?x=1", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"fragment", "https://srv.example#x", notifyAddressPolicy{}, "Server URL must be an HTTPS address with a host and no username, query or fragment"},
		{"ftp scheme with http possible", "ftp://srv.example", notifyAddressPolicy{envAllowHTTP: true}, "Server URL must be an http or https address with a host and no username, query or fragment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The network check refuses everything, so a structural error is the only way to pass.
			validate := stubBaseURLValidator(t, errors.New("network check refused"))
			_, err := normalizeProviderBaseURL(tt.raw, tt.policy, "svc.base_url", validate)
			var pve *ProviderValidationError
			require.True(t, errors.As(err, &pve))
			assert.Equal(t, "svc.base_url", pve.Field)
			assert.Equal(t, tt.message, pve.Message)
		})
	}
}

func TestNormalizeProviderBaseURL_HTTPAllowedByPolicy(t *testing.T) {
	allowAll := func(string, notifyAddressPolicy) error { return nil }
	got, err := normalizeProviderBaseURL("http://srv.example/", notifyAddressPolicy{envAllowHTTP: true}, "svc.base_url", allowAll)
	require.NoError(t, err)
	assert.Equal(t, "http://srv.example", got)
}

func TestNormalizeProviderBaseURL_NetworkFailure(t *testing.T) {
	cause := errors.New("dns lookup failed")
	_, err := normalizeProviderBaseURL("https://srv.example", notifyAddressPolicy{}, "svc.base_url", stubBaseURLValidator(t, cause))
	var pve *ProviderValidationError
	require.True(t, errors.As(err, &pve))
	assert.Equal(t, "svc.base_url", pve.Field)
	assert.Equal(t, "Server URL could not be resolved or is not allowed", pve.Message)
	assert.ErrorIs(t, err, cause)
}

func TestNormalizeProviderBaseURL_PrivateDisabledMessage(t *testing.T) {
	// The public policy refuses a private host, and the widened policy accepts it: the opt-in is off.
	validate := stubBaseURLValidator(t, nil)
	_, err := normalizeProviderBaseURL("https://10.0.0.5:8443", notifyAddressPolicy{}, "svc.base_url", validate)
	var pve *ProviderValidationError
	require.True(t, errors.As(err, &pve))
	assert.Equal(t, privateDestinationDisabledMessage, pve.Message)

	// Plain HTTP to a private host with the opt-in off also names the setting.
	_, err = normalizeProviderBaseURL("http://10.0.0.5", notifyAddressPolicy{}, "svc.base_url", validate)
	require.True(t, errors.As(err, &pve))
	assert.Equal(t, privateDestinationDisabledMessage, pve.Message)
}

func TestNormalizeProviderBaseURL_PrivateAllowed(t *testing.T) {
	got, err := normalizeProviderBaseURL("https://10.0.0.5", notifyAddressPolicy{privateNetworks: true}, "svc.base_url", stubBaseURLValidator(t, nil))
	require.NoError(t, err)
	assert.Equal(t, "https://10.0.0.5", got)
}

func TestNormalizeConfiguredEnum(t *testing.T) {
	allowed := map[string]bool{"info": true, "error": true}

	got, ok := normalizeConfiguredEnum("  INFO ", allowed)
	assert.True(t, ok)
	assert.Equal(t, "info", got)

	got, ok = normalizeConfiguredEnum("", allowed)
	assert.True(t, ok, "empty means not set and is valid")
	assert.Equal(t, "", got)

	got, ok = normalizeConfiguredEnum("loud", allowed)
	assert.False(t, ok)
	assert.Equal(t, "", got)
}

func TestPayloadEnumValid(t *testing.T) {
	allowed := map[string]bool{"info": true}

	assert.True(t, payloadEnumValid(map[string]any{}, "level", allowed), "absent key is valid")
	assert.True(t, payloadEnumValid(map[string]any{"level": "info"}, "level", allowed))
	assert.False(t, payloadEnumValid(map[string]any{"level": "INFO"}, "level", allowed), "payload values match exactly")
	assert.False(t, payloadEnumValid(map[string]any{"level": 1}, "level", allowed), "non-string is invalid")
}

func TestHasNonEmptyStringField(t *testing.T) {
	assert.True(t, hasNonEmptyStringField(map[string]any{"message": "hi"}, "message"))
	assert.False(t, hasNonEmptyStringField(map[string]any{"message": ""}, "message"))
	assert.False(t, hasNonEmptyStringField(map[string]any{"message": 3}, "message"))
	assert.False(t, hasNonEmptyStringField(map[string]any{}, "message"))
}

func TestPreviewStringField(t *testing.T) {
	assert.Equal(t, "Disk", previewStringField(map[string]any{"Title": "Disk"}, "Title"))
	assert.Equal(t, "", previewStringField(map[string]any{"Title": 7}, "Title"))
	assert.Equal(t, "", previewStringField(map[string]any{}, "Title"))
}

type typedTestConfig struct {
	Namespace string `json:"namespace"`
	Topic     string `json:"topic"`
}

func TestParseTypedServiceConfig(t *testing.T) {
	_, err := parseTypedServiceConfig[typedTestConfig]("", "widget")
	require.Error(t, err)
	assert.Equal(t, "widget service config is empty", err.Error())

	_, err = parseTypedServiceConfig[typedTestConfig]("  \n", "widget")
	require.Error(t, err)

	_, err = parseTypedServiceConfig[typedTestConfig]("{not json", "widget")
	require.Error(t, err)
	assert.ErrorContains(t, err, "parse widget service config")

	cfg, err := parseTypedServiceConfig[typedTestConfig](`{"namespace":"acme","topic":"alerts"}`, "widget")
	require.NoError(t, err)
	assert.Equal(t, typedTestConfig{Namespace: "acme", Topic: "alerts"}, cfg)
}

func TestHermesUsesCustomTemplate(t *testing.T) {
	cases := []struct {
		name           string
		selector       string
		customTemplate string
		want           bool
	}{
		{"minimal ignores a custom template", "minimal", `{"body":"x"}`, false},
		{"minimal with surrounding space and case", " Minimal ", `{"body":"x"}`, false},
		{"detailed ignores a custom template", "detailed", `{"body":"x"}`, false},
		{"upper-case detailed ignores a custom template", "DETAILED", `{"body":"x"}`, false},
		{"custom with surrounding space and case", " Custom ", `{}`, true},
		{"custom with a template", "custom", `{"body":"x"}`, true},
		{"blank selector with a template", "", `{"body":"x"}`, true},
		{"unrecognised selector with a template", "bogus", `{"body":"x"}`, true},
		{"minimal with no template", "minimal", "", false},
		{"custom with no template", "custom", "", false},
		{"blank selector with no template", "", "", false},
		{"unrecognised selector with no template", "bogus", "", false},
		{"whitespace-only template with a blank selector", "", "   ", true},
		{"whitespace-only template with a custom selector", "custom", " \t ", true},
		{"whitespace-only template with an unrecognised selector", "bogus", "   ", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, hermesUsesCustomTemplate(tc.selector, tc.customTemplate))
		})
	}
}
