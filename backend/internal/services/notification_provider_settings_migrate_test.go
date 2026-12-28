package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// columnRowCases are rows as releases before the sealed form stored them, one for each established generated type.
// Address and credential are obviously fake and unique, so a leak shows up in a search.
// #nosec G101 -- test fixtures, not credentials
var columnRowCases = map[string]struct{ url, token string }{
	"discord":  {url: "https://discord.com/api/webhooks/123456/fake-discord-secret"},
	"slack":    {url: "#alerts", token: "https://hooks.slack.com/services/T00000000/B00000000/FAKESLACKSECRET"},
	"gotify":   {url: "https://gotify.example.test", token: "fake-gotify-secret"},
	"webhook":  {url: "https://hook.example.test/fake-webhook-secret"},
	"telegram": {url: "987654321", token: "123456:fake-telegram-secret"},
	"pushover": {url: "fake-pushover-user", token: "fake-pushover-secret"},
	"ntfy":     {url: "https://ntfy.example.test/fake-ntfy-topic", token: "fake-ntfy-secret"},
}

// createColumnRow stores a version 0 row of the type, with its credential sealed when cipher is set.
func createColumnRow(t *testing.T, db *gorm.DB, cipher crypto.VersionedCipher, providerType string) models.NotificationProvider {
	t.Helper()
	sample, ok := columnRowCases[providerType]
	require.True(t, ok, "%s has no sample row", providerType)
	sealed, err := sealValue(cipher, sample.token)
	require.NoError(t, err)
	row := models.NotificationProvider{
		ID: "row-" + providerType, Name: providerType, Type: providerType, URL: sample.url, LegacyURL: sample.url,
		TokenEnc: sealed.Cipher, TokenKeyVersion: sealed.Version, LegacyToken: sealed.Legacy, Template: "minimal", Enabled: true,
	}
	require.NoError(t, db.Create(&row).Error)
	return row
}

// sentTimePattern matches the send time in a body, which differs between two sends of the same message. Hermes's
// gotify transport writes a space after the colon ("time": "..."); other transports do not, so both are matched.
var sentTimePattern = regexp.MustCompile(`"time":\s*"[^"]*",?`)

// deliveredRequest sends the test message of a stored provider and returns the request in one comparable text.
func deliveredRequest(t *testing.T, db *gorm.DB, cipher crypto.VersionedCipher, id string) string {
	t.Helper()
	w, rt := newCapturingWrapper()
	svc := NewNotificationService(db, nil, WithSecretCipher(cipher), WithNotifyTransportWrapper(w))
	opened, err := svc.providerWithCredential(reloadProvider(t, svc, id))
	require.NoError(t, err)
	sender, err := buildNotifySender(opened, w)
	require.NoError(t, err)
	require.NoError(t, sender.Send(context.Background(), notify.Message{Title: "Title", Body: "Body", EventType: "test"}))
	req, body := rt.last()
	require.NotNil(t, req)
	var headers bytes.Buffer
	require.NoError(t, req.Header.WriteSubset(&headers, map[string]bool{"X-Request-Id": true}))
	return strings.Join([]string{req.Method, req.URL.String(), headers.String(), sentTimePattern.ReplaceAllString(string(body), "")}, "\n")
}

// rawProviderRow returns every column of a stored provider as text.
func rawProviderRow(t *testing.T, db *gorm.DB, id string) map[string]any {
	t.Helper()
	row := map[string]any{}
	require.NoError(t, db.Table("notification_providers").Where("id = ?", id).Take(&row).Error)
	return row
}

func migrateSettings(t *testing.T, db *gorm.DB, cipher crypto.VersionedCipher) {
	t.Helper()
	require.NoError(t, MigrateProviderSettings(context.Background(), db, cipher))
}

func newMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	return sealDBWithTables(t, &models.NotificationProvider{}, &models.NotificationTemplate{}, &models.Notification{}, &models.Setting{}, &models.WebPushSubscription{})
}

func TestColumnRowCases_CoverEveryEstablishedType(t *testing.T) {
	for providerType := range establishedGeneratedTypes {
		assert.Contains(t, columnRowCases, providerType)
	}
	assert.Len(t, columnRowCases, len(establishedGeneratedTypes))
}

