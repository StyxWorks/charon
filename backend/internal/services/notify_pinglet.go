package services

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/models"
)

// pingletProviderType is the provider type name Pinglet is registered under in Hermes.
const pingletProviderType = "pinglet"

// pingletDefaultBaseURL is the Pinglet server used when a provider sets no base URL.
const pingletDefaultBaseURL = "https://pinglet.dev"

// pingletNamespaceMaxLength is Charon's own cap on namespaces. Pinglet publishes no limit.
const pingletNamespaceMaxLength = 128

// pingletAPIKeyMaxLength caps the length of a stored Pinglet API key.
const pingletAPIKeyMaxLength = 256

// pingletNamespacePattern mirrors the namespace rule of Hermes providers/pinglet v0.5.0 (validateNamespace).
// "." and ".." are rejected separately.
var pingletNamespacePattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)

// pingletTopicPattern mirrors topicPattern in Hermes providers/pinglet v0.5.0. It also caps the topic at 32 characters.
var pingletTopicPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$`)

// pingletPriorities and pingletLevels mirror the Hermes v0.5.0 enums. Configured values are matched
// case-insensitively after lower-casing; template-supplied values are matched exactly.
var (
	pingletPriorities = map[string]bool{"silent": true, "normal": true, "urgent": true}
	pingletLevels     = map[string]bool{"info": true, "success": true, "warning": true, "error": true}
)

// validatePingletBaseURLFunc is a test hook for the network part of base URL validation (DNS resolution
// and private or loopback blocking). Production uses validateNotifyDestination, the same check the
// transport wrapper applies at dispatch. Unit tests replace it so that they never touch DNS.
var validatePingletBaseURLFunc = func(rawURL string, policy notifyAddressPolicy) error {
	_, err := validateNotifyDestination(rawURL, policy)
	return err
}

// pingletServiceConfig is the JSON stored in NotificationProvider.ServiceConfig for a Pinglet provider.
// It is always built on the server from validated settings; client JSON is never stored as-is.
type pingletServiceConfig struct {
	Namespace string `json:"namespace"`
	Topic     string `json:"topic"`
	BaseURL   string `json:"base_url,omitempty"`
	Priority  string `json:"priority,omitempty"` // "", silent, normal or urgent (stored lower-case)
	Level     string `json:"level,omitempty"`    // "", info, success, warning or error (stored lower-case)
}

// normalizePingletSettings validates the typed settings from a request and returns the form to store.
// Each returned error is a *ProviderValidationError naming the offending pinglet field.
func normalizePingletSettings(settings *models.PingletSettings, policy notifyAddressPolicy) (pingletServiceConfig, error) {
	if settings == nil {
		return pingletServiceConfig{}, &ProviderValidationError{Field: "pinglet", Message: "Pinglet settings are required"}
	}

	namespace := strings.TrimSpace(settings.Namespace)
	if !validPingletNamespace(namespace) {
		return pingletServiceConfig{}, &ProviderValidationError{
			Field:   "pinglet.namespace",
			Message: "Namespace must be 1-128 characters of letters, digits, '.', '_', '~' or '-', and not '.' or '..'",
		}
	}

	topic := strings.TrimSpace(settings.Topic)
	if !pingletTopicPattern.MatchString(topic) {
		return pingletServiceConfig{}, &ProviderValidationError{
			Field:   "pinglet.topic",
			Message: "Topic must be 1-32 characters of a-z, 0-9, '-' or '_', starting and ending with a letter or digit",
		}
	}

	priority, ok := normalizeConfiguredEnum(settings.Priority, pingletPriorities)
	if !ok {
		return pingletServiceConfig{}, &ProviderValidationError{Field: "pinglet.priority", Message: "Priority must be silent, normal or urgent"}
	}

	level, ok := normalizeConfiguredEnum(settings.Level, pingletLevels)
	if !ok {
		return pingletServiceConfig{}, &ProviderValidationError{Field: "pinglet.level", Message: "Level must be info, success, warning or error"}
	}

	// A blank base URL is valid: pingletBaseURL falls back to the default server.
	baseURL, err := normalizeProviderBaseURL(settings.BaseURL, policy, "pinglet.base_url", validatePingletBaseURLFunc)
	if err != nil {
		return pingletServiceConfig{}, err
	}

	return pingletServiceConfig{
		Namespace: namespace,
		Topic:     topic,
		BaseURL:   baseURL,
		Priority:  priority,
		Level:     level,
	}, nil
}

func validPingletNamespace(namespace string) bool {
	return len(namespace) <= pingletNamespaceMaxLength &&
		namespace != "." && namespace != ".." &&
		pingletNamespacePattern.MatchString(namespace)
}

// pingletBaseURL returns the server a stored config sends to.
func pingletBaseURL(cfg pingletServiceConfig) string {
	if cfg.BaseURL == "" {
		return pingletDefaultBaseURL
	}
	return cfg.BaseURL
}

// pingletDisplayURL derives the read-only url column value. Dispatch never reads it.
func pingletDisplayURL(cfg pingletServiceConfig) string {
	return pingletBaseURL(cfg) + "/" + url.PathEscape(cfg.Namespace) + "/" + url.PathEscape(cfg.Topic)
}

// pingletEffectiveHost returns the lower-cased host (with port) that a config sends to. Changing it
// requires the API key to be entered again.
func pingletEffectiveHost(cfg pingletServiceConfig) string {
	parsed, err := url.Parse(pingletBaseURL(cfg))
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Host)
}

// parsePingletServiceConfig decodes a stored config. It fails closed on empty or invalid JSON.
func parsePingletServiceConfig(raw string) (pingletServiceConfig, error) {
	return parseTypedServiceConfig[pingletServiceConfig](raw, pingletProviderType)
}

// PingletSettingsView returns the client view of a stored Pinglet service config, or nil when it cannot be read.
func PingletSettingsView(serviceConfig string) *models.PingletSettings {
	cfg, err := parsePingletServiceConfig(serviceConfig)
	if err != nil {
		return nil
	}
	return &models.PingletSettings{
		Namespace: cfg.Namespace,
		Topic:     cfg.Topic,
		BaseURL:   cfg.BaseURL,
		Priority:  cfg.Priority,
		Level:     cfg.Level,
	}
}

// validatePingletAPIKey checks the publish key. The key is required, at most 256 characters, and has
// no whitespace or control characters. Its format is not checked, because Pinglet does not publish one.
func validatePingletAPIKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return &ProviderValidationError{Field: "token", Message: "API key is required"}
	}
	if utf8.RuneCountInString(key) > pingletAPIKeyMaxLength {
		return &ProviderValidationError{Field: "token", Message: "API key must be 256 characters or fewer"}
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return &ProviderValidationError{Field: "token", Message: "API key must not contain spaces or control characters"}
		}
	}
	return nil
}

// validatePingletPayload checks a rendered custom template the way Hermes Send does: it must be a JSON
// object with a non-empty string message (or body), and any priority or level must be an exact allowed
// value. Rejecting it on save keeps a bad template from failing every dispatch.
func validatePingletPayload(rendered string) error {
	_, err := parsePingletPayload(rendered)
	return err
}

// parsePingletPayload decodes a rendered template and applies the checks in validatePingletPayload.
func parsePingletPayload(rendered string) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil || payload == nil {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template must render a JSON object"}
	}
	if !hasNonEmptyStringField(payload, "message") && !hasNonEmptyStringField(payload, "body") {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template must render a non-empty message field"}
	}
	if !payloadEnumValid(payload, "priority", pingletPriorities) {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template priority must be silent, normal or urgent"}
	}
	if !payloadEnumValid(payload, "level", pingletLevels) {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template level must be info, success, warning or error"}
	}
	return payload, nil
}

// pingletServiceNamesKey is the flat data key that carries the names of the services in a service-down alert.
// Pinglet's data has no lists, so a template reads the names as one text value.
const pingletServiceNamesKey = "ServiceNames"

// pingletMessageData turns the legacy host extras into the flat data Pinglet's "data" accepts. Only
// scalar values are kept. A service-down list ([]monitorDownInfo) is joined into ServiceNames and Services is
// left out, so a template that ranges over Services renders nothing instead of failing. Other service lists are
// joined into Services. It returns nil when nothing is left, so Hermes omits "data".
func pingletMessageData(data map[string]any) map[string]any {
	out := make(map[string]any)
	for key, value := range data {
		if key == "Services" {
			if monitors, ok := value.([]monitorDownInfo); ok {
				if joined := joinMonitorServiceNames(monitors); joined != "" {
					out[pingletServiceNamesKey] = joined
				}
				continue
			}
			if joined := joinPingletServices(value); joined != "" {
				out[key] = joined
			}
			continue
		}
		if isPingletScalar(value) {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// joinPingletServices joins a list of service names ([]string or []any of scalars). Any other value yields "".
func joinPingletServices(value any) string {
	var names []string
	switch list := value.(type) {
	case []string:
		for _, s := range list {
			names = appendPingletServiceName(names, s)
		}
	case []any:
		for _, entry := range list {
			if isPingletScalar(entry) {
				names = appendPingletServiceName(names, fmt.Sprint(entry))
			}
		}
	}
	return strings.Join(names, ", ")
}

// joinMonitorServiceNames joins the Name of each service-down entry. Blank names are skipped.
func joinMonitorServiceNames(monitors []monitorDownInfo) string {
	var names []string
	for _, monitor := range monitors {
		names = appendPingletServiceName(names, monitor.Name)
	}
	return strings.Join(names, ", ")
}

// appendPingletServiceName appends name when it is not blank after trimming whitespace.
func appendPingletServiceName(names []string, name string) []string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return append(names, trimmed)
	}
	return names
}

// isPingletScalar reports whether a value is one of the JSON scalar kinds Pinglet's data accepts.
func isPingletScalar(value any) bool {
	switch value.(type) {
	case string, bool, int, int32, int64, float32, float64:
		return true
	}
	return false
}

// Local copies of the built-in templates of Hermes providers/pinglet v0.5.0. They exist only for
// preview, and go away once Hermes exports a preview helper (finding F5).
const (
	pingletPreviewMinimalTemplate  = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`
	pingletPreviewDetailedTemplate = `{"message": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}{{if .Data}}, "data": {{toJSON .Data}}{{end}}}`
)

