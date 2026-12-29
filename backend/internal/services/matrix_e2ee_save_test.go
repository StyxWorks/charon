package services

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/crypto/cryptotest"
	"github.com/styxworks/charon/backend/internal/models"
)

func (e *matrixEnv) settings(overrides map[string]any) map[string]any {
	settings := map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": matrixBotToken}
	maps.Copy(settings, overrides)
	return settings
}

func TestMatrixE2EESave_CreateStoresTheEncryptedForm(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())

	row := e.row(t)
	assert.Equal(t, encryptedSettingsVersion, row.SettingsVersion)
	assert.NotEmpty(t, row.TokenEnc)
	assert.Empty(t, row.LegacyToken)

	state := e.state(t)
	assert.NotEmpty(t, state.Generation)
	assert.Equal(t, []string{string(fakeAlice)}, state.AllowedUsers)
	assert.Equal(t, "notice", state.OnFailure)
	assert.Nil(t, state.SetupAt)
	key, err := decryptSecret(e.svc.secrets, state.PickleKeyEnc, state.PickleKeyVersion)
	require.NoError(t, err)
	assert.Len(t, key, 32)
}

func TestMatrixE2EESave_UnencryptedMatrixIsUnchanged(t *testing.T) {
	for name, encryption := range map[string]*models.EncryptionRequest{
		"omitted": nil, "off": {Enabled: matrixBool(false)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryption)

			assert.Equal(t, sealedSettingsVersion, e.row(t).SettingsVersion)
			var states int64
			require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Count(&states).Error)
			assert.Zero(t, states)

			posts := e.newPosts(func() { e.dispatch(t) })
			require.Len(t, posts, 1)
			assert.Equal(t, "m.room.message", posts[0].EventType)
			assert.Contains(t, string(posts[0].Body), matrixAlertBody)
		})
	}
}

// Every kind of edit of an encrypted provider leaves it encrypted, and the next send is encrypted.
func TestMatrixE2EESave_EveryEditStaysEncrypted(t *testing.T) {
	const secondToken = "fake-second-token-of-the-same-device"
	edits := map[string]func(t *testing.T, e *matrixEnv, p *models.NotificationProvider){
		"rename":         func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) { p.Name = "renamed" },
		"enabled switch": func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) { p.Enabled = false },
		"event choices":  func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) { p.NotifyUptime = true },
		"template": func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) {
			p.Template, p.Config = "custom", `{"message": {{toJSON .Message}}}`
		},
		"room": func(_ *testing.T, e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(map[string]any{"room_id": "!other:example.org"})
		},
		"homeserver": func(t *testing.T, e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(map[string]any{"base_url": e.hs.serve(t).URL})
		},
		"token": func(_ *testing.T, e *matrixEnv, p *models.NotificationProvider) {
			e.hs.addToken(secondToken, fakeBot, fakeBotDevice)
			p.Settings = e.settings(map[string]any{"access_token": secondToken})
		},
		"message type": func(_ *testing.T, e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(map[string]any{"msg_type": "m.notice"})
		},
		"allowed users": func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) {
			p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice), string(fakeBob)}}
		},
		"failure mode": func(_ *testing.T, _ *matrixEnv, p *models.NotificationProvider) {
			p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText("plain"), AcknowledgePlaintext: true}
		},
		"omitted encryption with settings": func(_ *testing.T, e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(nil)
		},
	}
	for name, change := range edits {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionOn())
			e.setUp(t)

			update := e.edit(t)
			change(t, e, update)
			require.NoError(t, e.svc.UpdateProvider(update))

			assert.Equal(t, encryptedSettingsVersion, e.row(t).SettingsVersion)
			e.requireNextSendEncrypted(t)
		})
	}
}

func TestMatrixE2EESave_SettingsMigrationKeepsEncryption(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	e.setUp(t)
	// A filled url makes the start-up migration rewrite the row.
	require.NoError(t, e.db.Model(&models.NotificationProvider{}).Where("id = ?", e.id).
		UpdateColumn("legacy_url", "left over").Error)

	require.NoError(t, MigrateProviderSettings(t.Context(), e.db, e.svc.secrets))

	row := e.row(t)
	assert.Empty(t, row.LegacyURL, "the row was rewritten")
	assert.Equal(t, encryptedSettingsVersion, row.SettingsVersion)
	e.requireNextSendEncrypted(t)
}

