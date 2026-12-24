package handlers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/services"
)

// Hermes messages that come from an Apprise row's settings or rendered template. Each must answer with the
// Apprise settings message, never the generic failure and never a Hermes value.
func TestClassifyProviderTestFailure_AppriseSettingsErrorsAreValidation(t *testing.T) {
	messages := []string{
		"apprise base url is not configured",
		"apprise base url is invalid",
		"apprise base url must not contain userinfo, a query or a fragment",
		"apprise config key must be 1-128 characters of letters, digits, '_' or '-'",
		`apprise type "LOUD" is not supported`,
		`apprise format "pdf" is not supported`,
		`apprise payload "type" is not a supported value`,
		"apprise payload must include a 'body' field",
		"invalid JSON payload: unexpected end of JSON input",
	}

	for _, message := range messages {
		code, category, text := classifyProviderTestFailure("apprise", errors.New(message))
		assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code, message)
		assert.Equal(t, "validation", category, message)
		assert.Contains(t, text, "Apprise settings are invalid", message)
		assert.NotContains(t, text, "LOUD", "the fixed message never echoes Hermes values")
		assert.NotContains(t, text, "pdf", "the fixed message never echoes Hermes values")
	}
}

// Hermes names the disallowed key and lists the allowed ones, including template. The settings message must
// carry neither: the key can come from event text, so it is never echoed.
func TestClassifyProviderTestFailure_AppriseDisallowedPayloadKeyIsNotEchoed(t *testing.T) {
	message := `apprise payload key "attachment" is not allowed (allowed: body, title, type, format, tag, template)`
	code, category, text := classifyProviderTestFailure("apprise", errors.New(message))
	assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code)
	assert.Equal(t, "validation", category)
	assert.Contains(t, text, "Apprise settings are invalid")
	assert.NotContains(t, text, "attachment", "the disallowed key is never echoed")
	assert.NotContains(t, text, "allowed:", "Hermes's allowed-key list is never echoed")
}

// The stateless-mode guard has a colon after "apprise", so it must not match the settings prefix. Charon never
// sets urls, so this text should not occur; if it did, it is an internal error and stays generic.
func TestClassifyProviderTestFailure_AppriseStatelessGuardFallsBackToGeneric(t *testing.T) {
	code, category, message := classifyProviderTestFailure("apprise", errors.New("apprise: URLs must be non-empty when ConfigKey is not set (stateless mode)"))
	assert.Equal(t, "PROVIDER_TEST_FAILED", code)
	assert.Equal(t, "dispatch", category)
	assert.Equal(t, "Provider test failed", message)
}

// A guard refusal must win over the Apprise settings rule, even when the error is wrapped. Apprise gets its own
// field list. A type without one gets the generic template message, and never the Apprise settings message.
func TestClassifyProviderTestFailure_GuardRefusalGivesTheTemplateMessage(t *testing.T) {
	wrapped := fmt.Errorf("notify provider adapter: %w", services.ErrCustomTemplatePayloadRefused)
	for providerType, want := range map[string]string{
		"apprise": "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template",
		"Apprise": "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template",
		"webhook": "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value",
		"gotify":  "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value",
	} {
		code, category, message := classifyProviderTestFailure(providerType, wrapped)
		assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code, providerType)
		assert.Equal(t, "validation", category, providerType)
		assert.Equal(t, want, message, providerType)
		assert.NotContains(t, message, "Apprise settings are invalid", providerType)
	}
}

// Private-network refusals are checked before the guard, so a row that hits both still gets the private message.
func TestClassifyProviderTestFailure_PrivateDestinationBeatsGuardRefusal(t *testing.T) {
	both := errors.Join(services.ErrPrivateDestinationDisabled, services.ErrCustomTemplatePayloadRefused)
	code, _, _ := classifyProviderTestFailure("apprise", both)
	assert.Equal(t, "PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED", code)
}

// Credential-unreadable failures are checked before the guard too.
func TestClassifyProviderTestFailure_CredentialUnreadableBeatsGuardRefusal(t *testing.T) {
	both := errors.Join(services.ErrProviderCredentialUnreadable, services.ErrCustomTemplatePayloadRefused)
	code, _, _ := classifyProviderTestFailure("apprise", both)
	assert.Equal(t, "PROVIDER_CREDENTIAL_UNREADABLE", code)
}

func TestClassifyProviderTestFailure_AppriseStatusHints(t *testing.T) {
	tests := []struct {
		message     string
		wantCode    string
		wantMessage string
	}{
		{
			"failed to send apprise notification: provider returned status 404",
			"PROVIDER_TEST_ENDPOINT_NOT_FOUND",
			"Your Apprise server has no configuration saved under this key. Check the config key",
		},
		{
			"failed to send apprise notification: provider returned status 424",
			"PROVIDER_TEST_REMOTE_REJECTED",
			"Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag",
		},
	}

	for _, tt := range tests {
		code, _, message := classifyProviderTestFailure("apprise", errors.New(tt.message))
		assert.Equal(t, tt.wantCode, code, tt.message)
		assert.Equal(t, tt.wantMessage, message, tt.message)
	}
}

// 401 and 403 keep the generic auth message for Apprise.
func TestClassifyProviderTestFailure_AppriseAuthStatusesKeepGenericMessage(t *testing.T) {
	for _, status := range []string{"401", "403"} {
		message := "failed to send apprise notification: provider returned status " + status
		code, category, text := classifyProviderTestFailure("apprise", errors.New(message))
		assert.Equal(t, "PROVIDER_TEST_AUTH_REJECTED", code, status)
		assert.Equal(t, "dispatch", category, status)
		assert.Equal(t, "Provider rejected authentication. Verify your credentials", text, status)
	}
}

// The Apprise status hints apply only to Apprise rows. Other types keep their generic 404 and 424 messages.
func TestClassifyProviderTestFailure_AppriseStatusHintsAreTypeScoped(t *testing.T) {
	code, _, message := classifyProviderTestFailure("webhook", errors.New("provider returned status 404"))
	assert.Equal(t, "PROVIDER_TEST_ENDPOINT_NOT_FOUND", code)
	assert.Equal(t, "Provider endpoint was not found. Verify the provider URL path", message)

	code, _, message = classifyProviderTestFailure("gotify", errors.New("provider returned status 424"))
	assert.Equal(t, "PROVIDER_TEST_REMOTE_REJECTED", code)
	assert.Equal(t, "Provider rejected the test request (HTTP 424)", message)
}

// The Apprise type lookup is normalized like the Pinglet one.
func TestClassifyProviderTestFailure_AppriseTypeLookupIsCaseInsensitive(t *testing.T) {
	code, _, message := classifyProviderTestFailure("  Apprise ", errors.New("failed to send apprise notification: provider returned status 404"))
	assert.Equal(t, "PROVIDER_TEST_ENDPOINT_NOT_FOUND", code)
	assert.Contains(t, message, "Apprise server")
}
