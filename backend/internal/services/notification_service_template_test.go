package services

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

func TestNotificationService_TemplateCRUD(t *testing.T) {
	t.Parallel()

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))

	svc := NewNotificationService(db, nil)

	tmpl := &models.NotificationTemplate{
		Name:        "Custom",
		Description: "initial description",
		Config:      `{"message":"hello"}`,
		Template:    "custom",
	}

	require.NoError(t, svc.CreateTemplate(tmpl))
	require.NotEmpty(t, tmpl.ID)

	fetched, err := svc.GetTemplate(tmpl.ID)
	require.NoError(t, err)
	assert.Equal(t, tmpl.Name, fetched.Name)
	assert.Equal(t, tmpl.Description, fetched.Description)

	tmpl.Description = "updated description"
	require.NoError(t, svc.UpdateTemplate(tmpl))

	list, err := svc.ListTemplates()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "updated description", list[0].Description)

	require.NoError(t, svc.DeleteTemplate(tmpl.ID))
	list, err = svc.ListTemplates()
	require.NoError(t, err)
	assert.Empty(t, list)
}

// appriseDriftCase is one preview request. The drift test sends the same settings and message through the real
// Hermes sender and compares the two payloads.
type appriseDriftCase struct {
	name     string
	template string
	config   string
	settings models.AppriseSettings
	data     map[string]any
}

func appriseDriftCases() []appriseDriftCase {
	settings := models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", Tag: " ops ", NotifyType: " Warning ", Format: "MARKDOWN"}
	withTitle := map[string]any{"Title": "Disk", "Message": "Disk is full", "EventType": "security_waf"}
	noTitle := map[string]any{"Message": "Disk is full", "EventType": "security_waf"}
	return []appriseDriftCase{
		{name: "minimal with title", template: "minimal", settings: settings, data: withTitle},
		{name: "minimal without title", template: "minimal", settings: settings, data: noTitle},
		{name: "detailed equals minimal", template: "detailed", settings: settings, data: withTitle},
		{
			name:     "custom with a type",
			template: "custom", settings: settings, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "type": "failure"}`,
		},
		{
			name:     "custom without a type takes the request default",
			template: "custom", settings: settings, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`,
		},
		{
			// Hermes overwrites a rendered tag whenever the provider Tag is non-empty, so both paths must use "ops".
			name:     "provider tag overrides a template tag",
			template: "custom", settings: settings, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "tag": "template-tag"}`,
		},
		{
			// A whitespace-only provider Tag is blank, so the template's tag is kept.
			name:     "blank provider tag keeps a template tag",
			template: "custom", settings: models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", Tag: "   "}, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "tag": "template-tag"}`,
		},
		{
			// Apprise's own template field is an object of names and values. Preview and send must agree on it.
			name:     "custom with a template object",
			template: "custom", settings: settings, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "template": {"NAME": "value"}}`,
		},
		{
			name:     "provider tag and a template object together",
			template: "custom", settings: settings, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "tag": "template-tag", "template": {}}`,
		},
		{
			name:     "blank selector with a custom template is custom",
			template: "", settings: models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon"}, data: withTitle,
			config: `{"body": {{toJSON .Message}}, "tag": "override"}`,
		},
	}
}

