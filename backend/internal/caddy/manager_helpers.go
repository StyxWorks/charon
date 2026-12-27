package caddy

import (
	"strings"
)

// extractBaseDomain extracts the base domain from a domain name.
// Handles wildcard domains (*.example.com -> example.com)
func extractBaseDomain(domainNames string) string {
	if domainNames == "" {
		return ""
	}

	// Split by comma and take first domain
	domains := strings.Split(domainNames, ",")
	if len(domains) == 0 {
		return ""
	}

	domain := strings.TrimSpace(domains[0])
	// Strip wildcard prefix if present
	domain = strings.TrimPrefix(domain, "*.")

	return strings.ToLower(domain)
}

// matchesZoneFilter checks if a domain matches a zone filter pattern.
// exactOnly=true means only check for exact matches, false allows wildcards.
func matchesZoneFilter(zoneFilter, domain string, exactOnly bool) bool {
	if strings.TrimSpace(zoneFilter) == "" {
		return false // Empty filter is catch-all, handled separately
	}

	// Parse comma-separated zones
	zones := strings.Split(zoneFilter, ",")
	for _, zone := range zones {
		zone = strings.ToLower(strings.TrimSpace(zone))
		if zone == "" {
			continue
		}

		// Exact match
		if zone == domain {
			return true
		}

		// Wildcard match (only if not exact-only)
		if !exactOnly && strings.HasPrefix(zone, "*.") {
			suffix := zone[2:] // Remove "*."
			if strings.HasSuffix(domain, "."+suffix) || domain == suffix {
				return true
			}
		}
	}

	return false
}
