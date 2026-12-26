package services

import (
	"context"
	"testing"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// legacySettingsCases gives, for each generated type that predates the catalogue, the settings its url and
// token columns stand for.
var legacySettingsCases = map[string]map[string]any{
	"discord":  {"webhook_url": "the-url"},
	"slack":    {"webhook_url": "the-token"},
	"gotify":   {"base_url": "the-url", "token": "the-token"},
	"webhook":  {"url": "the-url"},
	"telegram": {"bot_token": "the-token", "chat_id": "the-url"},
	"pushover": {"user_key": "the-url", "api_token": "the-token"},
	"ntfy":     {"url": "the-url", "token": "the-token"},
}

func TestLegacyProviderSettings_MapsEveryEstablishedType(t *testing.T) {
	for providerType := range establishedGeneratedTypes {
		want, ok := legacySettingsCases[providerType]
		require.True(t, ok, "%s has no case", providerType)
		assert.Equal(t, want, legacyProviderSettings(providerType, "the-url", "the-token"), providerType)

		entry, ok := lookupCatalogEntry(providerType)
		require.True(t, ok, providerType)
		for key := range want {
			assert.True(t, offersSetting(entry, key), "%s.%s is not an offered setting", providerType, key)
		}
	}
	assert.Equal(t, legacySettingsCases["webhook"], legacyProviderSettings("generic", "the-url", "the-token"))
	assert.Equal(t, legacySettingsCases["ntfy"], legacyProviderSettings(" NTFY ", "the-url", "the-token"))
	assert.Empty(t, legacyProviderSettings("matrix", "the-url", "the-token"))
}

func TestReadProviderSettings_MergesColumnsAndServiceConfig(t *testing.T) {
	for providerType, want := range legacySettingsCases {
		got, err := readProviderSettings(models.NotificationProvider{Type: providerType, URL: "the-url"}, "the-token")
		require.NoError(t, err)
		assert.Equal(t, want, got, providerType)
	}

	stored := models.NotificationProvider{
		Type: "gotify", URL: "the-url",
		ServiceConfig: `{"base_url":"stale","token":"from-config","unknown":"dropped","transport":"dropped"}`,
	}
	got, err := readProviderSettings(stored, "")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"base_url": "the-url", "token": "from-config"}, got, "a filled column wins")

	// The address of a public service is not offered, so a stored value cannot redirect the credential.
	telegram := models.NotificationProvider{Type: "telegram", URL: "42", ServiceConfig: `{"base_url":"https://elsewhere.example"}`}
	got, err = readProviderSettings(telegram, "bot")
	require.NoError(t, err)
	assert.NotContains(t, got, "base_url")

	// The columns are complete on their own, so an unusable service_config never stops a send.
	broken := models.NotificationProvider{Type: "webhook", URL: "the-url", ServiceConfig: "{not json"}
	got, err = readProviderSettings(broken, "")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"url": "the-url"}, got)
}

func TestReadProviderSettings_RefusesTypesWithoutGeneratedSettings(t *testing.T) {
	for _, providerType := range []string{"email", "webpush", pingletProviderType, appriseProviderType, "nope"} {
		_, err := readProviderSettings(models.NotificationProvider{Type: providerType}, "")
		assert.Error(t, err, providerType)
	}
}

func TestProviderSettings_OpenedUnopenedAndFormRows(t *testing.T) {
	form := models.NotificationProvider{Type: "ntfy", URL: "the-url", Token: "typed"}
	got, err := providerSettings(form)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"url": "the-url", "token": "typed"}, got)

	for name, row := range map[string]models.NotificationProvider{
		"sealed": {Type: "ntfy", URL: "the-url", TokenEnc: "cipher"},
		"plain":  {Type: "ntfy", URL: "the-url", LegacyToken: "plain"},
	} {
		_, err = providerSettings(row)
		assert.ErrorIs(t, err, errProviderSettingsNotOpened, name)
	}

	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	opened, err := svc.providerWithCredential(models.NotificationProvider{Type: "ntfy", URL: "the-url", LegacyToken: "plain"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"url": "the-url", "token": "plain"}, opened.OpenedSettings)
	got, err = providerSettings(opened)
	require.NoError(t, err)
	assert.Equal(t, opened.OpenedSettings, got)

	dedicated, err := svc.providerWithCredential(models.NotificationProvider{Type: appriseProviderType, LegacyToken: "a:b"})
	require.NoError(t, err)
	assert.Equal(t, "a:b", dedicated.Token)
	assert.Nil(t, dedicated.OpenedSettings)
}