func TestMigrateProviderSettings_KeepsTheDeliveredRequestOfEveryType(t *testing.T) {
	for providerType, sample := range columnRowCases {
		t.Run(providerType, func(t *testing.T) {
			db, cipher := newMigrationDB(t), storedSecretCipher(t)
			row := createColumnRow(t, db, cipher, providerType)
			before := deliveredRequest(t, db, cipher, row.ID)

			migrateSettings(t, db, cipher)

			assert.Equal(t, before, deliveredRequest(t, db, cipher, row.ID))
			raw := rawProviderRow(t, db, row.ID)
			assert.Equal(t, "", raw["url"])
			assert.Equal(t, "", raw["legacy_url"])
			assert.Equal(t, "", raw["token"])
			assert.EqualValues(t, sealedSettingsVersion, raw["settings_version"])
			assert.NotContains(t, strings.ToLower(raw["service_config"].(string)), "fake", "no secret value is stored as plain text")

			spec, _ := lookupProviderType(providerType)
			stored, err := parseStoredSettings(raw["service_config"].(string))
			require.NoError(t, err)
			for i := range spec.Settings {
				if spec.Settings[i].Secret {
					assert.NotContains(t, stored.Values, spec.Settings[i].Key)
				}
			}

			migrateSettings(t, db, cipher)
			assert.Equal(t, raw, rawProviderRow(t, db, row.ID), "a second run writes nothing")
			assert.NotEmpty(t, sample.url)
		})
	}
}

func TestMigrateProviderSettings_WithoutKeyThenWithKey(t *testing.T) {
	for providerType := range columnRowCases {
		t.Run(providerType, func(t *testing.T) {
			db := newMigrationDB(t)
			row := createColumnRow(t, db, nil, providerType)
			before := deliveredRequest(t, db, nil, row.ID)

			migrateSettings(t, db, nil)
			raw := readRawProviderSecret(t, db, row.ID)
			assert.Empty(t, raw.TokenEnc)
			_, sealed := parseSealedSettings(raw.Token)
			assert.True(t, sealed, "without a key the settings object is stored as entered")
			assert.Equal(t, before, deliveredRequest(t, db, nil, row.ID))

			cipher := storedSecretCipher(t)
			_, err := SealStoredSecrets(context.Background(), db, cipher)
			require.NoError(t, err)
			migrateSettings(t, db, cipher)
			raw = readRawProviderSecret(t, db, row.ID)
			assert.Empty(t, raw.Token, "a key added later seals it")
			assert.NotEmpty(t, raw.TokenEnc)
			assert.Equal(t, before, deliveredRequest(t, db, cipher, row.ID))
		})
	}
}

func TestMigrateProviderSettings_UnreadableCredentialIsLeftAndLoggedByID(t *testing.T) {
	db, cipher := newMigrationDB(t), storedSecretCipher(t)
	broken := createColumnRow(t, db, cipher, "gotify")
	good := createColumnRow(t, db, cipher, "telegram")
	require.NoError(t, db.Exec("UPDATE notification_providers SET token_enc = 'not-a-ciphertext' WHERE id = ?", broken.ID).Error)
	before := rawProviderRow(t, db, broken.ID)
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	migrateSettings(t, db, cipher)

	assert.Equal(t, before, rawProviderRow(t, db, broken.ID))
	assert.EqualValues(t, sealedSettingsVersion, rawProviderRow(t, db, good.ID)["settings_version"])
	requireSkippedRowLogged(t, hook, broken.ID)
}

// requireSkippedRowLogged checks that exactly one row was logged as skipped, by ID and with nothing it holds.
func requireSkippedRowLogged(t *testing.T, hook *logtest.Hook, id string) {
	t.Helper()
	logged := 0
	for _, entry := range hook.AllEntries() {
		if !strings.HasPrefix(entry.Message, "Notification provider settings not moved") {
			continue
		}
		logged++
		assert.Equal(t, id, entry.Data["provider_id"])
		text, err := entry.String()
		require.NoError(t, err)
		for _, sample := range columnRowCases {
			assert.NotContains(t, text, sample.url)
			if sample.token != "" {
				assert.NotContains(t, text, sample.token)
			}
		}
		assert.NotContains(t, text, "not-a-ciphertext")
	}
	assert.Equal(t, 1, logged)
}

