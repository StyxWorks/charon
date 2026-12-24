package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// ntfySaveHost is the ntfy server the save tests address. It is an IP literal, so the save-time address check needs no DNS.
const ntfySaveHost = "https://203.0.113.10"

// ntfyTopicTemplate sets the topic in the body, so the URL may be the server root (E8.3).
const ntfyTopicTemplate = `{"topic": "alerts", "message": {{toJSON .Message}}}`

// requireNtfyTopicRefused asserts err is the save-time topic refusal on the url field.
func requireNtfyTopicRefused(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "want a ProviderValidationError, got %v", err)
	assert.Equal(t, "url", validationErr.Field)
	assert.Equal(t, ntfyTopicMessage, validationErr.Message)
	assert.True(t, errors.Is(err, errNtfyTopicUnusable))
}

// E8.3: a URL that gives no usable topic is refused, and Hermes decides which URLs those are.
func TestCheckNtfyTopic_RefusesURLWithoutUsableTopic(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	long := strings.Repeat("a", 65)
	tests := []struct {
		name string
		url  string
		tmpl string
		cfg  string
	}{
		{name: "server root, minimal", url: ntfySaveHost, tmpl: "minimal"},
		{name: "trailing slash, minimal", url: ntfySaveHost + "/", tmpl: "minimal"},
		{name: "sub-path with trailing slash", url: ntfySaveHost + "/ntfy/", tmpl: "minimal"},
		{name: "invalid topic in URL", url: ntfySaveHost + "/bad.topic", tmpl: "minimal"},
		{name: "topic over 64 bytes", url: ntfySaveHost + "/" + long, tmpl: "minimal"},
		{name: "custom template without topic", url: ntfySaveHost, tmpl: "custom", cfg: `{"message": {{toJSON .Message}}}`},
		{name: "custom template with invalid topic", url: ntfySaveHost, tmpl: "custom", cfg: `{"topic": "bad.topic", "message": {{toJSON .Message}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := models.NotificationProvider{Type: "ntfy", URL: tt.url, Template: tt.tmpl, Config: tt.cfg}
			requireNtfyTopicRefused(t, svc.checkNtfyTopic(provider, realisticProbeMessages(provider.Type)))
		})
	}
}

// E8.3: a URL with a valid topic is accepted, including a sub-path, a topic named like a path segment and a 64-byte
// topic. A topic in the URL wins over one the template sets, so an invalid template topic does not matter there.
func TestCheckNtfyTopic_AcceptsUsableTopics(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	tests := []struct {
		name string
		url  string
		tmpl string
		cfg  string
	}{
		{name: "root topic", url: ntfySaveHost + "/my-topic", tmpl: "minimal"},
		{name: "sub-path topic", url: ntfySaveHost + "/ntfy/my-topic", tmpl: "minimal"},
		{name: "publish segment is a topic name", url: ntfySaveHost + "/topic/publish", tmpl: "minimal"},
		{name: "64-byte topic", url: ntfySaveHost + "/" + strings.Repeat("a", 64), tmpl: "minimal"},
		{name: "template topic on root", url: ntfySaveHost, tmpl: "custom", cfg: ntfyTopicTemplate},
		{name: "template topic on trailing slash", url: ntfySaveHost + "/ntfy/", tmpl: "custom", cfg: ntfyTopicTemplate},
		{name: "URL topic wins over template topic", url: ntfySaveHost + "/url-topic", tmpl: "custom", cfg: `{"topic": "bad.topic", "message": {{toJSON .Message}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := models.NotificationProvider{Type: "ntfy", URL: tt.url, Template: tt.tmpl, Config: tt.cfg}
			assert.NoError(t, svc.checkNtfyTopic(provider, realisticProbeMessages(provider.Type)))
		})
	}
}

// E8.3: a template refusal is a template problem, not a topic problem, so the save names the template field.
func TestCreateProvider_NtfyTemplateRefusalIsNotATopicProblem(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: `{"message": 5}`}
	err := svc.CreateProvider(provider)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "want a validation error, got %v", err)
	assert.Equal(t, "config", validationErr.Field)
	assert.NotContains(t, validationErr.Message, "topic")
}

// E8.3: a save without a usable topic is refused on the url field and stores nothing.
func TestCreateProvider_NtfyWithoutTopicRefusedOnURL(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "minimal"}
	requireNtfyTopicRefused(t, svc.CreateProvider(provider))

	var count int64
	require.NoError(t, db.Model(&models.NotificationProvider{}).Count(&count).Error)
	assert.Zero(t, count)
}

// E8.3: a save with no topic in the URL is accepted when the custom template sets one.
func TestCreateProvider_NtfyTemplateTopicAccepted(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateProvider(provider))
}

// E8.3: a saved template that sets a topic lets the URL go without one.
func TestCreateProvider_NtfySavedTemplateTopicAccepted(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	tmpl := &models.NotificationTemplate{Name: "With topic", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))

	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID}
	require.NoError(t, svc.CreateProvider(provider))
}

