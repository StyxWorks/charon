package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// unescapedWebhookTemplate inserts the message without toJSON. It renders for a plain sentence, but the probe
// text with quotes and line breaks makes the payload invalid JSON.
const unescapedWebhookTemplate = `{"text": "{{.Message}}"}`

// escapedWebhookTemplate escapes every inserted value, so it is valid for any message.
const escapedWebhookTemplate = `{"text": {{toJSON .Message}}}`

// probeSafeURL is a literal public address, so no test depends on DNS.
const probeSafeURL = "https://93.184.216.34/hooks/charon"

func newCheckWebhook(name, template, config string) *models.NotificationProvider {
	return &models.NotificationProvider{
		Name:     name,
		Type:     "webhook",
		URL:      probeSafeURL,
		Template: template,
		Config:   config,
		Enabled:  true,
	}
}

func requireTemplateRefusal(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr), "error must be a ProviderValidationError: %v", err)
	assert.Equal(t, "config", validationErr.Field)
	assert.Equal(t, CustomTemplateRefusalMessage, validationErr.Message)
	assert.NotContains(t, validationErr.Error(), "{{", "a refusal never quotes the template")
}

func TestCreateProvider_RefusesUnescapedCustomTemplate(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)

	provider := newCheckWebhook("unescaped", "custom", unescapedWebhookTemplate)
	requireTemplateRefusal(t, svc.CreateProvider(provider))

	var count int64
	require.NoError(t, db.Model(&models.NotificationProvider{}).Count(&count).Error)
	assert.Zero(t, count, "a refused provider is not stored")
}

func TestCreateProvider_AcceptsEscapedCustomTemplate(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)

	require.NoError(t, svc.CreateProvider(newCheckWebhook("escaped", "custom", escapedWebhookTemplate)))
}

func TestCheckProviderTemplate_RefusesUnescapedInsertionOfEventData(t *testing.T) {
	// A bare value from event data is valid only with the probe that carries it, so the no-data probe refuses it.
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("bare", "custom", `{"count": {{index .Data "ServiceCount"}}}`)
	requireInvalidJSONRefusal(t, svc.CheckProviderTemplate(provider))
}

func TestCheckProviderTemplate_RefusesUnescapedHostNameInEventData(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("host", "custom", `{"host": "{{index .Data "HostName"}}"}`)
	requireTemplateRefusal(t, svc.CheckProviderTemplate(provider))
}

func TestCheckProviderTemplate_SyntaxErrorKeepsLegacyMessage(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("broken", "custom", `{"broken": "{{.Title"}`)

	err := svc.CheckProviderTemplate(provider)
	require.Error(t, err)
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr))
	assert.Equal(t, "config", validationErr.Field)
	assert.Equal(t, legacyProviderValidationMessage, validationErr.Message)
	assert.NotContains(t, validationErr.Error(), "{{.Title")
}

func TestCheckProviderTemplate_SkippedWhenHermesDoesNotUseCustomText(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)

	// Minimal and detailed ignore the custom text, so a broken text is not checked.
	assert.NoError(t, svc.CheckProviderTemplate(*newCheckWebhook("minimal", "minimal", unescapedWebhookTemplate)))
	assert.NoError(t, svc.CheckProviderTemplate(*newCheckWebhook("detailed", "detailed", unescapedWebhookTemplate)))
	// An empty custom text is not a custom payload either.
	assert.NoError(t, svc.CheckProviderTemplate(*newCheckWebhook("empty", "custom", "")))
}

func TestCheckProviderTemplate_EmailHasNoJSONBodyToCheck(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Name: "mail", Type: "email", Template: "custom", Config: unescapedWebhookTemplate}
	assert.NoError(t, svc.CheckProviderTemplate(provider))
}

func TestCheckProviderTemplate_AppriseRefusesUnescapedBody(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := newGuardAppriseProvider(t, "custom", `{"body": "{{.Message}}"}`)
	requireTemplateRefusal(t, svc.CheckProviderTemplate(provider))

	escaped := newGuardAppriseProvider(t, "custom", `{"body": {{toJSON .Message}}}`)
	assert.NoError(t, svc.CheckProviderTemplate(escaped))
}

