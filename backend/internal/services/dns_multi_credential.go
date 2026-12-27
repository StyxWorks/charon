package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

var (
	// ErrUseEnableMultiCredentials is returned when a provider update asks to turn multi-credential mode on. Only the
	// enable endpoint copies the provider's credentials to a zone credential.
	ErrUseEnableMultiCredentials = errors.New("to turn on multiple credentials, use POST /api/v1/dns-providers/:id/enable-multi-credentials")
	// ErrNoCredentialsToMigrate is returned when multi-credential mode is turned on for a provider without saved
	// credentials.
	ErrNoCredentialsToMigrate = errors.New("this DNS provider has no saved credentials. Save its credentials before turning on multiple credentials")
	// ErrSavedCredentialsUnusable is returned when multi-credential mode is turned off without new credentials and the
	// saved ones cannot be used.
	ErrSavedCredentialsUnusable = errors.New("the saved credentials cannot be used. Enter new credentials to turn off multiple credentials")
)

// Where the credentials of a provider come from when multi-credential mode is turned off, as recorded in the audit log.
const (
	turnOffFromRequest  = "request"
	turnOffFromZone     = "zone_credential"
	turnOffFromProvider = "provider"
)

// enabledCatchAll returns the enabled zone credential without a zone filter that the proxy config uses, or nil. The
// first one wins, as in domainname.MatchZone.
func enabledCatchAll(tx *gorm.DB, providerID uint) (*models.DNSProviderCredential, error) {
	var credentials []models.DNSProviderCredential
	if err := tx.Where("dns_provider_id = ? AND enabled = ?", providerID, true).Order("id").Find(&credentials).Error; err != nil {
		return nil, fmt.Errorf("read zone credentials of dns provider %d: %w", providerID, err)
	}
	for i := range credentials {
		if strings.TrimSpace(credentials[i].ZoneFilter) == "" {
			return &credentials[i], nil
		}
	}
	return nil, nil
}

// useSavedCredentials gives provider the credentials it uses once multi-credential mode is off: the catch-all's, because
// they are in use now, else its own. The provider's own copy dates from when the mode was turned on. keepTimeout keeps
// the provider's timeout instead of the catch-all's. The chosen credentials must be readable and valid. It returns where
// they came from (GitHub #2497).
func (s *dnsProviderService) useSavedCredentials(tx *gorm.DB, provider *models.DNSProvider, keepTimeout bool) (source string, err error) {
	catchAll, err := enabledCatchAll(tx, provider.ID)
	if err != nil {
		return "", err
	}
	source = turnOffFromProvider
	if catchAll != nil {
		source = turnOffFromZone
		provider.CredentialsEncrypted = catchAll.CredentialsEncrypted
		provider.KeyVersion = catchAll.KeyVersion
		// A catch-all without a timeout already uses the provider's.
		if !keepTimeout && catchAll.PropagationTimeout != 0 {
			provider.PropagationTimeout = catchAll.PropagationTimeout
			provider.TimeoutRaisePending = catchAll.TimeoutRaisePending
		}
	}

	var credentials map[string]string
	plaintext, err := decryptSecret(s.secrets, provider.CredentialsEncrypted, provider.KeyVersion)
	if err == nil {
		err = json.Unmarshal(plaintext, &credentials)
	}
	if err != nil {
		logger.Log().WithError(err).WithField("provider_id", provider.ID).Warn("Saved DNS credentials cannot be read, so multiple credentials stay on")
		return "", ErrSavedCredentialsUnusable
	}
	err = validateCredentials(provider.ProviderType, credentials)
	if errors.Is(err, ErrInvalidCredentials) {
		return "", fmt.Errorf("%w (%w)", ErrSavedCredentialsUnusable, err)
	}
	return source, err
}

// logMultiCredentialsDisabled records that multi-credential mode was turned off, without credential values.
func (s *dnsProviderService) logMultiCredentialsDisabled(ctx context.Context, provider *models.DNSProvider, source string) {
	detailsJSON, _ := json.Marshal(map[string]any{
		"provider_id":       provider.ID,
		"provider_name":     provider.Name,
		"credential_source": source,
	})
	if err := s.securityService.LogAudit(&models.SecurityAudit{
		Actor:         getActorFromContext(ctx),
		Action:        "multi_credential_disabled",
		EventCategory: "dns_provider",
		ResourceID:    &provider.ID,
		ResourceUUID:  provider.UUID,
		Details:       string(detailsJSON),
		IPAddress:     getIPFromContext(ctx),
		UserAgent:     getUserAgentFromContext(ctx),
	}); err != nil {
		logger.Log().WithError(err).Warn("Failed to log audit event")
	}
}

// ZoneCredentialCounts returns how many zone credentials are stored for each of the providers, enabled or not and in
// either mode. A provider without any is not in the map.
func (s *dnsProviderService) ZoneCredentialCounts(ctx context.Context, providerIDs ...uint) (map[uint]int64, error) {
	var rows []struct {
		DNSProviderID uint
		Total         int64
	}
	err := s.db.WithContext(ctx).Model(&models.DNSProviderCredential{}).
		Select("dns_provider_id, COUNT(*) AS total").
		Where("dns_provider_id IN ?", providerIDs).
		Group("dns_provider_id").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("count zone credentials: %w", err)
	}
	counts := make(map[uint]int64, len(rows))
	for _, row := range rows {
		counts[row.DNSProviderID] = row.Total
	}
	return counts, nil
}

// storeCatchAll gives the provider's own credentials and timeout to its enabled catch-all, or to a new one when there is
// none. previous is the row it replaced, or nil when it created one (GitHub #2497).
func storeCatchAll(tx *gorm.DB, provider *models.DNSProvider) (previous *models.DNSProviderCredential, written models.DNSProviderCredential, err error) {
	previous, err = enabledCatchAll(tx, provider.ID)
	if err != nil {
		return nil, written, err
	}
	catchAll := models.DNSProviderCredential{
		UUID:          uuid.New().String(),
		DNSProviderID: provider.ID,
		Label:         "Default (migrated)",
		ZoneFilter:    "", // Empty = catch-all
		Enabled:       true,
	}
	if previous != nil {
		catchAll = *previous
	}
	catchAll.CredentialsEncrypted = provider.CredentialsEncrypted
	catchAll.KeyVersion = provider.KeyVersion
	catchAll.PropagationTimeout = zoneCredentialTimeout(provider)
	catchAll.TimeoutRaisePending = provider.TimeoutRaisePending

	if previous != nil {
		err = saveFields(tx, &catchAll, writeColumns(dnsCredentialStore, true, "PropagationTimeout", "TimeoutRaisePending")...)
	} else {
		err = tx.Create(&catchAll).Error
	}
	if err != nil {
		return nil, written, fmt.Errorf("failed to store default credential: %w", err)
	}
	written, err = readRow[models.DNSProviderCredential](tx, catchAll.ID)
	return previous, written, err
}
