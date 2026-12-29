package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// MatrixE2EEStore persists the encryption state of one provider for one e2ee.Encryptor. It is
// bound to the generation the Encryptor was built from, so calls from before a change are refused.
//
// The database pool has one connection: never call an Encryptor inside a transaction.
type MatrixE2EEStore struct {
	db         *gorm.DB
	providerID string
	generation string
}

// NewMatrixE2EEStore returns the store for providerID at generation.
func NewMatrixE2EEStore(db *gorm.DB, providerID, generation string) *MatrixE2EEStore {
	return &MatrixE2EEStore{db: db, providerID: providerID, generation: generation}
}

// row selects the state row, only while it still has the store's generation.
func (s *MatrixE2EEStore) row(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&models.MatrixE2EEState{}).
		Where("id = ? AND generation = ?", s.providerID, s.generation)
}

// Load returns the saved state and its revision, or nil and 0 when nothing is saved yet. A missing
// row or another generation is e2ee.ErrConflict, never "nothing saved".
func (s *MatrixE2EEStore) Load(ctx context.Context) (state []byte, revision uint64, err error) {
	var row models.MatrixE2EEState
	err = s.row(ctx).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, fmt.Errorf("load matrix encryption state: %w", e2ee.ErrConflict)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("load matrix encryption state: %w", err)
	}
	if len(row.State) == 0 {
		return nil, row.Revision, nil
	}
	return row.State, row.Revision, nil
}

// Save stores state as revision+1 if the row still has revision and the store's generation,
// otherwise it returns e2ee.ErrConflict. It never inserts, so it cannot recreate a deleted row.
func (s *MatrixE2EEStore) Save(ctx context.Context, state []byte, revision uint64) error {
	result := s.row(ctx).Where("revision = ?", revision).UpdateColumns(map[string]any{
		"state":      state,
		"revision":   revision + 1,
		"updated_at": time.Now(),
	})
	if result.Error != nil {
		return fmt.Errorf("save matrix encryption state: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("save matrix encryption state: %w", e2ee.ErrConflict)
	}
	return nil
}
