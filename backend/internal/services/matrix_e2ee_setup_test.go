package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// newConfirmedEnv is an encrypted provider with a confirmed setup that sends the whole alert when it cannot
// encrypt. The bot's own account is on the list of allowed users.
func newConfirmedEnv(t *testing.T) (*matrixEnv, *testClock) {
	t.Helper()
	e := newMatrixEnv(t)
	clock := &testClock{now: time.Now()}
	e.svc.matrixLimits.now = clock.Now
	e.create(t, &models.EncryptionRequest{
		Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice), string(fakeBot)},
		OnFailure: matrixText(matrixOnFailurePlain), AcknowledgePlaintext: true,
	})
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	return e, clock
}

func (e *matrixEnv) botUserID(t *testing.T) string {
	t.Helper()
	var botUserID string
	require.NoError(t, e.db.Raw("SELECT COALESCE(bot_user_id, '') FROM matrix_e2ee_states WHERE id = ?", e.id).Scan(&botUserID).Error)
	return botUserID
}

func (hs *fakeHomeserver) setIntercept(intercept func(w http.ResponseWriter, r *http.Request) bool) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	hs.intercept = intercept
}

func (hs *fakeHomeserver) setRoomEncryption(encryption jsonObject) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	hs.encryption = encryption
}

func (e *matrixEnv) requireNotice(t *testing.T) {
	t.Helper()
	posts := e.newPosts(func() { e.dispatch(t) })
	require.Len(t, posts, 1)
	assert.Equal(t, matrixNoticeEvent, string(posts[0].Body))
}

func (e *matrixEnv) requirePlain(t *testing.T) {
	t.Helper()
	posts := e.newPosts(func() { e.dispatch(t) })
	require.Len(t, posts, 1)
	assert.Contains(t, string(posts[0].Body), matrixAlertBody)
}

func TestMatrixE2EESetup_ResetOfTheBotItselfIsRefused(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	assert.Equal(t, string(fakeBot), e.botUserID(t))

	requireEncryptionRefused(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeBot)), "user_id")

	assert.NotNil(t, e.state(t).SetupAt)
	e.requireNextSendEncrypted(t)
}

// Without the bot's ID, any reset may be one of the bot, so the setup counts as unconfirmed again.
func TestMatrixE2EESetup_ResetWithAnUnknownBotUnconfirmsSetup(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	e.setState(t, "bot_user_id", "")

	require.NoError(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeBot)))

	assert.Nil(t, e.state(t).SetupAt)
	assert.Equal(t, "not_set_up", e.status(t).Status)
	e.requireNotice(t)
	require.NoError(t, e.setUpByService(e.recoveryKey, false))
	assert.Equal(t, string(fakeBot), e.botUserID(t))
	e.requireNextSendEncrypted(t)
}

func TestMatrixE2EESetup_UnconfirmNeedsTheSameGeneration(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	e.setState(t, "bot_user_id", "")
	before := e.state(t)
	overtakeStateUpdate(t, e, func() { e.setState(t, "generation", "another") })

	requireFault(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)), "E2EE_CONFLICT")

	assert.NotNil(t, e.state(t).SetupAt)
	assert.Equal(t, before.State, e.state(t).State)
}

// The bot's ID is read after the setup; an answer that is of no use does not fail the setup.
func TestMatrixE2EESetup_BotLookupFailureKeepsTheSetup(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   any
	}{
		"refused":          {http.StatusInternalServerError, jsonObject{"errcode": "M_UNKNOWN"}},
		"not JSON objects": {http.StatusOK, []string{"x"}},
		"not a user ID":    {http.StatusOK, jsonObject{"user_id": "bot"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionSkipping())
			e.hs.setIntercept(func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/whoami") || r.UserAgent() == "hermes-matrix-e2ee" {
					return false
				}
				fakeReply(w, answer.status, answer.body)
				return true
			})
			require.NoError(t, e.setUpByService(e.recoveryKey, false))
			assert.NotNil(t, e.state(t).SetupAt)
			assert.Empty(t, e.botUserID(t))
		})
	}
}

