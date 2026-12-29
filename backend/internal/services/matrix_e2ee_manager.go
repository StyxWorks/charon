package services

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// ErrMatrixE2EEStateUnreadable means the stored pickle key or encryption data cannot be used.
var ErrMatrixE2EEStateUnreadable = errors.New("the stored matrix encryption data cannot be opened")

// maxMatrixSkippedKept is how many skipped recipients of the last send are kept per provider.
const maxMatrixSkippedKept = 50

// matrixE2EEHealth is what the last send of an encrypted provider showed. It is kept in memory only.
type matrixE2EEHealth struct {
	LastError    error // why the last message could not be encrypted, or nil
	LastErrorAt  time.Time
	Skipped      []e2ee.Skipped // recipients that got no key, the first 50
	SkippedTotal int
	// SetupInvalid means a confirmed setup was found to no longer hold. It lasts until a message gets past that
	// check or a setup succeeds.
	SetupInvalid bool
}

// matrixE2EEEntry is the one Encryptor of a provider, with what it was built from.
type matrixE2EEEntry struct {
	encryptor   *e2ee.Encryptor
	fingerprint [sha256.Size]byte
	epoch       uint64 // the manager's epoch when it was built
	// gate lets one send at a time encrypt. Charon queues here rather than inside the module, so that a
	// send can check the settings after its wait.
	gate   chan struct{}
	health matrixE2EEHealth // guarded by the manager's mutex
}

// matrixE2EEManager owns one Encryptor per encrypted provider, reused across sends.
type matrixE2EEManager struct {
	svc *NotificationService

	mu      sync.Mutex
	entries map[string]*matrixE2EEEntry
	epoch   uint64   // raised by reset
	setups  sync.Map // provider ID -> chan struct{}, held by the setup, start over or reset that runs
	// queued, when set by a test, is called as a send starts to wait its turn.
	queued func()
}

// encryptorFor returns the Encryptor of an encrypted provider. p must carry its opened settings.
func (m *matrixE2EEManager) encryptorFor(p models.NotificationProvider) (*e2ee.Encryptor, error) {
	entry, err := m.entryFor(p)
	if err != nil {
		return nil, err
	}
	return entry.encryptor, nil
}

// entryFor returns the cached entry of p, building a new one when what it was built from has changed. The
// database is read and the pickle key opened outside the lock.
func (m *matrixE2EEManager) entryFor(p models.NotificationProvider) (*matrixE2EEEntry, error) {
	settings, err := providerSettings(p)
	if err != nil {
		return nil, fmt.Errorf("provider settings: %w", err)
	}
	m.mu.Lock()
	epoch := m.epoch
	m.mu.Unlock()

	var row models.MatrixE2EEState
	err = m.svc.DB.Where("id = ?", p.ID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errMatrixE2EEStateMissing
	}
	if err != nil {
		return nil, fmt.Errorf("load matrix encryption state: %w", err)
	}
	fingerprint := matrixFingerprint(&row, settings)
	if entry := m.lookup(p.ID); entry != nil && entry.fingerprint == fingerprint && entry.epoch == epoch {
		return entry, nil
	}

	entry, err := m.build(&row)
	if err != nil {
		return nil, err
	}
	entry.fingerprint, entry.epoch = fingerprint, epoch

	m.mu.Lock()
	defer m.mu.Unlock()
	if current := m.entries[p.ID]; current != nil && current.fingerprint == fingerprint && current.epoch == epoch {
		return current, nil
	}
	if m.entries == nil {
		m.entries = map[string]*matrixE2EEEntry{}
	}
	m.entries[p.ID] = entry
	return entry, nil
}

func (m *matrixE2EEManager) lookup(providerID string) *matrixE2EEEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[providerID]
}

// build makes the Encryptor of a state row. It makes no request.
func (m *matrixE2EEManager) build(row *models.MatrixE2EEState) (*matrixE2EEEntry, error) {
	// The module reads an empty list as "everyone in the room".
	if len(row.AllowedUsers) == 0 {
		return nil, fmt.Errorf("%w: no allowed users", ErrMatrixE2EEStateUnreadable)
	}
	pickleKey, err := decryptSecret(m.svc.secrets, row.PickleKeyEnc, row.PickleKeyVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMatrixE2EEStateUnreadable, err)
	}
	encryptor, err := e2ee.New(e2ee.Config{
		Wrapper:      m.svc.matrixE2EEWrapper(),
		Store:        NewMatrixE2EEStore(m.svc.DB, row.ID, row.Generation),
		PickleKey:    pickleKey,
		OnSkipped:    collectMatrixSkipped,
		AllowedUsers: slices.Clone(row.AllowedUsers),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMatrixE2EEStateUnreadable, err)
	}
	return &matrixE2EEEntry{encryptor: encryptor, gate: make(chan struct{}, 1)}, nil
}

