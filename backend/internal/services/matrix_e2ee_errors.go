package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/styxworks/hermes/providers/matrix/e2ee"
)

const (
	// PrivateDestinationMessage answers a self-hosted server on a private network while the opt-in is off.
	PrivateDestinationMessage = `This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.`
	// CredentialUnreadableMessage answers a saved credential that the configured keys cannot open.
	CredentialUnreadableMessage = "The stored provider credential cannot be opened with the configured encryption keys"
	noEncryptionKeyMessage      = "Set Charon's encryption key before turning this on."

	matrixE2EEFailedCode = "E2EE_FAILED"
)

// MatrixEncryptionError is a failure to set up or to encrypt. Its text can hold what a server said, so it is
// classified and never shown. It tells a failure to encrypt apart from a failure to post.
type MatrixEncryptionError struct{ Err error }

func (e *MatrixEncryptionError) Error() string { return e.Err.Error() }

func (e *MatrixEncryptionError) Unwrap() error { return e.Err }

// MatrixEncryptionFault is what an admin is told about an encryption error: fixed text only.
type MatrixEncryptionFault struct {
	Code    string
	Status  int // HTTP status of the answer
	Message string
}

var matrixEncryptionFaults = []struct {
	err   error
	fault MatrixEncryptionFault
}{
	{ErrPrivateDestinationDisabled, MatrixEncryptionFault{"PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED", http.StatusBadRequest, PrivateDestinationMessage}},
	{ErrProviderCredentialUnreadable, MatrixEncryptionFault{"PROVIDER_CREDENTIAL_UNREADABLE", http.StatusBadRequest, CredentialUnreadableMessage}},
	{ErrMatrixE2EENoEncryptionKey, MatrixEncryptionFault{"E2EE_NO_ENCRYPTION_KEY", http.StatusConflict, noEncryptionKeyMessage}},
	{e2ee.ErrNotSetUp, MatrixEncryptionFault{"E2EE_NOT_SET_UP", http.StatusBadRequest, "Encryption is not set up yet, or the bot account's security keys changed. Run setup with the recovery key."}},
	{e2ee.ErrCrossSigningMissing, MatrixEncryptionFault{"E2EE_CROSS_SIGNING_MISSING", http.StatusBadRequest, "The bot account has no recovery key yet. Sign in as the bot in Element and create one."}},
	{e2ee.ErrRecoveryKeyRequired, MatrixEncryptionFault{"E2EE_RECOVERY_KEY_REQUIRED", http.StatusBadRequest, "Enter the recovery key."}},
	{e2ee.ErrRecoveryKeyMismatch, MatrixEncryptionFault{"E2EE_RECOVERY_KEY_MISMATCH", http.StatusBadRequest, "That recovery key does not belong to this account."}},
	{e2ee.ErrRoomNotEncrypted, MatrixEncryptionFault{"E2EE_ROOM_NOT_ENCRYPTED", http.StatusBadRequest, "Encryption is not turned on in this room. Turn it on in Element, or turn it off here."}},
	{e2ee.ErrNoRecipients, MatrixEncryptionFault{"E2EE_NO_RECIPIENTS", http.StatusBadRequest, "Nobody could read this message. Check the allowed users and that they have verified their devices."}},
	{e2ee.ErrDeviceMismatch, MatrixEncryptionFault{"E2EE_DEVICE_MISMATCH", http.StatusConflict, "This access token belongs to a different device than the one set up. Get a new token for the bot (one per encrypted provider), save it, then choose Set up. If this message appears again, choose Start over."}},
	{e2ee.ErrConflict, matrixConflictFault},
	{ErrMatrixE2EESettingsChanged, matrixConflictFault},
	{ErrMatrixE2EEStateUnreadable, MatrixEncryptionFault{"E2EE_STATE_UNREADABLE", http.StatusConflict, "The stored encryption data cannot be opened. Check Charon's encryption key. If the key is right, get a new token for the bot, save it, choose Set up, then choose Start over."}},
	// Starting over needs the stored row; saving the provider makes a new one.
	{errMatrixE2EEStateMissing, MatrixEncryptionFault{"E2EE_NOT_SET_UP", http.StatusBadRequest, "The stored encryption data is missing. Save the provider again, then set it up."}},
}

var matrixConflictFault = MatrixEncryptionFault{"E2EE_CONFLICT", http.StatusConflict, "Something else changed the encryption data. Try again."}

// EncryptionFailedFault is the answer to an encryption error of no known kind.
func EncryptionFailedFault() MatrixEncryptionFault {
	return MatrixEncryptionFault{matrixE2EEFailedCode, http.StatusBadRequest, "Could not talk to the server. Check the address and try again."}
}

// ClassifyMatrixEncryptionError says what to tell an admin about err. It reports false for an error that has
// nothing to do with encryption, such as a post that failed.
func ClassifyMatrixEncryptionError(err error) (MatrixEncryptionFault, bool) {
	for _, known := range matrixEncryptionFaults {
		if errors.Is(err, known.err) {
			return known.fault, true
		}
	}
	var failed *MatrixEncryptionError
	if !errors.As(err, &failed) {
		return MatrixEncryptionFault{}, false
	}
	// The module never wraps a request error, so the homeserver's answer is only in its text.
	text := failed.Err.Error()
	switch {
	// A server answers M_MISSING_TOKEN to a token it cannot read, such as one with spaces.
	case strings.Contains(text, "M_UNKNOWN_TOKEN"), strings.Contains(text, "M_MISSING_TOKEN"), strings.Contains(text, "status 401"):
		return MatrixEncryptionFault{"E2EE_TOKEN_REJECTED", http.StatusBadRequest, "The server rejected the access token."}, true
	case errors.Is(err, context.DeadlineExceeded):
		return MatrixEncryptionFault{"E2EE_TIMEOUT", http.StatusBadRequest, "The server took too long. Try again."}, true
	}
	return EncryptionFailedFault(), true
}

// markMatrixStateUnreadable names a stored state the module cannot open, for which it has no error of its own.
func markMatrixStateUnreadable(err error) error {
	text := err.Error()
	for _, unreadable := range []string{
		"e2ee: the state does not open",
		"e2ee: the state is not a valid document",
		"e2ee: the state has an unknown format version",
		"e2ee: the Olm account in the state does not open",
	} {
		if strings.Contains(text, unreadable) {
			return fmt.Errorf("%w: %w", ErrMatrixE2EEStateUnreadable, err)
		}
	}
	return err
}