func TestProviderConfigMap_CarriesTheOpenedSettings(t *testing.T) {
	for providerType, want := range legacySettingsCases {
		config, err := providerConfigMap(models.NotificationProvider{Type: providerType, OpenedSettings: want}, nil, "minimal", "")
		require.NoError(t, err)
		for key, value := range want {
			assert.Equal(t, value, config[key], "%s.%s", providerType, key)
		}
		assert.Len(t, config, len(want)+3, providerType)
	}
	w, _ := newCapturingWrapper()
	_, err := buildNotifySender(models.NotificationProvider{Type: "gotify", URL: ntfySaveHost, LegacyToken: "plain"}, w)
	assert.ErrorIs(t, err, errProviderSettingsNotOpened)
}

func TestProviderDestinationURL_ReadsTheAddressSetting(t *testing.T) {
	for providerType, key := range map[string]string{"gotify": "base_url", "ntfy": "url", "webhook": "url"} {
		row := models.NotificationProvider{Type: providerType, OpenedSettings: map[string]any{key: " http://192.168.1.5 ", "token": "secret"}}
		address, ok := providerDestinationURL(row)
		assert.True(t, ok, providerType)
		assert.Equal(t, "http://192.168.1.5", address, providerType)
	}
	_, ok := providerDestinationURL(models.NotificationProvider{Type: "gotify", URL: "http://192.168.1.5", LegacyToken: "plain"})
	assert.False(t, ok, "a row that was not opened has no known address")
}

func TestPreviewProviderFor_DropsOpenedSettings(t *testing.T) {
	row := models.NotificationProvider{Type: "gotify", OpenedSettings: map[string]any{"base_url": "https://real.example", "token": "real"}}
	settings, err := providerSettings(previewProviderFor(row))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"base_url": "https://gotify.example", "token": "preview-token"}, settings)
}

func TestProviderAddressConfigured(t *testing.T) {
	for _, providerType := range []string{"discord", "gotify", "webhook", "telegram", "pushover", "ntfy", appriseProviderType, pingletProviderType, "nope"} {
		assert.True(t, ProviderAddressConfigured(models.NotificationProvider{Type: providerType, URL: "x", TokenEnc: "cipher"}), providerType)
		assert.False(t, ProviderAddressConfigured(models.NotificationProvider{Type: providerType, URL: "  ", TokenEnc: "cipher"}), providerType)
	}
}

func TestCheckNtfyTopic_UnopenedRowIsReported(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	row := models.NotificationProvider{Type: "ntfy", URL: ntfySaveHost + "/my-topic", Template: "minimal", TokenEnc: "cipher"}
	err := svc.checkNtfyTopic(row, []notify.Message{sendTestMessage("ntfy")})
	require.ErrorIs(t, err, errProviderSettingsNotOpened)
	assert.NotErrorIs(t, err, errNtfyTopicUnusable)
}

// A save checks the settings in the request, so a row loaded with its stored credential needs no opening.
func TestUpdateProvider_NtfyLoadedRowIsCheckedWithoutOpening(t *testing.T) {
	db := setupNotificationTestDB(t)
	row := unreadableNtfyRow(t, db, ntfySaveHost+"/my-topic", "minimal")
	svc := NewNotificationService(db, nil)

	row.URL = ntfySaveHost + "/other-topic"
	require.NoError(t, svc.UpdateProvider(&row))
	row.URL = ntfySaveHost
	requireNtfyTopicRefused(t, svc.UpdateProvider(&row))
}