func TestMigrateProviderSettings_AWriteErrorOnOneRowLeavesTheOthersConverted(t *testing.T) {
	for name, raise := range map[string]string{
		"write error":     "RAISE(ABORT, 'write rejected')",
		"matches nothing": "RAISE(IGNORE)",
	} {
		t.Run(name, func(t *testing.T) {
			db, cipher := newMigrationDB(t), storedSecretCipher(t)
			first := createColumnRow(t, db, cipher, "discord")
			refused := createColumnRow(t, db, cipher, "gotify")
			last := createColumnRow(t, db, cipher, "telegram")
			require.NoError(t, db.Exec("CREATE TRIGGER refuse_one BEFORE UPDATE ON notification_providers WHEN OLD.id = '"+refused.ID+"' BEGIN SELECT "+raise+"; END").Error)
			before := rawProviderRow(t, db, refused.ID)
			hook := logtest.NewLocal(logger.Log().Logger)
			defer hook.Reset()

			migrateSettings(t, db, cipher)

			assert.Equal(t, before, rawProviderRow(t, db, refused.ID))
			for _, id := range []string{first.ID, last.ID} {
				assert.EqualValues(t, sealedSettingsVersion, rawProviderRow(t, db, id)["settings_version"], id)
			}
			requireSkippedRowLogged(t, hook, refused.ID)

			require.NoError(t, db.Exec("DROP TRIGGER refuse_one").Error)
			migrateSettings(t, db, cipher)
			assert.EqualValues(t, sealedSettingsVersion, rawProviderRow(t, db, refused.ID)["settings_version"], "the next start tries again")
		})
	}
}

func TestMigrateProviderSettings_KeepsUpdatedAt(t *testing.T) {
	db := newMigrationDB(t)
	row := createColumnRow(t, db, nil, "webhook")
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	require.NoError(t, db.Model(&models.NotificationProvider{}).Where("id = ?", row.ID).UpdateColumn("updated_at", old).Error)

	migrateSettings(t, db, nil)

	stored := reloadProvider(t, NewNotificationService(db, nil), row.ID)
	assert.Equal(t, sealedSettingsVersion, stored.SettingsVersion)
	assert.True(t, old.Equal(stored.UpdatedAt), "got %s", stored.UpdatedAt)
}

func TestMigrateProviderSettings_RowWithNullColumns(t *testing.T) {
	db := newMigrationDB(t)
	// GORM would write empty strings, so the row is made with raw SQL. Every column left out is NULL.
	require.NoError(t, db.Exec("INSERT INTO notification_providers (id, name, type, url, enabled) VALUES ('nulls', 'Nulls', 'webhook', 'https://hook.example.test/a', 1)").Error)
	raw := rawProviderRow(t, db, "nulls")
	for _, column := range []string{"legacy_url", "token", "token_enc", "service_config"} {
		require.Nil(t, raw[column], "%s must be NULL for this test", column)
	}

	migrateSettings(t, db, nil)

	stored := reloadProvider(t, NewNotificationService(db, nil), "nulls")
	assert.Equal(t, sealedSettingsVersion, stored.SettingsVersion)
	assert.Equal(t, "https://hook.example.test/a", openedSetting(t, NewNotificationService(db, nil), "nulls", "url"))
}

func TestMigrateProviderSettings_LeavesDedicatedAndUnknownTypesAlone(t *testing.T) {
	db, cipher := newMigrationDB(t), storedSecretCipher(t)
	var ids []string
	for _, providerType := range []string{"email", "webpush", "apprise", "pinglet", "legacy_sms"} {
		row := models.NotificationProvider{ID: "row-" + providerType, Name: providerType, Type: providerType, URL: "kept", LegacyURL: "kept", ServiceConfig: `{"kept":true}`, LegacyToken: "kept"}
		require.NoError(t, db.Create(&row).Error)
		ids = append(ids, row.ID)
	}
	before := map[string]map[string]any{}
	for _, id := range ids {
		before[id] = rawProviderRow(t, db, id)
	}
	migrateSettings(t, db, cipher)
	for _, id := range ids {
		assert.Equal(t, before[id], rawProviderRow(t, db, id), id)
		assert.EqualValues(t, columnSettingsVersion, before[id]["settings_version"], id)
	}
}

func TestMigrateProviderSettings_ValueThatBecameSecretIsSealed(t *testing.T) {
	db, cipher := newMigrationDB(t), storedSecretCipher(t)
	// The row was written while the ntfy address was not marked secret.
	require.NoError(t, db.Create(&models.NotificationProvider{
		ID: "newly-secret", Name: "ntfy", Type: "ntfy", SettingsVersion: sealedSettingsVersion,
		ServiceConfig: `{"values":{"url":"https://ntfy.example.test/private-topic"},"secret_keys":[]}`,
	}).Error)

	presented := reloadProvider(t, NewNotificationService(db, nil), "newly-secret")
	PresentProvider(&presented)
	assert.Empty(t, presented.Settings, "the value is hidden even before it is moved")
	assert.Equal(t, []string{"url"}, presented.StoredSecrets)

	migrateSettings(t, db, cipher)

	raw := rawProviderRow(t, db, "newly-secret")
	assert.NotContains(t, raw["service_config"], "private-topic")
	assert.Equal(t, "https://ntfy.example.test/private-topic", openedSetting(t, NewNotificationService(db, nil, WithSecretCipher(cipher)), "newly-secret", "url"))
}