// stateChange captures what an edit did to the state row of a provider that is set up.
func stateChange(t *testing.T, change func(e *matrixEnv, p *models.NotificationProvider)) (before, after models.MatrixE2EEState) {
	t.Helper()
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Where("id = ?", e.id).
		Updates(map[string]any{"setup_at": time.Now(), "state": []byte("sealed"), "revision": 4}).Error)
	before = e.state(t)
	update := e.edit(t)
	change(e, update)
	require.NoError(t, e.svc.UpdateProvider(update))
	return before, e.state(t)
}

func TestMatrixE2EESave_ConnectionChangesStartANewGeneration(t *testing.T) {
	changes := map[string]func(e *matrixEnv, p *models.NotificationProvider){
		"token": func(e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(map[string]any{"access_token": "another-token"})
		},
		"homeserver": func(e *matrixEnv, p *models.NotificationProvider) {
			p.Settings = e.settings(map[string]any{"base_url": "http://127.0.0.1:1"})
		},
		"off": func(_ *matrixEnv, p *models.NotificationProvider) {
			p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false), AllowedUsers: []string{}, OnFailure: matrixText("junk")}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			before, after := stateChange(t, change)

			assert.NotEqual(t, before.Generation, after.Generation)
			assert.Nil(t, after.SetupAt)
			assert.Equal(t, before.State, after.State)
			assert.Equal(t, before.Revision, after.Revision)
			assert.Equal(t, before.PickleKeyEnc, after.PickleKeyEnc)
			assert.Equal(t, before.AllowedUsers, after.AllowedUsers)
			assert.Equal(t, before.OnFailure, after.OnFailure)
		})
	}
}

func TestMatrixE2EESave_EncryptionFieldEditsWriteOnlyWhatWasSent(t *testing.T) {
	before, after := stateChange(t, func(_ *matrixEnv, p *models.NotificationProvider) {
		p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText("skip")}
	})
	assert.Equal(t, "skip", after.OnFailure)
	assert.Equal(t, before.AllowedUsers, after.AllowedUsers)
	assert.Equal(t, before.Generation, after.Generation)
	assert.Equal(t, before.SetupAt, after.SetupAt)
	assert.Equal(t, before.State, after.State)

	before, after = stateChange(t, func(_ *matrixEnv, p *models.NotificationProvider) {
		p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{" @bob:example.org "}}
	})
	assert.Equal(t, []string{"@bob:example.org"}, after.AllowedUsers)
	assert.Equal(t, before.OnFailure, after.OnFailure)
	assert.Equal(t, before.Generation, after.Generation)
}

func TestMatrixE2EESave_TurningOffAndOnKeepsDeviceAndSettings(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	e.setUp(t)
	setUp := e.state(t)

	off := e.edit(t)
	off.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
	require.NoError(t, e.svc.UpdateProvider(off))
	assert.Equal(t, sealedSettingsVersion, e.row(t).SettingsVersion)
	posts := e.newPosts(func() { e.dispatch(t) })
	require.Len(t, posts, 1)
	assert.Equal(t, "m.room.message", posts[0].EventType)

	disabled := e.state(t)
	on := e.edit(t)
	on.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true)}
	require.NoError(t, e.svc.UpdateProvider(on))

	after := e.state(t)
	assert.NotEqual(t, disabled.Generation, after.Generation)
	assert.Equal(t, setUp.PickleKeyEnc, after.PickleKeyEnc)
	assert.Equal(t, setUp.State, after.State)
	assert.Equal(t, setUp.AllowedUsers, after.AllowedUsers)
	e.requireNextSendEncrypted(t)
}

func requireEncryptionRefused(t *testing.T, err error, field string) {
	t.Helper()
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, field, validationErr.Field)
}

