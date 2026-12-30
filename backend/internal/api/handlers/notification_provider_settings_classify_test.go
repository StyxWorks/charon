package handlers

import (
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"
)

// buildSettingError returns the error notify.New gives for a provider type and config, wrapped as the production
// adapter wraps it, so the classifier sees the same chain Send Test does.
func buildSettingError(t *testing.T, providerType string, config map[string]any) error {
	t.Helper()
	config["transport"] = transport.NewWrapper()
	_, err := notify.New(providerType, config)
	require.Error(t, err, "notify.New must refuse this config")
	return fmt.Errorf("build notify sender: notify provider adapter: %w", err)
}

// Settings refused when the sender is built are *notify.SettingError values. Each must classify with a fixed message
// and no message may echo a configured value.
func TestClassifyProviderTestFailure_BuildSettingErrorsAreValidation(t *testing.T) {
	const tokenMarker = "SECRETMARK"
	const validation = "PROVIDER_TEST_VALIDATION_FAILED"
	const urlInvalid = "PROVIDER_TEST_URL_INVALID"
	tests := []struct {
		name         string
		providerType string
		config       map[string]any
		wantCode     string
		wantText     string
	}{
		{"telegram blank chat ID", "telegram", map[string]any{"bot_token": "123:abc", "chat_id": "  "}, validation, "Telegram settings are invalid"},
		{"telegram token with a slash", "telegram", map[string]any{"bot_token": "123:abc/" + tokenMarker, "chat_id": "1"}, validation, "Telegram settings are invalid"},
		{"telegram wrong-typed chat ID", "telegram", map[string]any{"bot_token": "123:abc", "chat_id": 5}, validation, "Telegram settings are invalid"},
		{"pushover blank user key", "pushover", map[string]any{"user_key": " ", "api_token": "tok"}, validation, "Pushover settings are invalid"},
		{"ntfy without topic on built-in template", "ntfy", map[string]any{"url": "https://ntfy.example/", "template": "minimal"}, validation, "ntfy topic"},
		{"ntfy invalid topic in URL", "ntfy", map[string]any{"url": "https://ntfy.example/bad.topic", "template": "minimal"}, validation, "ntfy topic"},
		{"webhook non-http URL", "webhook", map[string]any{"url": "ftp://hooks.example/x"}, urlInvalid, "Provider URL is invalid or blocked"},
		{"webhook URL with userinfo", "webhook", map[string]any{"url": "https://u:p@hooks.example/x"}, urlInvalid, "Provider URL is invalid or blocked"}, // #nosec G101 -- test fixture: URL with made-up userinfo, not a credential
		{"gotify non-http base URL", "gotify", map[string]any{"base_url": "ftp://gotify.example", "token": "t"}, urlInvalid, "Provider URL is invalid or blocked"},
		{"pinglet base URL with query", "pinglet", map[string]any{"namespace": "acme", "topic": "alerts", "api_key": "k", "base_url": "https://pinglet.example/?x=1"}, validation, "Pinglet settings are invalid"},
		{"apprise base URL with query", "apprise", map[string]any{"base_url": "https://apprise.example/?x=1", "config_key": "charon"}, validation, "Apprise settings are invalid"},
		{"webpush missing VAPID public key", "webpush", map[string]any{"vapid_public_key": ""}, validation, "Web Push settings are invalid"},
		{"mqtt web URL", "mqtt", map[string]any{"dialer": &net.Dialer{}, "broker_url": "https://broker.example", "topic": "a"}, urlInvalid, "Provider URL is invalid or blocked"},
		{"gotify wrong-typed token", "gotify", map[string]any{"base_url": "https://gotify.example", "token": 5}, validation, genericSettingsMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := buildSettingError(t, tt.providerType, tt.config)
			code, category, text := classifyProviderTestFailure(tt.providerType, err)
			assert.Equal(t, tt.wantCode, code)
			assert.Equal(t, "validation", category)
			assert.Contains(t, text, tt.wantText)
			assert.NotContains(t, text, tokenMarker, "a message never echoes a configured value")
		})
	}
}

// TestClassifyProviderTestFailure_Broker gives each failure of the MQTT sender an answer the user can act on.
func TestClassifyProviderTestFailure_Broker(t *testing.T) {
	tests := []struct{ err, code, text string }{
		{"mqtt: payload: invalid JSON", "PROVIDER_TEST_VALIDATION_FAILED", "template"},
		{"mqtt: connect: address not allowed", "PROVIDER_TEST_URL_INVALID", "blocked"},
		{"mqtt: connect: bad user name or password", "PROVIDER_TEST_AUTH_REJECTED", "password"},
		{"mqtt: connect: not authorized", "PROVIDER_TEST_AUTH_REJECTED", "access rules"},
		{"mqtt: connect: client identifier rejected", "PROVIDER_TEST_REMOTE_REJECTED", "client ID"},
		{"mqtt: connect: websocket handshake failed with status 404", "PROVIDER_TEST_ENDPOINT_NOT_FOUND", "/mqtt"},
		{"mqtt: publish: delivery unknown", "PROVIDER_TEST_REMOTE_REJECTED", "topic"},
		{"mqtt: connect: dns lookup failed", "PROVIDER_TEST_DNS_FAILED", "host name"},
		{"mqtt: connect: connection refused", "PROVIDER_TEST_CONNECTION_REFUSED", "port"},
		{"mqtt: connect: request timed out", "PROVIDER_TEST_TIMEOUT", "in time"},
		{"mqtt: connect: tls handshake failed", "PROVIDER_TEST_TLS_FAILED", "CA certificate"},
		{"mqtt: connect: protocol error", "PROVIDER_TEST_UNREACHABLE", "Could not connect"},
	}
	for _, tt := range tests {
		t.Run(tt.err, func(t *testing.T) {
			code, _, text := classifyProviderTestFailure("mqtt", errors.New(tt.err))
			assert.Equal(t, tt.code, code)
			assert.Contains(t, text, tt.text)
		})
	}
}
