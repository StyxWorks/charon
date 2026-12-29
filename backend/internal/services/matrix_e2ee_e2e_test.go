package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"
	"maunium.net/go/mautrix/crypto"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

const (
	matrixAlertTitle = "Proxy host down"
	matrixAlertBody  = "very private alert body"
	matrixBotToken   = "fake-token-of-the-new-device" //nolint:gosec // G101: fake test token
)

// matrixEnv is a Charon notification service and a fake homeserver, with a bot account as its owner leaves
// it in Element: cross-signing, a recovery key, and a new device for Charon that has no keys yet.
type matrixEnv struct {
	hs          *fakeHomeserver
	db          *gorm.DB
	svc         *NotificationService
	element     *fakePeer
	alice       *fakePeer
	recoveryKey string
	id          string
}

func newMatrixServiceDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _ := testutil.OpenFileDB(t, testutil.WithProductionPool())
	require.NoError(t, db.AutoMigrate(&models.Notification{}, &models.NotificationProvider{},
		&models.NotificationTemplate{}, &models.Setting{}, &models.MatrixE2EEState{}))
	return db
}

func newMatrixEnv(t *testing.T, opts ...NotificationServiceOption) *matrixEnv {
	t.Helper()
	t.Setenv("CHARON_ENV", "test")
	useTestExactLoopback(t)
	e := &matrixEnv{hs: newFakeMatrixHomeserver(t), db: newMatrixServiceDB(t)}
	e.hs.members[fakeBot] = "join"
	e.element = e.hs.addDevice(t, fakeBot, "ELEMENT")
	e.createCrossSigning(t)
	e.hs.addToken(matrixBotToken, fakeBot, fakeBotDevice)
	e.alice = e.hs.member(t, fakeAlice, "ALICE1")

	e.svc = NewNotificationService(e.db, nil, append([]NotificationServiceOption{WithSecretCipher(storedSecretCipher(t))}, opts...)...)
	_, _, err := e.svc.SetProviderTypeEnabled("matrix", true)
	require.NoError(t, err)
	return e
}

// createCrossSigning does what "Create recovery key" does in Element.
func (e *matrixEnv) createCrossSigning(t *testing.T) {
	t.Helper()
	var keys *crypto.CrossSigningKeysCache
	var err error
	e.recoveryKey, keys, err = e.element.mach.GenerateAndUploadCrossSigningKeys(t.Context(), nil, "")
	require.NoError(t, err)
	e.element.signedBy(t, keys)
}

func matrixBool(v bool) *bool     { return &v }
func matrixText(v string) *string { return &v }

// encryptionOn is the request that turns encryption on for alice.
func encryptionOn() *models.EncryptionRequest {
	return &models.EncryptionRequest{Enabled: matrixBool(true), AllowedUsers: []string{string(fakeAlice)}}
}

// encryptionSkipping is encryptionOn for a test of what is not posted: a failure sends nothing at all.
func encryptionSkipping() *models.EncryptionRequest {
	req := encryptionOn()
	req.OnFailure = matrixText(matrixOnFailureSkip)
	return req
}

func (e *matrixEnv) newProvider(encryption *models.EncryptionRequest) *models.NotificationProvider {
	return &models.NotificationProvider{
		Name: "matrix", Type: "matrix", Enabled: true, Template: "minimal", NotifyProxyHosts: true,
		Settings:   map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": matrixBotToken},
		Encryption: encryption,
	}
}

func (e *matrixEnv) create(t *testing.T, encryption *models.EncryptionRequest) {
	t.Helper()
	p := e.newProvider(encryption)
	require.NoError(t, e.svc.CreateProvider(p))
	e.id = p.ID
}

// edit is an update request that changes nothing until the test changes it.
func (e *matrixEnv) edit(t *testing.T) *models.NotificationProvider {
	t.Helper()
	stored := e.row(t)
	return &models.NotificationProvider{
		ID: stored.ID, Name: stored.Name, Type: stored.Type, Enabled: stored.Enabled, Template: stored.Template,
		Config: stored.Config, NotifyProxyHosts: stored.NotifyProxyHosts,
	}
}

func (e *matrixEnv) row(t *testing.T) models.NotificationProvider {
	t.Helper()
	var p models.NotificationProvider
	require.NoError(t, e.db.Where("id = ?", e.id).Take(&p).Error)
	return p
}

func (e *matrixEnv) state(t *testing.T) models.MatrixE2EEState {
	t.Helper()
	return readMatrixState(t, e.db, e.id)
}

