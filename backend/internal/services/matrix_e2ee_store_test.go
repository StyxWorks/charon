package services

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

var _ e2ee.Store = (*MatrixE2EEStore)(nil)

func newMatrixStateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _ := testutil.OpenFileDB(t)
	require.NoError(t, db.AutoMigrate(&models.MatrixE2EEState{}))
	return db
}

func seedMatrixState(t *testing.T, db *gorm.DB) models.MatrixE2EEState {
	t.Helper()
	row := models.MatrixE2EEState{
		ID:               uuid.NewString(),
		Generation:       uuid.NewString(),
		PickleKeyEnc:     "sealed-pickle-key",
		PickleKeyVersion: 1,
		AllowedUsers:     []string{"@alice:example.org"},
		OnFailure:        "notice",
	}
	require.NoError(t, db.Create(&row).Error)
	return row
}

func readMatrixState(t *testing.T, db *gorm.DB, id string) models.MatrixE2EEState {
	t.Helper()
	var row models.MatrixE2EEState
	require.NoError(t, db.Where("id = ?", id).Take(&row).Error)
	return row
}

func TestMatrixE2EEStore_FirstLoadReportsNothingSaved(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)

	state, revision, err := NewMatrixE2EEStore(db, row.ID, row.Generation).Load(context.Background())

	require.NoError(t, err)
	assert.Nil(t, state)
	assert.Zero(t, revision)
}

func TestMatrixE2EEStore_SaveThenLoadReturnsStateAndNextRevision(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)
	store := NewMatrixE2EEStore(db, row.ID, row.Generation)
	ctx := context.Background()

	require.NoError(t, store.Save(ctx, []byte("first"), 0))
	require.NoError(t, store.Save(ctx, []byte("second"), 1))

	state, revision, err := store.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, []byte("second"), state)
	assert.Equal(t, uint64(2), revision)

	saved := readMatrixState(t, db, row.ID)
	assert.True(t, saved.UpdatedAt.After(row.UpdatedAt), "a save stamps updated_at")
	assert.Equal(t, row.PickleKeyEnc, saved.PickleKeyEnc)
	assert.Equal(t, row.Generation, saved.Generation)
	assert.Equal(t, row.AllowedUsers, saved.AllowedUsers)
	assert.Equal(t, row.OnFailure, saved.OnFailure)
}

func TestMatrixE2EEStore_StaleRevisionConflicts(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)
	store := NewMatrixE2EEStore(db, row.ID, row.Generation)
	ctx := context.Background()
	require.NoError(t, store.Save(ctx, []byte("kept"), 0))

	err := store.Save(ctx, []byte("stale"), 0)

	require.ErrorIs(t, err, e2ee.ErrConflict)
	saved := readMatrixState(t, db, row.ID)
	assert.Equal(t, []byte("kept"), saved.State)
	assert.Equal(t, uint64(1), saved.Revision)
}

func TestMatrixE2EEStore_ConcurrentSavesHaveOneWinner(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)
	store := NewMatrixE2EEStore(db, row.ID, row.Generation)

	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = store.Save(context.Background(), []byte(strconv.Itoa(i)), 0)
		}()
	}
	close(start)
	wg.Wait()

	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	require.NoError(t, errs[winner])
	require.ErrorIs(t, errs[1-winner], e2ee.ErrConflict)
	saved := readMatrixState(t, db, row.ID)
	assert.Equal(t, []byte(strconv.Itoa(winner)), saved.State)
	assert.Equal(t, uint64(1), saved.Revision)
}

func TestMatrixE2EEStore_WrongGenerationConflictsOnLoadAndSave(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)
	ctx := context.Background()
	require.NoError(t, NewMatrixE2EEStore(db, row.ID, row.Generation).Save(ctx, []byte("current"), 0))
	old := NewMatrixE2EEStore(db, row.ID, uuid.NewString())

	state, revision, err := old.Load(ctx)
	require.ErrorIs(t, err, e2ee.ErrConflict)
	assert.Nil(t, state)
	assert.Zero(t, revision)

	require.ErrorIs(t, old.Save(ctx, []byte("old"), 1), e2ee.ErrConflict)
	assert.Equal(t, []byte("current"), readMatrixState(t, db, row.ID).State)
}

func TestMatrixE2EEStore_MissingRowConflictsAndIsNeverInserted(t *testing.T) {
	db := newMatrixStateDB(t)
	store := NewMatrixE2EEStore(db, uuid.NewString(), uuid.NewString())
	ctx := context.Background()

	_, _, err := store.Load(ctx)
	require.ErrorIs(t, err, e2ee.ErrConflict)
	require.ErrorIs(t, store.Save(ctx, []byte("state"), 0), e2ee.ErrConflict)

	var count int64
	require.NoError(t, db.Model(&models.MatrixE2EEState{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestMatrixE2EEStore_DatabaseFailureIsNotAConflict(t *testing.T) {
	db := newMatrixStateDB(t)
	row := seedMatrixState(t, db)
	require.NoError(t, db.Migrator().DropTable(&models.MatrixE2EEState{}))
	store := NewMatrixE2EEStore(db, row.ID, row.Generation)

	_, _, loadErr := store.Load(context.Background())
	saveErr := store.Save(context.Background(), []byte("state"), 0)

	for _, err := range []error{loadErr, saveErr} {
		require.Error(t, err)
		assert.False(t, errors.Is(err, e2ee.ErrConflict), err)
	}
}

func TestComputeEncryptionKeyRequired_MatrixStateRequiresKey(t *testing.T) {
	db := newMatrixStateDB(t)
	svc := &BackupService{db: db}
	require.False(t, svc.computeEncryptionKeyRequired(), "an empty table needs no key")

	seedMatrixState(t, db)

	assert.True(t, svc.computeEncryptionKeyRequired(), "a sealed pickle key needs the key")
}
