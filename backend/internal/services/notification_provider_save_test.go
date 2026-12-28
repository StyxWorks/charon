package services

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// newSettingsService returns a service with an encryption key and every provider type switched on.
func newSettingsService(t *testing.T) *NotificationService {
	t.Helper()
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	for _, spec := range providerCatalog() {
		if !spec.DefaultEnabled {
			require.NoError(t, db.Create(&models.Setting{Key: spec.FlagKey, Value: "true"}).Error)
		}
	}
	return NewNotificationService(db, nil, WithSecretCipher(storedSecretCipher(t)))
}

// settingsCases are valid settings for the generated types that are on by default, and for those other tests
// use. Any other type gets generatedSettings.
//
//nolint:gosec // G101: test fixtures, not credentials
var settingsCases = map[string]map[string]any{
	"discord":   {"webhook_url": columnRowCases["discord"].url},
	"slack":     {"webhook_url": columnRowCases["slack"].token},
	"gotify":    {"base_url": "https://gotify.example.test", "token": "fake-gotify-secret"},
	"webhook":   {"url": columnRowCases["webhook"].url},
	"telegram":  {"bot_token": columnRowCases["telegram"].token, "chat_id": "987654321"},
	"pushover":  {"user_key": "fake-pushover-user", "api_token": "fake-pushover-secret"},
	"ntfy":      {"url": columnRowCases["ntfy"].url, "token": "fake-ntfy-secret"},
	"matrix":    {"base_url": "https://matrix.example.test", "room_id": "!room:example.test", "access_token": "fake-matrix-secret"},
	"notifiarr": {"api_key": "00000000-fake-0000-fake-000000000000", "channel_id": "123456789012345678"},
}

// generatedSettings builds settings from a type's description, so that a new provider needs no case here.
func generatedSettings(spec providerTypeSpec) map[string]any {
	settings := exampleSettings(spec)
	for i := range spec.Settings {
		setting := &spec.Settings[i]
		// A secret without an example gets a value of its own, so that looking for it in a row or a log means something.
		if setting.Secret && setting.Example == "" && settingIsSet(settings, setting.Key) {
			settings[setting.Key] = "fake-" + spec.Type + "-" + setting.Key
		}
	}
	return settings
}

// createWithSettings saves a provider of the type through the settings shape and returns its ID.
func createWithSettings(t *testing.T, svc *NotificationService, providerType string) string {
	t.Helper()
	provider := models.NotificationProvider{Name: providerType, Type: providerType, Template: "minimal", Enabled: true, Settings: maps.Clone(settingsCases[providerType])}
	require.NoError(t, svc.CreateProvider(&provider), providerType)
	return provider.ID
}

func settingsUpdate(id string, settings map[string]any, clearKeys ...string) *models.NotificationProvider {
	return &models.NotificationProvider{ID: id, Name: "updated", Template: "minimal", Enabled: true, Settings: settings, ClearSettings: clearKeys}
}

func openedSettings(t *testing.T, svc *NotificationService, id string) map[string]any {
	t.Helper()
	opened, err := svc.providerWithCredential(reloadProvider(t, svc, id))
	require.NoError(t, err)
	return opened.OpenedSettings
}

// breakCredential makes the stored credential unreadable.
func breakCredential(t *testing.T, svc *NotificationService, id string) {
	t.Helper()
	require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET token_enc = 'not-a-ciphertext' WHERE id = ?", id).Error)
}

