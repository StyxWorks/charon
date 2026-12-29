package services

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

func TestMatrixE2EEManager_ReusesAndRebuilds(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	first := e.encryptor(t)
	assert.Same(t, first, e.encryptor(t))

	previous := first
	rebuilt := func(change func(p *models.NotificationProvider)) {
		update := e.edit(t)
		change(update)
		require.NoError(t, e.svc.UpdateProvider(update))
		next := e.encryptor(t)
		assert.NotSame(t, previous, next)
		assert.Same(t, next, e.encryptor(t))
		previous = next
	}
	rebuilt(func(p *models.NotificationProvider) { p.Settings = e.settings(map[string]any{"access_token": "other"}) })
	rebuilt(func(p *models.NotificationProvider) {
		p.Settings = e.settings(map[string]any{"base_url": "http://127.0.0.1:1", "access_token": "other"})
	})
	rebuilt(func(p *models.NotificationProvider) {
		p.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeBob)}}
	})

	e.svc.matrixE2EE.evict(e.id)
	evicted := e.encryptor(t)
	assert.NotSame(t, previous, evicted)

	require.NoError(t, e.svc.ResetMatrixEncryption(t.Context(), e.db))
	assert.NotSame(t, evicted, e.encryptor(t))
}

func TestMatrixE2EEManager_ConcurrentCallsShareOneEncryptor(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	opened := e.opened(t)

	results := make(chan *e2ee.Encryptor, 8)
	for range cap(results) {
		go func() {
			enc, err := e.svc.matrixE2EE.encryptorFor(opened)
			assert.NoError(t, err)
			results <- enc
		}()
	}
	first := <-results
	for range cap(results) - 1 {
		assert.Same(t, first, <-results)
	}
}

func getThrough(t *testing.T, w *transport.Wrapper, target string) error {
	t.Helper()
	client, err := w.HTTPClient(target, transport.HTTPClientLimits{})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if err == nil {
		require.NoError(t, resp.Body.Close())
	}
	return err
}

func TestMatrixE2EEWrapper_FollowsTheLiveAddressPolicy(t *testing.T) {
	t.Setenv("CHARON_ENV", "production")
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)
	svc := NewNotificationService(newMatrixServiceDB(t), nil)
	_, err := svc.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})
	require.NoError(t, err)

	w := svc.matrixE2EEWrapper() // one wrapper, as an Encryptor keeps it
	require.NoError(t, getThrough(t, w, server.URL))
	require.Equal(t, int32(1), hits.Load())

	_, err = svc.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: false})
	require.NoError(t, err)

	require.Error(t, getThrough(t, w, server.URL))
	assert.Equal(t, int32(1), hits.Load())
}

func TestMatrixE2EEWrapper_RefusesAReservedPort(t *testing.T) {
	t.Setenv("CHARON_ENV", "test")
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)
	parsed, err := url.Parse(server.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(parsed.Port())
	require.NoError(t, err)

	svc := NewNotificationService(newMatrixServiceDB(t), nil)
	now := time.Unix(1000, 0)
	svc.reservedGuard = guardWithClock(&now, func(*gorm.DB) (map[int]struct{}, error) {
		return map[int]struct{}{port: {}}, nil
	})

	require.Error(t, getThrough(t, svc.matrixE2EEWrapper(), server.URL))
	assert.Zero(t, hits.Load())
}

