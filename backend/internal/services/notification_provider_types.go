package services

import (
	"slices"
	"strings"
)

// providerUsesSelfHostedServer reports whether the private-network setting applies to providerType.
// Only types whose server address the admin types in qualify. Unknown types, including the legacy
// "generic" alias, get the public-service policy, so they fail safe.
func providerUsesSelfHostedServer(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.SelfHosted
}

// providerUsesNativeDetailedTemplate reports whether a "detailed" selector goes to the provider's own
// Hermes template rather than the legacy flat-shape translation.
func providerUsesNativeDetailedTemplate(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && !spec.LegacyDetailed
}

// legacyJSONTemplateAliases are type names accepted by supportsJSONTemplates but not by the catalogue.
var legacyJSONTemplateAliases = map[string]bool{"generic": true}

// normalizeProviderType is the form every lookup uses: lower-cased and trimmed.
func normalizeProviderType(providerType string) string {
	return strings.ToLower(strings.TrimSpace(providerType))
}

// SupportedNotificationProviderTypes returns the provider types Charon can offer, sorted.
func SupportedNotificationProviderTypes() []string {
	catalog := providerCatalog()
	types := make([]string, 0, len(catalog))
	for providerType := range catalog {
		types = append(types, providerType)
	}
	slices.Sort(types)
	return types
}
