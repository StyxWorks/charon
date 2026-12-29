package services

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

const (
	matrixProviderType = "matrix"

	// Failure modes of an alert that cannot be encrypted, as stored in MatrixE2EEState.OnFailure.
	matrixOnFailureSkip   = "skip"
	matrixOnFailureNotice = "notice" // the default on first enable
	matrixOnFailurePlain  = "plain"

	maxMatrixAllowedUsers  = 100
	maxMatrixUserIDBytes   = 255
	matrixPickleKeyBytes   = 32
	matrixEncryptionField  = "encryption"
	matrixAllowedUserField = "encryption.allowed_users"
)

// ErrMatrixE2EENoEncryptionKey means Charon has no encryption key, which an encrypted provider needs.
var ErrMatrixE2EENoEncryptionKey = errors.New("no encryption key is configured for matrix encryption")

// errMatrixE2EEStateMissing means an encrypted provider has no encryption data.
var errMatrixE2EEStateMissing = errors.New("matrix encryption data is missing")

// noEncryptionKeyError is the refusal of a save that needs Charon's encryption key.
func noEncryptionKeyError() error {
	return &ProviderValidationError{
		Field:   matrixEncryptionField,
		Message: noEncryptionKeyMessage,
		Err:     ErrMatrixE2EENoEncryptionKey,
	}
}

func encryptionError(field, message string) error {
	return &ProviderValidationError{Field: field, Message: message}
}

// checkEncryptionRequest checks what can be checked of an encryption request without the stored row. Fields sent
// with encryption off are ignored.
func checkEncryptionRequest(providerType string, req *models.EncryptionRequest) error {
	if req == nil {
		return nil
	}
	if registryTypeForProvider(providerType) != matrixProviderType {
		return encryptionError(matrixEncryptionField, "Only Matrix providers can be encrypted")
	}
	if req.Enabled == nil {
		return encryptionError("encryption.enabled", "Say whether encryption is on or off")
	}
	if !*req.Enabled || req.OnFailure == nil {
		return nil
	}
	switch *req.OnFailure {
	case matrixOnFailureSkip, matrixOnFailureNotice, matrixOnFailurePlain:
		return nil
	}
	return encryptionError("encryption.on_failure", "Choose what happens when a message cannot be encrypted")
}

// checkMatrixAllowedUsers returns the list to store: 1 to 100 different user IDs.
func checkMatrixAllowedUsers(users []string) ([]string, error) {
	if len(users) == 0 || len(users) > maxMatrixAllowedUsers {
		return nil, encryptionError(matrixAllowedUserField, "List 1 to 100 users who may read the alerts")
	}
	checked := make([]string, 0, len(users))
	for _, user := range users {
		user = strings.TrimSpace(user)
		if !isMatrixUserID(user) {
			return nil, encryptionError(matrixAllowedUserField, "Write each user like @name:server")
		}
		if slices.Contains(checked, user) {
			return nil, encryptionError(matrixAllowedUserField, "List each user once")
		}
		checked = append(checked, user)
	}
	return checked, nil
}