func TestMatrixE2EESave_Refusals(t *testing.T) {
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = "@u" + strconv.Itoa(i) + ":example.org"
	}
	users := func(ids ...string) *models.EncryptionRequest {
		return &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: ids}
	}
	cases := []struct {
		name    string
		request *models.EncryptionRequest
		field   string
	}{
		{"no enabled", &models.EncryptionRequest{AllowedUsers: []string{string(fakeAlice)}}, "encryption.enabled"},
		{"no users", &models.EncryptionRequest{Enabled: matrixBool(true)}, "encryption.allowed_users"},
		{"empty users", users([]string{}...), "encryption.allowed_users"},
		{"too many users", users(tooMany...), "encryption.allowed_users"},
		{"no sigil", users("alice:example.org"), "encryption.allowed_users"},
		{"no server", users("@alice"), "encryption.allowed_users"},
		{"empty server", users("@alice:"), "encryption.allowed_users"},
		{"empty name", users("@:example.org"), "encryption.allowed_users"},
		{"space inside", users("@al ice:example.org"), "encryption.allowed_users"},
		{"too long", users("@" + string(make([]byte, 250)) + ":example.org"), "encryption.allowed_users"},
		{"twice", users(string(fakeAlice), string(fakeAlice)), "encryption.allowed_users"},
		{"unknown mode", &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice)}, OnFailure: matrixText("retry")}, "encryption.on_failure"},
		{"plain unacknowledged", &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice)}, OnFailure: matrixText("plain")}, "encryption.acknowledge_plaintext"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newMatrixEnv(t)
			requireEncryptionRefused(t, e.svc.CreateProvider(e.newProvider(tc.request)), tc.field)

			e.create(t, nil)
			update := e.edit(t)
			update.Encryption = tc.request
			requireEncryptionRefused(t, e.svc.UpdateProvider(update), tc.field)
			assert.Equal(t, sealedSettingsVersion, e.row(t).SettingsVersion)
		})
	}

	t.Run("another provider type", func(t *testing.T) {
		e := newMatrixEnv(t)
		other := &models.NotificationProvider{Name: "hook", Type: "webhook", URL: "http://127.0.0.1:1/hook"}
		other.Encryption = encryptionOn()
		requireEncryptionRefused(t, e.svc.CreateProvider(other), "encryption")

		other.Encryption = nil
		require.NoError(t, e.svc.CreateProvider(other))
		other.Encryption = encryptionOn()
		requireEncryptionRefused(t, e.svc.UpdateProvider(other), "encryption")
	})
}

func TestMatrixE2EESave_SwitchingToPlainNeedsAcknowledgement(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	toPlain := e.edit(t)
	toPlain.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText("plain")}
	requireEncryptionRefused(t, e.svc.UpdateProvider(toPlain), "encryption.acknowledge_plaintext")

	toPlain = e.edit(t)
	toPlain.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText("plain"), AcknowledgePlaintext: true}
	require.NoError(t, e.svc.UpdateProvider(toPlain))

	// Already plain: no new acknowledgement.
	again := e.edit(t)
	again.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText("plain")}
	require.NoError(t, e.svc.UpdateProvider(again))

	// Turned off and on again with the kept mode: acknowledge it again.
	off := e.edit(t)
	off.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
	require.NoError(t, e.svc.UpdateProvider(off))
	on := e.edit(t)
	on.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true)}
	requireEncryptionRefused(t, e.svc.UpdateProvider(on), "encryption.acknowledge_plaintext")
}

// A save that repeats "plain" without acknowledging it is refused when another admin chose something else after
// the save read the stored mode. Nothing of the save is kept.
func TestMatrixE2EESave_RepeatedPlainDoesNotUndoANewerChoice(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, &models.EncryptionRequest{
		Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice)},
		OnFailure: matrixText(matrixOnFailurePlain), AcknowledgePlaintext: true,
	})
	update := e.edit(t)
	update.Name = "renamed"
	update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), OnFailure: matrixText(matrixOnFailurePlain)}
	overtaken := false
	require.NoError(t, e.db.Callback().Query().After("gorm:after_query").Register("test:newer_choice", func(tx *gorm.DB) {
		if overtaken || tx.Statement.Table != "matrix_e2ee_states" {
			return
		}
		overtaken = true
		e.setState(t, "on_failure", matrixOnFailureSkip)
	}))

	require.ErrorIs(t, e.svc.UpdateProvider(update), ErrProviderChanged)

	assert.True(t, overtaken)
	assert.Equal(t, matrixOnFailureSkip, e.state(t).OnFailure)
	assert.Equal(t, "matrix", e.row(t).Name)
}

func TestMatrixE2EESave_NoEncryptionKey(t *testing.T) {
	e := newMatrixEnv(t)
	noKey := NewNotificationService(e.db, nil)

	err := noKey.CreateProvider(e.newProvider(encryptionOn()))
	require.ErrorIs(t, err, ErrMatrixE2EENoEncryptionKey)

	e.create(t, encryptionOn())
	// The key is taken away: a settings change would store the token in clear.
	update := e.edit(t)
	update.Settings = e.settings(map[string]any{"access_token": "another-token"})
	require.ErrorIs(t, noKey.UpdateProvider(update), ErrMatrixE2EENoEncryptionKey)

	row := e.row(t)
	assert.Equal(t, encryptedSettingsVersion, row.SettingsVersion)
	assert.Empty(t, row.LegacyToken)

	rename := e.edit(t)
	rename.Name = "renamed"
	require.NoError(t, noKey.UpdateProvider(rename))
	assert.Equal(t, encryptedSettingsVersion, e.row(t).SettingsVersion)
}

