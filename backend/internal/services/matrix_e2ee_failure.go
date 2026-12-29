package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/ratelimit"
	"github.com/styxworks/charon/backend/internal/util"
)

// matrixNoticeText is the whole of the notice posted in place of an alert that could not be encrypted.
const matrixNoticeText = "Charon has a new alert that could not be encrypted. Open Charon to read it."

const (
	// encryptionFailureKind marks the in-app records of alerts that could not be encrypted.
	encryptionFailureKind = "encryption_failure"
	// maxEncryptionFailureRecords is how many of those records are kept, over all providers.
	maxEncryptionFailureRecords = 200

	matrixRecordsPerHour = 60
	matrixNoticeInterval = 5 * time.Minute
	matrixWarnInterval   = 5 * time.Minute
)

// matrixDelivery is what reached the room for an alert that could not be encrypted.
type matrixDelivery int

const (
	matrixSentNothing matrixDelivery = iota
	matrixSentNotice
	matrixSentPlain
	matrixNoticeFailed
	matrixPlainFailed
	matrixNoticeHeldBack
)

var matrixDeliveryText = map[matrixDelivery]string{
	matrixSentNothing:    "Nothing was sent to the room.",
	matrixSentNotice:     "A short notice without details was sent to the room.",
	matrixSentPlain:      "The whole alert was sent to the room without encryption.",
	matrixNoticeFailed:   "Nothing reached the room: the notice could not be sent.",
	matrixPlainFailed:    "Nothing reached the room: the alert could not be sent without encryption.",
	matrixNoticeHeldBack: "Nothing was sent to the room: a notice was already tried in the last 5 minutes.",
}

// MatrixFallbackError is a test send that could not be encrypted, but whose fallback message was delivered. It
// unwraps to why the message could not be encrypted.
type MatrixFallbackError struct {
	Note string // what was sent instead, for the admin
	Err  error
}

func (e *MatrixFallbackError) Error() string { return e.Err.Error() + ". " + e.Note }

func (e *MatrixFallbackError) Unwrap() error { return e.Err }

// matrixFailureLimits rate-limits, per provider, what alerts that cannot be encrypted cause.
type matrixFailureLimits struct {
	now                       func() time.Time // nil means time.Now
	records, notices, warning sync.Map         // provider ID -> *ratelimit.WarnBudget
}

func (l *matrixFailureLimits) take(budgets *sync.Map, providerID string, n int, interval time.Duration) (ok bool, suppressed uint64) {
	budget, found := budgets.Load(providerID)
	if !found {
		budget, _ = budgets.LoadOrStore(providerID, ratelimit.NewWarnBudget(n, interval, l.now))
	}
	return budget.(*ratelimit.WarnBudget).Take()
}

// failure returns why the alert of this send could not be encrypted, or nil when encryption is not why the send
// failed. ctx is the context of the send; one that ended before Encrypt was reached counts. A nil receiver is a
// provider that is not encrypted.
func (o *matrixEncryption) failure(ctx context.Context) error {
	switch {
	case o == nil:
		return nil
	case o.called:
		return o.err
	default:
		return ctx.Err()
	}
}

// matrixFailureMode reads, at the time of a failure, what to do with an alert of providerID that cannot be
// encrypted. Anything that cannot be read or is not known means to send nothing. Until setup is confirmed the
// whole alert is never sent.
func (s *NotificationService) matrixFailureMode(ctx context.Context, providerID string) string {
	var row models.MatrixE2EEState
	err := s.DB.WithContext(ctx).Select("on_failure", "setup_at").Where("id = ?", providerID).Take(&row).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Log().WithError(err).WithField("provider_id", providerID).Warn("Matrix encryption: the failure mode could not be read")
		}
		return matrixOnFailureSkip
	}
	switch {
	case row.OnFailure == matrixOnFailurePlain && row.SetupAt != nil:
		return matrixOnFailurePlain
	case row.OnFailure == matrixOnFailurePlain, row.OnFailure == matrixOnFailureNotice:
		return matrixOnFailureNotice
	}
	return matrixOnFailureSkip
}

// matrixFallback applies the failure mode of p to an alert that could not be encrypted because of cause. It
// sends at most one message, and none when the send is over or the settings are no longer known to be those of
// p. It is only for a send that posted nothing. limitNotice holds notices to one per matrixNoticeInterval.
func (s *NotificationService) matrixFallback(ctx context.Context, p models.NotificationProvider, msg notify.Message, cause error, limitNotice bool) matrixDelivery {
	if ctx.Err() != nil || errors.Is(cause, ErrMatrixE2EESettingsChanged) || errors.Is(cause, errMatrixE2EESettingsUnchecked) {
		return matrixSentNothing
	}

	fallback := unencryptedCopy(p)
	sent, failed := matrixSentPlain, matrixPlainFailed
	switch s.matrixFailureMode(ctx, p.ID) {
	case matrixOnFailurePlain:
	case matrixOnFailureNotice:
		if limitNotice {
			if ok, _ := s.matrixLimits.take(&s.matrixLimits.notices, p.ID, 1, matrixNoticeInterval); !ok {
				return matrixNoticeHeldBack
			}
		}
		sent, failed = matrixSentNotice, matrixNoticeFailed
		// Nothing of the alert or of the user's template goes into the notice.
		fallback.Template, fallback.Config = "minimal", ""
		msg = notify.Message{Body: matrixNoticeText}
	default:
		return matrixSentNothing
	}

	sender, err := buildNotifySender(fallback, s.wrapperFor(fallback.Type))
	if err == nil {
		err = sender.Send(ctx, msg)
	}
	if err != nil {
		s.warnMatrixFailure(p, err, matrixDeliveryText[failed])
		return failed
	}
	return sent
}