// unreadableNtfyRow stores an enabled ntfy provider whose credential a service without a key cannot open.
func unreadableNtfyRow(t *testing.T, db *gorm.DB, address, template string) models.NotificationProvider {
	t.Helper()
	row := models.NotificationProvider{Name: "unreadable", Type: "ntfy", URL: address, Template: template, Enabled: true, Token: "ntfy-secret"}
	require.NoError(t, NewNotificationService(db, nil, WithSecretCipher(storedSecretCipher(t))).sealProviderToken(&row))
	require.NoError(t, db.Create(&row).Error)
	return reloadProvider(t, NewNotificationService(db, nil), row.ID)
}

func TestUpdateTemplate_SkipsAndLogsUnreadableNtfyProvider(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))
	row := unreadableNtfyRow(t, db, ntfySaveHost, tmpl.ID)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	withoutTopic := `{"message": {{toJSON .Message}}}`
	require.NoError(t, svc.UpdateTemplate(&models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: withoutTopic}))
	logged := false
	for _, entry := range hook.AllEntries() {
		logged = logged || entry.Data["provider_id"] == row.ID
	}
	assert.True(t, logged, "the skipped provider's ID is logged")

	// A readable provider linked to the same template still blocks the edit, and only it is named.
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("id = ?", tmpl.ID).Update("config", ntfyTopicTemplate).Error)
	readable := models.NotificationProvider{Name: "phone", Type: "ntfy", URL: ntfySaveHost, Template: tmpl.ID, LegacyToken: "plain"}
	require.NoError(t, db.Create(&readable).Error)
	err := svc.UpdateTemplate(&models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: withoutTopic})
	require.ErrorIs(t, err, errNtfyTopicUnusable)
	assert.Contains(t, err.Error(), "phone")
	assert.NotContains(t, err.Error(), "unreadable")
}

func TestStartupCheck_UnreadableNtfySettingsReason(t *testing.T) {
	db := setupNotificationTestDB(t)
	row := unreadableNtfyRow(t, db, ntfySaveHost, "minimal")
	svc := NewNotificationService(db, nil)
	reason, failed := svc.startupTemplateFailure(context.Background(), row, map[string]error{})
	assert.True(t, failed)
	assert.Equal(t, "saved settings cannot be read", reason)

	readable := models.NotificationProvider{Type: "ntfy", URL: ntfySaveHost, Template: "minimal", LegacyToken: "plain"}
	reason, _ = svc.startupTemplateFailure(context.Background(), readable, map[string]error{})
	assert.Equal(t, startupReasonNtfyTopic, reason)
}

func TestTestProvider_UnreadableCredentialComesBeforeTheNtfyTopic(t *testing.T) {
	db := setupNotificationTestDB(t)
	row := unreadableNtfyRow(t, db, ntfySaveHost, "minimal")
	w, rt := newCapturingWrapper()
	err := NewNotificationService(db, nil, WithNotifyTransportWrapper(w)).TestProvider(row)
	require.ErrorIs(t, err, ErrProviderCredentialUnreadable)
	assert.NotErrorIs(t, err, errNtfyTopicUnusable)
	assert.Empty(t, rt.requests)
}

func TestCheckProviderTopic_BlankAddressUsesTheSavedOne(t *testing.T) {
	db := setupNotificationTestDB(t)
	row := unreadableNtfyRow(t, db, ntfySaveHost, "minimal")
	form := models.NotificationProvider{ID: row.ID, Type: "ntfy", Template: "minimal"}

	keyless := NewNotificationService(db, nil)
	require.ErrorIs(t, keyless.CheckProviderTopic(form), ErrProviderCredentialUnreadable)
	svc := NewNotificationService(db, nil, WithSecretCipher(storedSecretCipher(t)))
	requireNtfyTopicRefused(t, svc.CheckProviderTopic(form))

	typed := form
	typed.URL = ntfySaveHost + "/my-topic"
	assert.NoError(t, keyless.CheckProviderTopic(typed), "a typed address needs no stored row")

	unknown := form
	unknown.ID = "missing"
	assert.NoError(t, svc.CheckProviderTopic(unknown))

	require.NoError(t, db.Migrator().DropTable(&models.NotificationProvider{}))
	assert.Error(t, svc.CheckProviderTopic(form))
}
