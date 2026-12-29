package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

func (e *matrixEnv) status(t *testing.T) MatrixEncryptionStatus {
	t.Helper()
	status, err := e.svc.MatrixEncryption(e.id)
	require.NoError(t, err)
	return status
}

func (e *matrixEnv) setUpByService(recoveryKey string, startOver bool) error {
	return e.svc.SetUpMatrixEncryption(context.Background(), e.id, recoveryKey, startOver)
}

func requireFault(t *testing.T, err error, code string) {
	t.Helper()
	require.Error(t, err)
	fault, ok := ClassifyMatrixEncryptionError(err)
	require.True(t, ok, "not classified: %v", err)
	assert.Equal(t, code, fault.Code)
}

func TestMatrixE2EEAPI_ViewFollowsSetupAndSends(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, nil)
	off := e.status(t)
	assert.Equal(t, "off", off.Status)
	assert.False(t, off.Enabled)
	assert.NotNil(t, off.Skipped)

	update := e.edit(t)
	update.Encryption = encryptionSkipping()
	require.NoError(t, e.svc.UpdateProvider(update))
	notSetUp := e.status(t)
	assert.Equal(t, "not_set_up", notSetUp.Status)
	assert.Nil(t, notSetUp.SetupAt)
	assert.Nil(t, notSetUp.LastError)

	e.dispatch(t)
	failed := e.status(t)
	require.NotNil(t, failed.LastError)
	assert.Equal(t, "E2EE_NOT_SET_UP", failed.LastError.Code)
	assert.False(t, failed.LastError.At.IsZero())

	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	ready := e.status(t)
	assert.Equal(t, "ready", ready.Status)
	require.NotNil(t, ready.SetupAt)
	assert.Nil(t, ready.LastError)

	e.hs.member(t, fakeBob, "BOB1")
	e.dispatch(t)
	partial := e.status(t)
	assert.Equal(t, "needs_attention", partial.Status)
	assert.Equal(t, 1, partial.SkippedTotal)
	require.Len(t, partial.Skipped, 1)
	assert.Equal(t, string(fakeBob), partial.Skipped[0].UserID)
	assert.Equal(t, string(e2ee.SkipNotAllowed), partial.Skipped[0].Reason)

	// A check without the recovery key confirms an earlier setup.
	require.NoError(t, e.setUpByService("", false))
}

func TestMatrixE2EEAPI_SetupRefusals(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())

	requireFault(t, e.setUpByService("", false), "E2EE_RECOVERY_KEY_REQUIRED")
	requireFault(t, e.setUpByService("EsTc 5rr1 4Jhp Uyc7 5aWv 4bvP HCPm vxzb kXH3 Fy7X ZUYD ZzQh", false), "E2EE_RECOVERY_KEY_MISMATCH")
	assert.Nil(t, e.state(t).SetupAt)

	before := e.state(t)
	requireEncryptionRefused(t, e.setUpByService("  ", true), "recovery_key")
	requireEncryptionRefused(t, e.setUpByService(string(bytes.Repeat([]byte("k"), 257)), false), "recovery_key")
	assert.Equal(t, before.Generation, e.state(t).Generation, "nothing changed")

	_, err := e.svc.MatrixEncryption("missing")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.ErrorIs(t, e.svc.SetUpMatrixEncryption(t.Context(), "missing", "", false), gorm.ErrRecordNotFound)

	other := &models.NotificationProvider{Name: "d", Type: "discord", URL: "https://discord.com/api/webhooks/1/x", Enabled: true}
	require.NoError(t, e.db.Create(other).Error)
	_, err = e.svc.MatrixEncryption(other.ID)
	requireEncryptionRefused(t, err, "encryption")
	requireEncryptionRefused(t, e.svc.SetUpMatrixEncryption(t.Context(), other.ID, "", false), "encryption")

	_, _, err = e.svc.SetProviderTypeEnabled("matrix", false)
	require.NoError(t, err)
	require.ErrorIs(t, e.setUpByService(e.recoveryKey, false), ErrProviderTypeDisabled)
	_, _, err = e.svc.SetProviderTypeEnabled("matrix", true)
	require.NoError(t, err)

	off := e.edit(t)
	off.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
	require.NoError(t, e.svc.UpdateProvider(off))
	requireEncryptionRefused(t, e.setUpByService(e.recoveryKey, false), "encryption")
}

