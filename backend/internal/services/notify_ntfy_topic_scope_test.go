package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// ntfyTopicOnUptimeTemplate sets the topic only for the uptime event, so the root URL works for that event alone (E8.3).
const ntfyTopicOnUptimeTemplate = `{{if eq .EventType "uptime"}}{"topic": "alerts", "message": {{toJSON .Message}}}{{else}}{"message": {{toJSON .Message}}}{{end}}`

// E8.3: a template that sets the topic for some events is accepted on save, because one real event type yields a topic.
func TestCreateProvider_NtfyTopicForSomeEventsAccepted(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: ntfyTopicOnUptimeTemplate}
	require.NoError(t, svc.CreateProvider(provider))
}

// E8.3 and E8.4: the start-up check accepts the same provider, so it is not warned about.
func TestStartupTemplateFailure_NtfyTopicForSomeEventsAccepted(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	reason, failed := svc.startupTemplateFailure(context.Background(), models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: ntfyTopicOnUptimeTemplate}, map[string]error{})
	assert.False(t, failed, "a topic for one event is usable, got %q", reason)
}

// E8.4: Send Test keeps the test-event probe, so the same provider is refused there.
func TestTestProvider_NtfyTopicForSomeEventsOnlyRefused(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: ntfyTopicOnUptimeTemplate}
	requireNtfyTopicRefused(t, svc.TestProvider(provider))
}

// E8.3: a provider the save check can never accept is refused when no event type yields a topic.
func TestCreateProvider_NtfyTopicNeverSetRefused(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := &models.NotificationProvider{Name: "n", Type: "ntfy", URL: ntfySaveHost, Template: "custom", Config: `{"message": {{toJSON .Message}}}`}
	requireNtfyTopicRefused(t, svc.CreateProvider(provider))
}

// E3.10 for ntfy (E8.3): a linked provider whose URL can never give a topic does not block edits of the template. The
// edit did not cause the problem, so the save goes through.
func TestUpdateTemplate_NtfyAlreadyBrokenLinkedProviderDoesNotBlockEdit(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	broken := models.NotificationProvider{Name: "broken", Type: "ntfy", URL: ntfySaveHost + "/bad.topic", Template: tmpl.ID, Enabled: true}
	require.NoError(t, db.Create(&broken).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"topic": "alerts", "message": {{toJSON .Message}} }`}
	require.NoError(t, svc.UpdateTemplate(&edited))
}

// E3.10 for ntfy (E8.3): a switched-off linked provider with no topic does not block an edit that keeps it topicless.
func TestUpdateTemplate_NtfySwitchedOffTopiclessProviderDoesNotBlockEdit(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: `{"message": {{toJSON .Message}}}`}
	require.NoError(t, svc.CreateTemplate(tmpl))
	off := models.NotificationProvider{Name: "off", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID, Enabled: false}
	require.NoError(t, db.Create(&off).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"message": {{toJSON .Message}} }`}
	require.NoError(t, svc.UpdateTemplate(&edited))
}

// E3.10 for ntfy (E8.3): an edit that gives a working linked provider no topic is still refused, switched off or not.
func TestUpdateTemplate_NtfySwitchedOffProviderEditCausingProblemRefused(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	off := models.NotificationProvider{Name: "off", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID, Enabled: false}
	require.NoError(t, db.Create(&off).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"message": {{toJSON .Message}}}`}
	err := svc.UpdateTemplate(&edited)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "want a validation error, got %v", err)
	assert.Equal(t, "template", validationErr.Field)
	assert.Contains(t, validationErr.Message, "off")
	assert.Contains(t, validationErr.Message, "sets no usable ntfy topic")
}

// E3.10 for ntfy (E8.3): the template refusal says the template sets no usable topic, which is also true when the new
// template sets an invalid one.
func TestUpdateTemplate_NtfyInvalidTemplateTopicMessage(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	linked := models.NotificationProvider{Name: "phone", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID, Enabled: true}
	require.NoError(t, db.Create(&linked).Error)

	edited := models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"topic": "bad.topic", "message": {{toJSON .Message}}}`}
	err := svc.UpdateTemplate(&edited)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "want a validation error, got %v", err)
	assert.Contains(t, validationErr.Message, "sets no usable ntfy topic")
	assert.NotContains(t, validationErr.Message, "bad.topic")
}

// E8.3: a stored row with a blank selector is treated as minimal, so a rename that sends "minimal" with a bad URL saves.
func TestUpdateProvider_NtfyBlankSelectorRenameWithMinimalAllowed(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	stored := models.NotificationProvider{Name: "old", Type: "ntfy", URL: ntfySaveHost, Template: "", Enabled: true}
	require.NoError(t, db.Create(&stored).Error)

	renamed := models.NotificationProvider{ID: stored.ID, Name: "new", Type: "ntfy", URL: ntfySaveHost, Template: "minimal", Enabled: true}
	require.NoError(t, svc.UpdateProvider(&renamed), "a blank and a minimal selector are the same selection")
}

// E8.3: templateSelectionUnchanged compares canonical selectors, so blank and minimal match, and a real change does not.
func TestTemplateSelectionUnchanged_CanonicalSelectors(t *testing.T) {
	tests := []struct {
		name     string
		provider models.NotificationProvider
		existing models.NotificationProvider
		want     bool
	}{
		{name: "blank stored, minimal requested", provider: models.NotificationProvider{Template: "minimal"}, existing: models.NotificationProvider{Template: ""}, want: true},
		{name: "minimal stored, blank requested", provider: models.NotificationProvider{Template: ""}, existing: models.NotificationProvider{Template: "Minimal"}, want: true},
		{name: "blank stored with text, custom requested", provider: models.NotificationProvider{Template: "custom", Config: "x"}, existing: models.NotificationProvider{Template: "", Config: "x"}, want: true},
		{name: "blank stored without text, custom requested", provider: models.NotificationProvider{Template: "custom", Config: "x"}, existing: models.NotificationProvider{Template: ""}, want: false},
		{name: "minimal stored, detailed requested", provider: models.NotificationProvider{Template: "detailed"}, existing: models.NotificationProvider{Template: "minimal"}, want: false},
		{name: "saved template ID kept case-sensitive", provider: models.NotificationProvider{Template: "ABC"}, existing: models.NotificationProvider{Template: "abc"}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, templateSelectionUnchanged(&tt.provider, &tt.existing))
		})
	}
}
