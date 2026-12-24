package handlers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/services"
)

// Hermes v0.5.0 Pinglet errors that mean the saved settings or the template are wrong.
func TestClassifyProviderTestFailure_PingletSettingsErrorsAreValidation(t *testing.T) {
	messages := []string{
		"pinglet namespace is not configured",
		"pinglet namespace is invalid",
		"pinglet topic is not configured",
		"pinglet topic must be 1-32 characters of a-z, 0-9, '-' or '_', starting and ending with a letter or digit",
		"pinglet API key is not configured",
		`pinglet priority "LOUD" is not supported`,
		`pinglet level "bogus" is not supported`,
		"pinglet base URL is invalid",
		"pinglet base URL must not contain userinfo, a query or a fragment",
		`pinglet payload "priority" is not a supported value`,
		"pinglet payload must include a 'message' field",
		"invalid JSON payload: unexpected end of JSON input",
	}

	for _, message := range messages {
		code, category, text := classifyProviderTestFailure("pinglet", errors.New(message))
		assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code, message)
		assert.Equal(t, "validation", category, message)
		assert.Contains(t, text, "Pinglet settings are invalid", message)
		assert.NotContains(t, text, "LOUD", "the fixed message never echoes Hermes values")
		assert.NotContains(t, text, "bogus", "the fixed message never echoes Hermes values")
	}
}

// Transport failures come back wrapped with the same prefix, so they must keep their transport codes.
func TestClassifyProviderTestFailure_PingletTransportFailuresKeepTheirCodes(t *testing.T) {
	tests := []struct {
		message  string
		wantCode string
	}{
		{"failed to send pinglet notification: provider returned status 401", "PROVIDER_TEST_AUTH_REJECTED"},
		{"failed to send pinglet notification: provider returned status 404", "PROVIDER_TEST_ENDPOINT_NOT_FOUND"},
		{"failed to send pinglet notification: outbound request failed: dns lookup failed", "PROVIDER_TEST_DNS_FAILED"},
		{"failed to send pinglet notification: outbound request failed: connection refused", "PROVIDER_TEST_CONNECTION_REFUSED"},
	}

	for _, tt := range tests {
		code, _, _ := classifyProviderTestFailure("pinglet", errors.New(tt.message))
		assert.Equal(t, tt.wantCode, code, tt.message)
	}
}

func TestClassifyProviderTestFailure_PingletUnknownErrorsFallBackToGenericFailure(t *testing.T) {
	for _, message := range []string{
		"marshal pinglet payload: unsupported value",
		"failed to send pinglet notification: pinglet namespace is invalid",
	} {
		code, category, _ := classifyProviderTestFailure("pinglet", errors.New(message))
		assert.Equal(t, "PROVIDER_TEST_FAILED", code, message)
		assert.Equal(t, "dispatch", category, message)
	}
}

// Hermes returns "invalid json payload" for any provider whose rendered template is not valid JSON. Only Pinglet
// owns that message; other providers must not be told that Pinglet settings are wrong.
func TestClassifyProviderTestFailure_InvalidJSONPayloadIsPingletOnly(t *testing.T) {
	for _, providerType := range []string{"webhook", "gotify", "ntfy", "discord", "email"} {
		code, category, message := classifyProviderTestFailure(providerType, errors.New("invalid JSON payload: unexpected end of JSON input"))
		assert.Equal(t, "PROVIDER_TEST_FAILED", code, providerType)
		assert.Equal(t, "dispatch", category, providerType)
		assert.Equal(t, "Provider test failed", message, providerType)
		assert.NotContains(t, message, "Pinglet", providerType)
	}
}

// Stored types are not guaranteed lowercase, so the rule lookup normalizes the type before matching.
func TestClassifyProviderTestFailure_PingletTypeLookupIsCaseInsensitive(t *testing.T) {
	code, category, message := classifyProviderTestFailure("  Pinglet ", errors.New("invalid JSON payload: unexpected end of JSON input"))
	assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code)
	assert.Equal(t, "validation", category)
	assert.Contains(t, message, "Pinglet settings are invalid")
}

// A refused Pinglet template names Pinglet's own fields, not Apprise's.
func TestClassifyProviderTestFailure_PingletGuardRefusalNamesPingletFields(t *testing.T) {
	wrapped := fmt.Errorf("notify provider adapter: %w", services.ErrCustomTemplatePayloadRefused)
	code, category, text := classifyProviderTestFailure("pinglet", wrapped)
	assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code)
	assert.Equal(t, "validation", category)
	assert.Equal(t, "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value. Set a message, and a priority (silent, normal or urgent) and level (info, success, warning or error) only when you need them", text)
	assert.NotContains(t, text, "tag")
}
