package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// matrixE2EETimeout bounds one homeserver request made to set up or encrypt. The post keeps its own limit.
const matrixE2EETimeout = 15 * time.Second

var (
	// ErrMatrixE2EESettingsChanged means the provider changed while a send waited, so nothing is sent for it.
	ErrMatrixE2EESettingsChanged = errors.New("settings changed while this alert was waiting")
	// errMatrixE2EESettingsUnchecked means the settings could not be read again, so nothing is sent.
	errMatrixE2EESettingsUnchecked = errors.New("settings could not be checked")
)

// matrixE2EEWrapper is the transport of the Encryptors. An Encryptor keeps one wrapper for its life, so the
// address policy is looked up at each request: turning private destinations off refuses the next one.
func (s *NotificationService) matrixE2EEWrapper() *transport.Wrapper {
	if s.notifyWrapper != nil {
		return s.notifyWrapper
	}
	return transport.NewWrapper(
		transport.WithClientFactory(func(allow bool, redirects int) *http.Client {
			return notifyClientFactoryFor(s.addressPolicyFor(matrixProviderType), s.reservedGuard.Check, matrixE2EETimeout)(allow, redirects)
		}),
		transport.WithURLValidator(func(raw string, _ bool) (string, error) {
			return validateNotifyDestination(raw, s.addressPolicyFor(matrixProviderType))
		}),
		transport.WithAllowHTTP(s.envAllowHTTP),
		transport.WithMaxRedirects(resolveNotifyMaxRedirects()),
	)
}

// ResetMatrixEncryption is the restore fix-up: it drops every Encryptor, whose data was replaced.
func (s *NotificationService) ResetMatrixEncryption(context.Context, *gorm.DB) error {
	s.matrixE2EE.reset()
	return nil
}

// unencryptedCopy returns p without the encrypted marker. It is the only code that clears it.
func unencryptedCopy(p models.NotificationProvider) models.NotificationProvider {
	p.SettingsVersion, p.Encryption = columnSettingsVersion, nil
	return p
}

// senderFor builds the sender of an opened provider. encryption is nil unless the provider is encrypted; its
// send method is used either way.
func (s *NotificationService) senderFor(p models.NotificationProvider) (sender notify.Sender, encryption *matrixEncryption, err error) {
	w := s.wrapperFor(p.Type)
	if p.SettingsVersion != encryptedSettingsVersion {
		opts, connErr := s.directConnectionFor(p)
		if connErr != nil {
			return nil, nil, connErr
		}
		sender, err = buildNotifySender(p, w, opts...)
		return sender, nil, err
	}
	encryption = s.matrixE2EE.forSend(p)
	sender, err = buildNotifySender(p, w, withMatrixEncryptor(encryption))
	return sender, encryption, err
}

// matrixEncryption is the encryption of one send. It records what Encrypt returned.
type matrixEncryption struct {
	manager    *matrixE2EEManager
	providerID string
	entry      *matrixE2EEEntry // nil when no Encryptor could be built
	refusal    error            // why, when entry is nil

	called bool
	err    error // what Encrypt returned; nothing was posted when it is not nil
}

var _ matrix.Encryptor = (*matrixEncryption)(nil)

// forSend returns the encryption of one send of p. Without a usable Encryptor every message is refused with the
// reason, so it counts as a failure to encrypt.
func (m *matrixE2EEManager) forSend(p models.NotificationProvider) *matrixEncryption {
	entry, err := m.entryFor(p)
	return &matrixEncryption{manager: m, providerID: p.ID, entry: entry, refusal: err}
}

// Encrypt implements matrix.Encryptor.
func (o *matrixEncryption) Encrypt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, error) {
	content, err := o.encrypt(ctx, req)
	o.called, o.err = true, err
	return content, err
}

