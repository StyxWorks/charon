package services

import (
	"testing"

	notify "github.com/styxworks/hermes"
)

// TestSupportedProviderAllowlistIsSubsetOfRegisteredTypes is a build-configuration drift guard: every provider type
// Charon accepts must be registered in the Hermes registry by the import in notify_providers_import.go. It does not
// check the other direction, because the catalogue may exclude a registered type that Charon cannot offer.
func TestSupportedProviderAllowlistIsSubsetOfRegisteredTypes(t *testing.T) {
	registered := make(map[string]struct{}, len(notify.RegisteredTypes()))
	for _, name := range notify.RegisteredTypes() {
		registered[name] = struct{}{}
	}

	// Derived from the metadata table that backs isSupportedNotificationProviderType,
	// so a new type is checked against the registry without editing this test.
	supportedTypes := SupportedNotificationProviderTypes()

	for _, providerType := range supportedTypes {
		if !isSupportedNotificationProviderType(providerType) {
			t.Fatalf("test bug: %q is not actually in isSupportedNotificationProviderType's allowlist", providerType)
		}
		if _, ok := registered[providerType]; !ok {
			t.Errorf("provider type %q is in isSupportedNotificationProviderType's allowlist but is not registered "+
				"in the notify registry (registered types: %v) — "+
				"check the import in notify_providers_import.go", providerType, notify.RegisteredTypes())
		}
	}
}
