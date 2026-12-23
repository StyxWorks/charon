package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// realSendDataKeys are the only keys a real send puts in notify.Message.Data for a JSON provider type.
var realSendDataKeys = []string{"HostName", "HostIP", "ServiceCount", "Services"}

func TestRealisticProbes_DataHasOnlyTheKeysARealSendHas(t *testing.T) {
	probes := realisticProbeMessages("webhook")
	require.NotEmpty(t, probes)
	for _, msg := range probes {
		if msg.Data == nil {
			continue
		}
		assert.Len(t, msg.Data, len(realSendDataKeys), "probe %q carries keys a real send never has", msg.EventType)
		for _, key := range realSendDataKeys {
			assert.Contains(t, msg.Data, key)
		}
	}
}

func TestRealisticProbes_IncludeFullPartialAndEmptyEventData(t *testing.T) {
	var full, partial, empty int
	for _, msg := range realisticProbeMessages("webhook") {
		switch {
		case msg.Data == nil || msg.Data["HostName"] == nil:
			empty++
		case msg.Data["HostIP"] == nil:
			partial++
		default:
			full++
		}
	}
	assert.NotZero(t, full, "full event data is probed")
	assert.NotZero(t, partial, "batched service-down data without HostIP is probed")
	assert.NotZero(t, empty, "an empty event is probed")
}

func TestCheckProviderTemplate_RefusesTemplatesThatBreakWithoutEventData(t *testing.T) {
	templates := map[string]string{
		"if guard on Data":      `{"message": {{toJSON .Message}}{{if .Data}}, "count": {{index .Data "ServiceCount"}}{{end}}}`,
		"with guard on Data":    `{"message": {{toJSON .Message}}{{with .Data}}, "count": {{index . "ServiceCount"}}{{end}}}`,
		"bare count":            `{"message": {{toJSON .Message}}, "count": {{index .Data "ServiceCount"}}}`,
		"len of services":       `{"message": {{toJSON .Message}}, "count": {{len (index .Data "Services")}}}`,
		"guarded by has-length": `{"message": {{toJSON .Message}}{{if (index .Data "HostIP")}}, "ip": {{index .Data "HostIP"}}{{end}}}`,
	}
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	for name, text := range templates {
		t.Run(name, func(t *testing.T) {
			provider := *newCheckWebhook("probe", "custom", text)
			requireRefusedTemplate(t, svc.CheckProviderTemplate(provider))
		})
	}
}

func TestSendTestMessage_DataMatchesARealSend(t *testing.T) {
	for _, providerType := range []string{"webhook", "pinglet"} {
		msg := sendTestMessage(providerType)
		assert.Equal(t, notifyMessageDataFor(providerType, nil), msg.Data, "Send Test carries the data shape of a real send for %s", providerType)
	}
}

func TestPreviewSampleData_ServicesAreDownInfoList(t *testing.T) {
	sample := PreviewSampleData(nil)
	services, ok := sample["Services"].([]monitorDownInfo)
	require.True(t, ok, "Services is a list shaped like a real send's list")
	require.NotEmpty(t, services)
	assert.NotEmpty(t, services[0].Name)
	assert.Equal(t, "Preview Title", sample["Title"])
	assert.Equal(t, "preview", sample["EventType"])
}

func TestRenderTemplate_PreviewRangesOverServiceNames(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	text := `{"message": {{toJSON .Message}}, "names": [{{range $i, $s := (index .Data "Services")}}{{if $i}}, {{end}}{{toJSON $s.Name}}{{end}}]}`
	provider := *newCheckWebhook("preview", "custom", text)

	rendered, _, err := svc.RenderTemplate(provider, PreviewSampleData(nil))
	require.NoError(t, err)
	assert.Contains(t, rendered, `"names": ["preview-service"]`)
}

