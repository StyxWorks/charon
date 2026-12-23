package services

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// startupWarningMessage is the fixed text of the start-up warning for a provider whose template cannot be sent.
const startupWarningMessage = "Notification provider template failed the start-up check"

// startupTemplateWarnings returns the warning entries the start-up check wrote, in order.
func startupTemplateWarnings(hook *logtest.Hook) []map[string]any {
	var out []map[string]any
	for _, entry := range hook.AllEntries() {
		if entry.Level.String() == "warning" && entry.Message == startupWarningMessage {
			out = append(out, entry.Data)
		}
	}
	return out
}

func TestWarnUnsendableProviderTemplates_WarnsOncePerFailingEnabledProvider(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "tpl-broken", Name: "Broken", Config: unescapedWebhookTemplate}).Error)
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "tpl-good", Name: "Good", Config: escapedWebhookTemplate}).Error)

	providers := []models.NotificationProvider{
		{ID: "p-custom-bad", Name: "custom bad", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: unescapedWebhookTemplate, Enabled: true},
		{ID: "p-custom-good", Name: "custom good", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: escapedWebhookTemplate, Enabled: true},
		{ID: "p-custom-off", Name: "custom off", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: unescapedWebhookTemplate, Enabled: false},
		{ID: "p-minimal", Name: "minimal", Type: "webhook", URL: probeSafeURL, Template: "minimal", Config: unescapedWebhookTemplate, Enabled: true},
		{ID: "p-saved-bad", Name: "saved bad", Type: "webhook", URL: probeSafeURL, Template: "tpl-broken", Enabled: true},
		{ID: "p-saved-good", Name: "saved good", Type: "webhook", URL: probeSafeURL, Template: "tpl-good", Enabled: true},
		{ID: "p-saved-missing", Name: "saved missing", Type: "webhook", URL: probeSafeURL, Template: "tpl-gone", Enabled: true},
	}
	for i := range providers {
		require.NoError(t, db.Create(&providers[i]).Error)
	}

	svc.WarnUnsendableProviderTemplates(context.Background())

	warnings := startupTemplateWarnings(hook)
	require.Len(t, warnings, 3, "one warning per enabled provider that fails, and none for the others")
	assert.Equal(t, "custom bad", warnings[0]["provider"])
	assert.Equal(t, "custom template cannot be sent", warnings[0]["reason"])
	assert.Equal(t, "saved bad", warnings[1]["provider"])
	assert.Equal(t, "saved template cannot be sent", warnings[1]["reason"])
	assert.Equal(t, "saved missing", warnings[2]["provider"])
	assert.Equal(t, "saved template no longer exists", warnings[2]["reason"])
}

func TestWarnUnsendableProviderTemplates_ChangesNothingStored(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	provider := models.NotificationProvider{
		ID: "p-bad", Name: "bad", Type: "webhook", URL: probeSafeURL, Template: "custom",
		Config: unescapedWebhookTemplate, Enabled: true,
	}
	require.NoError(t, db.Create(&provider).Error)
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "tpl-gone-later", Name: "Gone", Config: escapedWebhookTemplate}).Error)

	svc.WarnUnsendableProviderTemplates(context.Background())

	require.Len(t, startupTemplateWarnings(hook), 1)
	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "id = ?", "p-bad").Error)
	assert.Equal(t, provider.Config, stored.Config)
	assert.Equal(t, provider.Template, stored.Template)
	assert.True(t, stored.Enabled, "a failing provider is not switched off")
	var templates int64
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Count(&templates).Error)
	assert.EqualValues(t, 1, templates, "no template is changed or removed")
}

