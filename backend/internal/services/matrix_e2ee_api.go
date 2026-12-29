package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/styxworks/hermes/providers/matrix/e2ee"

	"github.com/styxworks/charon/backend/internal/models"
)

// matrixSetupTimeout bounds one setup or reset of a user. It is a variable so tests can shrink it.
var matrixSetupTimeout = newAtomicDuration(60 * time.Second)

const maxMatrixRecoveryKeyChars = 256

// Status of a provider's encryption, as MatrixEncryptionStatus reports it.
const (
	matrixStatusOff            = "off"
	matrixStatusNotSetUp       = "not_set_up"
	matrixStatusReady          = "ready"
	matrixStatusNeedsAttention = "needs_attention"
)

// MatrixEncryptionStatus is the state of a Matrix provider's encryption, as the API shows it.
type MatrixEncryptionStatus struct {
	Enabled      bool                     `json:"enabled"`
	Status       string                   `json:"status"`
	SetupAt      *time.Time               `json:"setup_at"`
	LastError    *MatrixEncryptionProblem `json:"last_error"`
	Skipped      []MatrixSkippedRecipient `json:"skipped"`
	SkippedTotal int                      `json:"skipped_total"`
}

// MatrixEncryptionProblem is why messages of a provider cannot be encrypted.
type MatrixEncryptionProblem struct {
	Code    string    `json:"code"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// MatrixSkippedRecipient is a recipient that got no key for the last message.
type MatrixSkippedRecipient struct {
	UserID   string `json:"user_id"`
	DeviceID string `json:"device_id"`
	Reason   string `json:"reason"`
	CanReset bool   `json:"can_reset"` // whether ResetMatrixEncryptionUser may help
}

// AttachEncryption sets the encryption view of each Matrix provider. Other types are left alone. On an error
// the views still say whether encryption is on.
func (s *NotificationService) AttachEncryption(providers ...*models.NotificationProvider) error {
	byID := map[string]*models.NotificationProvider{}
	ids := []string{}
	for _, p := range providers {
		if normalizeProviderType(p.Type) != matrixProviderType {
			continue
		}
		p.EncryptionView = &models.EncryptionView{Enabled: p.SettingsVersion == encryptedSettingsVersion}
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []models.MatrixE2EEState
	if err := s.DB.Select("id", "allowed_users", "on_failure").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return fmt.Errorf("load matrix encryption choices: %w", err)
	}
	for _, p := range byID {
		// What a first enable stores, so a form starts from it.
		p.EncryptionView.OnFailure = matrixOnFailureNotice
	}
	for i := range rows {
		view := byID[rows[i].ID].EncryptionView
		view.AllowedUsers = rows[i].AllowedUsers
		switch rows[i].OnFailure {
		case matrixOnFailureNotice, matrixOnFailurePlain:
			view.OnFailure = rows[i].OnFailure
		default:
			view.OnFailure = matrixOnFailureSkip
		}
	}
	return nil
}

// matrixProvider returns the stored row of a Matrix provider.
func (s *NotificationService) matrixProvider(providerID string) (models.NotificationProvider, error) {
	var p models.NotificationProvider
	if err := s.DB.Where("id = ?", providerID).Take(&p).Error; err != nil {
		return p, fmt.Errorf("load notification provider: %w", err)
	}
	if normalizeProviderType(p.Type) != matrixProviderType {
		return p, encryptionError(matrixEncryptionField, "Only Matrix providers can be encrypted")
	}
	return p, nil
}

// MatrixEncryption reports the state of a provider's encryption. It makes no request.
func (s *NotificationService) MatrixEncryption(providerID string) (MatrixEncryptionStatus, error) {
	status := MatrixEncryptionStatus{Status: matrixStatusOff, Skipped: []MatrixSkippedRecipient{}}
	stored, err := s.matrixProvider(providerID)
	if err != nil || stored.SettingsVersion != encryptedSettingsVersion {
		return status, err
	}
	row, err := s.matrixE2EEState(&stored)
	if err != nil {
		return status, err
	}
	status.Enabled, status.Status = true, matrixStatusNotSetUp
	if row != nil {
		status.SetupAt = row.SetupAt
	}

	// Without an Encryptor there is no health: building it says why nothing can be encrypted.
	opened, err := s.providerWithCredential(stored)
	if err == nil {
		_, err = s.matrixE2EE.encryptorFor(opened)
	}
	if err != nil {
		status.Status, status.LastError = matrixStatusNeedsAttention, matrixProblem(err, time.Now())
		return status, nil
	}

	health, _ := s.matrixE2EE.health(providerID)
	if health.LastError != nil {
		status.LastError = matrixProblem(health.LastError, health.LastErrorAt)
	}
	for _, skipped := range health.Skipped {
		status.Skipped = append(status.Skipped, MatrixSkippedRecipient{
			UserID: skipped.UserID, DeviceID: skipped.DeviceID, Reason: string(skipped.Reason),
			CanReset: canResetMatrixUser(row, skipped),
		})
	}
	status.SkippedTotal = health.SkippedTotal
	switch {
	case status.SetupAt == nil:
	case status.LastError != nil || status.SkippedTotal > 0:
		status.Status = matrixStatusNeedsAttention
	default:
		status.Status = matrixStatusReady
	}
	return status, nil
}

func matrixProblem(err error, at time.Time) *MatrixEncryptionProblem {
	fault, ok := ClassifyMatrixEncryptionError(&MatrixEncryptionError{Err: err})
	if !ok {
		fault = EncryptionFailedFault()
	}
	return &MatrixEncryptionProblem{Code: fault.Code, Message: fault.Message, At: at}
}

// matrixTarget is an encrypted provider that a request to its homeserver is about to be made for.
type matrixTarget struct {
	generation string // of the state row, read before the provider row
	provider   models.NotificationProvider
}

// matrixRequestTarget reads and checks a provider for a setup or a reset. The state row is read before the
// provider row, so a change between the two reads leaves an old generation.
func (s *NotificationService) matrixRequestTarget(providerID string) (matrixTarget, error) {
	row, err := s.matrixE2EEState(&models.NotificationProvider{ID: providerID})
	if err != nil {
		return matrixTarget{}, err
	}
	var target matrixTarget
	if row != nil {
		target.generation = row.Generation
	}
	stored, err := s.matrixProvider(providerID)
	if err != nil {
		return target, err
	}
	if switchErr := s.CheckProviderTypeSwitch(stored.Type); switchErr != nil {
		return target, switchErr
	}
	if stored.SettingsVersion != encryptedSettingsVersion {
		return target, encryptionError(matrixEncryptionField, "Turn encryption on for this provider and save it first")
	}
	if target.provider, err = s.providerWithCredential(stored); err != nil {
		return target, err
	}
	return target, s.diagnosePrivateTestDestination(target.provider)
}

// matrixRequestContext is the context of a setup or a reset. It outlives the request, so a closed page does not
// leave the work half done, and ends with the service.
func (s *NotificationService) matrixRequestContext(ctx context.Context) (bounded context.Context, done func()) {
	base, release := s.detachedSendBase(ctx)
	bounded, cancel := context.WithTimeout(base, matrixSetupTimeout.Load())
	return bounded, func() {
		cancel()
		release()
	}
}

// withMatrixSetupLock runs work on a Matrix provider while no other setup, start over or reset of it runs. The
// context of work covers the wait too.
func (s *NotificationService) withMatrixSetupLock(ctx context.Context, providerID string, work func(ctx context.Context) error) error {
	if _, err := s.matrixProvider(providerID); err != nil {
		return err
	}
	bounded, done := s.matrixRequestContext(ctx)
	defer done()
	release, err := s.matrixE2EE.lockSetup(bounded, ctx, providerID)
	if err != nil {
		return err
	}
	defer release()
	return work(bounded)
}

// SetUpMatrixEncryption sets up the device of an encrypted provider, or without a recovery key checks that an
// earlier setup still holds. startOver first empties the device state, which drops every pinned identity. The
// recovery key is used here and nowhere kept.
func (s *NotificationService) SetUpMatrixEncryption(ctx context.Context, providerID, recoveryKey string, startOver bool) error {
	switch {
	case utf8.RuneCountInString(recoveryKey) > maxMatrixRecoveryKeyChars:
		return encryptionError("recovery_key", "That is too long to be a recovery key")
	case startOver && strings.TrimSpace(recoveryKey) == "":
		return encryptionError("recovery_key", "Enter the recovery key to start over")
	}
	return s.withMatrixSetupLock(ctx, providerID, func(ctx context.Context) error {
		return s.setUpMatrixEncryption(ctx, providerID, recoveryKey, startOver)
	})
}

// setUpMatrixEncryption is SetUpMatrixEncryption under the setup lock.
func (s *NotificationService) setUpMatrixEncryption(ctx context.Context, providerID, recoveryKey string, startOver bool) error {
	target, err := s.matrixRequestTarget(providerID)
	if err != nil {
		return err
	}
	if startOver {
		// A confirmed setup means the homeserver holds this token's device keys, so a start over would end in a
		// device mismatch: refuse it while the pinned identities are still there.
		row, rowErr := s.matrixE2EEState(&target.provider)
		if rowErr != nil {
			return rowErr
		}
		switch {
		case row == nil:
			return errMatrixE2EEStateMissing
		case row.SetupAt != nil:
			return &MatrixEncryptionError{Err: e2ee.ErrDeviceMismatch}
		}
		if startErr := s.startOverMatrixEncryption(providerID, target.generation); startErr != nil {
			return startErr
		}
		if target, err = s.matrixRequestTarget(providerID); err != nil {
			return err
		}
	}

	encryptor, err := s.matrixE2EE.encryptorFor(target.provider)
	if err != nil {
		return &MatrixEncryptionError{Err: err}
	}
	// The Encryptor was built from a later read of the state row: it must be of the same generation.
	row, err := s.matrixE2EEState(&target.provider)
	if err != nil {
		return err
	}
	if row == nil || row.Generation != target.generation {
		return &MatrixEncryptionError{Err: e2ee.ErrConflict}
	}

	err = encryptor.Setup(ctx, e2ee.SetupRequest{
		HomeserverURL: settingText(target.provider.OpenedSettings, "base_url"),
		AccessToken:   settingText(target.provider.OpenedSettings, "access_token"),
		RecoveryKey:   recoveryKey,
	})
	if err != nil {
		if row.SetupAt != nil && matrixSetupUndone(err) {
			s.matrixE2EE.markSetupInvalid(providerID)
		}
		return &MatrixEncryptionError{Err: markMatrixStateUnreadable(err)}
	}
	return s.confirmMatrixSetup(providerID, target.generation, s.matrixBotUserID(ctx, target.provider))
}

// matrixSetupUndone reports whether a failed setup or check shows that the setup before it no longer holds.
func matrixSetupUndone(err error) bool {
	return errors.Is(err, e2ee.ErrRecoveryKeyRequired) || errors.Is(err, e2ee.ErrCrossSigningMissing) || errors.Is(err, e2ee.ErrNotSetUp)
}

// confirmMatrixSetup stamps setup_at, unless the settings the setup was made with are gone. An empty botUserID
// keeps the one stored for the same settings.
func (s *NotificationService) confirmMatrixSetup(providerID, generation, botUserID string) error {
	now := time.Now()
	result := s.DB.Model(&models.MatrixE2EEState{}).Where("id = ? AND generation = ?", providerID, generation).
		Updates(models.MatrixE2EEState{SetupAt: &now, BotUserID: botUserID})
	if result.Error != nil {
		return fmt.Errorf("confirm matrix encryption setup: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return &MatrixEncryptionError{Err: e2ee.ErrConflict}
	}
	s.matrixE2EE.clearError(providerID)
	return nil
}

// unconfirmMatrixSetup clears setup_at, unless the encryption data is no longer of generation.
func (s *NotificationService) unconfirmMatrixSetup(providerID, generation string) error {
	result := s.DB.Model(&models.MatrixE2EEState{}).Where("id = ? AND generation = ?", providerID, generation).
		Select("SetupAt", "UpdatedAt").Updates(models.MatrixE2EEState{})
	if result.Error != nil {
		return fmt.Errorf("unconfirm matrix encryption setup: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return &MatrixEncryptionError{Err: e2ee.ErrConflict}
	}
	return nil
}

// ResetMatrixEncryptionUser forgets the pinned identity of an allowed user, so the next one seen is trusted. The
// bot itself is refused, because that would undo its setup.
func (s *NotificationService) ResetMatrixEncryptionUser(ctx context.Context, providerID, userID string) error {
	return s.withMatrixSetupLock(ctx, providerID, func(ctx context.Context) error {
		return s.resetMatrixEncryptionUser(ctx, providerID, userID)
	})
}

// resetMatrixEncryptionUser is ResetMatrixEncryptionUser under the setup lock.
func (s *NotificationService) resetMatrixEncryptionUser(ctx context.Context, providerID, userID string) error {
	target, err := s.matrixRequestTarget(providerID)
	if err != nil {
		return err
	}
	row, err := s.matrixE2EEState(&target.provider)
	if err != nil {
		return err
	}
	switch {
	case row == nil:
		return errMatrixE2EEStateMissing
	case !slices.Contains(row.AllowedUsers, userID):
		return encryptionError("user_id", "Choose one of the users who may read the alerts")
	case userID == row.BotUserID:
		return encryptionError("user_id", "This is the bot's own account. Run setup again instead.")
	}
	encryptor, err := s.matrixE2EE.encryptorFor(target.provider)
	if err != nil {
		return &MatrixEncryptionError{Err: err}
	}
	if row.BotUserID == "" && row.SetupAt != nil {
		// This may be the bot, whose reset undoes the setup.
		if err := s.unconfirmMatrixSetup(providerID, row.Generation); err != nil {
			return err
		}
	}
	if err := encryptor.ResetUser(ctx, userID); err != nil {
		return &MatrixEncryptionError{Err: markMatrixStateUnreadable(err)}
	}
	s.matrixE2EE.dropSkipped(providerID, userID)
	return nil
}

// ProviderEncrypted reports whether a stored provider posts its alerts encrypted.
func ProviderEncrypted(p models.NotificationProvider) bool {
	return p.SettingsVersion == encryptedSettingsVersion
}
