package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// savedTemplateText renders an event type and the message as JSON, so a send shows which text was used.
const savedTemplateText = `{"event": {{toJSON .EventType}}, "text": {{toJSON .Message}}}`

const savedTemplateID = "5b0c7e1a-3d2f-4a8b-9c6e-1f2a3b4c5d6e"

// savedTemplateSendService returns a service whose sends are captured, with the saved template stored when text is set.
func savedTemplateSendService(t *testing.T, text string) (*NotificationService, *gorm.DB, *capturingRoundTripper) {
	t.Helper()
	db := setupNotificationTestDB(t)
	if text != "" {
		require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Saved", Config: text}).Error)
	}
	w, rt := newCapturingWrapper()
	return NewNotificationService(db, nil, WithNotifyTransportWrapper(w)), db, rt
}

// savedTemplateWebhook is a webhook provider that selects the saved template by ID.
func savedTemplateWebhook(selector string) models.NotificationProvider {
	return models.NotificationProvider{ID: "p-hook", Name: "Hook", Type: "webhook", URL: "https://hooks.example.test/in", Template: selector}
}

func TestSavedTemplate_SendUsesTheSelectedTemplateText(t *testing.T) {
	svc, _, rt := savedTemplateSendService(t, savedTemplateText)

	svc.dispatchViaNotify(context.Background(), savedTemplateWebhook(savedTemplateID), "uptime_down", "Title", "It's down", nil)

	body := lastAppriseBody(t, rt)
	assert.Equal(t, "uptime_down", body["event"])
	assert.Equal(t, "It's down", body["text"])
}

func TestSavedTemplate_SendUsesTheCurrentTextAfterAnEdit(t *testing.T) {
	svc, db, rt := savedTemplateSendService(t, savedTemplateText)
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("id = ?", savedTemplateID).
		Update("config", `{"edited": {{toJSON .Message}}}`).Error)

	svc.dispatchViaNotify(context.Background(), savedTemplateWebhook(savedTemplateID), "test", "Title", "next", nil)

	body := lastAppriseBody(t, rt)
	assert.Equal(t, "next", body["edited"])
	assert.NotContains(t, body, "text", "the stored text from before the edit is not used")
}

func TestSavedTemplate_MissingTemplateSendsMinimalWithoutTheSavedText(t *testing.T) {
	svc, _, rt := savedTemplateSendService(t, "")

	svc.dispatchViaNotify(context.Background(), savedTemplateWebhook(savedTemplateID), "test", "Title", "M", nil)

	body := lastAppriseBody(t, rt)
	assert.NotContains(t, body, "text", "the built-in Minimal payload is sent")
	assert.Equal(t, "M", body["message"])
}

func TestSavedTemplate_ProviderForSendFallsBackOnlyWhenTheTemplateCannotBeUsed(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, savedTemplateText)

	used := svc.providerForSend(savedTemplateWebhook(savedTemplateID))
	assert.Equal(t, "custom", used.Template)
	assert.Equal(t, savedTemplateText, used.Config)

	missing := svc.providerForSend(savedTemplateWebhook("gone"))
	assert.Equal(t, "minimal", missing.Template)
	assert.Empty(t, missing.Config)

	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))
	unreadable := svc.providerForSend(savedTemplateWebhook(savedTemplateID))
	assert.Equal(t, "minimal", unreadable.Template, "a read failure at send falls back to Minimal too")
	assert.Empty(t, unreadable.Config)
}

func TestSavedTemplate_ResolveReportsMissingAndUnreadableDifferently(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, savedTemplateText)

	_, err := svc.resolveSavedTemplate(savedTemplateWebhook("gone"))
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
	assert.False(t, errors.Is(err, ErrSavedTemplateUnreadable))

	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))
	_, err = svc.resolveSavedTemplate(savedTemplateWebhook(savedTemplateID))
	assert.True(t, errors.Is(err, ErrSavedTemplateUnreadable))
	assert.False(t, errors.As(err, &validation))
}

func TestSavedTemplate_ResolveLeavesBuiltInSelectorsAlone(t *testing.T) {
	svc, _, _ := savedTemplateSendService(t, "")
	for _, selector := range []string{"", "minimal", "Detailed", "custom"} {
		got, err := svc.resolveSavedTemplate(savedTemplateWebhook(selector))
		require.NoError(t, err)
		assert.Equal(t, selector, got.Template)
	}
}

func TestSavedTemplate_TestProviderRefusesAMissingTemplateBeforeSending(t *testing.T) {
	svc, _, rt := savedTemplateSendService(t, "")

	err := svc.TestProvider(savedTemplateWebhook("gone"))
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
	assert.Empty(t, rt.requests, "nothing is sent")
}