func TestMatrixE2EEAPI_PrivateDestinationIsDiagnosed(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	t.Setenv("CHARON_ENV", "production")
	e.svc.envAllowHTTP = false
	stored := e.opened(t)
	stored.OpenedSettings["base_url"] = "https://10.0.0.5"
	require.NoError(t, sealSettingsIntoColumns(e.svc.secrets, &stored, stored.OpenedSettings, encryptedSettingsVersion))
	require.NoError(t, e.db.Model(&models.NotificationProvider{}).Where("id = ?", e.id).Updates(map[string]any{
		"service_config": stored.ServiceConfig, "token_enc": stored.TokenEnc, "token_key_version": stored.TokenKeyVersion,
	}).Error)

	err := e.setUpByService(e.recoveryKey, false)
	require.ErrorIs(t, err, ErrPrivateDestinationDisabled)
	requireFault(t, err, "PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED")
}

// TestMatrixE2EEAPI_SetupOvertakenByAChange makes a change while a setup runs: between its read of the state row
// and of the provider row, and after both. Neither setup may be confirmed.
func TestMatrixE2EEAPI_SetupOvertakenByAChange(t *testing.T) {
	changes := map[string]func(t *testing.T, e *matrixEnv){
		"token changed": func(t *testing.T, e *matrixEnv) {
			e.hs.addToken("fake-second-token", fakeBot, fakeBotDevice)
			update := e.edit(t)
			update.Settings = map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": "fake-second-token"}
			require.NoError(t, e.svc.UpdateProvider(update))
		},
		"turned off": func(t *testing.T, e *matrixEnv) {
			update := e.edit(t)
			update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
			require.NoError(t, e.svc.UpdateProvider(update))
		},
		"started over": func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.svc.startOverMatrixEncryption(e.id, e.state(t).Generation))
		},
	}
	points := map[string]func(t *testing.T, e *matrixEnv, change func()){
		"between the two reads": func(t *testing.T, e *matrixEnv, change func()) {
			done, stateRead := false, false
			require.NoError(t, e.db.Callback().Query().Before("gorm:query").Register("test:overtake", func(tx *gorm.DB) {
				stateRead = stateRead || tx.Statement.Table == "matrix_e2ee_states"
				if done || !stateRead || tx.Statement.Table != "notification_providers" {
					return
				}
				done = true
				change()
			}))
		},
		"before the confirmation is written": func(t *testing.T, e *matrixEnv, change func()) {
			done := false
			require.NoError(t, e.db.Callback().Update().Before("gorm:begin_transaction").Register("test:overtake", func(tx *gorm.DB) {
				if done || tx.Statement.Table != "matrix_e2ee_states" {
					return
				}
				done = true
				change()
			}))
		},
	}
	for changeName, change := range changes {
		for pointName, point := range points {
			t.Run(changeName+" "+pointName, func(t *testing.T) {
				e := newMatrixEnv(t)
				e.create(t, encryptionSkipping())
				require.NoError(t, e.setUpByService(e.recoveryKey, false))
				require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Where("id = ?", e.id).Update("setup_at", nil).Error)

				point(t, e, func() { change(t, e) })
				err := e.setUpByService("", false)

				require.Error(t, err)
				assert.Nil(t, e.state(t).SetupAt)
				if pointName == "before the confirmation is written" {
					requireFault(t, err, "E2EE_CONFLICT")
				}
			})
		}
	}
}

func TestMatrixE2EEAPI_StartOverAfterADeviceMismatch(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	e.hs.addToken("fake-token-of-another-device", fakeBot, "CHARON2")
	update := e.edit(t)
	update.Settings = map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": "fake-token-of-another-device"}
	require.NoError(t, e.svc.UpdateProvider(update))

	requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_DEVICE_MISMATCH")
	require.NoError(t, e.setUpByService(e.recoveryKey, true))
	assert.NotNil(t, e.state(t).SetupAt)
	e.requireNextSendEncrypted(t)
}