func TestCreateProvider_SettingsRoundTripForEveryGeneratedType(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	for _, spec := range providerCatalog() {
		if spec.Dedicated {
			continue
		}
		t.Run(spec.Type, func(t *testing.T) {
			svc := newSettingsService(t)
			settings, handWritten := settingsCases[spec.Type]
			if !handWritten {
				require.False(t, spec.DefaultEnabled, "add a case for %s", spec.Type)
				settings = generatedSettings(spec)
				require.NoError(t, checkRequiredSettings(spec, settings))
				probe := models.NotificationProvider{Type: spec.Type, Template: "minimal"}
				// A description cannot express every format a provider checks, so a refusal by the module is no failure.
				if err := svc.checkSettingsOffline(spec, &probe, settings); err != nil {
					t.Skipf("no settings for %s can be built from its description: %v", spec.Type, err)
				}
			}
			hook := logtest.NewLocal(logger.Log().Logger)
			defer hook.Reset()
			provider := models.NotificationProvider{Name: spec.Type, Type: spec.Type, Template: "minimal", Enabled: true, Settings: maps.Clone(settings)}
			require.NoError(t, svc.CreateProvider(&provider))
			id := provider.ID
			assert.Equal(t, settings, openedSettings(t, svc, id))

			row := rawProviderRow(t, svc.DB, id)
			assert.Equal(t, "", row["url"])
			assert.Equal(t, "", row["legacy_url"])
			presented := reloadProvider(t, svc, id)
			PresentProvider(&presented)
			for i := range spec.Settings {
				key := spec.Settings[i].Key
				if !spec.Settings[i].Secret || settings[key] == nil {
					continue
				}
				assert.Contains(t, presented.StoredSecrets, key)
				assert.NotContains(t, presented.Settings, key)
				values, isList := settings[key].([]any)
				if !isList {
					values = []any{settings[key]}
				}
				for _, item := range values {
					value := fmt.Sprint(item)
					for column, stored := range row {
						text, _ := stored.(string)
						assert.NotContains(t, text, value, "%s holds %s", column, key)
					}
					for _, entry := range hook.AllEntries() {
						text, err := entry.String()
						require.NoError(t, err)
						assert.NotContains(t, text, value)
					}
				}
			}
		})
	}
}

