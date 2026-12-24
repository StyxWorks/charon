package handlers

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/services"
)

// webPushSendFailure builds the error a Web Push test send returns when the push service answered with status.
func webPushSendFailure(status int) error {
	return fmt.Errorf("web push test reached no device: %w", fmt.Errorf("failed to send web push: provider returned status %d", status))
}

func TestClassifyProviderTestFailure_WebPushGoneAsksToEnablePushAgain(t *testing.T) {
	for _, status := range []int{404, 410} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			code, category, message := classifyProviderTestFailure("webpush", webPushSendFailure(status))

			assert.Equal(t, "PROVIDER_TEST_SUBSCRIPTION_GONE", code)
			assert.Equal(t, "dispatch", category)
			assert.Contains(t, message, "removed")
			assert.Contains(t, message, "Enable push on this device again")
		})
	}
}

func TestClassifyProviderTestFailure_WebPushAuthRejectedDoesNotAskForCredentials(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			code, _, message := classifyProviderTestFailure("webpush", webPushSendFailure(status))

			assert.Equal(t, "PROVIDER_TEST_AUTH_REJECTED", code)
			assert.NotContains(t, message, "credentials", "Charon makes the VAPID key, so there is nothing for the user to verify")
		})
	}
}

func TestClassifyProviderTestFailure_WebPushUnreadableDeviceSecret(t *testing.T) {
	err := fmt.Errorf("web push test reached no device: %w", fmt.Errorf("%w: open web push auth", services.ErrProviderCredentialUnreadable))

	code, category, _ := classifyProviderTestFailure("webpush", err)

	assert.Equal(t, "PROVIDER_CREDENTIAL_UNREADABLE", code)
	assert.Equal(t, "validation", category)
}

func TestClassifyProviderTestFailure_WebPushNoDeviceAnsweringIsProviderTestTimeout(t *testing.T) {
	err := fmt.Errorf("web push test reached no device: %w", services.ErrWebPushTestTimedOut)

	code, category, message := classifyProviderTestFailure("webpush", err)

	assert.Equal(t, "PROVIDER_TEST_TIMEOUT", code)
	assert.Equal(t, "dispatch", category)
	assert.Contains(t, message, "device")
}

func TestClassifyProviderTestFailure_WebPushRulesDoNotApplyToOtherTypes(t *testing.T) {
	code, _, _ := classifyProviderTestFailure("webhook", webPushSendFailure(410))
	assert.NotEqual(t, "PROVIDER_TEST_SUBSCRIPTION_GONE", code)
}