// Charon's own request for the bot's ID does not take the access token to another server.
func TestMatrixE2EESetup_BotLookupKeepsTheTokenOnItsServer(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		fakeReply(w, http.StatusOK, jsonObject{"user_id": string(fakeAlice)})
	}))
	t.Cleanup(other.Close)
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionSkipping())
			var redirected atomic.Bool
			e.hs.setIntercept(func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/whoami") || r.UserAgent() == "hermes-matrix-e2ee" {
					return false
				}
				redirected.Store(true)
				w.Header().Set("Location", other.URL+"/_matrix/client/v3/account/whoami")
				w.WriteHeader(status)
				return true
			})

			require.NoError(t, e.setUpByService(e.recoveryKey, false))

			assert.True(t, redirected.Load())
			assert.Zero(t, elsewhere.Load(), "the other server gets no request")
			assert.Empty(t, e.botUserID(t))
		})
	}
}

func TestMatrixE2EESetup_NewTokenForgetsTheBot(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	e.hs.addToken("fake-token-of-another-bot", "@other:example.org", "CHARON9")
	update := e.edit(t)
	update.Settings = e.settings(map[string]any{"access_token": "fake-token-of-another-bot"})
	require.NoError(t, e.svc.UpdateProvider(update))
	assert.Empty(t, e.botUserID(t))
}

// When the bot's security keys change on the server, the confirmed setup no longer holds: the whole alert is
// not sent, also when a later alert fails for another reason, until setup is run again.
func TestMatrixE2EESetup_ChangedBotKeysSendTheNotice(t *testing.T) {
	for name, notice := range map[string]func(t *testing.T, e *matrixEnv, clock *testClock){
		"found by a send": func(t *testing.T, e *matrixEnv, clock *testClock) {
			e.requireNotice(t)
			clock.advance(matrixNoticeInterval)
		},
		"found by a check": func(t *testing.T, e *matrixEnv, _ *testClock) {
			requireFault(t, e.setUpByService("", false), "E2EE_RECOVERY_KEY_REQUIRED")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, clock := newConfirmedEnv(t)
			e.createCrossSigning(t)

			notice(t, e, clock)
			status := e.status(t)
			assert.Equal(t, "needs_attention", status.Status)
			require.NotNil(t, status.LastError)
			assert.Equal(t, "E2EE_NOT_SET_UP", status.LastError.Code)

			e.hs.setRoomEncryption(nil)
			e.requireNotice(t)

			require.NoError(t, e.setUpByService(e.recoveryKey, false))
			e.requirePlain(t)
		})
	}
}

func TestMatrixE2EESetup_ASendThatWorksEndsTheDoubt(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	entry := e.svc.matrixE2EE.lookup(e.id)
	e.svc.matrixE2EE.record(e.id, entry, e2ee.ErrNotSetUp, nil, 0)
	e.requireNextSendEncrypted(t)
	e.hs.setRoomEncryption(nil)
	e.requirePlain(t)
}

func TestMatrixE2EESetup_SkippedSaysWhoCanBeReset(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	skipped := []e2ee.Skipped{
		{UserID: string(fakeAlice), DeviceID: "A1", Reason: e2ee.SkipIdentityChanged},
		{UserID: string(fakeAlice), DeviceID: "A2", Reason: e2ee.SkipDeviceKeyChanged},
		{UserID: string(fakeAlice), DeviceID: "A3", Reason: e2ee.SkipUnverified},
		{UserID: string(fakeBob), DeviceID: "B1", Reason: e2ee.SkipIdentityChanged},
		{UserID: string(fakeBot), DeviceID: "ELEMENT", Reason: e2ee.SkipDeviceKeyChanged},
	}
	record := func() {
		e.svc.matrixE2EE.record(e.id, e.svc.matrixE2EE.lookup(e.id), nil, skipped, len(skipped)+10)
	}
	canReset := func() (flags []bool) {
		raw, err := json.Marshal(e.status(t))
		require.NoError(t, err)
		var view struct {
			Skipped []struct {
				CanReset *bool `json:"can_reset"`
			} `json:"skipped"`
		}
		require.NoError(t, json.Unmarshal(raw, &view))
		for _, s := range view.Skipped {
			require.NotNil(t, s.CanReset, "can_reset is always sent")
			flags = append(flags, *s.CanReset)
		}
		return flags
	}
	record()
	assert.Equal(t, []bool{true, true, false, false, false}, canReset())

	require.NoError(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)))
	status := e.status(t)
	assert.Equal(t, 12, status.SkippedTotal, "her three entries are gone")
	require.Len(t, status.Skipped, 2)
	assert.Equal(t, string(fakeBob), status.Skipped[0].UserID)

	e.setState(t, "bot_user_id", "")
	record()
	assert.Equal(t, []bool{false, false, false, false, false}, canReset(), "any of them may be the bot")
}

