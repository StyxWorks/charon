package services

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestPresentProvider_ColumnRowShowsNoAddressOrSecret(t *testing.T) {
	for providerType, sample := range columnRowCases {
		t.Run(providerType, func(t *testing.T) {
			svc := newSettingsService(t)
			row := createColumnRow(t, svc.DB, storedSecretCipher(t), providerType)
			require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET service_config = ? WHERE id = ?", `{"token":"fake-in-config"}`, row.ID).Error)

			presented := reloadProvider(t, svc, row.ID)
			PresentProvider(&presented)
			body, err := json.Marshal(presented)
			require.NoError(t, err)
			assert.NotContains(t, strings.ToLower(string(body)), "fake")
			assert.Empty(t, presented.URL)
			assert.Empty(t, presented.LegacyURL)
			assert.Empty(t, presented.ServiceConfig)
			assert.NotEmpty(t, sample.url)
			assert.True(t, presented.HasToken)

			spec := mustSpec(t, providerType)
			for i := range spec.Settings {
				key := spec.Settings[i].Key
				_, shown := presented.Settings[key]
				assert.False(t, shown && spec.Settings[i].Secret, key)
			}
			assert.True(t, ProviderHasDestination(presented))
		})
	}
}

func TestPresentProvider_DedicatedTypeKeepsItsColumns(t *testing.T) {
	row := models.NotificationProvider{Type: "email", URL: "ops@example.com", LegacyToken: "x"}
	PresentProvider(&row)
	assert.Equal(t, "ops@example.com", row.URL)
	assert.True(t, row.HasToken)
	assert.Nil(t, row.Settings)
	assert.True(t, ProviderHasDestination(row))

	unknown := models.NotificationProvider{Type: "gone_type", URL: "x", ServiceConfig: `{"values":{"a":"b"}}`, SettingsVersion: sealedSettingsVersion}
	PresentProvider(&unknown)
	assert.Empty(t, unknown.URL)
	assert.Empty(t, unknown.ServiceConfig, "a sealed-form row never shows its columns, whatever its type")
}

func TestStoredSettingsView_ValueStoredAsSecretStaysHidden(t *testing.T) {
	row := models.NotificationProvider{
		Type: "gotify", SettingsVersion: sealedSettingsVersion, LegacyToken: "sealed",
		ServiceConfig: `{"values":{},"secret_keys":["base_url"]}`,
	}
	values, secrets := storedSettingsView(mustSpec(t, "gotify"), row)
	assert.Empty(t, values)
	assert.Equal(t, []string{"base_url"}, secrets)

	row.ServiceConfig = "{"
	values, secrets = storedSettingsView(mustSpec(t, "gotify"), row)
	assert.Empty(t, values)
	assert.Empty(t, secrets)
}

func TestSettingsCarrySecret(t *testing.T) {
	for name, tt := range map[string]struct {
		providerType string
		settings     map[string]any
		want         bool
	}{
		"secret":                        {"gotify", map[string]any{"token": "x"}, true},
		"blank secret":                  {"gotify", map[string]any{"token": " "}, false},
		"secret recipient":              {"pushover", map[string]any{"user_key": "x"}, true},
		"secret address is let through": {"ntfy", map[string]any{"url": "https://ntfy.example.test/a"}, false},
		"not secret":                    {"telegram", map[string]any{"chat_id": "1"}, false},
		"unknown type":                  {"nope", map[string]any{"a": "x"}, true},
		"dedicated type":                {"email", map[string]any{"a": "x"}, true},
		"nothing":                       {"nope", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, SettingsCarrySecret(tt.providerType, tt.settings))
		})
	}
}

