package caddy

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/styxworks/charon/backend/internal/domainname"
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
func (m *Manager) loadDNSProviders(hosts []models.ProxyHost, redirectHosts []models.RedirectionHost) ([]models.DNSProvider, []DNSProviderConfig) {
	var providers []models.DNSProvider
	if err := m.db.Order("id").Find(&providers).Error; err != nil {
		logger.Log().WithError(err).Warn("failed to load DNS providers for config generation")
		return nil, nil
	}

	cands := newTLSCandidates(hosts, redirectHosts)
	inUse := wildcardProviders(cands)
	configs := make([]DNSProviderConfig, 0, len(providers))
	for i := range providers {
		provider := &providers[i]
		config := DNSProviderConfig{
			ID:                  provider.ID,
			ProviderType:        provider.ProviderType,
			PropagationTimeout:  provider.PropagationTimeout,
			UseMultiCredentials: provider.UseMultiCredentials,
			Unused:              !inUse[provider.ID],
		}
		switch {
		case !provider.Enabled:
			config.Issue = issueDisabled
		case provider.UseMultiCredentials:
			m.resolveZoneCredentials(&config, cands)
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

// wildcardProviders returns the IDs of the providers that a host with a wildcard selects. Only those can get a DNS-01
// policy.
func wildcardProviders(cands []*tlsCandidate) map[uint]bool {
	inUse := make(map[uint]bool)
	for _, c := range cands {
		if c.dnsProviderID != nil && hasWildcard(tlsDomains(c.domainNames)) {
			inUse[*c.dnsProviderID] = true
		}
	}
	return inUse
}

// resolveZoneCredentials fills config with the zone credential of every domain of the enabled proxy and redirection hosts
// that use the provider (GitHub #2495). A credential that matches but cannot be read says so in its Issue.
func (m *Manager) resolveZoneCredentials(config *DNSProviderConfig, cands []*tlsCandidate) {
	var credentials []models.DNSProviderCredential
	if err := m.db.Where("dns_provider_id = ? AND enabled = ?", config.ID, true).Order("id").Find(&credentials).Error; err != nil {
		logger.Log().WithError(err).WithField("provider_id", config.ID).Warn("failed to load zone credentials of DNS provider")
		config.Issue = issueZonesNotLoaded
		return
	}
	filters := make([]string, len(credentials))
	for i := range credentials {
		filters[i] = credentials[i].ZoneFilter
	}

	config.ZoneCredentials = make(map[string]ZoneCredential)
	config.DomainCredentials = make(map[string]ZoneMatch)
	for _, c := range cands {
		if c.dnsProviderID == nil || *c.dnsProviderID != config.ID {
			continue
		}
		for _, domain := range tlsDomains(c.domainNames) {
			index, zone := domainname.MatchZone(domain, filters)
			if index < 0 {
				continue // GenerateConfig reports a domain without a credential.
			}
			credential := &credentials[index]
			config.DomainCredentials[domain] = ZoneMatch{CredentialUUID: credential.UUID, Zone: zone}
			if _, loaded := config.ZoneCredentials[credential.UUID]; !loaded {
				config.ZoneCredentials[credential.UUID] = m.loadZoneCredential(credential)
			}
		}
	}
}

// loadZoneCredential decrypts one zone credential.
func (m *Manager) loadZoneCredential(credential *models.DNSProviderCredential) ZoneCredential {
	zoneCredential := ZoneCredential{Label: credential.Label, PropagationTimeout: credential.PropagationTimeout}
	fields := map[string]any{
		"provider_id":      credential.DNSProviderID,
		"credential_uuid":  credential.UUID,
		"credential_label": credential.Label,
		"zone_filter":      credential.ZoneFilter,
	}
	values, err := m.decryptCredentials(credential.CredentialsEncrypted, credential.KeyVersion)
	if err != nil {
		logger.Log().WithError(err).WithFields(fields).Warn("zone credential cannot be used")
		zoneCredential.Issue = credentialIssue(err)
		return zoneCredential
	}
	logger.Log().WithFields(fields).Info("selected zone credential")
	zoneCredential.Credentials = values
	return zoneCredential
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