// warnMatrixFailure logs that an alert of p was not encrypted, within a budget per provider.
func (s *NotificationService) warnMatrixFailure(p models.NotificationProvider, cause error, outcome string) {
	ok, suppressed := s.matrixLimits.take(&s.matrixLimits.warning, p.ID, 1, matrixWarnInterval)
	if !ok {
		return
	}
	logger.Log().WithError(cause).
		WithField("provider", util.SanitizeForLog(p.Name)).
		WithField("provider_id", p.ID).
		WithField("suppressed", suppressed).
		Warn("Matrix encryption: an alert was not encrypted. " + outcome)
}

// matrixFailureReason is the fixed text that says why an alert was not encrypted. It never holds text of the
// error, which can come from a server.
func matrixFailureReason(cause error) string {
	for _, known := range []struct {
		err    error
		reason string
	}{
		{ErrMatrixE2EESettingsChanged, "Settings changed while this alert was waiting."},
		{errMatrixE2EESettingsUnchecked, "The settings could not be checked."},
		{context.DeadlineExceeded, "The send took too long."},
		{context.Canceled, "The send was stopped."},
		{ErrProviderCredentialUnreadable, "The stored access token cannot be opened. Check Charon's encryption key."},
		{errMatrixE2EEStateMissing, "The stored encryption data is missing."},
		{ErrMatrixE2EEStateUnreadable, "The stored encryption data cannot be opened."},
		{e2ee.ErrNotSetUp, "Encryption is not set up yet, or the bot account's security keys changed."},
		{e2ee.ErrCrossSigningMissing, "The bot account has no recovery key yet."},
		{e2ee.ErrRoomNotEncrypted, "Encryption is not turned on in this room."},
		{e2ee.ErrNoRecipients, "Nobody could read this message."},
		{e2ee.ErrDeviceMismatch, "The access token belongs to a different device than the one set up."},
		{e2ee.ErrConflict, "Something else changed the encryption data."},
	} {
		if errors.Is(cause, known.err) {
			return known.reason
		}
	}
	return "The message could not be encrypted."
}

// recordMatrixFailure keeps an alert that was not encrypted in Charon, with why and what was sent. Records over
// the hourly limit of a provider are counted, and the count is recorded with the next one that is kept. It does
// not use the context of the send, which may be over.
func (s *NotificationService) recordMatrixFailure(p models.NotificationProvider, msg notify.Message, cause error, sent matrixDelivery) {
	s.warnMatrixFailure(p, cause, matrixDeliveryText[sent])
	ok, suppressed := s.matrixLimits.take(&s.matrixLimits.records, p.ID, matrixRecordsPerHour, time.Hour)
	if !ok {
		return
	}

	title := "Alert not encrypted: " + p.Name
	var rows []models.Notification
	if suppressed > 0 {
		rows = append(rows, models.Notification{
			Type: models.NotificationTypeWarning, Title: title, Kind: encryptionFailureKind,
			Message: fmt.Sprintf("%d more alerts could not be encrypted.", suppressed),
		})
	}
	rows = append(rows, models.Notification{
		Type: models.NotificationTypeWarning, Title: title, Kind: encryptionFailureKind,
		Message: strings.Join([]string{msg.Title, msg.Body, "", matrixFailureReason(cause), matrixDeliveryText[sent]}, "\n"),
		// Security alerts hold client addresses.
		AdminOnly: strings.HasPrefix(msg.EventType, "security_"),
	})

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("store record: %w", err)
		}
		return pruneEncryptionFailures(tx)
	})
	if err != nil {
		logger.Log().WithError(err).WithField("provider_id", p.ID).Error("Failed to record an alert that was not encrypted")
	}
}

// pruneEncryptionFailures keeps the newest maxEncryptionFailureRecords records and deletes no other notification.
func pruneEncryptionFailures(tx *gorm.DB) error {
	newest := tx.Model(&models.Notification{}).Select("id").Where("kind = ?", encryptionFailureKind).
		Order("created_at DESC, rowid DESC").Limit(maxEncryptionFailureRecords)
	if err := tx.Where("kind = ? AND id NOT IN (?)", encryptionFailureKind, newest).Delete(&models.Notification{}).Error; err != nil {
		return fmt.Errorf("prune records: %w", err)
	}
	return nil
}