// A version-2 row never posts plain content, whichever caller builds the sender.
func TestMatrixE2EEFailClosed(t *testing.T) {
	t.Run("sender built without an encryptor", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionOn())
		w, capture := newPreviewCaptureWrapper()
		sender, err := buildNotifySender(e.opened(t), w)
		require.NoError(t, err)

		err = sender.Send(t.Context(), notify.Message{Title: matrixAlertTitle, Body: matrixAlertBody})

		require.ErrorIs(t, err, e2ee.ErrNotSetUp)
		assert.Nil(t, capture.body)
	})
	t.Run("version 2 on another type is not built", func(t *testing.T) {
		w, _ := newPreviewCaptureWrapper()
		_, err := buildNotifySender(models.NotificationProvider{
			Type: "webhook", SettingsVersion: encryptedSettingsVersion,
			OpenedSettings: map[string]any{"url": "https://example.invalid/hook"},
		}, w)
		require.Error(t, err)
	})

	broken := map[string]struct {
		damage func(t *testing.T, e *matrixEnv)
		want   error
	}{
		"missing state row": {func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.db.Where("id = ?", e.id).Delete(&models.MatrixE2EEState{}).Error)
		}, errMatrixE2EEStateMissing},
		"unreadable pickle key": {func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Where("id = ?", e.id).
				UpdateColumn("pickle_key_enc", "junk").Error)
			e.svc.matrixE2EE.reset() // the pickle key is read when an Encryptor is built
		}, ErrMatrixE2EEStateUnreadable},
		"no allowed users": {func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Where("id = ?", e.id).
				UpdateColumn("allowed_users", "[]").Error)
		}, ErrMatrixE2EEStateUnreadable},
		"no encryption key": {func(_ *testing.T, e *matrixEnv) { e.svc.secrets = nil }, ErrProviderCredentialUnreadable},
		"wrong encryption key": {func(t *testing.T, e *matrixEnv) {
			e.svc.secrets = wrongKeyCipher(t)
		}, ErrProviderCredentialUnreadable},
	}
	for name, tc := range broken {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionSkipping())
			e.setUp(t)
			tc.damage(t, e)
			before := e.hs.requestCount()

			e.dispatch(t)
			require.ErrorIs(t, e.svc.TestProvider(e.row(t)), tc.want)

			assert.Equal(t, before, e.hs.requestCount(), "no request is made")
		})
	}
}

func TestMatrixE2EE_PreviewNeedsNoStateOrNetwork(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	var stateReads atomic.Int32
	require.NoError(t, e.db.Callback().Query().After("gorm:query").Register("count_state_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "matrix_e2ee_states" {
			stateReads.Add(1)
		}
	}))
	requests := e.hs.requestCount()

	body, err := renderPreviewBody(previewProviderFor(e.row(t)), notify.Message{Title: "Preview", Body: "Preview body"})
	require.NoError(t, err)
	assert.Contains(t, body, "Preview body")
	_, _, err = e.svc.RenderTemplate(e.row(t), PreviewSampleData(nil))
	require.NoError(t, err)

	assert.Zero(t, stateReads.Load())
	assert.Equal(t, requests, e.hs.requestCount())
}

// holdGate occupies the provider's send queue and returns its release.
func holdGate(t *testing.T, e *matrixEnv) func() {
	t.Helper()
	entry, err := e.svc.matrixE2EE.entryFor(e.opened(t))
	require.NoError(t, err)
	entry.gate <- struct{}{}
	return func() { <-entry.gate }
}

// whileQueued starts send, changes something while it waits its turn, and returns once it has finished.
func whileQueued(t *testing.T, e *matrixEnv, send, change func()) {
	t.Helper()
	release := holdGate(t, e)
	queued := make(chan struct{})
	e.svc.matrixE2EE.queued = func() { close(queued) }
	defer func() { e.svc.matrixE2EE.queued = nil }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		send()
	}()
	wait := func(signal <-chan struct{}) {
		select {
		case <-signal:
		case <-time.After(30 * time.Second):
			t.Fatal("the queued send did not finish")
		}
	}
	wait(queued)
	change()
	release()
	wait(done)
}

// sendQueued runs a test send of the provider as it is now through whileQueued, and returns its result.
func sendQueued(t *testing.T, e *matrixEnv, change func()) (err error) {
	t.Helper()
	row := e.row(t)
	whileQueued(t, e, func() { err = e.svc.TestProvider(row) }, change)
	return err
}