func TestSavedTemplate_TestProviderReportsAFailedReadAsNotAValidationError(t *testing.T) {
	svc, db, rt := savedTemplateSendService(t, savedTemplateText)
	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))

	err := svc.TestProvider(savedTemplateWebhook(savedTemplateID))
	assert.True(t, errors.Is(err, ErrSavedTemplateUnreadable))
	var validation *ProviderValidationError
	assert.False(t, errors.As(err, &validation))
	assert.Empty(t, rt.requests)
}

func TestSavedTemplate_TestProviderSendsTheSavedText(t *testing.T) {
	svc, _, rt := savedTemplateSendService(t, savedTemplateText)

	require.NoError(t, svc.TestProvider(savedTemplateWebhook(savedTemplateID)))

	body := lastAppriseBody(t, rt)
	assert.Equal(t, "test", body["event"])
}

func TestSavedTemplate_PreviewMatchesWhatSendingPosts(t *testing.T) {
	svc, _, rt := savedTemplateSendService(t, savedTemplateText)
	data := map[string]any{"Title": "T", "Message": "It's \"quoted\"", "EventType": "uptime_down"}

	selected, _, err := svc.RenderTemplate(savedTemplateWebhook(savedTemplateID), data)
	require.NoError(t, err)
	inline, _, err := svc.RenderTemplate(models.NotificationProvider{Type: "webhook", Template: "custom", Config: savedTemplateText}, data)
	require.NoError(t, err)

	assert.Equal(t, inline, selected)
	assert.Empty(t, rt.requests, "a preview makes no network request")
}

func TestSavedTemplate_PreviewReportsMissingAndUnreadable(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, savedTemplateText)
	data := map[string]any{"Message": "M", "EventType": "preview"}

	_, _, err := svc.RenderTemplate(savedTemplateWebhook("gone"), data)
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)

	require.NoError(t, db.Migrator().DropTable(&models.NotificationTemplate{}))
	_, _, err = svc.RenderTemplate(savedTemplateWebhook(savedTemplateID), data)
	assert.True(t, errors.Is(err, ErrSavedTemplateUnreadable))
}

func TestSavedTemplate_CheckRefusesABrokenSavedTemplateOnTheTemplateField(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, "")
	// Stored directly, as a template saved before the check existed.
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Old", Config: `{"content": {{.Message}}}`}).Error)

	discord := models.NotificationProvider{Type: "discord", Template: savedTemplateID}
	err := svc.CheckProviderTemplate(discord)
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
}

func TestSavedTemplate_SaveRefusesAnUnknownSelectorOnCreateOrWhenItChanges(t *testing.T) {
	svc, _, _ := savedTemplateSendService(t, "")

	create := savedTemplateWebhook("gone")
	requireValidationField(t, svc.validateCustomProviderTemplate(context.Background(), &create, nil), "template")

	stored := savedTemplateWebhook("gone")
	changed := savedTemplateWebhook("other-gone")
	requireValidationField(t, svc.validateCustomProviderTemplate(context.Background(), &changed, &stored), "template")
}

func TestSavedTemplate_SaveKeepsAProviderWhoseTemplateWasDeleted(t *testing.T) {
	svc, _, _ := savedTemplateSendService(t, "")

	stored := savedTemplateWebhook("gone")
	unchanged := savedTemplateWebhook("gone")
	require.NoError(t, svc.validateCustomProviderTemplate(context.Background(), &unchanged, &stored), "renaming or disabling is not locked out")
	assert.Equal(t, "gone", unchanged.Template, "the stored ID is kept")
}

func TestSavedTemplate_SaveChecksALinkedSelectionAgainstItsType(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, "")
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Shared", Config: `{"content": {{toJSON .Message}}}`}).Error)

	ok := models.NotificationProvider{Type: "discord", Template: savedTemplateID}
	require.NoError(t, svc.validateCustomProviderTemplate(context.Background(), &ok, nil))

	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("id = ?", savedTemplateID).Update("config", `{"content": {{.Message}}}`).Error)
	bad := models.NotificationProvider{Type: "discord", Template: savedTemplateID}
	err := svc.validateCustomProviderTemplate(context.Background(), &bad, nil)
	var validation *ProviderValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "template", validation.Field)
}

func TestSavedTemplate_ApprisePicksTheSavedTextForItsCheck(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, "")
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Body", Config: `{"body": {{toJSON .Message}}}`}).Error)

	provider := models.NotificationProvider{Type: appriseProviderType, Template: savedTemplateID}
	require.NoError(t, svc.validateCustomProviderTemplate(context.Background(), &provider, nil))
	assert.Equal(t, savedTemplateID, provider.Template, "the stored selector is the ID, not the text")
}

func TestSavedTemplate_SelectorHelpers(t *testing.T) {
	assert.False(t, isSavedTemplateSelector(""))
	assert.False(t, isSavedTemplateSelector("  Minimal "))
	assert.True(t, isSavedTemplateSelector(savedTemplateID))
}