func TestMatrixE2EEAPI_UnusableData(t *testing.T) {
	t.Run("state that does not open", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		e.setState(t, "state", []byte("damaged"))
		e.setState(t, "revision", 1)

		requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_STATE_UNREADABLE")
		e.dispatch(t)
		status := e.status(t)
		require.NotNil(t, status.LastError)
		assert.Equal(t, "E2EE_STATE_UNREADABLE", status.LastError.Code)
		assert.Contains(t, onlyRecord(t, e.db).Message, "The stored encryption data cannot be opened.")
		require.NoError(t, e.setUpByService(e.recoveryKey, true))
	})
	t.Run("pickle key that does not open", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		e.setState(t, "pickle_key_enc", "not sealed")
		status := e.status(t)
		assert.Equal(t, "needs_attention", status.Status)
		require.NotNil(t, status.LastError)
		assert.Equal(t, "E2EE_STATE_UNREADABLE", status.LastError.Code)
	})
	t.Run("missing row", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		require.NoError(t, e.db.Where("id = ?", e.id).Delete(&models.MatrixE2EEState{}).Error)
		status := e.status(t)
		require.NotNil(t, status.LastError)
		assert.Equal(t, "E2EE_NOT_SET_UP", status.LastError.Code)
		requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_NOT_SET_UP")
	})
	t.Run("access token that does not open", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		e.svc.secrets = wrongKeyCipher(t)
		status := e.status(t)
		assert.Equal(t, "needs_attention", status.Status)
		require.NotNil(t, status.LastError)
		assert.Equal(t, "PROVIDER_CREDENTIAL_UNREADABLE", status.LastError.Code)
		require.ErrorIs(t, e.setUpByService(e.recoveryKey, false), ErrProviderCredentialUnreadable)
	})
	t.Run("no encryption key", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		e.svc.secrets = nil
		require.Error(t, e.setUpByService(e.recoveryKey, true))
	})
}

func TestMatrixE2EEAPI_SetupDeadlines(t *testing.T) {
	t.Run("outlives the request", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.NoError(t, e.svc.SetUpMatrixEncryption(ctx, e.id, e.recoveryKey, false))
	})
	t.Run("ends with the service", func(t *testing.T) {
		lifetime, stop := context.WithCancel(context.Background())
		e := newMatrixEnv(t, WithLifetime(lifetime))
		e.create(t, encryptionSkipping())
		stop()
		require.Error(t, e.setUpByService(e.recoveryKey, false))
		assert.Nil(t, e.state(t).SetupAt)
	})
	t.Run("is limited", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		previous := matrixSetupTimeout.Load()
		matrixSetupTimeout.Store(time.Nanosecond)
		t.Cleanup(func() { matrixSetupTimeout.Store(previous) })
		requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_TIMEOUT")
		requireFault(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)), "E2EE_TIMEOUT")
	})
}

func TestMatrixE2EEAPI_ResetUser(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	e.requireNextSendEncrypted(t)

	require.NoError(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)))
	requireEncryptionRefused(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeBob)), "user_id")
	require.ErrorIs(t, e.svc.ResetMatrixEncryptionUser(t.Context(), "missing", string(fakeAlice)), gorm.ErrRecordNotFound)
}

// TestMatrixE2EEAPI_RecoveryKeyIsNotKept runs a setup, a check and a start over, then searches the database file
// and the log for the key.
func TestMatrixE2EEAPI_RecoveryKeyIsNotKept(t *testing.T) {
	var logs bytes.Buffer
	logger.Init(true, &logs)
	t.Cleanup(func() { logger.Init(false, os.Stdout) })

	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	// The device keeps its published keys, so a start over needs a new device.
	requireFault(t, e.setUpByService(e.recoveryKey, true), "E2EE_DEVICE_MISMATCH")
	e.dispatch(t)

	assert.NotContains(t, logs.String(), e.recoveryKey)
	var tables []string
	require.NoError(t, e.db.Raw("SELECT name FROM sqlite_master WHERE type = 'table'").Scan(&tables).Error)
	require.True(t, slices.Contains(tables, "matrix_e2ee_states"))
	for _, table := range tables {
		var rows []map[string]any
		require.NoError(t, e.db.Table(table).Find(&rows).Error)
		for _, row := range rows {
			for _, value := range row {
				if raw, ok := value.([]byte); ok {
					value = string(raw)
				}
				assert.NotContains(t, fmt.Sprint(value), e.recoveryKey, table)
			}
		}
	}
}