func isMatrixUserID(user string) bool {
	name, server, found := strings.Cut(strings.TrimPrefix(user, "@"), ":")
	return strings.HasPrefix(user, "@") && found && name != "" && server != "" && len(user) <= maxMatrixUserIDBytes &&
		!strings.ContainsFunc(user, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// settingsVersionFor is the form the settings of a saved provider are stored in. An omitted request keeps an
// encrypted provider encrypted. It never reads the version of the request's own row.
func settingsVersionFor(providerType string, req *models.EncryptionRequest, existing *models.NotificationProvider) int {
	if providerType != matrixProviderType {
		return sealedSettingsVersion
	}
	if req != nil {
		if req.Enabled != nil && *req.Enabled {
			return encryptedSettingsVersion
		}
		return sealedSettingsVersion
	}
	if existing != nil && existing.SettingsVersion == encryptedSettingsVersion {
		return encryptedSettingsVersion
	}
	return sealedSettingsVersion
}

// matrixConnectionChanged reports whether the access token or homeserver differ. A saved value that could not
// be read counts as changed.
func matrixConnectionChanged(current *currentSettings, merged map[string]any) bool {
	return slices.ContainsFunc([]string{"access_token", "base_url"}, func(key string) bool {
		return slices.Contains(current.unreadable, key) || settingText(current.values, key) != settingText(merged, key)
	})
}

// matrixE2EEWrite is what one provider save writes to the encryption data. It is worked out before the
// transaction, because the database has one connection and sealing must not run inside it. Nil writes nothing.
type matrixE2EEWrite struct {
	insert  *models.MatrixE2EEState // a first enable
	columns []string                // otherwise the columns of the existing row to write
	values  models.MatrixE2EEState
	// requirePlain: an unacknowledged "plain" is written only while the row already holds it.
	requirePlain bool
}

// apply writes to the row of providerID through tx.
func (w *matrixE2EEWrite) apply(tx *gorm.DB, providerID string) error {
	if w == nil {
		return nil
	}
	if w.insert != nil {
		row := *w.insert
		row.ID = providerID
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("store matrix encryption state: %w", err)
		}
		return nil
	}
	query := tx.Model(&models.MatrixE2EEState{}).Where("id = ?", providerID)
	if w.requirePlain {
		query = query.Where("on_failure = ?", matrixOnFailurePlain)
	}
	result := query.Select(w.columns).Updates(w.values)
	if result.Error != nil {
		return fmt.Errorf("update matrix encryption state: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrProviderChanged
	}
	return nil
}

// planMatrixE2EEWrite works out what saving provider writes to its encryption data. provider carries the
// version it will be stored with. existing is nil on create. rebound reports a new token or homeserver.
func (s *NotificationService) planMatrixE2EEWrite(provider, existing *models.NotificationProvider, rebound bool) (*matrixE2EEWrite, error) {
	if registryTypeForProvider(provider.Type) != matrixProviderType {
		return nil, nil
	}
	encrypted := provider.SettingsVersion == encryptedSettingsVersion
	was := existing != nil && existing.SettingsVersion == encryptedSettingsVersion
	if !encrypted && !was {
		return nil, nil
	}
	row, err := s.matrixE2EEState(existing)
	if err != nil {
		return nil, err
	}

	write := &matrixE2EEWrite{}
	if row != nil && (encrypted != was || rebound) {
		write.columns = []string{"Generation", "SetupAt", "BotUserID", "UpdatedAt"}
		write.values.Generation = uuid.NewString()
	}
	if req := provider.Encryption; encrypted && req != nil {
		if err := s.planMatrixE2EEFields(write, req, row, was); err != nil {
			return nil, err
		}
	}
	if write.insert == nil && (row == nil || len(write.columns) == 0) {
		return nil, nil
	}
	return write, nil
}

// planMatrixE2EEFields checks the encryption fields a save results in, and adds the sent ones to write. Without
// a stored row it prepares a new one with a new pickle key.
func (s *NotificationService) planMatrixE2EEFields(write *matrixE2EEWrite, req *models.EncryptionRequest, row *models.MatrixE2EEState, was bool) error {
	var stored models.MatrixE2EEState
	if row != nil {
		stored = *row
	}

	users := req.AllowedUsers
	if users == nil {
		users = stored.AllowedUsers
	}
	users, err := checkMatrixAllowedUsers(users)
	if err != nil {
		return err
	}

	mode := matrixOnFailureNotice
	if row != nil {
		mode = stored.OnFailure
	}
	if req.OnFailure != nil {
		mode = *req.OnFailure
	}
	alreadyPlain := was && stored.OnFailure == matrixOnFailurePlain
	if mode == matrixOnFailurePlain && !alreadyPlain && !req.AcknowledgePlaintext {
		return encryptionError("encryption.acknowledge_plaintext", "Confirm that alerts may be sent without encryption")
	}

	if row == nil {
		sealed, version, err := s.newMatrixPickleKey()
		if err != nil {
			return err
		}
		write.insert = &models.MatrixE2EEState{
			Generation: uuid.NewString(), PickleKeyEnc: sealed, PickleKeyVersion: version,
			AllowedUsers: users, OnFailure: mode,
		}
		return nil
	}

	if req.AllowedUsers != nil {
		write.columns = append(write.columns, "AllowedUsers")
		write.values.AllowedUsers = users
	}
	if req.OnFailure != nil {
		write.columns = append(write.columns, "OnFailure")
		write.values.OnFailure = mode
		write.requirePlain = mode == matrixOnFailurePlain && !req.AcknowledgePlaintext
	}
	return nil
}

// matrixE2EEState returns the stored encryption data of a saved provider, or nil when it has none.
func (s *NotificationService) matrixE2EEState(existing *models.NotificationProvider) (*models.MatrixE2EEState, error) {
	if existing == nil {
		return nil, nil
	}
	var row models.MatrixE2EEState
	err := s.DB.Where("id = ?", existing.ID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load matrix encryption state: %w", err)
	}
	return &row, nil
}

// newMatrixPickleKey returns a new random key for one device's state, sealed with Charon's encryption key.
func (s *NotificationService) newMatrixPickleKey() (sealed string, version int, err error) {
	if s.secrets == nil {
		return "", 0, noEncryptionKeyError()
	}
	key := make([]byte, matrixPickleKeyBytes)
	if _, err = rand.Read(key); err != nil {
		return "", 0, fmt.Errorf("make matrix pickle key: %w", err)
	}
	sealed, version, err = encryptSecret(s.secrets, key)
	if err != nil {
		return "", 0, fmt.Errorf("seal matrix pickle key: %w", err)
	}
	return sealed, version, nil
}

// startOverMatrixEncryption empties the device state of a provider under a new pickle key, which drops every
// pinned identity. The provider must be set up again. It is refused when the encryption data is no longer of
// generation, or when its setup is confirmed: the homeserver then holds the keys of the device.
func (s *NotificationService) startOverMatrixEncryption(providerID, generation string) error {
	sealed, version, err := s.newMatrixPickleKey()
	if err != nil {
		return err
	}
	result := s.DB.Model(&models.MatrixE2EEState{}).
		Where("id = ? AND generation = ? AND setup_at IS NULL", providerID, generation).
		Select("Generation", "PickleKeyEnc", "PickleKeyVersion", "State", "Revision", "BotUserID", "UpdatedAt").
		Updates(models.MatrixE2EEState{Generation: uuid.NewString(), PickleKeyEnc: sealed, PickleKeyVersion: version})
	if result.Error != nil {
		return fmt.Errorf("start matrix encryption over: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return &MatrixEncryptionError{Err: e2ee.ErrConflict}
	}
	s.matrixE2EE.evict(providerID)
	return nil
}

// checkMatrixAccessToken refuses a token with spaces, which no homeserver issues. A recovery key has them.
func checkMatrixAccessToken(settings map[string]any) error {
	if !strings.ContainsFunc(settingText(settings, "access_token"), unicode.IsSpace) {
		return nil
	}
	return encryptionError(settingFieldPrefix+"access_token",
		"An access token has no spaces. If this is the recovery key, enter it under Set up encryption instead.")
}