func TestWarnUnsendableProviderTemplates_LogsNameAndFixedReasonOnly(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	const secretMarker = "SECRET-MARKER-7f3a"
	const hostMarker = "https://hooks.marker.invalid/abc"
	// The name carries a line break and a control character, which must not reach the log as they are.
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "p-leaky", Name: "leaky\nname\x07", Type: "webhook", URL: hostMarker,
		Template: "custom", Config: `{"text": "` + secretMarker + `{{.Message}}"}`, Enabled: true,
	}).Error)

	svc.WarnUnsendableProviderTemplates(context.Background())

	warnings := startupTemplateWarnings(hook)
	require.Len(t, warnings, 1)
	assert.Equal(t, "leaky name ", warnings[0]["provider"])
	assert.Len(t, warnings[0], 2, "only the provider name and the reason are logged")
	for _, entry := range hook.AllEntries() {
		rendered := entry.Message
		for k, v := range entry.Data {
			rendered += " " + k + "=" + fmt.Sprint(v)
		}
		assert.NotContains(t, rendered, secretMarker)
		assert.NotContains(t, rendered, "hooks.marker.invalid")
		assert.NotContains(t, rendered, "{{")
	}
}

func TestWarnUnsendableProviderTemplates_NoNetworkOrDNS(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	// Any dial through the default resolver, and any host lookup in the private-address check, marks the test.
	var touched atomic.Bool
	originalResolver := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			touched.Store(true)
			return nil, errors.New("network is disabled in this test")
		},
	}
	t.Cleanup(func() { net.DefaultResolver = originalResolver })
	originalLookup := notifyLookupHost
	notifyLookupHost = func(context.Context, string) ([]net.IPAddr, error) {
		touched.Store(true)
		return nil, errors.New("lookups are disabled in this test")
	}
	t.Cleanup(func() { notifyLookupHost = originalLookup })

	// Hostnames, not literal addresses, so a lookup would be attempted if the path resolved them.
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "p-host", Name: "host", Type: "webhook", URL: "https://hooks.example.invalid/x",
		Template: "custom", Config: unescapedWebhookTemplate, Enabled: true,
	}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "p-discord", Name: "discord", Type: "discord", URL: "https://discord.example.invalid/api",
		Template: "custom", Config: unescapedWebhookTemplate, Enabled: true,
	}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "p-http", Name: "plain http", Type: "webhook", URL: "http://plain.example.invalid/x",
		Template: "custom", Config: escapedWebhookTemplate, Enabled: true,
	}).Error)

	done := make(chan struct{})
	go func() {
		svc.WarnUnsendableProviderTemplates(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the start-up template check did not finish")
	}

	assert.False(t, touched.Load(), "the start-up check must not resolve or dial any host")
	assert.Len(t, startupTemplateWarnings(hook), 2)
}

func TestWarnUnsendableProviderTemplates_ReadErrorsAreLoggedAndIgnored(t *testing.T) {
	t.Run("saved template table unreadable", func(t *testing.T) {
		db := setupNotificationTestDB(t)
		svc := NewNotificationService(db, nil)
		hook := logtest.NewLocal(logger.Log().Logger)
		defer hook.Reset()

		require.NoError(t, db.Create(&models.NotificationProvider{
			ID: "p-linked", Name: "linked", Type: "webhook", URL: probeSafeURL, Template: "tpl-any", Enabled: true,
		}).Error)
		require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))

		svc.WarnUnsendableProviderTemplates(context.Background())

		assert.Empty(t, startupTemplateWarnings(hook), "an unreadable template is not a warning about the template")
		var logged bool
		for _, entry := range hook.AllEntries() {
			if entry.Level.String() == "error" && entry.Data["provider"] == "linked" {
				logged = true
			}
		}
		assert.True(t, logged, "the read error is logged")
	})

	t.Run("provider table unreadable", func(t *testing.T) {
		db := setupNotificationTestDB(t)
		svc := NewNotificationService(db, nil)
		hook := logtest.NewLocal(logger.Log().Logger)
		defer hook.Reset()

		require.NoError(t, db.Migrator().DropTable(&models.NotificationProvider{}))

		svc.WarnUnsendableProviderTemplates(context.Background())

		assert.Empty(t, startupTemplateWarnings(hook))
		require.NotEmpty(t, hook.AllEntries())
		assert.Equal(t, "error", hook.LastEntry().Level.String())
	})
}