func TestCheckProviderTemplate_LegacyInlineSelectorIsCustom(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("legacy", "webhook-json", escapedWebhookTemplate)

	require.NoError(t, svc.CheckProviderTemplate(provider), "a non-built-in selector with inline text sends that text, as before")

	resolved, err := svc.resolveSavedTemplate(provider)
	require.NoError(t, err)
	assert.Equal(t, "custom", resolved.Template)
	assert.Equal(t, escapedWebhookTemplate, resolved.Config)
}

func TestCheckProviderTemplate_UUIDSelectorWithoutTemplateFallsBackAsMissing(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("gone", uuid.NewString(), escapedWebhookTemplate)

	err := svc.CheckProviderTemplate(provider)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr))
	assert.Equal(t, "template", validationErr.Field)
	assert.Equal(t, unknownTemplateMessage, validationErr.Message)
}

func TestCheckProviderTemplate_InvalidJSONOnPlainTextHasItsOwnMessage(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("trailing", "custom", `{"text": "plain",}`)

	err := svc.CheckProviderTemplate(provider)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr))
	assert.Equal(t, invalidTemplateJSONMessage, validationErr.Message)
	assert.True(t, strings.HasPrefix(validationErr.Message, "The template does not produce valid JSON"))
	assert.NotEqual(t, CustomTemplateRefusalMessage, validationErr.Message)
}

func TestCheckProviderTemplate_ToJSONMessageStaysForQuoteBreakage(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("quotes", "custom", unescapedWebhookTemplate)

	requireTemplateRefusal(t, svc.CheckProviderTemplate(provider))
}

func TestCreateProvider_EmailNormalisesCustomTemplateToMinimal(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	provider := models.NotificationProvider{Name: "mail", Type: "email", URL: "notify@example.com", Enabled: true, Template: "custom", Config: unescapedWebhookTemplate}

	require.NoError(t, svc.CreateProvider(&provider))
	assert.Equal(t, "minimal", provider.Template)
	assert.Empty(t, provider.Config)
}

func TestUpdateTemplate_EmailRowsDoNotBlockAnEdit(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tpl := models.NotificationTemplate{ID: "tpl-mail", Name: "Mail", Config: escapedWebhookTemplate}
	require.NoError(t, db.Create(&tpl).Error)
	// A stored email row linked to the template, written directly as an older save would have left it.
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-mail", Name: "mail", Type: "email", URL: "notify@example.com", Enabled: true, Template: tpl.ID}).Error)

	tpl.Config = `{"text": {{toJSON .Message}}, "n": 1}`
	require.NoError(t, svc.UpdateTemplate(&tpl))
}

