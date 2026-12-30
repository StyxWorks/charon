package services

import (
	"fmt"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
)

// legacyDetailedTemplate reproduces, verbatim in JSON key structure, the old
// Charon `detailedTemplate` const that lived in notification_service.go's
// sendJSONPayload (and its identical copy in the old RenderTemplate):
//
//	{"title": {{toJSON .Title}}, "message": {{toJSON .Message}}, "time": {{toJSON .Time}},
//	 "event": {{toJSON .EventType}}, "host": {{toJSON .HostName}}, "host_ip": {{toJSON .HostIP}},
//	 "service_count": {{toJSON .ServiceCount}}, "services": {{toJSON .Services}}, "data": {{toJSON .}}}
//
// This is a deliberate backward-compatibility decision (extraction spec
// §3.6 step 5 / §7 risk 1b, "err toward the safer option"): the extracted
// module's own built-in "detailed" template (providers/internal/render's
// DetailedTemplate) nests all host-specific extras under a single "data"
// object via notify.Message.Data instead of exposing them as flat top-level
// JSON fields. Falling through to that new built-in template for an
// already-configured "detailed" provider would silently change the JSON
// payload shape delivered to any existing consumer that parses the old flat
// keys (Discord embed parsers, custom webhook receivers, etc.).
// buildNotifySender/resolveTemplateFields below translate a stored
// `provider.Template == "detailed"` into `Template: "custom"`,
// `CustomTemplate: legacyDetailedTemplate`, so already-configured
// "detailed" providers see zero payload-shape change once cutover (a later
// phase — Commits 3-9) wires this adapter into production dispatch.
//
// Field-access note: the module's shared render engine
// (providers/internal/render.TemplateData) exposes host-specific extras
// under a single `.Data` map (notify.Message.Data), not as top-level
// template fields the way Charon's old flat `data map[string]any` did — so
// `.HostName` becomes `(index .Data "HostName")` here. Go's text/template
// `index` returns the map's zero value (nil, renders as JSON `null`) for a
// missing key, matching the old template's behavior when a caller's data
// map lacked one of these optional fields.
//
// One narrow, intentionally-documented difference from the original: the
// old template's final `"data": {{toJSON .}}` serialized the ENTIRE input
// map — which included Title/Message/Time/EventType as well as the
// extras — under "data", since `.` was the whole flat map passed into
// sendJSONPayload. Here, `"data": {{toJSON .Data}}` serializes only
// notify.Message.Data (the caller-supplied extras), because Title/Message/
// Time/EventType are no longer part of that map — they became top-level
// notify.Message fields. What ends up inside `msg.Data` at cutover time is
// decided by Commits 3-9 (SendExternal's new notify.Message construction),
// not by this file; this comment flags the difference explicitly so that
// decision is made consciously rather than by accident, per the extraction
// spec's instruction not to let payload-shape decisions happen implicitly.
const legacyDetailedTemplate = `{"title": {{toJSON .Title}}, "message": {{toJSON .Message}}, "time": {{toJSON .Time}}, "event": {{toJSON .EventType}}, "host": {{toJSON (index .Data "HostName")}}, "host_ip": {{toJSON (index .Data "HostIP")}}, "service_count": {{toJSON (index .Data "ServiceCount")}}, "services": {{toJSON (index .Data "Services")}}, "data": {{toJSON .Data}}}`

// resolveTemplateFields translates a GORM NotificationProvider row's
// Template/Config columns into the (template, customTemplate) pair every
// extracted provider package's Config expects, applying the
// "detailed" -> flat-shape CustomTemplate backward-compat translation
// documented on legacyDetailedTemplate above. A provider type whose catalogue
// entry does not set LegacyDetailed skips that translation: its "detailed"
// selector passes straight through to that Hermes provider's own built-in
// detailed template. "minimal" and "custom" (and any other/empty selector,
// which the module's own render.SelectTemplate treats as "custom") pass
// through unchanged.
func resolveTemplateFields(provider models.NotificationProvider) (template, customTemplate string) {
	if strings.EqualFold(strings.TrimSpace(provider.Template), "detailed") && !providerUsesNativeDetailedTemplate(provider.Type) {
		return "custom", legacyDetailedTemplate
	}
	return provider.Template, provider.Config
}