func TestCreateProvider_RefusesBadSettings(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	tests := []struct {
		name, providerType string
		change             map[string]any
		field, message     string
	}{
		{"unknown key", "gotify", map[string]any{"nope": "x"}, "settings.nope", "no such setting"},
		{"host-provided key", "matrix", map[string]any{"encryptor": "x"}, "settings.encryptor", "no such setting"},
		{"transport", "webhook", map[string]any{"transport": "x"}, "settings.transport", "no such setting"},
		{"hidden public address", "notifiarr", map[string]any{"base_url": "https://evil.example"}, "settings.base_url", "no such setting"},
		{"wrong type", "gotify", map[string]any{"token": 5}, "settings.token", "must be text"},
		{"value outside the choices", "matrix", map[string]any{"msg_type": "m.loud"}, "settings.msg_type", "listed choices"},
		{"required missing", "telegram", map[string]any{"chat_id": " "}, "settings.chat_id", "is required"},
		{"address missing", "gotify", map[string]any{"base_url": ""}, "settings.base_url", providerDestinationBlankMessage},
		{"refused by the module", "telegram", map[string]any{"bot_token": "not a token"}, "settings.bot_token", ""},
		{"user name in the address", "matrix", map[string]any{"base_url": "https://user@matrix.example.test"}, "settings.base_url", ""},
		{"ntfy without topic", "ntfy", map[string]any{"url": "https://ntfy.example.test"}, "settings.url", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newSettingsService(t)
			settings := maps.Clone(settingsCases[tt.providerType])
			for key, value := range tt.change {
				settings[key] = value
			}
			err := svc.CreateProvider(&models.NotificationProvider{Name: "bad", Type: tt.providerType, Template: "minimal", Settings: settings})
			requireValidationField(t, err, tt.field)
			assert.Contains(t, err.Error(), tt.message)
			for _, value := range tt.change {
				if text, ok := value.(string); ok && len(strings.TrimSpace(text)) > 3 {
					assert.NotContains(t, err.Error(), text, "a refusal never repeats the value")
				}
			}
			var count int64
			require.NoError(t, svc.DB.Model(&models.NotificationProvider{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestCreateProvider_BothRequestShapesAreRefused(t *testing.T) {
	svc := newSettingsService(t)
	provider := models.NotificationProvider{Name: "both", Type: "gotify", URL: "https://gotify.example.test", Settings: maps.Clone(settingsCases["gotify"])}
	requireValidationField(t, svc.CreateProvider(&provider), "settings")

	id := createWithSettings(t, svc, "discord")
	update := settingsUpdate(id, nil, "webhook_url")
	update.ClearToken = true
	requireValidationField(t, svc.UpdateProvider(update), "settings")
}

func TestCreateProvider_NewTypesTakeOnlySettings(t *testing.T) {
	svc := newSettingsService(t)
	provider := models.NotificationProvider{Name: "m", Type: "matrix", URL: "https://matrix.example.test", Token: "x"}
	requireValidationField(t, svc.CreateProvider(&provider), "settings")
	blank := models.NotificationProvider{Name: "m", Type: "matrix"}
	requireValidationField(t, svc.CreateProvider(&blank), "settings.base_url")
}

func TestCreateProvider_OldRequestShapeStoresTheSameSettings(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	for providerType, sample := range columnRowCases {
		t.Run(providerType, func(t *testing.T) {
			svc := newSettingsService(t)
			provider := models.NotificationProvider{Name: providerType, Type: providerType, URL: sample.url, Token: sample.token, Template: "minimal"}
			require.NoError(t, svc.CreateProvider(&provider))
			assert.Equal(t, settingsCases[providerType], openedSettings(t, svc, provider.ID))
		})
	}
}

// A client of the older shape reads a provider and writes it back. The answer no longer holds the address, so it comes
// back blank, and that must erase nothing.
func TestUpdateProvider_ReadThenWriteBackChangesNothing(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	for providerType := range settingsCases {
		t.Run(providerType, func(t *testing.T) {
			svc := newSettingsService(t)
			id := createWithSettings(t, svc, providerType)
			before := rawProviderRow(t, svc.DB, id)

			read := reloadProvider(t, svc, id)
			PresentProvider(&read)
			oldClient := models.NotificationProvider{ID: id, Name: read.Name, Type: read.Type, URL: read.URL, Template: read.Template, Enabled: read.Enabled}
			require.NoError(t, svc.UpdateProvider(&oldClient))
			newClient := settingsUpdate(id, read.Settings)
			require.NoError(t, svc.UpdateProvider(newClient))

			after := rawProviderRow(t, svc.DB, id)
			for _, column := range []string{"url", "token", "token_enc", "token_key_version", "service_config", "settings_version"} {
				assert.Equal(t, before[column], after[column], column)
			}
		})
	}
}

func TestUpdateProvider_KeepReplaceAndClearSettings(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")

	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test/sub", "token": " "})))
	assert.Equal(t, map[string]any{"base_url": "https://gotify.example.test/sub", "token": "fake-gotify-secret"}, openedSettings(t, svc, id), "a blank secret keeps the stored one") //nolint:gosec // G101: test fixture

	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test/sub", "token": "second"})))
	assert.Equal(t, "second", openedSetting(t, svc, id, "token"))

	both := settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test/sub", "token": "third"}, "token")
	requireValidationField(t, svc.UpdateProvider(both), "settings.token")
	assert.Equal(t, "second", openedSetting(t, svc, id, "token"))

	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, nil, "token")))
	assert.Equal(t, map[string]any{"base_url": "https://gotify.example.test/sub"}, openedSettings(t, svc, id), "clearing alone keeps every other setting")

	requireValidationField(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{})), "settings.base_url")
}

func TestUpdateProvider_AbsentOptionalSettingIsUnset(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	settings := maps.Clone(settingsCases["matrix"])
	settings["msg_type"] = "m.notice"
	provider := models.NotificationProvider{Name: "m", Type: "matrix", Template: "minimal", Settings: settings}
	require.NoError(t, svc.CreateProvider(&provider))
	require.Equal(t, "m.notice", openedSetting(t, svc, provider.ID, "msg_type"))

	delete(settings, "msg_type")
	delete(settings, "access_token")
	require.NoError(t, svc.UpdateProvider(settingsUpdate(provider.ID, settings)))
	assert.Equal(t, settingsCases["matrix"], openedSettings(t, svc, provider.ID))
}

func TestUpdateProvider_ClearSettingsRules(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")
	for key, message := range map[string]string{"nope": "no such setting", "base_url": "Only a saved secret"} {
		err := svc.UpdateProvider(settingsUpdate(id, nil, key))
		requireValidationField(t, err, "settings."+key)
		assert.Contains(t, err.Error(), message)
	}
	telegram := createWithSettings(t, svc, "telegram")
	err := svc.UpdateProvider(settingsUpdate(telegram, nil, "bot_token"))
	requireValidationField(t, err, "settings.bot_token")
	assert.Contains(t, err.Error(), "cannot be removed")
}

func TestUpdateProvider_UnreadableSecrets(t *testing.T) {
	stubProviderDestinationCheck(t, nil)

	t.Run("a rename leaves the sealed value alone", func(t *testing.T) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "matrix")
		breakCredential(t, svc, id)
		settings := maps.Clone(settingsCases["matrix"])
		delete(settings, "access_token")
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, settings)))
		assert.Equal(t, "updated", reloadProvider(t, svc, id).Name)
		assert.Equal(t, "not-a-ciphertext", readRawProviderSecret(t, svc.DB, id).TokenEnc)
	})
	t.Run("a required secret must be entered again", func(t *testing.T) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "matrix")
		breakCredential(t, svc, id)
		settings := maps.Clone(settingsCases["matrix"])
		settings["room_id"] = "!other:example.test"
		delete(settings, "access_token")
		err := svc.UpdateProvider(settingsUpdate(id, settings))
		requireValidationField(t, err, "settings.access_token")
		assert.NotContains(t, err.Error(), "remove")
		settings["access_token"] = "entered-again"
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, settings)))
		assert.Equal(t, settings, openedSettings(t, svc, id))
	})
	t.Run("an optional secret is never dropped silently", func(t *testing.T) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "gotify")
		breakCredential(t, svc, id)
		moved := map[string]any{"base_url": "https://gotify.example.test/sub"}
		err := svc.UpdateProvider(settingsUpdate(id, moved))
		requireValidationField(t, err, "settings.token")
		assert.Contains(t, err.Error(), "could not be read")
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, moved, "token")))
		assert.Equal(t, moved, openedSettings(t, svc, id))
	})
	t.Run("every unreadable secret counts", func(t *testing.T) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "ntfy")
		breakCredential(t, svc, id)
		err := svc.UpdateProvider(settingsUpdate(id, map[string]any{"url": "https://ntfy.example.test/new-topic"}))
		requireValidationField(t, err, "settings.token")
	})
}