// TestMatrixE2EEAPI_ResavingTheSameChoiceKeepsSetup covers the interface, which sends the whole encryption object
// and the homeserver address with every save.
func TestMatrixE2EEAPI_ResavingTheSameChoiceKeepsSetup(t *testing.T) {
	e := newMatrixEnv(t)
	req := encryptionOn()
	req.OnFailure = matrixText(matrixOnFailurePlain)
	req.AcknowledgePlaintext = true
	e.create(t, req)
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	before := e.state(t)

	update := e.edit(t)
	update.Settings = map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom)}
	update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice)}, OnFailure: matrixText(matrixOnFailurePlain)}
	require.NoError(t, e.svc.UpdateProvider(update))

	after := e.state(t)
	assert.Equal(t, before.Generation, after.Generation)
	require.NotNil(t, after.SetupAt)
}

func TestMatrixE2EEAPI_AttachEncryption(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	plain := e.newProvider(nil)
	require.NoError(t, e.svc.CreateProvider(plain))
	other := &models.NotificationProvider{ID: "d", Type: "discord"}
	stored := e.row(t)

	require.NoError(t, e.svc.AttachEncryption(&stored, plain, other))
	assert.Equal(t, &models.EncryptionView{Enabled: true, AllowedUsers: []string{string(fakeAlice)}, OnFailure: "notice"}, stored.EncryptionView)
	// A provider that was never encrypted shows the failure mode a first enable stores.
	assert.Equal(t, &models.EncryptionView{OnFailure: "notice"}, plain.EncryptionView)
	assert.Nil(t, other.EncryptionView)

	e.setState(t, "on_failure", "surprise")
	require.NoError(t, e.svc.AttachEncryption(&stored))
	assert.Equal(t, "skip", stored.EncryptionView.OnFailure)

	require.NoError(t, e.db.Migrator().DropTable(&models.MatrixE2EEState{}))
	require.Error(t, e.svc.AttachEncryption(&stored))
	assert.True(t, stored.EncryptionView.Enabled, "the switch is known from the provider row")
}

func TestClassifyMatrixEncryptionError(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		status int
	}{
		{e2ee.ErrNotSetUp, "E2EE_NOT_SET_UP", 400},
		{e2ee.ErrCrossSigningMissing, "E2EE_CROSS_SIGNING_MISSING", 400},
		{e2ee.ErrRecoveryKeyRequired, "E2EE_RECOVERY_KEY_REQUIRED", 400},
		{e2ee.ErrRecoveryKeyMismatch, "E2EE_RECOVERY_KEY_MISMATCH", 400},
		{e2ee.ErrRoomNotEncrypted, "E2EE_ROOM_NOT_ENCRYPTED", 400},
		{e2ee.ErrNoRecipients, "E2EE_NO_RECIPIENTS", 400},
		{e2ee.ErrDeviceMismatch, "E2EE_DEVICE_MISMATCH", 409},
		{e2ee.ErrConflict, "E2EE_CONFLICT", 409},
		{ErrMatrixE2EESettingsChanged, "E2EE_CONFLICT", 409},
		{ErrMatrixE2EEStateUnreadable, "E2EE_STATE_UNREADABLE", 409},
		{noEncryptionKeyError(), "E2EE_NO_ENCRYPTION_KEY", 409},
		{&MatrixEncryptionError{Err: errors.New("e2ee: whoami failed: M_UNKNOWN_TOKEN")}, "E2EE_TOKEN_REJECTED", 400},
		{&MatrixEncryptionError{Err: errors.New("e2ee: whoami failed: M_MISSING_TOKEN")}, "E2EE_TOKEN_REJECTED", 400},
		{&MatrixEncryptionError{Err: errors.New("e2ee: whoami failed: status 401")}, "E2EE_TOKEN_REJECTED", 400},
		{&MatrixEncryptionError{Err: context.DeadlineExceeded}, "E2EE_TIMEOUT", 400},
		{&MatrixEncryptionError{Err: errors.New("secret server text")}, "E2EE_FAILED", 400},
		{ErrPrivateDestinationDisabled, "PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED", 400},
		{ErrProviderCredentialUnreadable, "PROVIDER_CREDENTIAL_UNREADABLE", 400},
	}
	for _, tc := range cases {
		fault, ok := ClassifyMatrixEncryptionError(fmt.Errorf("wrapped: %w", tc.err))
		require.True(t, ok, tc.code)
		assert.Equal(t, tc.code, fault.Code)
		assert.Equal(t, tc.status, fault.Status, tc.code)
		assert.NotContains(t, fault.Message, "secret server text")
		assert.NotEmpty(t, fault.Message)
	}
	// A failed post is not an encryption error.
	_, ok := ClassifyMatrixEncryptionError(errors.New("provider returned status 401"))
	assert.False(t, ok)
	assert.Equal(t, http.StatusBadRequest, EncryptionFailedFault().Status)
}