func (e *matrixEnv) opened(t *testing.T) models.NotificationProvider {
	t.Helper()
	p, err := e.svc.providerWithCredential(e.row(t))
	require.NoError(t, err)
	return p
}

func (e *matrixEnv) encryptor(t *testing.T) *e2ee.Encryptor {
	t.Helper()
	enc, err := e.svc.matrixE2EE.encryptorFor(e.opened(t))
	require.NoError(t, err)
	return enc
}

// setUpWith runs Setup as the setup endpoint will.
func (e *matrixEnv) setUpWith(t *testing.T, token, recoveryKey string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	return e.encryptor(t).Setup(ctx, e2ee.SetupRequest{HomeserverURL: e.hs.server.URL, AccessToken: token, RecoveryKey: recoveryKey})
}

func (e *matrixEnv) setUp(t *testing.T) {
	t.Helper()
	require.NoError(t, e.setUpWith(t, matrixBotToken, e.recoveryKey))
}

// dispatch sends one alert the way an event does, and waits for it.
func (e *matrixEnv) dispatch(t *testing.T) {
	t.Helper()
	e.svc.dispatchViaNotify(t.Context(), e.row(t), "proxy_host", matrixAlertTitle, matrixAlertBody, nil)
}

// newPosts runs action and returns what it posted to the room.
func (e *matrixEnv) newPosts(action func()) []fakePost {
	before := len(e.hs.posted())
	action()
	return e.hs.posted()[before:]
}

// requireNextSendEncrypted sends an alert and requires exactly one post, encrypted and readable by alice.
func (e *matrixEnv) requireNextSendEncrypted(t *testing.T) {
	t.Helper()
	posts := e.newPosts(func() { e.dispatch(t) })
	require.Len(t, posts, 1, "one room event is posted")
	require.Equal(t, "m.room.encrypted", posts[0].EventType)
	assert.NotContains(t, string(posts[0].Body), matrixAlertBody)
	assert.NotContains(t, string(posts[0].Body), matrixAlertTitle)
	body, err := e.alice.decrypt(t, posts[0].Room, posts[0].Body)
	require.NoError(t, err)
	assert.Contains(t, body, matrixAlertBody)
}

func (e *matrixEnv) requireNothingPosted(t *testing.T, action func()) {
	t.Helper()
	assert.Empty(t, e.newPosts(action))
}

func TestMatrixE2EE_SetupThenEncryptedSendAndTest(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())

	e.requireNothingPosted(t, func() { e.dispatch(t) })
	require.ErrorIs(t, e.svc.TestProvider(e.row(t)), e2ee.ErrNotSetUp)

	e.setUp(t)
	e.requireNextSendEncrypted(t)
	posts := e.newPosts(func() { require.NoError(t, e.svc.TestProvider(e.row(t))) })
	require.Len(t, posts, 1)
	assert.Equal(t, "m.room.encrypted", posts[0].EventType)

	health, ok := e.svc.matrixE2EE.health(e.id)
	require.True(t, ok)
	require.NoError(t, health.LastError)
	assert.Empty(t, health.Skipped)
}

func TestMatrixE2EE_SkippedRecipientsAreCollected(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionOn())
	e.setUp(t)
	e.hs.member(t, fakeBob, "BOB1") // a member who is not allowed to read

	e.requireNextSendEncrypted(t)

	health, ok := e.svc.matrixE2EE.health(e.id)
	require.True(t, ok)
	assert.Equal(t, []e2ee.Skipped{{UserID: string(fakeBob), Reason: e2ee.SkipNotAllowed}}, health.Skipped)
	assert.Equal(t, 1, health.SkippedTotal)
}