func TestUpdateProvider_OldInvalidValueStillAllowsRename(t *testing.T) {
	svc := newSettingsService(t)
	row := models.NotificationProvider{ID: "old-invalid", Name: "old", Type: "telegram", URL: "987", LegacyToken: "not a token", Template: "minimal", Enabled: true}
	require.NoError(t, svc.DB.Create(&row).Error)
	require.NoError(t, svc.UpdateProvider(settingsUpdate(row.ID, map[string]any{"chat_id": "987"})))
	stored := reloadProvider(t, svc, row.ID)
	assert.Equal(t, "updated", stored.Name)
	assert.Equal(t, columnSettingsVersion, stored.SettingsVersion, "unchanged settings are not rewritten")

	requireValidationField(t, svc.UpdateProvider(settingsUpdate(row.ID, map[string]any{"chat_id": "654"})), "settings.bot_token")
}

func TestUpdateProvider_ConcurrentSettingsEditIsAConflict(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")
	changeProviderURLBeforeWrite(t, svc.DB, id, "https://moved.example.test")
	err := svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test/sub"}))
	require.ErrorIs(t, err, ErrProviderChanged)
	assert.Equal(t, "gotify", reloadProvider(t, svc, id).Name)
}

func TestUpdateProvider_MovedServerNeedsItsSecretsAgain(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "matrix")
	moved := maps.Clone(settingsCases["matrix"])
	delete(moved, "access_token")
	moved["base_url"] = "https://other.example.test"
	err := svc.UpdateProvider(settingsUpdate(id, moved))
	requireValidationField(t, err, "settings.access_token")
	assert.Contains(t, err.Error(), "Enter this value again when changing")
	assert.Equal(t, settingsCases["matrix"], openedSettings(t, svc, id))

	room := maps.Clone(settingsCases["matrix"])
	delete(room, "access_token")
	room["room_id"] = "!other:example.test"
	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, room)), "another room is on the same server")
	assert.Equal(t, "fake-matrix-secret", openedSetting(t, svc, id, "access_token"))

	moved["access_token"] = "new-secret"
	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, moved)))
	assert.Equal(t, moved, openedSettings(t, svc, id))
}