// Drift guard (§3.4.7): the preview payload parses to exactly what the real Hermes Apprise sender posts.
func TestRenderApprisePreview_MatchesTheRealSenderPayload(t *testing.T) {
	for _, tc := range appriseDriftCases() {
		t.Run(tc.name, func(t *testing.T) {
			settings := tc.settings
			provider := models.NotificationProvider{Type: appriseProviderType, Template: tc.template, Config: tc.config, Apprise: &settings}

			s := NewNotificationService(setupNotificationTestDB(t), nil)
			_, preview, err := s.RenderTemplate(provider, tc.data)
			require.NoError(t, err)

			// The saved row holds the canonical form of the same settings, as the save path stores it.
			stored := appriseDispatchProvider(t, appriseServiceConfig{
				BaseURL: settings.BaseURL, ConfigKey: settings.ConfigKey,
				Tag:        strings.TrimSpace(settings.Tag),
				NotifyType: strings.ToLower(strings.TrimSpace(settings.NotifyType)),
				Format:     strings.ToLower(strings.TrimSpace(settings.Format)),
			}, "", tc.template, tc.config)
			w, rt := newCapturingWrapper()
			sender, err := buildNotifySender(stored, w)
			require.NoError(t, err)
			msg := notify.Message{Title: previewStringField(tc.data, "Title"), Body: previewStringField(tc.data, "Message"), EventType: previewStringField(tc.data, "EventType")}
			require.NoError(t, sender.Send(context.Background(), msg))

			assert.Equal(t, lastAppriseBody(t, rt), preview)
		})
	}
}

// Detailed renders exactly the minimal payload, as Hermes does.
func TestRenderApprisePreview_DetailedEqualsMinimal(t *testing.T) {
	settings := models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon"}
	data := map[string]any{"Title": "T", "Message": "M", "EventType": "security_waf", "HostName": "h"}
	s := NewNotificationService(setupNotificationTestDB(t), nil)

	minimalBody, _, err := s.RenderTemplate(models.NotificationProvider{Type: "apprise", Template: "minimal", Apprise: &settings}, data)
	require.NoError(t, err)
	detailedBody, _, err := s.RenderTemplate(models.NotificationProvider{Type: "apprise", Template: "detailed", Apprise: &settings}, data)
	require.NoError(t, err)
	assert.Equal(t, minimalBody, detailedBody)
}

// Preview takes its defaults from the request settings, never from the stored ServiceConfig.
func TestRenderApprisePreview_IgnoresStoredServiceConfig(t *testing.T) {
	settings := models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", NotifyType: "failure"}
	provider := models.NotificationProvider{
		Type:          "apprise",
		Template:      "minimal",
		Apprise:       &settings,
		ServiceConfig: `{"base_url":"http://other.test","config_key":"x","notify_type":"info","format":"html","tag":"stored"}`,
	}
	s := NewNotificationService(setupNotificationTestDB(t), nil)
	_, parsed, err := s.RenderTemplate(provider, map[string]any{"Message": "M", "EventType": "e"})
	require.NoError(t, err)
	assert.Equal(t, "failure", parsed.(map[string]any)["type"])
	assert.NotContains(t, parsed.(map[string]any), "format")
	assert.NotContains(t, parsed.(map[string]any), "tag")
}

// A preview of a custom template that sets a disallowed key is a validation error. The same holds with a blank
// selector, because the preview picks the custom template with hermesUsesCustomTemplate.
func TestRenderApprisePreview_DisallowedKeyIsAValidationError(t *testing.T) {
	settings := models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon"}
	const attach = `{"body": "b", "attach": "http://127.0.0.1:1/x"}`
	s := NewNotificationService(setupNotificationTestDB(t), nil)

	for _, selector := range []string{"custom", ""} {
		provider := models.NotificationProvider{Type: "apprise", Template: selector, Config: attach, Apprise: &settings}
		_, _, err := s.RenderTemplate(provider, map[string]any{"Message": "M", "EventType": "e"})
		var validation *ProviderValidationError
		require.ErrorAs(t, err, &validation, "selector %q", selector)
		assert.Equal(t, "config", validation.Field)
	}
}

// An unsupported request default is rejected by the preview, as the sender would reject it.
func TestRenderApprisePreview_UnsupportedDefaultIsRejected(t *testing.T) {
	settings := models.AppriseSettings{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", NotifyType: "loud"}
	s := NewNotificationService(setupNotificationTestDB(t), nil)
	_, _, err := s.RenderTemplate(models.NotificationProvider{Type: "apprise", Template: "minimal", Apprise: &settings}, map[string]any{"Message": "M"})
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "apprise.notify_type", validation.Field)
}
