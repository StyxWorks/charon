package services

import (
	"sort"
	"strings"
)

// providerTypeSpec is Charon's policy for one provider type. The table below is the single source of
// truth for the allowlist, JSON-template support, credential handling and dispatch feature flags.
type providerTypeSpec struct {
	JSONTemplates    bool   // dispatched through the JSON-template notify path
	HasToken         bool   // carries a sealed credential in token/token_enc (true for webpush: server-generated VAPID key)
	TokenOptional    bool   // a provider may be created without its credential (gotify, ntfy, apprise)
	FlagKey          string // feature flag gating dispatch; "" means always dispatchable (discord)
	FlagDefault      bool   // value used when the flag has no stored setting
	SelfHostedServer bool   // the admin types in this type's server address; the private-network setting applies to it
	// OriginBoundToken: a server URL change to another origin needs the credential entered again or removed.
	// Types with a typed server settings object apply their own rule instead.
	OriginBoundToken bool
	// TypedSettings: the server builds ServiceConfig from a typed request object and derives URL.
	// Only these types may have service_config written by CreateProvider/UpdateProvider.
	TypedSettings bool
	// NativeDetailedTemplate: "detailed" goes to the Hermes provider's own template instead of the
	// legacy flat-shape translation (types with no legacy consumers and their own payload schema).
	NativeDetailedTemplate bool
}

// notificationProviderTypes lists every provider type Charon accepts.
var notificationProviderTypes = map[string]providerTypeSpec{
	"discord":  {JSONTemplates: true, FlagKey: "", FlagDefault: true},
	"email":    {FlagKey: FlagEmailServiceEnabled, FlagDefault: true},
	"gotify":   {JSONTemplates: true, HasToken: true, TokenOptional: true, FlagKey: FlagGotifyServiceEnabled, FlagDefault: true, SelfHostedServer: true, OriginBoundToken: true},
	"webhook":  {JSONTemplates: true, FlagKey: FlagWebhookServiceEnabled, FlagDefault: true, SelfHostedServer: true},
	"telegram": {JSONTemplates: true, HasToken: true, FlagKey: FlagTelegramServiceEnabled, FlagDefault: true},
	"slack":    {JSONTemplates: true, HasToken: true, FlagKey: FlagSlackServiceEnabled, FlagDefault: true},
	"pushover": {JSONTemplates: true, HasToken: true, FlagKey: FlagPushoverServiceEnabled, FlagDefault: true},
	"ntfy":     {JSONTemplates: true, HasToken: true, TokenOptional: true, FlagKey: FlagNtfyServiceEnabled, FlagDefault: true, SelfHostedServer: true, OriginBoundToken: true},
	"webpush":  {JSONTemplates: true, HasToken: true, FlagKey: FlagWebPushServiceEnabled, FlagDefault: true},
	"pinglet":  {JSONTemplates: true, HasToken: true, FlagKey: FlagPingletServiceEnabled, FlagDefault: true, SelfHostedServer: true, TypedSettings: true, NativeDetailedTemplate: true},
	"apprise":  {JSONTemplates: true, HasToken: true, TokenOptional: true, FlagKey: FlagAppriseServiceEnabled, FlagDefault: true, SelfHostedServer: true, TypedSettings: true, NativeDetailedTemplate: true},
}

// requiredTokenMessages names the credential a create form needs, for the types whose save-time check
// is the shared one in providerTokenRequired.
var requiredTokenMessages = map[string]string{
	"slack":    "Enter the Slack webhook URL",
	"telegram": "Enter the Telegram bot token",
	"pushover": "Enter the Pushover API token",
}

// providerTokenRequired reports whether a create must carry the admin's credential. Web Push is excluded
// because the server generates its VAPID key. Pinglet is excluded because it keeps its own "API key is
// required" check, so its response does not change.
func providerTokenRequired(providerType string) bool {
	normalized := normalizeProviderType(providerType)
	if normalized == "webpush" || normalized == pingletProviderType {
		return false
	}
	spec, ok := lookupProviderType(normalized)
	return ok && spec.HasToken && !spec.TokenOptional
}

// providerTokenRemovable reports whether an update may remove a stored credential that the type carries. Only
// types whose credential is optional qualify. A required credential, and Web Push's server-made key, is kept.
func providerTokenRemovable(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.HasToken && spec.TokenOptional
}

// missingTokenMessage is the fixed, value-free message for a create that lacks its required credential.
func missingTokenMessage(providerType string) string {
	if message, ok := requiredTokenMessages[normalizeProviderType(providerType)]; ok {
		return message
	}
	return "Enter the token for this provider"
}

// providerBindsTokenToOrigin reports whether a server URL change to another origin needs a credential again.
func providerBindsTokenToOrigin(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.OriginBoundToken
}

// providerUsesSelfHostedServer reports whether the private-network setting applies to providerType.
// Only types whose server address the admin types in qualify. Unknown types, including the legacy
// "generic" alias, get the public-service policy, so they fail safe.
func providerUsesSelfHostedServer(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.SelfHostedServer
}

// providerHasTypedSettings reports whether providerType takes a typed settings object and stores a
// server-built service config. Only these types may have service_config written on save.
func providerHasTypedSettings(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.TypedSettings
}

// providerUsesNativeDetailedTemplate reports whether a "detailed" selector goes to the provider's own
// Hermes template rather than the legacy flat-shape translation.
func providerUsesNativeDetailedTemplate(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	return ok && spec.NativeDetailedTemplate
}

// legacyJSONTemplateAliases are type names accepted by supportsJSONTemplates but not by the allowlist.
// "generic" predates the allowlist and is still asserted by notification_service_json_test.go.
var legacyJSONTemplateAliases = map[string]bool{"generic": true}

// normalizeProviderType is the form every lookup uses: lower-cased and trimmed.
func normalizeProviderType(providerType string) string {
	return strings.ToLower(strings.TrimSpace(providerType))
}

// lookupProviderType returns the policy for a provider type. Lookups lower-case and trim their input,
// so "Gotify" and " ntfy " resolve like "gotify" and "ntfy". Before this table existed, the token check
// was case-sensitive; every existing caller already passes a normalized type, so no response changes.
func lookupProviderType(providerType string) (providerTypeSpec, bool) {
	spec, ok := notificationProviderTypes[normalizeProviderType(providerType)]
	return spec, ok
}

// SupportedNotificationProviderTypes returns the allowlisted provider types, sorted.
func SupportedNotificationProviderTypes() []string {
	types := make([]string, 0, len(notificationProviderTypes))
	for providerType := range notificationProviderTypes {
		types = append(types, providerType)
	}
	sort.Strings(types)
	return types
}
