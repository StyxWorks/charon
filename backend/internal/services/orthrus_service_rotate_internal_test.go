package services

import (
	"errors"
	"github.com/styxworks/charon/backend/internal/testutil"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// recordingDisconnector stands in for the live OrthrusServer session table.
type recordingDisconnector struct {
	calls []string
	err   error
}

func (r *recordingDisconnector) DisconnectAgent(agentUUID string) error {
	r.calls = append(r.calls, agentUUID)
	return r.err
}

func TestOrthrusService_RotateKey_DisconnectsLiveSession(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	stub := &recordingDisconnector{}
	svc := &OrthrusService{db: db, server: stub}

	agent, _, err := svc.Provision("live-agent")
	require.NoError(t, err)

	_, err = svc.RotateKey(agent.UUID)
	require.NoError(t, err)
	assert.Equal(t, []string{agent.UUID}, stub.calls)
}

func TestOrthrusService_RotateKey_DisconnectErrorDoesNotFailRotation(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	svc := &OrthrusService{db: db, server: &recordingDisconnector{err: errors.New("close failed")}}

	agent, _, err := svc.Provision("flaky-agent")
	require.NoError(t, err)

	key, err := svc.RotateKey(agent.UUID)
	require.NoError(t, err)
	assert.NotEmpty(t, key)
}

func TestOrthrusService_RotateKey_UnknownUUIDDoesNotDisconnect(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	stub := &recordingDisconnector{}
	svc := &OrthrusService{db: db, server: stub}

	_, err := svc.RotateKey("missing")
	require.Error(t, err)
	assert.Empty(t, stub.calls)
}

func TestOrthrusService_NilServerSkipsDisconnect(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	svc := NewOrthrusService(db, nil)

	agent, _, err := svc.Provision("no-server")
	require.NoError(t, err)

	_, err = svc.RotateKey(agent.UUID)
	require.NoError(t, err)
	require.NoError(t, svc.Revoke(agent.UUID))
}

func setupOrthrusInternalDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _ := testutil.OpenFileDB(t)
	require.NoError(t, db.AutoMigrate(&models.OrthrusAgent{}))
	return db
}

func TestOrthrusService_Delete_DisconnectsLiveSession(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	stub := &recordingDisconnector{}
	svc := &OrthrusService{db: db, server: stub}

	agent, _, err := svc.Provision("delete-live-agent")
	require.NoError(t, err)

	require.NoError(t, svc.Delete(agent.UUID))
	assert.Equal(t, []string{agent.UUID}, stub.calls)
}

func TestOrthrusService_Delete_FailedDeleteKeepsSessionOpen(t *testing.T) {
	db := setupOrthrusInternalDB(t)
	stub := &recordingDisconnector{}
	svc := &OrthrusService{db: db, server: stub}

	agent, _, err := svc.Provision("delete-fails-agent")
	require.NoError(t, err)

	sqlDB, sqlErr := db.DB()
	require.NoError(t, sqlErr)
	require.NoError(t, sqlDB.Close())

	require.Error(t, svc.Delete(agent.UUID))
	assert.Empty(t, stub.calls)
}

// TestOrthrusService_Revoke_PlaceholderFailureIsReturned proves a failure to make the placeholder key stops the revoke
// before the stored key changes, and returns the error.
func TestOrthrusService_Revoke_PlaceholderFailureIsReturned(t *testing.T) {
	previous := unusableAuthKeyHash
	unusableAuthKeyHash = func() (string, error) { return "", errors.New("placeholder unavailable") }
	t.Cleanup(func() { unusableAuthKeyHash = previous })

	db := setupOrthrusInternalDB(t)
	stub := &recordingDisconnector{}
	svc := &OrthrusService{db: db, server: stub}

	agent, _, err := svc.Provision("placeholder-agent")
	require.NoError(t, err)
	var before models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", agent.UUID).First(&before).Error)

	err = svc.Revoke(agent.UUID)
	assert.ErrorContains(t, err, "revoke agent")
	assert.Empty(t, stub.calls, "a failed revoke does not disconnect the session")

	var after models.OrthrusAgent
	require.NoError(t, db.Where("uuid = ?", agent.UUID).First(&after).Error)
	assert.Equal(t, before.AuthKeyHash, after.AuthKeyHash)
}