func TestCheckProviderTemplate_DoesNotChangeTheRefusalForAUnrelatedPayload(t *testing.T) {
	// A template that is valid JSON for every message passes, even though its text has quotes and line breaks.
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("plain", "custom", `{"title": "Alert", "text": {{toJSON .Message}}, "time": {{toJSON .Time}}}`)
	require.NoError(t, svc.CheckProviderTemplate(provider))
}

func TestUpdateProvider_UnchangedBrokenTemplateCanBeRenamedAndDisabled(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	require.NoError(t, svc.CreateProvider(newCheckWebhook("ok", "custom", escapedWebhookTemplate)))

	var stored models.NotificationProvider
	require.NoError(t, db.Where("name = ?", "ok").First(&stored).Error)
	// Simulate a provider saved before the check existed: the stored text is broken.
	require.NoError(t, db.Model(&stored).Update("config", unescapedWebhookTemplate).Error)

	rename := models.NotificationProvider{
		ID: stored.ID, Name: "renamed", Type: "webhook", URL: probeSafeURL,
		Template: "custom", Config: unescapedWebhookTemplate, Enabled: false,
	}
	require.NoError(t, svc.UpdateProvider(&rename), "a rename or switch-off with the same template text is not checked (E3.15)")
}

func TestUpdateProvider_ChangedTemplateTextIsChecked(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	require.NoError(t, svc.CreateProvider(newCheckWebhook("ok", "custom", escapedWebhookTemplate)))

	var stored models.NotificationProvider
	require.NoError(t, db.Where("name = ?", "ok").First(&stored).Error)

	update := models.NotificationProvider{
		ID: stored.ID, Name: "ok", Type: "webhook", URL: probeSafeURL,
		Template: "custom", Config: unescapedWebhookTemplate, Enabled: true,
	}
	requireTemplateRefusal(t, svc.UpdateProvider(&update))
}

func TestUpdateProvider_ChangedTemplateSelectionIsChecked(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	require.NoError(t, svc.CreateProvider(newCheckWebhook("minimal", "minimal", "")))

	var stored models.NotificationProvider
	require.NoError(t, db.Where("name = ?", "minimal").First(&stored).Error)

	update := models.NotificationProvider{
		ID: stored.ID, Name: "minimal", Type: "webhook", URL: probeSafeURL,
		Template: "custom", Config: unescapedWebhookTemplate, Enabled: true,
	}
	requireTemplateRefusal(t, svc.UpdateProvider(&update))
}

func TestTestProvider_RefusesStoredUnescapedTemplateBeforeAnySend(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("stored", "custom", unescapedWebhookTemplate)

	// The URL is a literal public address and the check runs first, so no request is made.
	requireTemplateRefusal(t, svc.TestProvider(provider))
}

func TestTestProvider_RefusalNeverQuotesTheTemplate(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("stored", "custom", unescapedWebhookTemplate)

	err := svc.TestProvider(provider)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), unescapedWebhookTemplate)
}

// storeConfigBypassingCheck writes config onto a stored provider without the save check. It stands for a row saved
// before the check existed, which the send-time guard must still refuse.
func storeConfigBypassingCheck(t *testing.T, db *gorm.DB, id, config string) {
	t.Helper()
	require.NoError(t, db.Model(&models.NotificationProvider{}).Where("id = ?", id).Update("config", config).Error)
}

// unescapedOnlyForCertEvents inserts the message without toJSON for the certificate events only. Every other event
// renders escaped, so a check that looked at one event type would accept it.
const unescapedOnlyForCertEvents = `{{if eq .EventType "cert"}}{"text": "{{.Message}}"}{{else if eq .EventType "cert_expiry"}}{"text": "{{.Message}}"}{{else}}{"text": {{toJSON .Message}}}{{end}}`

func TestCheckProviderTemplate_RefusesTemplateUnescapedForOneEventType(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("cert-only", "custom", unescapedOnlyForCertEvents)
	requireTemplateRefusal(t, svc.CheckProviderTemplate(provider))
}

