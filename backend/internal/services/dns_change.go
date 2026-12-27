package services

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// Bounds of a propagation timeout set by a user, in seconds.
const (
	minPropagationTimeout = 30
	maxPropagationTimeout = 600
)

// ErrInvalidPropagationTimeout is returned when a new propagation timeout is out of bounds.
var ErrInvalidPropagationTimeout = fmt.Errorf("the propagation timeout must be between %d and %d seconds", minPropagationTimeout, maxPropagationTimeout)

// DNSChange says what a stored change of a DNS provider or zone credential means for the proxy (GitHub #2490).
type DNSChange struct {
	// NeedsApply is set when the change affects the proxy config and an enabled host uses the provider.
	NeedsApply bool
	// Undo puts the rows back as they were before the change. A newer change is kept, and Undo then returns
	// ErrRestoreSuperseded. Usage statistics are not part of the change. It is nil when nothing was stored.
	Undo func() error
}

// Columns that an undo writes back. They include the ciphertext and its key version, which only work together, and
// updated_at.
var (
	dnsProviderUndoColumns   = writeColumns(dnsProviderStore, true, "Name", "PropagationTimeout", "TimeoutRaisePending", "Enabled", "IsDefault", "UseMultiCredentials")
	dnsCredentialUndoColumns = writeColumns(dnsCredentialStore, true, "Label", "ZoneFilter", "PropagationTimeout", "TimeoutRaisePending", "Enabled")
)

// sameDNSProviderSettings reports whether two rows hold the same values in dnsProviderUndoColumns, updated_at and the
// pending mark aside.
func sameDNSProviderSettings(a, b *models.DNSProvider) bool {
	return a.Name == b.Name && a.PropagationTimeout == b.PropagationTimeout && a.Enabled == b.Enabled && a.IsDefault == b.IsDefault &&
		a.UseMultiCredentials == b.UseMultiCredentials && a.CredentialsEncrypted == b.CredentialsEncrypted && a.KeyVersion == b.KeyVersion
}

// sameDNSCredentialSettings reports whether two rows hold the same values in dnsCredentialUndoColumns, updated_at and
// the pending mark aside.
func sameDNSCredentialSettings(a, b *models.DNSProviderCredential) bool {
	return a.Label == b.Label && a.ZoneFilter == b.ZoneFilter && a.PropagationTimeout == b.PropagationTimeout && a.Enabled == b.Enabled &&
		a.CredentialsEncrypted == b.CredentialsEncrypted && a.KeyVersion == b.KeyVersion
}

// readWritten reads the row with id and returns ErrRestoreSuperseded unless it still holds written, as same decides.
func readWritten[T any](tx *gorm.DB, id uint, written *T, same func(a, b *T) bool) error {
	current, err := readRow[T](tx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrRestoreSuperseded
	}
	if err != nil {
		return err
	}
	if !same(&current, written) {
		return ErrRestoreSuperseded
	}
	return nil
}

// restoreDNSProvider writes before back while the stored row still holds written. UpdateColumns keeps the old updated_at.
func restoreDNSProvider(tx *gorm.DB, before, written *models.DNSProvider) error {
	if err := readWritten(tx, before.ID, written, sameDNSProviderSettings); err != nil {
		return err
	}
	return tx.Select(dnsProviderUndoColumns).UpdateColumns(before).Error
}

// restoreDefaultDNSProviders makes the rows the default provider again after the change that replaced them was undone.
func restoreDefaultDNSProviders(tx *gorm.DB, previous []models.DNSProvider) error {
	for i := range previous {
		err := tx.Model(&models.DNSProvider{}).Where("id = ?", previous[i].ID).
			UpdateColumns(map[string]any{"is_default": true, "updated_at": previous[i].UpdatedAt}).Error
		if err != nil {
			return fmt.Errorf("restore default DNS provider %d: %w", previous[i].ID, err)
		}
	}
	return nil
}

// restoreDNSCredential writes before back while the stored row still holds written. UpdateColumns keeps the old updated_at.
func restoreDNSCredential(tx *gorm.DB, before, written *models.DNSProviderCredential) error {
	if err := readWritten(tx, before.ID, written, sameDNSCredentialSettings); err != nil {
		return err
	}
	return tx.Select(dnsCredentialUndoColumns).UpdateColumns(before).Error
}