// pingletPreviewTemplate selects the template the way Hermes SelectTemplate does: the built-in named by
// Template, otherwise the custom template when one is set, otherwise minimal.
func pingletPreviewTemplate(p models.NotificationProvider) string {
	switch strings.ToLower(strings.TrimSpace(p.Template)) {
	case "minimal":
		return pingletPreviewMinimalTemplate
	case "detailed":
		return pingletPreviewDetailedTemplate
	}
	if p.Config != "" {
		return p.Config
	}
	return pingletPreviewMinimalTemplate
}

// renderPingletPreview renders the payload the Hermes sender would POST for an unsaved form. The defaults
// come from the request's pinglet settings (p.Pinglet), never from the stored ServiceConfig.
func renderPingletPreview(p models.NotificationProvider, data map[string]any) (resp string, parsed any, err error) {
	rendered, _, err := webhook.RenderPreview(pingletPreviewTemplate(p), previewMessageFor(pingletProviderType, data))
	if err != nil {
		return "", nil, fmt.Errorf("render pinglet preview: %w", err)
	}

	payload, err := parsePingletPayload(rendered)
	if err != nil {
		return "", nil, err
	}
	if defaultsErr := applyPingletDefaults(payload, p.Pinglet); defaultsErr != nil {
		return "", nil, defaultsErr
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("marshal pinglet preview: %w", err)
	}
	return string(body), payload, nil
}