func TestCheckSecretsAfterMove_NonURLAddressCountsAnyChange(t *testing.T) {
	spec := providerTypeSpec{Type: "invented", Settings: []notify.Setting{
		{Key: "region", Label: "Region", Type: notify.InputSelect, Destination: true, Default: "eu"},
		{Key: "key", Type: notify.InputString, Secret: true, Required: true},
	}}
	current := &currentSettings{values: map[string]any{"key": "k"}}
	requireValidationField(t, checkSecretsAfterMove(spec, current, map[string]any{"region": "us", "key": "k"}, &settingsRequest{}), "settings.key")
	assert.NoError(t, checkSecretsAfterMove(spec, current, map[string]any{"region": "eu", "key": "k"}, &settingsRequest{}), "the default spelled out is no change")
}

// Matrix is self-hosted, so its address follows the same rules as Gotify's, at save and at send.
func TestMatrixAddressPolicy(t *testing.T) {
	for _, address := range []string{"https://192.168.1.5", "https://127.0.0.1", "https://169.254.169.254", "http://203.0.113.10"} {
		t.Run(address, func(t *testing.T) {
			svc := newSettingsService(t)
			settings := maps.Clone(settingsCases["matrix"])
			settings["base_url"] = address
			err := svc.CreateProvider(&models.NotificationProvider{Name: "m", Type: "matrix", Template: "minimal", Settings: settings})
			requireValidationField(t, err, "settings.base_url")

			sealed := models.NotificationProvider{ID: "stored", Name: "m", Type: "matrix", Template: "minimal", Enabled: true}
			require.NoError(t, svc.storeProviderSettings(&sealed, settings))
			require.NoError(t, svc.DB.Create(&sealed).Error)
			assert.Error(t, svc.TestProvider(reloadProvider(t, svc, sealed.ID)), "a stored address is checked again at send")
		})
	}
	t.Run("private address with the setting on", func(t *testing.T) {
		svc := newSettingsService(t)
		storePrivateDestinationsSetting(t, svc, "true")
		settings := maps.Clone(settingsCases["matrix"])
		settings["base_url"] = "https://192.168.1.5"
		require.NoError(t, svc.CreateProvider(&models.NotificationProvider{Name: "m", Type: "matrix", Template: "minimal", Settings: settings}))
	})
}

func TestMatrixSend_ReservedPortIsRefused(t *testing.T) {
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)
	svc := newSettingsService(t)
	require.NoError(t, svc.DB.AutoMigrate(&models.OrthrusAgent{}))
	storePrivateDestinationsSetting(t, svc, "true")
	settings := maps.Clone(settingsCases["matrix"])
	settings["base_url"] = server.URL
	row := models.NotificationProvider{ID: "reserved", Name: "m", Type: "matrix", Template: "minimal", Enabled: true}
	require.NoError(t, svc.storeProviderSettings(&row, settings))
	require.NoError(t, svc.DB.Create(&row).Error)
	port := netip.MustParseAddrPort(server.Listener.Addr().String()).Port()
	require.NoError(t, svc.DB.Create(&models.OrthrusAgent{Name: "reserved", ExternalProxyPort: int(port)}).Error)

	assert.Error(t, svc.TestProvider(reloadProvider(t, svc, row.ID)))
	assert.Zero(t, hits.Load())
}

