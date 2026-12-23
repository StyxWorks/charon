package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// sendPingletGuarded builds the production sender for a Pinglet provider and sends msg to a capture server. It
// returns the capture and the send error, so a refused payload can be told apart from a sent one.
func sendPingletGuarded(t *testing.T, template, config string, msg notify.Message) (*pingletCapture, error) {
	t.Helper()
	srv, capture := newPingletCaptureServer(t)
	cfg := pingletServiceConfig{Namespace: "acme", Topic: "alerts", BaseURL: srv.URL}
	provider := newPingletDispatchProvider(t, cfg, template, config)

	sender, err := buildNotifySender(provider, newPingletTestWrapper(srv.Client()))
	require.NoError(t, err)
	return capture, sender.Send(context.Background(), msg)
}

// A custom Pinglet template whose payload fails the Pinglet check is refused before anything is sent.
func TestTemplateGuard_PingletBadPayloadIsRefused(t *testing.T) {
	for _, tt := range []struct {
		name, template, config string
	}{
		{"bad priority, explicit custom", "custom", `{"message": {{toJSON .Message}}, "priority": "loud"}`},
		{"missing message, explicit custom", "custom", `{"title": {{toJSON .Title}}}`},
		{"bad priority, blank selector with text", "", `{"message": {{toJSON .Message}}, "priority": "loud"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			capture, err := sendPingletGuarded(t, tt.template, tt.config, notify.Message{Title: "T", Body: "hi", EventType: "security_waf"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrCustomTemplatePayloadRefused), "got %v", err)
			assert.Equal(t, 0, capture.hits, "a refused payload is never sent")
		})
	}
}

// A custom Pinglet template whose payload passes the check still sends.
func TestTemplateGuard_PingletGoodPayloadIsSent(t *testing.T) {
	config := `{"message": {{toJSON .Message}}, "priority": "urgent", "level": "warning"}`
	capture, err := sendPingletGuarded(t, "custom", config, notify.Message{Body: "disk full", EventType: "security_waf"})
	require.NoError(t, err)
	assert.Equal(t, 1, capture.hits)
}

// A blank selector with template text is a custom send, so the check applies to it too.
func TestTemplateGuard_PingletBlankSelectorWithTextIsChecked(t *testing.T) {
	capture, err := sendPingletGuarded(t, "", `{"message": {{toJSON .Message}}, "priority": "urgent"}`, notify.Message{Body: "ok", EventType: "security_waf"})
	require.NoError(t, err)
	assert.Equal(t, 1, capture.hits)
}

// A built-in selector ignores the custom text, so an invalid text is not checked and minimal still sends.
func TestTemplateGuard_PingletBuiltInIgnoresInvalidText(t *testing.T) {
	capture, err := sendPingletGuarded(t, "minimal", `{"message": {{toJSON .Message}}, "priority": "loud"}`, notify.Message{Body: "ok", EventType: "security_waf"})
	require.NoError(t, err)
	assert.Equal(t, 1, capture.hits)
}

// Pinglet providers are wrapped only when Hermes would use their custom template.
func TestWrapWithTemplateGuard_PingletWrapsOnlyCustomPayloads(t *testing.T) {
	inner := &recordingSender{}
	provider := models.NotificationProvider{Type: pingletProviderType}
	_, wrapped := wrapWithTemplateGuard(inner, provider, "custom", `{"message": "x"}`).(guardedTemplateSender)
	assert.True(t, wrapped, "a custom payload is checked")
	_, wrapped = wrapWithTemplateGuard(inner, provider, "", `{"message": "x"}`).(guardedTemplateSender)
	assert.True(t, wrapped, "a blank selector with text is checked")
	assert.Same(t, notify.Sender(inner), wrapWithTemplateGuard(inner, provider, "minimal", `{"message": "x"}`))
	assert.Same(t, notify.Sender(inner), wrapWithTemplateGuard(inner, provider, "custom", ""))
}
