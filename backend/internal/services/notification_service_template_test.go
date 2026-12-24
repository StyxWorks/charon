package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

func TestNotificationService_TemplateCRUD(t *testing.T) {
	t.Parallel()

	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}, &models.NotificationProvider{}))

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

// savedTemplateTestService returns a service with the template and provider tables, and no network client.
func savedTemplateTestService(t *testing.T) (*NotificationService, *gorm.DB) {
	t.Helper()
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	return NewNotificationService(db, nil), db
}

// requireTemplateCheckRefusal asserts a saved-template refusal: a 400-class validation error on the template field
// whose message tells the user to wrap values in toJSON and never quotes the template text.
func requireTemplateCheckRefusal(t *testing.T, err error, templateText string) {
	t.Helper()
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
	assert.Contains(t, validation.Message, "toJSON")
	assert.NotContains(t, validation.Message, templateText)
}

func TestNotificationService_CreateTemplate_RefusesUnescapedValue(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	const text = `{"message": {{.Message}}}`
	err := svc.CreateTemplate(&models.NotificationTemplate{Name: "Bad", Config: text})
	requireTemplateCheckRefusal(t, err, text)

	list, listErr := svc.ListTemplates()
	require.NoError(t, listErr)
	assert.Empty(t, list, "a refused template must not be stored")
}

func TestNotificationService_CreateTemplate_AcceptsEscapedValues(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	tmpl := &models.NotificationTemplate{Name: "Good", Config: `{"message": {{toJSON .Message}}, "static": true}`}
	require.NoError(t, svc.CreateTemplate(tmpl))
	assert.NotEmpty(t, tmpl.ID)
}

func TestNotificationService_CreateTemplate_RefusesNonJSON(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	err := svc.CreateTemplate(&models.NotificationTemplate{Name: "Text", Config: "just some text"})
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
}

func TestNotificationService_CreateTemplate_RefusesBareNumberWithoutData(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	// Events without ServiceCount would render an empty value here, which is not valid JSON.
	const text = `{"count": {{index .Data "ServiceCount"}}}`
	err := svc.CreateTemplate(&models.NotificationTemplate{Name: "Count", Config: text})
	requireTemplateCheckRefusal(t, err, text)
}

func TestNotificationService_UpdateTemplate_UnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	err := svc.UpdateTemplate(&models.NotificationTemplate{ID: "missing", Name: "x", Config: `{}`})
	require.ErrorIs(t, err, ErrTemplateNotFound)

	list, listErr := svc.ListTemplates()
	require.NoError(t, listErr)
	assert.Empty(t, list, "an update to an unknown ID must not create a row")
}

func TestNotificationService_UpdateTemplate_RenameSkipsCheck(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)

	// A template stored before the check existed, with text the check would now refuse.
	const broken = `{"message": {{.Message}}}`
	stored := models.NotificationTemplate{ID: "legacy", Name: "Old", Config: broken, CreatedAt: time.Now().Add(-time.Hour)}
	require.NoError(t, db.Create(&stored).Error)

	require.NoError(t, svc.UpdateTemplate(&models.NotificationTemplate{ID: "legacy", Name: "Renamed", Description: "new", Config: broken}))

	fetched, err := svc.GetTemplate("legacy")
	require.NoError(t, err)
	assert.Equal(t, "Renamed", fetched.Name)
	assert.Equal(t, stored.CreatedAt.Unix(), fetched.CreatedAt.Unix(), "created_at must survive an update")
}

func TestNotificationService_UpdateTemplate_RefusesBrokenTextAndKeepsRow(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)

	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "good", Name: "Good", Config: `{"a": 1}`}).Error)

	const text = `{"message": {{.Message}}}`
	err := svc.UpdateTemplate(&models.NotificationTemplate{ID: "good", Name: "Good", Config: text})
	requireTemplateCheckRefusal(t, err, text)

	fetched, getErr := svc.GetTemplate("good")
	require.NoError(t, getErr)
	assert.Equal(t, `{"a": 1}`, fetched.Config)
}

