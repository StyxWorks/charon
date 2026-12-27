package handlers

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Gotify base URLs that Hermes rejects itself, before any request is sent. Each was answered as an invalid
// URL when the module's own validator rejected it, so Send Test must keep that answer.
func TestClassifyProviderTestFailure_GotifyBaseURLRejectionIsURLInvalid(t *testing.T) {
	messages := []string{
		"gotify base URL is invalid",
		"gotify base URL must not contain userinfo or a fragment",
	}

	for _, message := range messages {
		t.Run(message, func(t *testing.T) {
			code, category, text := classifyProviderTestFailure("gotify", errors.New(message))

			assert.Equal(t, "PROVIDER_TEST_URL_INVALID", code)
			assert.Equal(t, "validation", category)
			assert.Equal(t, "Provider URL is invalid or blocked. Verify the URL and try again", text)
		})
	}
}