// E8.3: an unchanged provider is not checked, so a rename or a switch-off of a stored bad URL still saves.
func TestUpdateProvider_NtfyBadURLRenameAndSwitchOffAllowed(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	stored := models.NotificationProvider{Name: "old", Type: "ntfy", URL: ntfySaveHost, Template: "minimal", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	renamed := models.NotificationProvider{ID: stored.ID, Name: "new", Type: "ntfy", URL: ntfySaveHost, Template: "minimal", Enabled: true}
	require.NoError(t, svc.UpdateProvider(&renamed), "a rename keeps the URL, so nothing is checked")

	off := models.NotificationProvider{ID: stored.ID, Name: "new", Type: "ntfy", URL: ntfySaveHost, Template: "minimal", Enabled: false}
	require.NoError(t, svc.UpdateProvider(&off), "switching off keeps the URL, so nothing is checked")
}

// E8.3: an update that changes the URL to one with no usable topic is refused, even when it switches the provider off.
func TestUpdateProvider_NtfyChangedBadURLRefused(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	stored := models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: "minimal", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	changed := models.NotificationProvider{ID: stored.ID, Name: "n", Type: "ntfy", URL: ntfySaveHost + "/", Template: "minimal", Enabled: false}
	requireNtfyTopicRefused(t, svc.UpdateProvider(&changed))
}

// E8.3: an update that changes the template is checked, so a template without a topic cannot be chosen for a URL
// that has none.
func TestUpdateProvider_NtfyTemplateChangeChecked(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	stored := models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: ntfyTopicTemplate, Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	toMinimal := models.NotificationProvider{ID: stored.ID, Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "minimal", Enabled: true}
	requireNtfyTopicRefused(t, svc.UpdateProvider(&toMinimal))
}

// E8.4: Send Test refuses a stored provider with no usable topic, on the url field.
func TestTestProvider_NtfyStoredBadURLRefused(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "minimal"}
	requireNtfyTopicRefused(t, svc.TestProvider(provider))
}

// E8.4: the start-up check names a stored provider whose URL has no usable topic, with the fixed reason.
func TestStartupTemplateFailure_NtfyTopicReason(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	reason, failed := svc.startupTemplateFailure(context.Background(), models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "minimal"}, map[string]error{})
	assert.True(t, failed)
	assert.Equal(t, startupReasonNtfyTopic, reason)

	reason, failed = svc.startupTemplateFailure(context.Background(), models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: "minimal"}, map[string]error{})
	assert.False(t, failed, "a usable topic is not reported, got %q", reason)
}

// E3.10 for ntfy (E8.3): editing a saved template refuses it when a linked ntfy provider would send it no topic,
// names that provider, and leaves the template unchanged.
func TestUpdateTemplate_NtfyLinkedProviderWithoutTopicRefused(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	linked := models.NotificationProvider{Name: "phone", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID, Enabled: true}
	require.NoError(t, db.Create(&linked).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"message": {{toJSON .Message}}}`}
	err := svc.UpdateTemplate(&edited)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "want a validation error, got %v", err)
	assert.Equal(t, "template", validationErr.Field)
	assert.Contains(t, validationErr.Message, "phone")
	assert.True(t, errors.Is(err, errNtfyTopicUnusable))

	var stored models.NotificationTemplate
	require.NoError(t, db.First(&stored, "id = ?", tmpl.ID).Error)
	assert.Equal(t, ntfyTopicTemplate, stored.Config)
}

// E3.10 for ntfy: a linked provider whose own URL carries the topic is not refused by a template without one.
func TestUpdateTemplate_NtfyLinkedProviderWithTopicInURLAccepted(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	linked := models.NotificationProvider{Name: "phone", Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: tmpl.ID, Enabled: true}
	require.NoError(t, db.Create(&linked).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"message": {{toJSON .Message}}}`}
	require.NoError(t, svc.UpdateTemplate(&edited))
}

// E8.2 and E8.3: the check Preview runs covers only an ntfy form with a URL typed in. A saved template that is gone or
// cannot be read keeps its own error, so it is never reported as a topic problem.
func TestCheckProviderTopic_ChecksOnlyNtfyFormsWithAURL(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	for name, form := range map[string]models.NotificationProvider{
		"another type":     {Type: "gotify", URL: ntfySaveHost, Template: "minimal"},
		"blank URL":        {Type: "ntfy", URL: "  ", Template: "minimal"},
		"topic in the URL": {Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: "minimal"},
	} {
		assert.NoError(t, svc.CheckProviderTopic(form), name)
	}
	requireNtfyTopicRefused(t, svc.CheckProviderTopic(models.NotificationProvider{Type: "NTFY", URL: ntfySaveHost, Template: "minimal"}))

	savedForm := models.NotificationProvider{Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: savedTemplateID}
	var validationErr *ProviderValidationError
	err := svc.CheckProviderTopic(savedForm)
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "template", validationErr.Field)
	assert.NotErrorIs(t, err, errNtfyTopicUnusable)

	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))
	err = svc.CheckProviderTopic(savedForm)
	require.ErrorIs(t, err, ErrSavedTemplateUnreadable)
	assert.NotErrorIs(t, err, errNtfyTopicUnusable)
}