func TestMatrixE2EE_EachSentinelPostsNothing(t *testing.T) {
	t.Run("recovery key required, then wrong", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		require.ErrorIs(t, e.setUpWith(t, matrixBotToken, ""), e2ee.ErrRecoveryKeyRequired)
		require.ErrorIs(t, e.setUpWith(t, matrixBotToken, "EsTc 5rr1 4jhk Cx4V nqkJ 9pUd 4Vvd UJCa 7wfh Ukzr 9x2T"), e2ee.ErrRecoveryKeyMismatch)
		e.requireNothingPosted(t, func() { e.dispatch(t) })
	})
	t.Run("cross-signing missing", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		delete(e.hs.master, fakeBot)
		require.ErrorIs(t, e.setUpWith(t, matrixBotToken, e.recoveryKey), e2ee.ErrCrossSigningMissing)
		e.requireNothingPosted(t, func() { e.dispatch(t) })
	})
	t.Run("room not encrypted", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, encryptionSkipping())
		e.setUp(t)
		e.hs.encryption = nil
		e.requireNothingPosted(t, func() {
			require.ErrorIs(t, e.svc.TestProvider(e.row(t)), e2ee.ErrRoomNotEncrypted)
		})
		health, ok := e.svc.matrixE2EE.health(e.id)
		require.True(t, ok)
		require.ErrorIs(t, health.LastError, e2ee.ErrRoomNotEncrypted)
		assert.False(t, health.LastErrorAt.IsZero())
	})
	t.Run("no recipients", func(t *testing.T) {
		e := newMatrixEnv(t)
		e.create(t, &models.EncryptionRequest{
			Enabled: matrixBool(true), AllowedUsers: []string{"@nobody:example.org"}, OnFailure: matrixText(matrixOnFailureSkip),
		})
		e.setUp(t)
		e.requireNothingPosted(t, func() {
			require.ErrorIs(t, e.svc.TestProvider(e.row(t)), e2ee.ErrNoRecipients)
		})
		health, ok := e.svc.matrixE2EE.health(e.id)
		require.True(t, ok)
		assert.Equal(t, 1, health.SkippedTotal)
	})
}

func TestMatrixE2EE_DeviceMismatchThenStartOver(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	e.setUp(t)
	before := e.state(t)

	const newToken = "fake-token-of-another-device"
	e.hs.addToken(newToken, fakeBot, "CHARON2")
	update := e.edit(t)
	update.Settings = map[string]any{"base_url": e.hs.server.URL, "room_id": string(fakeRoom), "access_token": newToken}
	require.NoError(t, e.svc.UpdateProvider(update))

	e.requireNothingPosted(t, func() {
		require.ErrorIs(t, e.svc.TestProvider(e.row(t)), e2ee.ErrDeviceMismatch)
	})
	require.ErrorIs(t, e.setUpWith(t, newToken, e.recoveryKey), e2ee.ErrDeviceMismatch)

	stale := NewMatrixE2EEStore(e.db, e.id, e.state(t).Generation)
	oldEncryptor := e.encryptor(t)
	require.NoError(t, e.svc.startOverMatrixEncryption(e.id, e.state(t).Generation))

	after := e.state(t)
	assert.NotEqual(t, before.Generation, after.Generation)
	assert.NotEqual(t, before.PickleKeyEnc, after.PickleKeyEnc)
	assert.Empty(t, after.State)
	assert.Zero(t, after.Revision)
	assert.Nil(t, after.SetupAt)
	assert.Equal(t, before.AllowedUsers, after.AllowedUsers)

	_, _, err := stale.Load(t.Context())
	require.ErrorIs(t, err, e2ee.ErrConflict)
	require.ErrorIs(t, stale.Save(t.Context(), []byte("x"), 0), e2ee.ErrConflict)
	require.ErrorIs(t, oldEncryptor.Setup(t.Context(), e2ee.SetupRequest{
		HomeserverURL: e.hs.server.URL, AccessToken: newToken, RecoveryKey: e.recoveryKey,
	}), e2ee.ErrConflict)

	require.NoError(t, e.setUpWith(t, newToken, e.recoveryKey))
	e.requireNextSendEncrypted(t)

	require.ErrorIs(t, e.svc.startOverMatrixEncryption("no-such-provider", "x"), e2ee.ErrConflict)
}

func TestMatrixE2EE_ResetUser(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, encryptionSkipping())
	e.setUp(t)
	e.requireNextSendEncrypted(t)
	e.alice = e.hs.member(t, fakeAlice, "ALICE2") // a new identity for alice

	e.requireNothingPosted(t, func() { e.dispatch(t) })
	health, ok := e.svc.matrixE2EE.health(e.id)
	require.True(t, ok)
	assert.Contains(t, health.Skipped, e2ee.Skipped{UserID: string(fakeAlice), DeviceID: "ALICE2", Reason: e2ee.SkipIdentityChanged})

	require.NoError(t, e.encryptor(t).ResetUser(t.Context(), string(fakeAlice)))
	posts := e.newPosts(func() { e.dispatch(t) })
	require.Len(t, posts, 1)
	assert.Equal(t, "m.room.encrypted", posts[0].EventType)
}
