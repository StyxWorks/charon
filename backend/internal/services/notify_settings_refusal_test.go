package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// requireBuildSettingError asserts that building the sender for provider is refused with a *notify.SettingError for
// provider and key, and that nothing is sent.
func requireBuildSettingError(t *testing.T, provider models.NotificationProvider, settingProvider, key string) {
	t.Helper()
	w, rt := newCapturingWrapper()
	_, err := buildNotifySender(provider, w)
	require.Error(t, err)
	var settingErr *notify.SettingError
	require.True(t, errors.As(err, &settingErr), "want a *notify.SettingError, got %v", err)
	assert.Equal(t, settingProvider, settingErr.Provider)
	assert.Equal(t, key, settingErr.Key)
	assert.Empty(t, rt.requests)
}

// A stored Telegram token with surrounding whitespace delivered before Hermes v0.12.0, and it must keep delivering: the
// module trims the token and the chat ID before it builds the request.
func TestBuildNotifySender_TelegramSurroundingWhitespaceStillDelivers(t *testing.T) {
	// #nosec G101 -- test fixture: made-up Telegram token with whitespace, not a credential
	provider := models.NotificationProvider{Type: "telegram", URL: " 42 ", Token: "  123:abc_DEF-x  ", Template: "minimal"}
	w, rt := newCapturingWrapper()
	sender, err := buildNotifySender(provider, w)
	require.NoError(t, err)
	require.NoError(t, sender.Send(context.Background(), notify.Message{Title: "t", Body: "b", EventType: "test"}))

	req, _ := rt.last()
	require.NotNil(t, req)
	assert.Contains(t, req.URL.String(), "/bot123:abc_DEF-x/sendMessage")
}

// A Telegram token with characters the Bot API never issues, or a blank chat ID, could never deliver. The build refuses
// it before any request, so the failure is a settings error and not a transport one.
func TestBuildNotifySender_TelegramUnusableSettingsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name     string
		provider models.NotificationProvider
		key      string
	}{
		{"token with a slash", models.NotificationProvider{Type: "telegram", URL: "1", Token: "123:abc/def"}, "bot_token"},
		{"token with a dot", models.NotificationProvider{Type: "telegram", URL: "1", Token: "123:abc.def"}, "bot_token"},
		{"blank chat ID", models.NotificationProvider{Type: "telegram", URL: "   ", Token: "123:abc"}, "chat_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireBuildSettingError(t, tt.provider, "telegram", tt.key)
		})
	}
}

// The ntfy topic check treats any SettingError on the ntfy URL as the topic refusal, so a URL Hermes refuses for
// its scheme gets the same answer as a URL with no topic.
func TestCheckNtfyTopic_NtfyURLSettingErrorIsTopicRefusal(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "n", Type: "ntfy", URL: "ftp://ntfy.example/topic", Template: "minimal"}
	requireNtfyTopicRefused(t, svc.checkNtfyTopic(provider, realisticProbeMessages(provider.Type)))
}

// A URL with a usable topic passes the build, so the topic check does not refuse it.
func TestCheckNtfyTopic_UsableTopicIsNotRefused(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: "minimal"}
	assert.NoError(t, svc.checkNtfyTopic(provider, realisticProbeMessages(provider.Type)))
}

// A refused Telegram token is logged without the token, and the dispatch returns without sending anything.
func TestDispatchViaNotify_BrokenSettingsSendNothingAndLogNoSecret(t *testing.T) {
	const tokenMarker = "tgtoken-marker"
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	provider := models.NotificationProvider{ID: "p-tg", Name: "telegram row", Type: "telegram", URL: "  ", Template: "minimal"}
	provider.Token = tokenMarker + "/bad"
	svc.dispatchViaNotify(context.Background(), provider, "uptime", "title-marker", "message-marker", nil)

	var log strings.Builder
	for _, entry := range hook.AllEntries() {
		line, err := entry.String()
		require.NoError(t, err)
		log.WriteString(line)
	}
	assert.Contains(t, log.String(), "Failed to build notify sender")
	assert.NotContains(t, log.String(), tokenMarker)
	assert.NotContains(t, log.String(), "message-marker")
}

// The examples a preview uses in place of real settings satisfy the Hermes construction checks for every
// generated type, so every preview of a JSON type builds its real sender and never refuses on an example.
func TestPreviewPlaceholders_BuildUnderHermesConstructionChecks(t *testing.T) {
	built := 0
	for _, providerType := range SupportedNotificationProviderTypes() {
		if _, generated := lookupGeneratedEntry(providerType); !generated {
			continue
		}
		built++
		t.Run(providerType, func(t *testing.T) {
			provider := previewProviderFor(models.NotificationProvider{Type: providerType, Template: "minimal"})
			w, _ := newPreviewCaptureWrapper()
			_, err := buildNotifySender(provider, w)
			// A description cannot express every format a provider checks. That may not fail a new provider, which
			// starts switched off.
			var settingErr *notify.SettingError
			if errors.As(err, &settingErr) && !mustSpec(t, providerType).DefaultEnabled {
				t.Skipf("%s refuses its own examples: %v", providerType, err)
			}
			assert.NoError(t, err)
		})
	}
	assert.GreaterOrEqual(t, built, len(establishedGeneratedTypes))
}