func TestProviderTypes_ListsEveryTypeWithSwitchAndCount(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	require.NoError(t, svc.DB.Where("key LIKE ?", "%notifiarr%").Delete(&models.Setting{}).Error)
	createWithSettings(t, svc, "gotify")
	createWithSettings(t, svc, "gotify")
	switchOffProviderType(t, svc, FlagGotifyServiceEnabled)

	types, err := svc.ProviderTypes()
	require.NoError(t, err)
	require.Len(t, types, len(providerCatalog()))
	assert.True(t, slices.IsSortedFunc(types, func(a, b ProviderTypeInfo) int {
		return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	}))
	byType := map[string]ProviderTypeInfo{}
	for _, info := range types {
		byType[info.Type] = info
		assert.NotEmpty(t, info.Categories, info.Type)
		assert.NotNil(t, info.Settings, info.Type)
		assert.NotNil(t, info.ExactlyOne, info.Type)
	}
	assert.EqualValues(t, 2, byType["gotify"].SavedCount)
	assert.False(t, byType["gotify"].Enabled)
	assert.True(t, byType["discord"].Enabled)
	assert.False(t, byType["notifiarr"].Enabled, "a new type starts switched off")
	assert.Equal(t, "dedicated", byType["email"].Form)
	assert.Empty(t, byType["email"].Settings)
	matrix := byType["matrix"]
	assert.Equal(t, "generated", matrix.Form)
	assert.True(t, matrix.SelfHosted)
	for _, setting := range matrix.Settings {
		assert.NotEqual(t, "encryptor", setting.Key)
		assert.NotNil(t, setting.Choices, setting.Key)
		if setting.Key == "msg_type" {
			assert.NotEmpty(t, setting.Choices)
		}
	}

	require.NoError(t, svc.DB.Migrator().DropTable(&models.NotificationProvider{}))
	_, err = svc.ProviderTypes()
	assert.Error(t, err)
}

func TestDescribeProviderType_UnknownCategoryIsOther(t *testing.T) {
	info := describeProviderType(providerTypeSpec{Type: "x", Categories: []notify.Category{"brand_new", "another", notify.CategoryPush}})
	assert.Equal(t, []string{"other", string(notify.CategoryPush)}, info.Categories)
	assert.Equal(t, []string{"other"}, describeProviderType(providerTypeSpec{Type: "x"}).Categories)
}

func TestProviderConfigured_ExactlyOneAndSealedRows(t *testing.T) {
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "telegram")
	assert.True(t, ProviderConfigured(reloadProvider(t, svc, id)))
	assert.False(t, ProviderConfigured(models.NotificationProvider{Type: "telegram", LegacyToken: "x"}))
	assert.True(t, ProviderConfigured(models.NotificationProvider{Type: "webpush"}))
	assert.False(t, ProviderConfigured(models.NotificationProvider{Type: "email", URL: " "}))
}

func TestCheckPreviewForm(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")
	assert.NoError(t, svc.CheckPreviewForm(models.NotificationProvider{ID: id, Type: "gotify"}))
	assert.NoError(t, svc.CheckPreviewForm(models.NotificationProvider{ID: "unsaved", Type: "ntfy"}))
	assert.NoError(t, svc.CheckPreviewForm(models.NotificationProvider{Type: "email"}))
	requireValidationField(t, svc.CheckPreviewForm(models.NotificationProvider{ID: id, Type: "ntfy"}), "type")
	requireValidationField(t, svc.CheckPreviewForm(models.NotificationProvider{Type: "gotify", Settings: map[string]any{"nope": 1}}), "settings.nope")

	require.NoError(t, svc.DB.Migrator().DropTable(&models.NotificationProvider{}))
	assert.Error(t, svc.CheckPreviewForm(models.NotificationProvider{ID: id, Type: "gotify"}))
}

func TestRenderTemplate_TypedSettingsReplaceTheExamples(t *testing.T) {
	svc := newSettingsService(t)
	_, parsed, err := svc.RenderTemplate(models.NotificationProvider{Type: "ntfy", Template: "minimal", Settings: map[string]any{"url": "https://ntfy.example.test/typed-topic"}}, PreviewSampleData(nil))
	require.NoError(t, err)
	assert.Equal(t, "typed-topic", parsed.(map[string]any)["topic"])

	_, _, err = svc.RenderTemplate(models.NotificationProvider{Type: "ntfy", Template: "minimal", Settings: map[string]any{"nope": "x"}}, PreviewSampleData(nil))
	requireValidationField(t, err, "settings.nope")
}