// providerConfigMap maps a GORM models.NotificationProvider row's
// type-specific fields onto the map[string]any key convention every
// extracted-module HTTP-based provider's Factory expects (per
// docs/plans/notify_provider_registry_spec.md §3.4: "transport" for the
// shared *transport.Wrapper, provider-specific fields under the lowercase
// snake_case name of their typed Config struct field). w is the
// *transport.Wrapper for the dispatch (see wrapperFor in notification_service.go)
//
// Generated types take every setting from providerSettings, so a stored row must have been opened with
// providerWithCredential. The dedicated types below read provider.Token, the opened credential:
//   - pinglet: namespace, topic, base_url, priority and level <- the typed
//     settings in ServiceConfig (an unreadable config is an error, so nothing
//     is sent with partial settings); api_key <- provider.Token. provider.URL
//     is a display value and is never read.
//   - apprise: base_url, config_key, tag, notify_type and format <- the typed settings in ServiceConfig
//     (an unreadable config is an error); basic_auth_user and basic_auth_password <- provider.Token split on its
//     first colon (an unsplittable credential is an error, so nothing is sent with half a credential). urls is
//     never set: Charon only uses the Apprise server's saved configuration (stateful mode). provider.URL is a
//     display value and is never read.
func providerConfigMap(provider models.NotificationProvider, w *transport.Wrapper, template, customTemplate string) (map[string]any, error) {
	config := map[string]any{
		transportSettingKey:      w,
		templateSettingKey:       template,
		customTemplateSettingKey: customTemplate,
	}

	if spec, ok := lookupGeneratedEntry(provider.Type); ok {
		settings, err := providerSettings(provider)
		if err != nil {
			return nil, fmt.Errorf("provider settings: %w", err)
		}
		// Only offered settings are copied, so a stored value can never replace the guarded transport.
		for i := range spec.Settings {
			if value, set := settings[spec.Settings[i].Key]; set {
				config[spec.Settings[i].Key] = value
			}
		}
		return config, nil
	}

	switch normalizeProviderType(provider.Type) {
	case pingletProviderType:
		cfg, err := parsePingletServiceConfig(provider.ServiceConfig)
		if err != nil {
			return nil, fmt.Errorf("pinglet provider settings: %w", err)
		}
		config["namespace"] = cfg.Namespace
		config["topic"] = cfg.Topic
		config["base_url"] = cfg.BaseURL
		config["priority"] = cfg.Priority
		config["level"] = cfg.Level
		config["api_key"] = provider.Token
	case appriseProviderType:
		cfg, err := parseAppriseServiceConfig(provider.ServiceConfig)
		if err != nil {
			return nil, fmt.Errorf("apprise provider settings: %w", err)
		}
		user, password, err := parseAppriseBasicAuth(provider.Token)
		if err != nil {
			return nil, fmt.Errorf("apprise provider credential: %w", err)
		}
		config["base_url"] = cfg.BaseURL
		config["config_key"] = cfg.ConfigKey
		config["tag"] = cfg.Tag
		config["notify_type"] = cfg.NotifyType
		config["format"] = cfg.Format
		if provider.Token != "" {
			config["basic_auth_user"] = user
			config["basic_auth_password"] = password
		}
	}

	return config, nil
}

// providerDestinationURL returns the server URL an opened self-hosted provider row sends to: the address setting
// of a generated type (as a web address for a direct one), the Pinglet server (the default when blank) and the stored Apprise base URL. It
// returns false for public service types and for a row whose settings cannot be read.
func providerDestinationURL(provider models.NotificationProvider) (string, bool) {
	if !providerUsesSelfHostedServer(provider.Type) {
		return "", false
	}
	if normalizeProviderType(provider.Type) == pingletProviderType {
		cfg, err := parsePingletServiceConfig(provider.ServiceConfig)
		if err != nil {
			return "", false
		}
		return pingletBaseURL(cfg), true
	}
	if normalizeProviderType(provider.Type) == appriseProviderType {
		cfg, err := parseAppriseServiceConfig(provider.ServiceConfig)
		if err != nil {
			return "", false
		}
		return cfg.BaseURL, true
	}
	settings, err := providerSettings(provider)
	if err != nil {
		return "", false
	}
	address := addressSetting(provider.Type, settings)
	if direct, ok := directProviderFor(provider.Type); ok {
		return direct.webAddress(address)
	}
	return address, true
}