func TestMigrateProviderSettings_BrokenSealedRowIsLeftAlone(t *testing.T) {
	db := newMigrationDB(t)
	for id, row := range map[string]models.NotificationProvider{
		"bad-json":    {ServiceConfig: `{"values":`, SettingsVersion: sealedSettingsVersion},
		"bad-version": {ServiceConfig: `{}`, SettingsVersion: 7},
	} {
		row.ID, row.Name, row.Type = id, id, "gotify"
		require.NoError(t, db.Create(&row).Error)
		before := rawProviderRow(t, db, id)
		migrateSettings(t, db, nil)
		assert.Equal(t, before, rawProviderRow(t, db, id), id)

		svc := NewNotificationService(db, nil)
		_, err := svc.providerWithCredential(reloadProvider(t, svc, id))
		assert.Error(t, err, "%s must not be sent with partial settings", id)
	}
}

func TestMigrateProviderSettings_SealFailureLeavesTheRow(t *testing.T) {
	db := newMigrationDB(t)
	row := createColumnRow(t, db, nil, "webhook")
	before := rawProviderRow(t, db, row.ID)
	migrateSettings(t, db, failingCipher{})
	assert.Equal(t, before, rawProviderRow(t, db, row.ID))
}

func TestMigrateProviderSettings_UnreadableTableIsAnError(t *testing.T) {
	assert.Error(t, MigrateProviderSettings(context.Background(), sealDBWithTables(t), nil))
}

// oldVersionWrites are the columns the update of an older release writes for each type. It knows nothing of the
// sealed form: it writes url as sent, writes a credential only when one was entered, and clears the credential of the
// types it stores none for.
func oldVersionWrites(t *testing.T, cipher crypto.VersionedCipher, providerType, url, token string) map[string]any {
	t.Helper()
	updates := map[string]any{"url": url}
	storesToken := !slices.Contains([]string{"discord", "webhook"}, providerType)
	if token != "" || !storesToken {
		sealed, err := sealValue(cipher, token)
		require.NoError(t, err)
		updates["token"], updates["token_enc"], updates["token_key_version"] = sealed.Legacy, sealed.Cipher, sealed.Version
	}
	return updates
}

func TestMigrateProviderSettings_DowngradeAndReturn(t *testing.T) {
	type visit struct {
		name       string
		url, token string
		keepsToken bool // the admin left the credential field blank, so the sealed credential stays in the row
	}
	// #nosec G101 -- test fixtures, not credentials
	visits := map[string][]visit{
		"discord":  {{name: "address", url: "https://discord.com/api/webhooks/777/second"}},
		"webhook":  {{name: "address", url: "https://hook.example.test/second"}},
		"slack":    {{name: "credential only", url: "", token: "https://hooks.slack.com/services/T00000001/B00000001/SECOND"}},
		"gotify":   {{name: "both", url: "https://second.example.test", token: "second"}, {name: "token kept", url: "https://second.example.test", keepsToken: true}},
		"ntfy":     {{name: "both", url: "https://second.example.test/topic", token: "second"}, {name: "token kept", url: "https://second.example.test/topic", keepsToken: true}},
		"telegram": {{name: "both", url: "111", token: "999:second"}, {name: "token kept", url: "111", keepsToken: true}},
		"pushover": {{name: "both", url: "second-user", token: "second"}, {name: "token kept", url: "second-user", keepsToken: true}},
	}
	require.Len(t, visits, len(establishedGeneratedTypes))
	for providerType, cases := range visits {
		for _, visit := range cases {
			t.Run(providerType+"/"+visit.name, func(t *testing.T) {
				cipher := storedSecretCipher(t)
				db := newMigrationDB(t)
				row := createColumnRow(t, db, cipher, providerType)
				migrateSettings(t, db, cipher)
				require.NoError(t, db.Model(&models.NotificationProvider{}).Where("id = ?", row.ID).
					Updates(oldVersionWrites(t, cipher, providerType, visit.url, visit.token)).Error)

				// Sending works before the row is repaired, and repairing it changes nothing.
				returned := deliveredRequest(t, db, cipher, row.ID)
				migrateSettings(t, db, cipher)
				assert.Equal(t, returned, deliveredRequest(t, db, cipher, row.ID))
				raw := rawProviderRow(t, db, row.ID)
				assert.Equal(t, "", raw["url"])

				// The same values saved by a release that never knew the sealed form.
				token := visit.token
				if visit.keepsToken {
					token = columnRowCases[providerType].token
				}
				wantDB := newMigrationDB(t)
				want := models.NotificationProvider{ID: row.ID, Name: row.Name, Type: providerType, URL: visit.url, LegacyToken: token, Template: "minimal"}
				require.NoError(t, wantDB.Create(&want).Error)
				assert.Equal(t, deliveredRequest(t, wantDB, nil, row.ID), returned)
			})
		}
	}
}