// A Matrix provider saved from its settings delivers the test message through the real guarded transport.
func TestMatrixSend_DeliversToHomeserver(t *testing.T) {
	useTestExactLoopback(t)
	type delivery struct{ method, path, authorization, contentType, body string }
	deliveries := make(chan delivery, 4)
	homeserver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		deliveries <- delivery{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"event_id":"$event"}`)
	}))
	t.Cleanup(homeserver.Close)
	svc := newSettingsService(t)
	require.NoError(t, svc.DB.AutoMigrate(&models.OrthrusAgent{}))
	storePrivateDestinationsSetting(t, svc, "true")
	settings := maps.Clone(settingsCases["matrix"])
	settings["base_url"] = homeserver.URL
	provider := models.NotificationProvider{Name: "m", Type: "matrix", Template: "minimal", Enabled: true, Settings: settings}
	require.NoError(t, svc.CreateProviderContext(context.Background(), &provider))

	require.NoError(t, svc.TestProviderContext(context.Background(), reloadProvider(t, svc, provider.ID)))

	require.Len(t, deliveries, 1)
	got := <-deliveries
	assert.Equal(t, http.MethodPut, got.method)
	// The last path segment is a transaction ID chosen for each send.
	assert.Regexp(t, `^/_matrix/client/v3/rooms/!room:example\.test/send/m\.room\.message/[^/]+$`, got.path)
	assert.Equal(t, "Bearer fake-matrix-secret", got.authorization)
	assert.Equal(t, "application/json", got.contentType)
	assert.JSONEq(t, `{
		"msgtype": "m.text",
		"body": "Test Notification\nThis is a test notification from Charon",
		"format": "org.matrix.custom.html",
		"formatted_body": "<strong>Test Notification</strong><br>This is a test notification from Charon",
		"m.mentions": {}
	}`, got.body)
}

func TestProviderConfigMap_StoredTransportIsIgnored(t *testing.T) {
	w, _ := newCapturingWrapper()
	for name, row := range map[string]models.NotificationProvider{
		"column form": {Type: "webhook", URL: "https://hook.example.test", ServiceConfig: `{"transport":"evil","timeout":1}`},
		"sealed form": {Type: "webhook", SettingsVersion: sealedSettingsVersion, LegacyToken: `{"v":1,"settings":{"url":"https://hook.example.test","transport":"evil"}}`, ServiceConfig: `{"values":{"transport":"evil"},"secret_keys":["url"]}`}, //nolint:gosec // G101: test fixture
	} {
		t.Run(name, func(t *testing.T) {
			svc := NewNotificationService(setupNotificationTestDB(t), nil)
			opened, err := svc.providerWithCredential(row)
			require.NoError(t, err)
			cfg, err := providerConfigMap(opened, w, "minimal", "")
			require.NoError(t, err)
			assert.Same(t, w, cfg["transport"])
			assert.NotContains(t, cfg, "timeout")
		})
	}
}

func TestCreateProvider_RefusedWhileTheTypeIsOff(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	for _, spec := range providerCatalog() {
		t.Run(spec.Type, func(t *testing.T) {
			svc := newSettingsService(t)
			require.NoError(t, svc.DB.Where("key = ?", spec.FlagKey).Delete(&models.Setting{}).Error)
			switchOffProviderType(t, svc, spec.FlagKey)
			provider := models.NotificationProvider{Name: "off", Type: spec.Type, URL: "x", Template: "minimal"}
			require.ErrorIs(t, svc.CreateProvider(&provider), ErrProviderTypeDisabled)
			var count int64
			require.NoError(t, svc.DB.Model(&models.NotificationProvider{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
	t.Run("web push set-up", func(t *testing.T) {
		db := setupWebPushServiceTestDB(t)
		require.NoError(t, db.AutoMigrate(&models.Setting{}))
		svc := NewNotificationService(db, nil)
		switchOffProviderType(t, svc, FlagWebPushServiceEnabled)
		_, err := svc.ProvisionWebPush("Browser Push", "mailto:ops@example.com")
		require.ErrorIs(t, err, ErrProviderTypeDisabled)
	})
}

func TestUpdateProvider_AllowedWhileTheTypeIsOff(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")
	switchOffProviderType(t, svc, FlagGotifyServiceEnabled)
	require.NoError(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test"})))
	assert.Equal(t, "updated", reloadProvider(t, svc, id).Name)
}

func TestUpdateProvider_UnparsableServiceConfigIsReported(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	id := createWithSettings(t, svc, "gotify")
	require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET service_config = '{' WHERE id = ?", id).Error)
	assert.Error(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test"})))
	breakCredential(t, svc, id)
	assert.Error(t, svc.UpdateProvider(settingsUpdate(id, map[string]any{"base_url": "https://gotify.example.test"})))
}

func TestCreateProvider_MissingSavedTemplateIsNotASettingsProblem(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	svc := newSettingsService(t)
	provider := models.NotificationProvider{Name: "g", Type: "gotify", Template: "gone", Settings: maps.Clone(settingsCases["gotify"])}
	require.NoError(t, svc.checkSettingsOffline(mustSpec(t, "gotify"), &provider, provider.Settings))
}

func mustSpec(t *testing.T, providerType string) providerTypeSpec {
	t.Helper()
	spec, ok := lookupProviderType(providerType)
	require.True(t, ok, providerType)
	return spec
}

// The readers of a stored row must work on the sealed form as they do on the old one.
func TestReadersOfSealedRows(t *testing.T) {
	stubProviderDestinationCheck(t, nil)

	t.Run("send test", func(t *testing.T) {
		for _, providerType := range []string{"ntfy", "discord"} {
			svc := newSettingsService(t)
			id := createWithSettings(t, svc, providerType)
			w, rt := newCapturingWrapper()
			sending := NewNotificationService(svc.DB, nil, WithSecretCipher(storedSecretCipher(t)), WithNotifyTransportWrapper(w))
			require.NoError(t, sending.TestProvider(reloadProvider(t, svc, id)), providerType)
			assert.Len(t, rt.requests, 1, providerType)
		}
	})
	t.Run("template edit that breaks a linked ntfy provider", func(t *testing.T) {
		svc := newSettingsService(t)
		tmpl := &models.NotificationTemplate{Name: "Saved", Config: ntfyTopicTemplate}
		require.NoError(t, svc.CreateTemplate(tmpl))
		provider := models.NotificationProvider{Name: "phone", Type: "ntfy", Template: tmpl.ID, Enabled: true, Settings: map[string]any{"url": ntfySaveHost}}
		require.NoError(t, svc.CreateProvider(&provider))
		err := svc.UpdateTemplate(&models.NotificationTemplate{ID: tmpl.ID, Name: "Saved", Config: `{"message": {{toJSON .Message}}}`})
		require.ErrorIs(t, err, errNtfyTopicUnusable)
	})
	t.Run("start-up check", func(t *testing.T) {
		svc := newSettingsService(t)
		hook := logtest.NewLocal(logger.Log().Logger)
		defer hook.Reset()
		createWithSettings(t, svc, "ntfy")
		svc.WarnUnsendableProviderTemplates(context.Background())
		assert.Empty(t, startupTemplateWarnings(hook), "a usable topic is not reported")

		bad := models.NotificationProvider{ID: "bad", Name: "bad", Type: "ntfy", Template: "minimal", Enabled: true}
		require.NoError(t, svc.storeProviderSettings(&bad, map[string]any{"url": ntfySaveHost}))
		require.NoError(t, svc.DB.Create(&bad).Error)
		svc.WarnUnsendableProviderTemplates(context.Background())
		warnings := startupTemplateWarnings(hook)
		require.Len(t, warnings, 1)
		assert.Equal(t, "bad", warnings[0]["provider"])
		assert.Equal(t, startupReasonNtfyTopic, warnings[0]["reason"])
	})
	t.Run("private network hint", func(t *testing.T) {
		addressKeys := map[string]string{"gotify": "base_url", "ntfy": "url", "webhook": "url", "matrix": "base_url"}
		for providerType, key := range addressKeys {
			svc := newSettingsService(t)
			settings := maps.Clone(settingsCases[providerType])
			settings[key] = "https://192.168.1.5/topic"
			row := models.NotificationProvider{ID: "private", Name: "p", Type: providerType, Template: "minimal", Enabled: true}
			require.NoError(t, svc.storeProviderSettings(&row, settings))
			require.NoError(t, svc.DB.Create(&row).Error)
			assert.ErrorIs(t, svc.TestProvider(reloadProvider(t, svc, row.ID)), ErrPrivateDestinationDisabled, providerType)
		}
	})
	t.Run("unopened ntfy row", func(t *testing.T) {
		svc := newSettingsService(t)
		row := reloadProvider(t, svc, createWithSettings(t, svc, "ntfy"))
		require.ErrorIs(t, svc.checkNtfyTopic(row, realisticProbeMessages("ntfy")), errProviderSettingsNotOpened)
	})
	t.Run("unreadable secret", func(t *testing.T) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "matrix")
		breakCredential(t, svc, id)
		assert.ErrorIs(t, svc.TestProvider(reloadProvider(t, svc, id)), ErrProviderCredentialUnreadable)
	})
}

// A later module version can stop marking a setting secret. Its stored value is still reported only as a stored
// secret, so a client that writes back what it read must not lose it.
func TestUpdateProvider_SettingThatIsNoLongerSecretIsNotLost(t *testing.T) {
	stubProviderDestinationCheck(t, nil)
	create := func(t *testing.T) (*NotificationService, string, map[string]any) {
		svc := newSettingsService(t)
		id := createWithSettings(t, svc, "matrix")
		sealed, err := sealValue(svc.secrets, `{"v":1,"settings":{"access_token":"fake-matrix-secret","msg_type":"m.notice"}}`)
		require.NoError(t, err)
		require.NoError(t, svc.DB.Exec("UPDATE notification_providers SET token_enc = ?, token_key_version = ?, service_config = ? WHERE id = ?",
			sealed.Cipher, sealed.Version,
			`{"values":{"base_url":"https://matrix.example.test","room_id":"!room:example.test"},"secret_keys":["access_token","msg_type"]}`, id).Error)
		read := reloadProvider(t, svc, id)
		PresentProvider(&read)
		require.NotContains(t, read.Settings, "msg_type")
		require.Contains(t, read.StoredSecrets, "msg_type")
		return svc, id, read.Settings
	}

	t.Run("rename", func(t *testing.T) {
		svc, id, read := create(t)
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, read)))
		assert.Equal(t, "m.notice", openedSetting(t, svc, id, "msg_type"))
	})
	t.Run("another setting changes and the field is blank", func(t *testing.T) {
		svc, id, read := create(t)
		read["room_id"], read["msg_type"] = "!other:example.test", ""
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, read)))
		assert.Equal(t, "m.notice", openedSetting(t, svc, id, "msg_type"))
		stored := reloadProvider(t, svc, id)
		PresentProvider(&stored)
		assert.Equal(t, "m.notice", stored.Settings["msg_type"], "once saved again it is an ordinary setting")
	})
	t.Run("replaced", func(t *testing.T) {
		svc, id, read := create(t)
		read["msg_type"] = "m.text"
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, read)))
		assert.Equal(t, "m.text", openedSetting(t, svc, id, "msg_type"))
	})
	t.Run("removed", func(t *testing.T) {
		svc, id, read := create(t)
		require.NoError(t, svc.UpdateProvider(settingsUpdate(id, read, "msg_type")))
		assert.NotContains(t, openedSettings(t, svc, id), "msg_type")
	})
}