// registryTypeForProvider resolves a Charon provider.Type discriminator to
// the name it is registered under in the Hermes registry.
// "generic" is Charon's own alias for the module's "webhook" provider (the
// pre-registry switch handled both cases identically via webhook.New); the
// registry itself only knows the canonical "webhook" name, so the alias
// must be resolved here before calling notify.New.
func registryTypeForProvider(providerType string) string {
	t := strings.ToLower(strings.TrimSpace(providerType))
	if t == "generic" {
		return "webhook"
	}
	return t
}

// buildNotifySender maps a GORM models.NotificationProvider row into the
// map[string]any config the extracted module's provider registry expects
// (providerConfigMap, above) and constructs the corresponding notify.Sender
// via notify.New — replacing the per-type switch/constructor-call dispatch
// that used to live here (docs/plans/notify_provider_registry_spec.md
// §3.6.1). notify.New itself returns a descriptive error, never panics, for
// an unregistered provider type or a missing/invalid required config key
// (e.g. "transport" absent or nil) — buildNotifySender wraps that error
// rather than reinterpreting it.
//
// Email is handled separately (notify_email_adapter.go / providers/email),
// not by this function — the module's email package has a different shape
// (Mailer/TemplateRenderer, not a Wrapper-backed Sender) and Charon's
// dispatch code never routes an "email" provider.Type through here.
//
// A row of an encrypted provider always posts encrypted: without withMatrixEncryptor it gets an encryptor
// that refuses every message, so no caller can post its content in plain text by accident.
func buildNotifySender(provider models.NotificationProvider, w *transport.Wrapper, opts ...notifySenderOption) (notify.Sender, error) {
	tmpl, customTemplate := resolveTemplateFields(provider)
	config, err := providerConfigMap(provider, w, tmpl, customTemplate)
	if err != nil {
		return nil, fmt.Errorf("notify provider adapter: %w", err)
	}

	if err = requireEncryption(provider, config, opts); err != nil {
		return nil, fmt.Errorf("notify provider adapter: %w", err)
	}

	connectDirectly(provider, config, opts)

	sender, err := notify.New(registryTypeForProvider(provider.Type), config)
	if err != nil {
		return nil, fmt.Errorf("notify provider adapter: %w", err)
	}
	return wrapWithTemplateGuard(sender, provider, tmpl, customTemplate), nil
}

// notifySenderSettings holds what buildNotifySender takes besides the provider row and the transport.
type notifySenderSettings struct {
	encryptor matrix.Encryptor

	// Direct providers only.
	dialer         directDialer
	allowPlaintext bool
}

// notifySenderOption sets one of notifySenderSettings.
type notifySenderOption func(*notifySenderSettings)

// withMatrixEncryptor gives the sender of an encrypted Matrix provider what encrypts its messages.
func withMatrixEncryptor(enc matrix.Encryptor) notifySenderOption {
	return func(s *notifySenderSettings) { s.encryptor = enc }
}

// requireEncryption turns encryption on in the config of an encrypted provider.
func requireEncryption(provider models.NotificationProvider, config map[string]any, opts []notifySenderOption) error {
	if provider.SettingsVersion != encryptedSettingsVersion {
		return nil
	}
	if registryTypeForProvider(provider.Type) != matrixProviderType {
		return fmt.Errorf("provider type %q cannot be encrypted", normalizeProviderType(provider.Type))
	}
	settings := notifySenderSettings{encryptor: refusingMatrixEncryptor{err: e2ee.ErrNotSetUp}}
	for _, opt := range opts {
		opt(&settings)
	}
	config["encrypt"] = true
	config["encryptor"] = settings.encryptor
	return nil
}
