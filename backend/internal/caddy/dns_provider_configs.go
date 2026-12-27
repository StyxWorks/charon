package caddy

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// Errors of decryptCredentials that have their own reason for the user.
var (
	errNoEncryptionKey    = errors.New("no encryption key available")
	errNoSavedCredentials = errors.New("no credentials saved")
)

// loadDNSProviders reads every DNS provider with its credentials decrypted. One that cannot be used carries the reason
// in Issue, so GenerateConfig can leave it out and say why. The stored rows are returned for recordDNSIssues.
func (m *Manager) loadDNSProviders(hosts []models.ProxyHost) ([]models.DNSProvider, []DNSProviderConfig) {
	var providers []models.DNSProvider
	if err := m.db.Order("id").Find(&providers).Error; err != nil {
		logger.Log().WithError(err).Warn("failed to load DNS providers for config generation")
		return nil, nil
	}

	configs := make([]DNSProviderConfig, 0, len(providers))
	for i := range providers {
		provider := &providers[i]
		config := DNSProviderConfig{
			ID:                  provider.ID,
			ProviderType:        provider.ProviderType,
			PropagationTimeout:  provider.PropagationTimeout,
			UseMultiCredentials: provider.UseMultiCredentials,
		}
		switch {
		case !provider.Enabled:
			config.Issue = issueDisabled
		case provider.UseMultiCredentials:
			m.resolveZoneCredentials(&config, provider, hosts)
		default:
			credentials, err := m.decryptCredentials(provider.CredentialsEncrypted, provider.KeyVersion)
			if err != nil {
				logger.Log().WithError(err).WithField("provider_id", provider.ID).Warn("DNS provider credentials cannot be used")
				config.Issue = credentialIssue(err)
			}
			config.Credentials = credentials
		}
		configs = append(configs, config)
	}
	return providers, configs
}

// resolveZoneCredentials fills config with the zone credential of each base domain of the proxy hosts that use the
// provider. A credential that matches but cannot be read is recorded in ZoneIssues.
func (m *Manager) resolveZoneCredentials(config *DNSProviderConfig, provider *models.DNSProvider, hosts []models.ProxyHost) {
	config.ZoneCredentials = make(map[string]map[string]string)
	config.ZoneLabels = make(map[string]string)
	config.ZoneIssues = make(map[string]string)

	var zoneCredentials []models.DNSProviderCredential
	if err := m.db.Where("dns_provider_id = ?", provider.ID).Order("id").Find(&zoneCredentials).Error; err != nil {
		logger.Log().WithError(err).WithField("provider_id", provider.ID).Warn("failed to load zone credentials of DNS provider")
		config.Issue = issueZonesNotLoaded
		return
	}

	resolved := make(map[string]bool)
	for _, host := range hosts {
		if !host.Enabled || host.DNSProviderID == nil || *host.DNSProviderID != provider.ID {
			continue
		}
		baseDomain := extractBaseDomain(host.DomainNames)
		if baseDomain == "" || resolved[baseDomain] {
			continue
		}
		resolved[baseDomain] = true

		// GenerateConfig reports a domain without a credential.
		match := matchZoneCredential(baseDomain, zoneCredentials)
		if match == nil {
			continue
		}
		fields := map[string]any{
			"provider_id":      provider.ID,
			"domain":           baseDomain,
			"credential_uuid":  match.UUID,
			"credential_label": match.Label,
			"zone_filter":      match.ZoneFilter,
		}
		credentials, err := m.decryptCredentials(match.CredentialsEncrypted, match.KeyVersion)
		if err != nil {
			logger.Log().WithError(err).WithFields(fields).Warn("zone credential cannot be used")
			config.ZoneIssues[baseDomain] = fmt.Sprintf(issueZoneUnusable, match.Label, credentialIssue(err))
			continue
		}
		logger.Log().WithFields(fields).Info("selected credential for domain")
		config.ZoneCredentials[baseDomain] = credentials
		config.ZoneLabels[baseDomain] = match.Label
	}
}

// matchZoneCredential returns the enabled credential for domain: an exact zone first, then a wildcard zone, then a
// catch-all with an empty filter. It returns nil when none matches.
func matchZoneCredential(domain string, credentials []models.DNSProviderCredential) *models.DNSProviderCredential {
	domain = strings.ToLower(strings.TrimSpace(domain))
	for _, matches := range []func(filter string) bool{
		func(filter string) bool { return matchesZoneFilter(filter, domain, true) },
		func(filter string) bool { return matchesZoneFilter(filter, domain, false) },
		func(filter string) bool { return strings.TrimSpace(filter) == "" },
	} {
		for i := range credentials {
			if credentials[i].Enabled && matches(credentials[i].ZoneFilter) {
				return &credentials[i]
			}
		}
	}
	return nil
}

// decryptCredentials returns the stored credential fields.
func (m *Manager) decryptCredentials(ciphertext string, keyVersion int) (map[string]string, error) {
	if m.secrets == nil {
		return nil, errNoEncryptionKey
	}
	if ciphertext == "" {
		return nil, errNoSavedCredentials
	}
	plaintext, err := m.secrets.DecryptWithVersion(ciphertext, keyVersion)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt credentials: %w", err)
	}
	var credentials map[string]string
	if err := json.Unmarshal(plaintext, &credentials); err != nil {
		return nil, fmt.Errorf("failed to parse credentials: %w", err)
	}
	return credentials, nil
}

// credentialIssue returns the reason shown to the user for a decryptCredentials error.
func credentialIssue(err error) string {
	switch {
	case errors.Is(err, errNoEncryptionKey):
		return issueNoKey
	case errors.Is(err, errNoSavedCredentials):
		return issueNoCredentials
	default:
		return issueUnreadable
	}
}

// recordDNSIssues stores why each provider was left out of the config Caddy now runs, and clears the reason of the
// others. Only that column changes, updated_at included, and a failed write does not fail the apply.
func (m *Manager) recordDNSIssues(providers []models.DNSProvider, issues map[uint]string) {
	for i := range providers {
		provider := &providers[i]
		issue := issues[provider.ID]
		if provider.ConfigIssue == issue {
			continue
		}
		if err := m.db.Model(&models.DNSProvider{}).Where("id = ?", provider.ID).UpdateColumn("config_issue", issue).Error; err != nil {
			logger.Log().WithError(err).WithField("provider_id", provider.ID).Warn("failed to record why a DNS provider was left out")
		}
	}
}