func TestNotificationService_UpdateTemplate_LinkedProviderUsesItsOwnType(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)

	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: `{"content": "hi"}`}).Error)
	linked := models.NotificationProvider{ID: "p-linked", Name: "Chat", Type: "discord", Template: "shared", Config: ""}
	require.NoError(t, db.Create(&linked).Error)

	// A payload the linked Discord sender cannot use: the check runs for the provider's type and refuses the text.
	const text = `{"content": {{.Message}}}`
	err := svc.UpdateTemplate(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: text})
	requireTemplateCheckRefusal(t, err, text)

	// The same template with escaped values passes for the linked provider.
	require.NoError(t, svc.UpdateTemplate(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: `{"content": {{toJSON .Message}}}`}))
}

func TestNotificationService_CheckSavedTemplateText_DatabaseErrorIsNotAValidationError(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.Migrator().DropTable(&models.NotificationProvider{}))

	err := svc.checkSavedTemplateText(context.Background(), "shared", `{"a": 1}`)
	require.Error(t, err)
	var validation *ProviderValidationError
	assert.False(t, errors.As(err, &validation))
}

func TestNotificationService_DeleteTemplate_UnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	svc, _ := savedTemplateTestService(t)

	err := svc.DeleteTemplate("missing")
	require.ErrorIs(t, err, ErrTemplateNotFound)
}

func TestNotificationService_DeleteTemplate_UnusedTemplateIsRemoved(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "idle", Name: "Idle", Config: `{"a": 1}`}).Error)

	require.NoError(t, svc.DeleteTemplate("idle"))
	_, err := svc.GetTemplate("idle")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestNotificationService_DeleteTemplate_InUseNamesProvidersAndKeepsRow(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: `{"content": "secret text"}`}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-b", Name: "Beta Hook", Type: "webhook", Template: "shared"}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-a", Name: "Alpha Hook", Type: "discord", Template: "shared"}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-c", Name: "Unrelated", Type: "webhook", Template: "minimal"}).Error)

	err := svc.DeleteTemplate("shared")
	var inUse *TemplateInUseError
	require.ErrorAs(t, err, &inUse)
	assert.Equal(t, []string{"Alpha Hook", "Beta Hook"}, inUse.Providers)
	assert.Contains(t, err.Error(), "Alpha Hook")
	assert.NotContains(t, err.Error(), "secret text")

	fetched, getErr := svc.GetTemplate("shared")
	require.NoError(t, getErr, "a template in use must not be deleted")
	assert.Equal(t, `{"content": "secret text"}`, fetched.Config)
}

func TestNotificationService_DeleteTemplate_DatabaseErrorIsNotInUse(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "t1", Name: "T", Config: `{}`}).Error)
	require.NoError(t, db.Migrator().DropTable(&models.NotificationProvider{}))

	err := svc.DeleteTemplate("t1")
	require.Error(t, err)
	var inUse *TemplateInUseError
	assert.False(t, errors.As(err, &inUse))
}

func TestNotificationService_UpdateTemplate_UnchangedTextIsNotCheckedForLinkedProviders(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))

	// A text stored before the check existed, already refused for its linked provider.
	const broken = `{"content": {{.Message}}}`
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "old", Name: "Old", Config: broken}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-old", Name: "Legacy Chat", Type: "discord", Template: "old"}).Error)

	require.NoError(t, svc.UpdateTemplate(&models.NotificationTemplate{ID: "old", Name: "Renamed", Config: broken}))
}

func TestNotificationService_UpdateTemplate_LinkedRefusalNamesProviders(t *testing.T) {
	t.Parallel()
	svc, db := savedTemplateTestService(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: `{"content": "hi"}`}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-2", Name: "Chat Two", Type: "discord", Template: "shared"}).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-1", Name: "Chat One", Type: "discord", Template: "shared"}).Error)

	const text = `{"content": {{.Message}}}`
	err := svc.UpdateTemplate(&models.NotificationTemplate{ID: "shared", Name: "Shared", Config: text})
	requireTemplateCheckRefusal(t, err, text)
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Contains(t, validation.Message, "Chat One, Chat Two")

	fetched, getErr := svc.GetTemplate("shared")
	require.NoError(t, getErr)
	assert.Equal(t, `{"content": "hi"}`, fetched.Config, "a refused edit must not be stored")
}
