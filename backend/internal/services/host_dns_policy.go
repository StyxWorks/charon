package services

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// ErrDNSProviderCannotAutomate refuses a wildcard host whose DNS provider type cannot issue certificates automatically.
// A wildcard certificate needs the DNS challenge, so the host would never get one (GitHub #2488).
var ErrDNSProviderCannotAutomate = errors.New("this DNS provider cannot issue certificates automatically, so it cannot be used for a wildcard domain; choose another DNS provider")

// hostDNSBinding is the domain list and DNS provider of one proxy or redirection host.
type hostDNSBinding struct {
	domainNames   string
	dnsProviderID *uint
}

// refuseUnautomatedWildcard refuses a wildcard host with a provider that cannot issue certificates automatically.
// stored is the row being updated, nil for a create. A host whose domains and provider stay the same is accepted, so
// existing hosts can still be edited. An unknown provider type is accepted: its plugin may only be missing for now.
func refuseUnautomatedWildcard(tx *gorm.DB, stored *hostDNSBinding, next hostDNSBinding) error {
	domains := splitDomains(next.domainNames)
	if next.dnsProviderID == nil || !hasWildcardDomain(domains) {
		return nil
	}
	if stored != nil && sameUintPointer(stored.dnsProviderID, next.dnsProviderID) && maps.Equal(splitDomains(stored.domainNames), domains) {
		return nil
	}
	var provider models.DNSProvider
	err := tx.Select("provider_type").Where("id = ?", *next.dnsProviderID).First(&provider).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // The foreign key refuses the write.
	}
	if err != nil {
		return hostStorageError(fmt.Errorf("load dns provider %d: %w", *next.dnsProviderID, err))
	}
	plugin, ok := dnsprovider.Global().Get(provider.ProviderType)
	if !ok || dnsprovider.SupportsAutomaticCertificates(plugin) {
		return nil
	}
	return ErrDNSProviderCannotAutomate
}

func hasWildcardDomain(domains map[string]bool) bool {
	for domain := range domains {
		if strings.HasPrefix(domain, "*.") {
			return true
		}
	}
	return false
}