func TestMigrateProviderSettings_OldBackupRestored(t *testing.T) {
	db, cipher := newMigrationDB(t), storedSecretCipher(t)
	row := createColumnRow(t, db, cipher, "ntfy")
	backup := rawProviderRow(t, db, row.ID)
	want := deliveredRequest(t, db, cipher, row.ID)
	migrateSettings(t, db, cipher)

	// A restore puts the old rows back, and the restore fix-ups run the same steps as a start.
	require.NoError(t, db.Exec("DELETE FROM notification_providers").Error)
	require.NoError(t, db.Table("notification_providers").Create(backup).Error)
	_, err := SealStoredSecrets(context.Background(), db, cipher)
	require.NoError(t, err)
	migrateSettings(t, db, cipher)

	assert.EqualValues(t, sealedSettingsVersion, rawProviderRow(t, db, row.ID)["settings_version"])
	assert.Equal(t, want, deliveredRequest(t, db, cipher, row.ID))
}

func TestMigrateProviderSettings_GenericAliasStillSendsAsWebhook(t *testing.T) {
	db := newMigrationDB(t)
	require.NoError(t, db.Create(&models.NotificationProvider{ID: "alias", Name: "alias", Type: "generic", URL: "https://hook.example.test/a", Template: "minimal"}).Error)
	before := deliveredRequest(t, db, nil, "alias")
	assert.Contains(t, before, "https://hook.example.test/a")

	migrateSettings(t, db, nil)
	assert.Equal(t, before, deliveredRequest(t, db, nil, "alias"))
}

func TestWriteMigratedRow_RefusesAStaleRow(t *testing.T) {
	db := newMigrationDB(t)
	row := createColumnRow(t, db, nil, "webhook")
	require.NoError(t, db.Exec("UPDATE notification_providers SET url = 'https://hook.example.test/newer' WHERE id = ?", row.ID).Error)
	assert.ErrorIs(t, writeMigratedRow(db, &row, &row), errProviderRowChanged)
	assert.Contains(t, providerRowSkippedMessage(errProviderRowChanged), "changed meanwhile")
}

// TestGeneratedProvider_SendsAfterKeyRotation covers the settings object as a whole: rotation treats it like any other
// stored credential.
func TestGeneratedProvider_SendsAfterKeyRotation(t *testing.T) {
	keyOf := func(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }
	db, _ := testutil.OpenFileDB(t)
	require.NoError(t, db.AutoMigrate(
		&models.EncryptionKeyVersion{}, &models.DNSProvider{}, &models.DNSProviderCredential{}, &models.RemoteStorageTarget{},
		&models.SSLCertificate{}, &models.TunnelConfig{}, &models.NotificationProvider{}, &models.WebPushSubscription{},
		&models.Setting{}, &models.CrowdsecConsoleEnrollment{},
	))
	oldCipher, err := crypto.NewRotationService(db, config.EncryptionKeys{Current: keyOf(1)})
	require.NoError(t, err)
	row := createColumnRow(t, db, oldCipher, "ntfy")
	migrateSettings(t, db, oldCipher)
	before := deliveredRequest(t, db, oldCipher, row.ID)
	sealedBefore := readRawProviderSecret(t, db, row.ID).TokenEnc

	rotating, err := crypto.NewRotationService(db, config.EncryptionKeys{Current: keyOf(1), Next: keyOf(2)})
	require.NoError(t, err)
	_, err = rotating.RotateAll(context.Background())
	require.NoError(t, err)

	newCipher, err := crypto.NewRotationService(db, config.EncryptionKeys{Current: keyOf(2)})
	require.NoError(t, err)
	assert.NotEqual(t, sealedBefore, readRawProviderSecret(t, db, row.ID).TokenEnc)
	assert.Equal(t, before, deliveredRequest(t, db, newCipher, row.ID))
	assert.Contains(t, before, http.MethodPost)
}