func TestDeleteTemplate_OnlyEmailRowsLinkedIsAllowed(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tpl := models.NotificationTemplate{ID: "tpl-mail-only", Name: "Mail only", Config: escapedWebhookTemplate}
	require.NoError(t, db.Create(&tpl).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-mail-2", Name: "mail", Type: "email", URL: "notify@example.com", Enabled: true, Template: tpl.ID}).Error)

	require.NoError(t, svc.DeleteTemplate(tpl.ID))

	var row models.NotificationProvider
	require.NoError(t, db.First(&row, "id = ?", "p-mail-2").Error)
	assert.Equal(t, "minimal", row.Template, "the email row's selector is reset in the same transaction")
}

func TestDeleteTemplate_JSONRowStillBlocks(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tpl := models.NotificationTemplate{ID: "tpl-json", Name: "JSON", Config: escapedWebhookTemplate}
	require.NoError(t, db.Create(&tpl).Error)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-json", Name: "hook", Type: "webhook", URL: probeSafeURL, Enabled: true, Template: tpl.ID}).Error)

	var inUse *TemplateInUseError
	require.True(t, errors.As(svc.DeleteTemplate(tpl.ID), &inUse))
	assert.Equal(t, []string{"hook"}, inUse.Providers)
}

func TestWarnUnsendableProviderTemplates_CancelledContextStopsWithoutPanic(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-stop", Name: "stop", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: unescapedWebhookTemplate, Enabled: true}).Error)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc.WarnUnsendableProviderTemplates(ctx)

	assert.Empty(t, startupTemplateWarnings(hook), "a stopped check warns about nothing it did not reach")
}

// The start-up check ends between two providers when its context does: the providers were read, but none is checked.
func TestWarnUnsendableProviderTemplates_StopsBetweenProvidersWhenTheContextEnds(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-stop", Name: "stop", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: unescapedWebhookTemplate, Enabled: true}).Error)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.NoError(t, db.Callback().Query().After("*").Register("test:cancel_after_read", func(*gorm.DB) { cancel() }))
	svc.WarnUnsendableProviderTemplates(ctx)

	assert.Empty(t, startupTemplateWarnings(hook))
	require.NotNil(t, hook.LastEntry())
	assert.Equal(t, startupCheckStoppedMessage, hook.LastEntry().Message)
}

// A delete that fails after the email rows were set back to Minimal undoes that reset, so nothing is half changed.
func TestDeleteTemplate_FailedDeleteKeepsTheLinkedRows(t *testing.T) {
	svc, db, _ := savedTemplateSendService(t, savedTemplateText)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "p-mail", Name: "mail", Type: "email", Template: savedTemplateID}).Error)
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register("test:fail_delete", func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("delete failed"))
	}))

	err := svc.DeleteTemplate(savedTemplateID)

	require.ErrorContains(t, err, "delete notification template")
	var row models.NotificationProvider
	require.NoError(t, db.First(&row, "id = ?", "p-mail").Error)
	assert.Equal(t, savedTemplateID, row.Template)
	_, err = svc.GetTemplate(savedTemplateID)
	require.NoError(t, err, "the template is still stored")
}

func TestStartupCheckKey_SameTypeAndTextShareOneCheck(t *testing.T) {
	a := models.NotificationProvider{Type: "webhook", Template: "custom", Config: escapedWebhookTemplate}
	b := models.NotificationProvider{Name: "other", Type: "WEBHOOK", Template: "custom", Config: escapedWebhookTemplate}
	c := models.NotificationProvider{Type: "webhook", Template: "custom", Config: unescapedWebhookTemplate}

	assert.Equal(t, startupCheckKey(a), startupCheckKey(b))
	assert.NotEqual(t, startupCheckKey(a), startupCheckKey(c))
}

func TestDispatchViaNotify_LogsFixedReasonForTemplateRenderFailure(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()
	provider := models.NotificationProvider{ID: "p-render", Name: "render", Type: "webhook", URL: probeSafeURL, Template: "custom", Config: `{"text": {{.Message}}}`, Enabled: true}
	require.NoError(t, db.Create(&provider).Error)

	svc.dispatchViaNotify(context.Background(), provider, "test", "Title", "Message", nil)

	var found bool
	for _, entry := range hook.AllEntries() {
		if entry.Level.String() != "error" {
			continue
		}
		if reason, _ := entry.Data["reason"].(string); reason == customTemplateSendFailedReason {
			found = true
			assert.NotContains(t, entry.Message, "{{")
		}
		if logged, ok := entry.Data["error"].(error); ok {
			assert.NotContains(t, logged.Error(), "{{", "the template text never reaches the log")
		}
	}
	assert.True(t, found, "a template failure logs the fixed reason")
}

// requireRefusedTemplate asserts err refuses a custom template on the config field, with any fixed message.
func requireRefusedTemplate(t *testing.T, err error) {
	t.Helper()
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "config", validationErr.Field)
	assert.NotContains(t, validationErr.Error(), "{{", "a refusal never quotes the template")
}

// requireInvalidJSONRefusal asserts err refuses a template whose plain render is not JSON.
func requireInvalidJSONRefusal(t *testing.T, err error) {
	t.Helper()
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "config", validationErr.Field)
	assert.Equal(t, invalidTemplateJSONMessage, validationErr.Message)
}