// matrixFingerprint covers what an Encryptor and its sends are built from.
func matrixFingerprint(row *models.MatrixE2EEState, settings map[string]any) [sha256.Size]byte {
	// Strings and a string list always marshal.
	raw, _ := json.Marshal([]any{row.Generation, row.AllowedUsers, settingText(settings, "base_url"), settingText(settings, "access_token")})
	return sha256.Sum256(raw)
}

// currentEpoch changes when every encryptor was dropped.
func (m *matrixE2EEManager) currentEpoch() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// evict drops the Encryptor of one provider.
func (m *matrixE2EEManager) evict(providerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, providerID)
}

// reset drops every Encryptor and its sessions, after a restore.
func (m *matrixE2EEManager) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries = nil
	m.epoch++
}

// health returns what the last send of a provider showed. It reports false when nothing is cached.
func (m *matrixE2EEManager) health(providerID string) (matrixE2EEHealth, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[providerID]
	if entry == nil {
		return matrixE2EEHealth{}, false
	}
	health := entry.health
	health.Skipped = slices.Clone(health.Skipped)
	return health, true
}

// record keeps the outcome of one Encrypt call, and logs a changed set of skipped recipients once, with counts
// by reason and no user or device IDs.
func (m *matrixE2EEManager) record(providerID string, entry *matrixE2EEEntry, encryptErr error, skipped []e2ee.Skipped, total int) {
	m.mu.Lock()
	changed := total != entry.health.SkippedTotal || !slices.Equal(skipped, entry.health.Skipped)
	health := matrixE2EEHealth{LastError: encryptErr, Skipped: skipped, SkippedTotal: total}
	if encryptErr != nil {
		health.LastErrorAt = time.Now()
	}
	switch {
	case errors.Is(encryptErr, e2ee.ErrNotSetUp):
		health.SetupInvalid = true
	case encryptErr != nil && !errors.Is(encryptErr, e2ee.ErrNoRecipients):
		// It may have failed before the setup was checked.
		health.SetupInvalid = entry.health.SetupInvalid
	}
	entry.health = health
	m.mu.Unlock()

	if !changed || total == 0 {
		return
	}
	reasons := map[e2ee.SkipReason]int{}
	for _, s := range skipped {
		reasons[s.Reason]++
	}
	logger.Log().WithField("provider_id", providerID).WithField("skipped", total).WithField("reasons", reasons).
		Warn("Matrix encryption: some recipients did not get the last message")
}

// clearError forgets why the last message of a provider could not be encrypted, after a setup that succeeded.
func (m *matrixE2EEManager) clearError(providerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[providerID]; entry != nil {
		entry.health.LastError, entry.health.LastErrorAt, entry.health.SetupInvalid = nil, time.Time{}, false
	}
}

// markSetupInvalid keeps that the confirmed setup of a provider no longer holds.
func (m *matrixE2EEManager) markSetupInvalid(providerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[providerID]; entry != nil {
		entry.health.LastError, entry.health.LastErrorAt, entry.health.SetupInvalid = e2ee.ErrNotSetUp, time.Now(), true
	}
}

// dropSkipped takes a user out of the skipped recipients of the last message, after a reset of that user.
func (m *matrixE2EEManager) dropSkipped(providerID, userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[providerID]
	if entry == nil {
		return
	}
	kept := slices.DeleteFunc(slices.Clone(entry.health.Skipped), func(s e2ee.Skipped) bool { return s.UserID == userID })
	entry.health.SkippedTotal -= len(entry.health.Skipped) - len(kept)
	entry.health.Skipped = kept
}

// lockSetup waits until no other setup, start over or reset of a provider runs. The wait ends with ctx, or with
// request when the one who asked is gone. Sends do not take this lock.
func (m *matrixE2EEManager) lockSetup(ctx, request context.Context, providerID string) (release func(), err error) {
	stored, _ := m.setups.LoadOrStore(providerID, make(chan struct{}, 1))
	turn := stored.(chan struct{})
	release = func() { <-turn }
	select {
	case turn <- struct{}{}:
		return release, nil
	default:
	}
	select {
	case turn <- struct{}{}:
		return release, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-request.Done():
		err = request.Err()
	}
	return nil, &MatrixEncryptionError{Err: fmt.Errorf("wait for another setup: %w", err)}
}