// encrypt waits its turn and checks that the settings still are those of the Encryptor, so a queued send does
// not reach a reader who was removed meanwhile. It checks again after a failure, before any fallback.
func (o *matrixEncryption) encrypt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, error) {
	if o.entry == nil {
		return refusingMatrixEncryptor{err: o.refusal}.Encrypt(ctx, req)
	}
	if o.manager.queued != nil {
		o.manager.queued()
	}
	select {
	case o.entry.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("wait to encrypt: %w", ctx.Err())
	}
	defer func() { <-o.entry.gate }()
	// Both cases may have been ready.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("wait to encrypt: %w", err)
	}
	if err := o.stillCurrent(ctx); err != nil {
		return nil, err
	}
	content, err := o.entry.encryptor.Encrypt(ctx, req)
	if err != nil {
		// The send context may be over; the check is a local read.
		if changed := o.stillCurrent(context.WithoutCancel(ctx)); changed != nil {
			return nil, changed
		}
		return nil, fmt.Errorf("encrypt: %w", markMatrixStateUnreadable(err))
	}
	return content, nil
}

// stillCurrent reads the state row and then the provider row again, and compares them with what the Encryptor
// was built from.
func (o *matrixEncryption) stillCurrent(ctx context.Context) error {
	if o.entry.epoch != o.manager.currentEpoch() {
		return ErrMatrixE2EESettingsChanged
	}
	db := o.manager.svc.DB.WithContext(ctx)
	var row models.MatrixE2EEState
	var stored models.NotificationProvider
	err := db.Where("id = ?", o.providerID).Take(&row).Error
	if err == nil {
		err = db.Where("id = ?", o.providerID).Take(&stored).Error
	}
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrMatrixE2EESettingsChanged
	case err != nil:
		return fmt.Errorf("%w: %w", errMatrixE2EESettingsUnchecked, err)
	case stored.SettingsVersion != encryptedSettingsVersion:
		return ErrMatrixE2EESettingsChanged
	}
	opened, err := o.manager.svc.providerWithCredential(stored)
	if err != nil {
		return fmt.Errorf("%w: %w", errMatrixE2EESettingsUnchecked, err)
	}
	if matrixFingerprint(&row, opened.OpenedSettings) != o.entry.fingerprint {
		return ErrMatrixE2EESettingsChanged
	}
	return nil
}

// send sends msg through sender, collecting the skipped recipients, and keeps the outcome as the provider's
// health. A nil receiver is a provider that is not encrypted.
func (o *matrixEncryption) send(ctx context.Context, sender notify.Sender, msg notify.Message) error {
	if o == nil {
		return sender.Send(ctx, msg)
	}
	skips := &matrixSkips{}
	err := sender.Send(context.WithValue(ctx, matrixSkipsKey{}, skips), msg)
	// A send for settings that are gone says nothing about the provider as it is now.
	if o.entry != nil && o.called && !errors.Is(o.err, ErrMatrixE2EESettingsChanged) && !errors.Is(o.err, errMatrixE2EESettingsUnchecked) {
		list, total := skips.result()
		o.manager.record(o.providerID, o.entry, o.err, list, total)
	}
	return err
}

// refusingMatrixEncryptor encrypts nothing, so nothing is posted.
type refusingMatrixEncryptor struct{ err error }

// Encrypt implements matrix.Encryptor.
func (r refusingMatrixEncryptor) Encrypt(context.Context, matrix.EncryptRequest) (json.RawMessage, error) {
	return nil, r.err
}

type matrixSkipsKey struct{}

// matrixSkips collects the recipients one send gave no key.
type matrixSkips struct {
	mu    sync.Mutex
	list  []e2ee.Skipped
	total int
}

func (c *matrixSkips) result() (list []e2ee.Skipped, total int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list), c.total
}

// collectMatrixSkipped is the OnSkipped of every Encryptor. It must not block.
func collectMatrixSkipped(ctx context.Context, skipped e2ee.Skipped) {
	c, ok := ctx.Value(matrixSkipsKey{}).(*matrixSkips)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total++
	if len(c.list) < maxMatrixSkippedKept {
		c.list = append(c.list, skipped)
	}
}