// TestMatrixE2EEAPI_RecoveringUnreadableData walks what the E2EE_STATE_UNREADABLE and E2EE_DEVICE_MISMATCH
// messages tell an admin to do, after a setup put the device's keys on the homeserver.
func TestMatrixE2EEAPI_RecoveringUnreadableData(t *testing.T) {
	damage := map[string]string{"state": "state", "pickle key": "pickle_key_enc"}
	for name, column := range damage {
		prepare := func(t *testing.T) *matrixEnv {
			e := newMatrixEnv(t)
			e.create(t, encryptionSkipping())
			require.NoError(t, e.setUpByService(e.recoveryKey, false))
			e.setState(t, column, []byte("damaged"))
			return e
		}
		saveNewToken := func(t *testing.T, e *matrixEnv) {
			e.hs.addToken("fake-second-device-token", fakeBot, "CHARON2")
			update := e.edit(t)
			update.Settings = map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": "fake-second-device-token"} //nolint:gosec // G101: fake test token
			require.NoError(t, e.svc.UpdateProvider(update))
		}

		t.Run(name+": new token first", func(t *testing.T) {
			e := prepare(t)
			saveNewToken(t, e)
			requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_STATE_UNREADABLE")
			require.NoError(t, e.setUpByService(e.recoveryKey, true))
			e.requireNextSendEncrypted(t)
		})

		t.Run(name+": start over with the old token is refused and drops nothing", func(t *testing.T) {
			e := prepare(t)
			before := e.state(t)
			requireFault(t, e.setUpByService(e.recoveryKey, true), "E2EE_DEVICE_MISMATCH")
			after := e.state(t)
			assert.Equal(t, before.Generation, after.Generation)
			assert.Equal(t, before.State, after.State)
			assert.Equal(t, before.PickleKeyEnc, after.PickleKeyEnc)
		})

		t.Run(name+": state already emptied under the old token", func(t *testing.T) {
			e := prepare(t)
			e.setState(t, "setup_at", nil) // a confirmed setup is not started over
			require.NoError(t, e.svc.startOverMatrixEncryption(e.id, e.state(t).Generation))
			requireFault(t, e.setUpByService(e.recoveryKey, false), "E2EE_DEVICE_MISMATCH")
			requireFault(t, e.setUpByService(e.recoveryKey, true), "E2EE_DEVICE_MISMATCH")
			saveNewToken(t, e)
			status := e.status(t)
			assert.Nil(t, status.LastError, "the panel offers no start over here")
			require.NoError(t, e.setUpByService(e.recoveryKey, false), "a plain set up is enough")
			e.requireNextSendEncrypted(t)
		})
	}
}