// removeCreatedDNSCredential deletes a zone credential while the stored row still holds written.
func removeCreatedDNSCredential(tx *gorm.DB, written *models.DNSProviderCredential) error {
	if err := readWritten(tx, written.ID, written, sameDNSCredentialSettings); err != nil {
		return err
	}
	return tx.Delete(&models.DNSProviderCredential{}, written.ID).Error
}

// checkDNSCredentialReinsert refuses to bring back a deleted zone credential whose provider is gone or whose id or UUID
// is in use again.
func checkDNSCredentialReinsert(tx *gorm.DB, row *models.DNSProviderCredential) error {
	if _, err := readRow[models.DNSProvider](tx, row.DNSProviderID); err != nil {
		return fmt.Errorf("%w: %w", ErrRestoreSuperseded, err)
	}
	var taken int64
	if err := tx.Model(&models.DNSProviderCredential{}).Where("id = ? OR uuid = ?", row.ID, row.UUID).Count(&taken).Error; err != nil {
		return fmt.Errorf("check zone credential %d: %w", row.ID, err)
	}
	if taken > 0 {
		return ErrRestoreSuperseded
	}
	return nil
}

// countDNSProviderHosts counts the proxy and redirection hosts that select a provider.
func countDNSProviderHosts(tx *gorm.DB, id uint, onlyEnabled bool) (int64, error) {
	var total int64
	for _, hosts := range []struct {
		name  string
		model any
	}{
		{"proxy hosts", &models.ProxyHost{}},
		{"redirection hosts", &models.RedirectionHost{}},
	} {
		// A database without the table holds no references.
		if !tx.Migrator().HasTable(hosts.model) {
			continue
		}
		query := tx.Model(hosts.model).Where("dns_provider_id = ?", id)
		if onlyEnabled {
			query = query.Where("enabled = ?", true)
		}
		var count int64
		if err := query.Count(&count).Error; err != nil {
			return 0, fmt.Errorf("count %s using dns provider %d: %w", hosts.name, id, err)
		}
		total += count
	}
	return total, nil
}

// dnsProviderServesHosts reports whether an enabled host selects the provider, so a change to it must be applied.
func dnsProviderServesHosts(tx *gorm.DB, id uint) (bool, error) {
	count, err := countDNSProviderHosts(tx, id, true)
	return count > 0, err
}

// recommendedPropagationTimeout returns the timeout the provider type recommends, in seconds, or 0 when the type is not
// registered.
func recommendedPropagationTimeout(providerType string) int {
	provider, ok := dnsprovider.Global().Get(providerType)
	if !ok {
		return 0
	}
	return int(provider.PropagationTimeout().Seconds())
}

// zoneCredentialTimeout returns the timeout a zone credential takes when none is given: the provider's, else the
// recommended one.
func zoneCredentialTimeout(provider *models.DNSProvider) int {
	return cmp.Or(provider.PropagationTimeout, recommendedPropagationTimeout(provider.ProviderType))
}

// newPropagationTimeout returns the timeout to store for a requested one. 0 selects fallback; anything else must be in
// bounds.
func newPropagationTimeout(requested, fallback int) (int, error) {
	if requested == 0 {
		return fallback, nil
	}
	if requested < minPropagationTimeout || requested > maxPropagationTimeout {
		return 0, ErrInvalidPropagationTimeout
	}
	return requested, nil
}

// changedPropagationTimeout is newPropagationTimeout for an update. A request without a value, or with the stored one,
// keeps the stored value, even one from before the bounds existed.
func changedPropagationTimeout(requested *int, stored, fallback int) (int, error) {
	if requested == nil || *requested == stored {
		return stored, nil
	}
	return newPropagationTimeout(*requested, fallback)
}

// sealDNSCredentials validates credentials for the provider type and encrypts them with the current key.
func sealDNSCredentials(cipher crypto.VersionedCipher, providerType string, credentials map[string]string) (ciphertext string, keyVersion int, err error) {
	err = validateCredentials(providerType, credentials)
	if err != nil {
		return "", 0, err
	}
	plaintext, _ := json.Marshal(credentials) // a map of strings always encodes
	return encryptSecret(cipher, plaintext)
}