func TestMatrixE2EESave_UnreadableSecretRefusesAToggle(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	otherKey := NewNotificationService(e.db, nil, WithSecretCipher(wrongKeyCipher(t)))

	off := e.edit(t)
	off.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
	requireEncryptionRefused(t, otherKey.UpdateProvider(off), "settings.access_token")
	assert.Equal(t, encryptedSettingsVersion, e.row(t).SettingsVersion)
}

// hookedCipher runs hook before every encryption.
type hookedCipher struct {
	crypto.VersionedCipher
	hook func()
}

func (c *hookedCipher) EncryptWithCurrentKey(plaintext []byte) (ciphertext string, version int, err error) {
	if c.hook != nil {
		c.hook()
	}
	return c.VersionedCipher.EncryptWithCurrentKey(plaintext)
}

func TestMatrixE2EESave_ProviderChangedLeavesStateUntouched(t *testing.T) {
	e := newMatrixEnv(t)
	cipher := &hookedCipher{VersionedCipher: e.svc.secrets}
	e.svc.secrets = cipher
	e.create(t, encryptionOn())
	before := e.state(t)

	cipher.hook = func() {
		assert.NoError(t, e.db.Model(&models.NotificationProvider{}).Where("id = ?", e.id).
			UpdateColumn("service_config", `{"values":{},"secret_keys":[]}`).Error)
	}
	update := e.edit(t)
	update.Settings = e.settings(map[string]any{"access_token": "another-token"})
	update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeBob)}}

	require.ErrorIs(t, e.svc.UpdateProvider(update), ErrProviderChanged)

	after := e.state(t)
	assert.Equal(t, before, after)
}

// The pool has one connection: everything slow or sealing runs before the transaction.
func TestMatrixE2EESave_SealsOutsideTheTransaction(t *testing.T) {
	e := newMatrixEnv(t)
	var sealed, blocked atomic.Int32
	cipher := &hookedCipher{VersionedCipher: e.svc.secrets}
	cipher.hook = func() {
		sealed.Add(1)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var count int64
		if err := e.db.WithContext(ctx).Model(&models.NotificationProvider{}).Count(&count).Error; errors.Is(err, context.DeadlineExceeded) {
			blocked.Add(1)
		}
	}
	e.svc.secrets = cipher

	e.create(t, encryptionOn())
	update := e.edit(t)
	update.Settings = e.settings(map[string]any{"access_token": "another-token"})
	require.NoError(t, e.svc.UpdateProvider(update))

	assert.GreaterOrEqual(t, sealed.Load(), int32(3), "settings twice and the pickle key once")
	assert.Zero(t, blocked.Load())
}

func TestMatrixE2EESave_DeleteRemovesStateAndEvicts(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	e.encryptor(t)

	require.NoError(t, e.svc.DeleteProvider(e.id))

	var states, providers int64
	require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Count(&states).Error)
	require.NoError(t, e.db.Model(&models.NotificationProvider{}).Count(&providers).Error)
	assert.Zero(t, states)
	assert.Zero(t, providers)
	_, ok := e.svc.matrixE2EE.health(e.id)
	assert.False(t, ok, "the cache entry is gone")
}

// wrongKeyCipher is a cipher with a key other than the one the rows were sealed with.
func wrongKeyCipher(t *testing.T) crypto.VersionedCipher {
	t.Helper()
	svc, err := crypto.NewEncryptionService("MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	require.NoError(t, err)
	return cryptotest.SingleKey(svc)
}

// A recovery key pasted into the access token field is refused, and the working token stays.
func TestMatrixE2EESave_RecoveryKeyIsNoAccessToken(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	before := e.row(t)
	update := e.edit(t)
	update.Settings = map[string]any{ //nolint:gosec // G101: fake recovery key
		"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": "EsTc not a real recovery key",
	}

	var refused *ProviderValidationError
	require.ErrorAs(t, e.svc.UpdateProvider(update), &refused)

	assert.Equal(t, "settings.access_token", refused.Field)
	assert.Contains(t, refused.Message, "Set up encryption")
	assert.Equal(t, before.TokenEnc, e.row(t).TokenEnc)
}
