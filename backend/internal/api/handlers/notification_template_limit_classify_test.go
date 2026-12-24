package handlers

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/services"
)

// TestClassifyProviderTestFailure_TemplateOverLimit checks that a custom template refused for a rendering limit is
// answered with the limit message, whether the refusal is the send-time sentinel or the render error Hermes returns.
func TestClassifyProviderTestFailure_TemplateOverLimit(t *testing.T) {
	cases := map[string]error{
		"send-time sentinel": services.ErrCustomTemplateTooLarge,
		"render error":       errors.New("failed to execute template: rendered output exceeds maximum limit of 1048576 bytes"),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			code, category, message := classifyProviderTestFailure("webhook", err)
			assert.Equal(t, "PROVIDER_TEST_VALIDATION_FAILED", code)
			assert.Equal(t, "validation", category)
			assert.Equal(t, services.CustomTemplateLimitMessage, message)
		})
	}
}

// TestClassifyProviderTestFailure_DestinationReplyIsNotATemplateLimit checks that a destination's reply which repeats
// a limit message keeps its own status classification.
func TestClassifyProviderTestFailure_DestinationReplyIsNotATemplateLimit(t *testing.T) {
	err := errors.New("failed to send webhook: provider returned status 400: failed to execute template: rendered output exceeds maximum limit of 1048576 bytes")
	code, _, message := classifyProviderTestFailure("webhook", err)
	assert.NotEqual(t, services.CustomTemplateLimitMessage, message)
	assert.NotEqual(t, "PROVIDER_TEST_VALIDATION_FAILED", code)
}