func TestCheckProviderTemplate_AcceptsTemplateValidForEveryEventType(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("all-events", "custom",
		`{"text": {{toJSON .Message}}, "event": {{toJSON .EventType}}, "host": {{toJSON (index .Data "HostName")}}, "services": {{toJSON (index .Data "Services")}}}`)
	require.NoError(t, svc.CheckProviderTemplate(provider))
}

func TestRealisticProbeMessages_CoverEveryEventTypeWithAndWithoutData(t *testing.T) {
	probes := realisticProbeMessages("webhook")
	types := notificationEventTypes()
	assert.Len(t, probes, 3*len(types), "each event type is rendered with full, partial and no event data")

	seen := map[string]int{}
	for _, probe := range probes {
		seen[probe.EventType]++
	}
	for _, eventType := range types {
		assert.Equal(t, 3, seen[eventType], "event %q must be probed with full, partial and no data", eventType)
	}
	assert.Contains(t, types, "test", "the test send is probed too")
	assert.Contains(t, types, "cert_expiry")
	assert.Contains(t, types, "uptime")
}

func TestRealisticProbeMessages_CarryAwkwardHostAndServiceNames(t *testing.T) {
	var withData map[string]any
	for _, probe := range realisticProbeMessages("webhook") {
		if probe.Data != nil {
			withData = probe.Data
			break
		}
	}
	require.NotNil(t, withData)
	assert.Contains(t, withData["HostName"], "'")
	assert.Contains(t, withData["HostName"], "\"")
	assert.Contains(t, withData["HostName"], "\n")
}

func TestCheckProviderTemplate_RefusesUnescapedServiceNameInHostDownData(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := *newCheckWebhook("svc", "custom", `{"services": [{{range $i, $s := (index .Data "Services")}}{{if $i}},{{end}}"{{$s.Name}}"{{end}}]}`)
	requireTemplateRefusal(t, svc.CheckProviderTemplate(provider))
}

func TestCheckProviderTemplate_RealSenderRefusesPayloadTheProviderRejects(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)

	// Valid JSON, but Discord needs content or embeds, so its real sender refuses it.
	discord := models.NotificationProvider{
		Name: "discord", Type: "discord", URL: "https://discord.com/api/webhooks/1/a",
		Template: "custom", Config: `{"username": {{toJSON .Message}}}`, Enabled: true,
	}
	requireTemplateRefusal(t, svc.CheckProviderTemplate(discord))

	discord.Config = `{"content": {{toJSON .Message}}}`
	assert.NoError(t, svc.CheckProviderTemplate(discord), "a payload the provider accepts is not refused")
}

func TestCheckProviderTemplate_RealSenderRefusesTelegramWithoutText(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	telegram := models.NotificationProvider{
		Name: "telegram", Type: "telegram", URL: "1000000", Token: "1000000:token",
		Template: "custom", Config: `{"title": {{toJSON .Title}}}`, Enabled: true,
	}
	requireTemplateRefusal(t, svc.CheckProviderTemplate(telegram))
}

func TestProviderBoxTicked_ReadsTheSingleEventList(t *testing.T) {
	all := models.NotificationProvider{
		NotifyProxyHosts: true, NotifyRemoteServers: true, NotifyDomains: true, NotifyCerts: true,
		NotifyUptime: true, NotifySecurityWAFBlocks: true, NotifySecurityACLDenies: true,
		NotifySecurityRateLimitHits: true, NotifySecurityCrowdSecDecisions: true,
	}
	for _, eventType := range notificationEventTypes() {
		assert.True(t, providerBoxTicked(all, eventType), "event %q is subscribed by its box", eventType)
	}
	assert.True(t, providerBoxTicked(models.NotificationProvider{}, "test"), "test is always subscribed")
	assert.False(t, providerBoxTicked(all, "unknown_event"), "an unknown event is never subscribed")
	assert.False(t, providerBoxTicked(models.NotificationProvider{}, "cert_expiry"))
}