// applyPingletDefaults adds the configured priority and level when the payload does not set them, as Hermes
// does. Configured values are lower-cased first, and an unsupported value is an error.
func applyPingletDefaults(payload map[string]any, settings *models.PingletSettings) error {
	if settings == nil {
		return nil
	}
	priority, ok := normalizeConfiguredEnum(settings.Priority, pingletPriorities)
	if !ok {
		return &ProviderValidationError{Field: "pinglet.priority", Message: "Priority must be silent, normal or urgent"}
	}
	level, ok := normalizeConfiguredEnum(settings.Level, pingletLevels)
	if !ok {
		return &ProviderValidationError{Field: "pinglet.level", Message: "Level must be info, success, warning or error"}
	}

	if _, set := payload["priority"]; !set && priority != "" {
		payload["priority"] = priority
	}
	if _, set := payload["level"]; !set && level != "" {
		payload["level"] = level
	}
	return nil
}

// storePingletSettings writes the server-built config and the derived display URL onto provider.
func storePingletSettings(provider *models.NotificationProvider, cfg pingletServiceConfig) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode pinglet service config: %w", err)
	}
	provider.ServiceConfig = string(raw)
	provider.URL = pingletDisplayURL(cfg)
	return nil
}

// preparePingletUpdate validates Pinglet settings on update and stores the server-built config. A stored
// key is never sent to a different server: changing the effective host, or having no readable stored
// config to compare against, requires a replacement key.
func preparePingletUpdate(provider *models.NotificationProvider, existing models.NotificationProvider, replaceCredential bool, credential string, policy notifyAddressPolicy) error {
	cfg, err := normalizePingletSettings(provider.Pinglet, policy)
	if err != nil {
		return err
	}

	if replaceCredential {
		if err := validatePingletAPIKey(credential); err != nil {
			return err
		}
	} else {
		storedCfg, parseErr := parsePingletServiceConfig(existing.ServiceConfig)
		if parseErr != nil || pingletEffectiveHost(storedCfg) != pingletEffectiveHost(cfg) {
			return &ProviderValidationError{Field: "token", Message: "Enter the API key again when changing the server URL"}
		}
	}

	return storePingletSettings(provider, cfg)
}