func TestMatrixE2EE_QueuedSend(t *testing.T) {
	changes := map[string]func(t *testing.T, e *matrixEnv){
		"allowed users changed": func(t *testing.T, e *matrixEnv) {
			update := e.edit(t)
			update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeBob)}}
			require.NoError(t, e.svc.UpdateProvider(update))
		},
		"encryption turned off": func(t *testing.T, e *matrixEnv) {
			update := e.edit(t)
			update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(false)}
			require.NoError(t, e.svc.UpdateProvider(update))
		},
		"provider deleted": func(t *testing.T, e *matrixEnv) { require.NoError(t, e.svc.DeleteProvider(e.id)) },
		"started over": func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.svc.startOverMatrixEncryption(e.id, e.state(t).Generation))
		},
		"restored": func(t *testing.T, e *matrixEnv) {
			require.NoError(t, e.svc.ResetMatrixEncryption(t.Context(), e.db))
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionOn())
			e.setUp(t)
			before := len(e.hs.posted())

			err := sendQueued(t, e, func() { change(t, e) })

			require.ErrorIs(t, err, ErrMatrixE2EESettingsChanged)
			assert.Len(t, e.hs.posted(), before, "nothing is posted")
		})
	}

	t.Run("nothing changed", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionOn())
		e.setUp(t)
		posts := e.newPosts(func() { require.NoError(t, sendQueued(t, e, func() {})) })
		require.Len(t, posts, 1)
		assert.Equal(t, "m.room.encrypted", posts[0].EventType)
	})

	t.Run("settings cannot be checked", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionOn())
		e.setUp(t)
		var failing atomic.Bool
		require.NoError(t, e.db.Callback().Query().Before("gorm:query").Register("fail_state_reads", func(tx *gorm.DB) {
			if failing.Load() && tx.Statement.Table == "matrix_e2ee_states" {
				_ = tx.AddError(errors.New("read failed"))
			}
		}))
		before := len(e.hs.posted())

		err := sendQueued(t, e, func() { failing.Store(true) })

		require.ErrorIs(t, err, errMatrixE2EESettingsUnchecked)
		assert.Len(t, e.hs.posted(), before)
	})

	t.Run("deadline while waiting", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionOn())
		e.setUp(t)
		release := holdGate(t, e)
		defer release()
		previous := notificationSendTimeout.Load()
		notificationSendTimeout.Store(200 * time.Millisecond)
		t.Cleanup(func() { notificationSendTimeout.Store(previous) })
		before := len(e.hs.posted())

		require.ErrorIs(t, e.svc.TestProvider(e.row(t)), context.DeadlineExceeded)
		assert.Len(t, e.hs.posted(), before)
	})
}

// The settings change while an alert is being encrypted, and encrypting it then fails. The "send the whole alert"
// choice that the send began with no longer counts.
func TestMatrixE2EE_NoFallbackWhenSettingsChangeWhileEncrypting(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	update := e.edit(t)
	update.Encryption = &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeBob)}}
	var change sync.Once
	e.hs.setIntercept(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/send/") {
			return false
		}
		change.Do(func() { assert.NoError(t, e.svc.UpdateProvider(update)) })
		fakeReply(w, http.StatusForbidden, jsonObject{"errcode": "M_FORBIDDEN"})
		return true
	})

	e.requireNothingPosted(t, func() { e.dispatch(t) })

	assert.Equal(t, []string{string(fakeBob)}, e.state(t).AllowedUsers)
	assert.Contains(t, onlyRecord(t, e.db).Message, "Settings changed while this alert was waiting.")
}

func TestMatrixE2EE_TestSendStopsWithTheService(t *testing.T) {
	lifetime, stop := context.WithCancel(context.Background())
	e := newMatrixEnv(t, WithLifetime(lifetime))
	e.create(t, encryptionOn())
	stop()

	require.ErrorIs(t, e.svc.TestProvider(e.row(t)), context.Canceled)
	assert.Empty(t, e.hs.posted())
}