func TestMatrixE2EESetup_ResetShowsInTheStatusAtOnce(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	e.svc.matrixE2EE.record(e.id, e.svc.matrixE2EE.lookup(e.id), nil,
		[]e2ee.Skipped{{UserID: string(fakeAlice), DeviceID: "A1", Reason: e2ee.SkipIdentityChanged}}, 1)
	require.Equal(t, "needs_attention", e.status(t).Status)

	require.NoError(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)))

	status := e.status(t)
	assert.Equal(t, "ready", status.Status)
	assert.Empty(t, status.Skipped)
	assert.Zero(t, status.SkippedTotal)
}

// overtakeStateUpdate runs change once, right before the next write to the encryption data.
func overtakeStateUpdate(t *testing.T, e *matrixEnv, change func()) {
	t.Helper()
	done := false
	require.NoError(t, e.db.Callback().Update().Before("gorm:begin_transaction").Register("test:overtake", func(tx *gorm.DB) {
		if done || tx.Statement.Table != "matrix_e2ee_states" {
			return
		}
		done = true
		change()
	}))
}

func TestMatrixE2EESetup_StartOverKeepsASetupConfirmedMeanwhile(t *testing.T) {
	e, _ := newConfirmedEnv(t)
	e.setState(t, "setup_at", nil)
	before := e.state(t)
	overtakeStateUpdate(t, e, func() { e.setState(t, "setup_at", time.Now()) })

	requireFault(t, e.setUpByService(e.recoveryKey, true), "E2EE_CONFLICT")

	after := e.state(t)
	assert.Equal(t, before.Generation, after.Generation)
	assert.Equal(t, before.State, after.State)
	e.requireNextSendEncrypted(t)
}

// TestMatrixE2EESetup_RunsOneAtATime holds a setup inside a request to the homeserver.
func TestMatrixE2EESetup_RunsOneAtATime(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	reached, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo() // before the homeserver is closed, also when the test fails
	held := false
	e.hs.setIntercept(func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/keys/signatures/upload") && !held {
			held = true
			close(reached)
			<-release
		}
		return false
	})
	first := make(chan error, 1)
	go func() { first <- e.setUpByService(e.recoveryKey, false) }()
	select {
	case <-reached:
	case err := <-first:
		t.Fatalf("the setup ended early: %v", err)
	}
	before := e.state(t) // the database is free while others wait

	brief, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, e.svc.SetUpMatrixEncryption(brief, e.id, e.recoveryKey, true), context.DeadlineExceeded)

	previous := matrixSetupTimeout.Load()
	matrixSetupTimeout.Store(50 * time.Millisecond)
	requireFault(t, e.svc.ResetMatrixEncryptionUser(t.Context(), e.id, string(fakeAlice)), "E2EE_TIMEOUT")
	matrixSetupTimeout.Store(previous)

	second := make(chan error, 1)
	go func() { second <- e.setUpByService(e.recoveryKey, true) }()
	select {
	case err := <-second:
		t.Errorf("the start over did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	assert.Equal(t, before.Generation, e.state(t).Generation)
	letGo()

	require.NoError(t, <-first)
	requireFault(t, <-second, "E2EE_DEVICE_MISMATCH")
	assert.NotNil(t, e.state(t).SetupAt)
	e.requireNextSendEncrypted(t)
}
