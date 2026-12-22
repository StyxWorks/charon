package services

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/models"
)

// appriseProviderType is the provider type name Apprise is registered under in Hermes.
const appriseProviderType = "apprise"

// Charon's caps on Apprise settings. Hermes sets no limit on the tag. The credential caps are Charon's own.
const (
	appriseTagMaxLength      = 256
	appriseUsernameMaxLength = 128
	apprisePasswordMaxLength = 256
)

// appriseConfigKeyPattern mirrors configKeyPattern in Hermes providers/apprise v0.6.2 (and Apprise API's key rule).
var appriseConfigKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Mirrors validNotifyTypes and validFormats in Hermes providers/apprise v0.6.2.
var (
	appriseNotifyTypes = map[string]bool{"info": true, "success": true, "warning": true, "failure": true}
	appriseFormats     = map[string]bool{"text": true, "markdown": true, "html": true}
)

// appriseTemplateKeys are the only keys a rendered Apprise payload may contain. The check runs on save and
// on every send. Keys such as urls and attach would let a template pick destinations or fetch arbitrary URLs.
// template is Apprise's own object of names and values for ${NAME} markers; its contents are not inspected.
var appriseTemplateKeys = map[string]bool{"body": true, "title": true, "type": true, "format": true, "tag": true, "template": true}

// validateAppriseBaseURLFunc is a test hook for the network part of base URL validation. Production uses
// validateNotifyDestination, the same check the transport wrapper applies at dispatch. Unit tests replace it
// so that they never touch DNS.
var validateAppriseBaseURLFunc = func(rawURL string, policy notifyAddressPolicy) error {
	_, err := validateNotifyDestination(rawURL, policy)
	return err
}

// appriseServiceConfig is the JSON stored in NotificationProvider.ServiceConfig for an Apprise provider.
// It is always built on the server from validated settings; client JSON is never stored as-is.
type appriseServiceConfig struct {
	BaseURL    string `json:"base_url"`
	ConfigKey  string `json:"config_key"`
	Tag        string `json:"tag,omitempty"`
	NotifyType string `json:"notify_type,omitempty"` // stored lower-case
	Format     string `json:"format,omitempty"`      // stored lower-case
}

// normalizeAppriseSettings validates the typed settings from a request and returns the form to store.
// Each returned error is a *ProviderValidationError naming the offending apprise field. Unlike Pinglet there
// is no default server, so a blank base URL is an error.
func normalizeAppriseSettings(settings *models.AppriseSettings, policy notifyAddressPolicy) (appriseServiceConfig, error) {
	if settings == nil {
		return appriseServiceConfig{}, &ProviderValidationError{Field: "apprise", Message: "Apprise settings are required"}
	}

	baseURL, err := normalizeProviderBaseURL(settings.BaseURL, policy, "apprise.base_url", validateAppriseBaseURLFunc)
	if err != nil {
		return appriseServiceConfig{}, err
	}
	if baseURL == "" {
		return appriseServiceConfig{}, &ProviderValidationError{Field: "apprise.base_url", Message: "Server URL is required"}
	}

	configKey := strings.TrimSpace(settings.ConfigKey)
	if !appriseConfigKeyPattern.MatchString(configKey) {
		return appriseServiceConfig{}, &ProviderValidationError{
			Field:   "apprise.config_key",
			Message: "Config key must be 1-128 characters of letters, digits, '_' or '-'",
		}
	}

	tag := strings.TrimSpace(settings.Tag)
	if !validAppriseTag(tag) {
		return appriseServiceConfig{}, &ProviderValidationError{
			Field:   "apprise.tag",
			Message: "Tag must be at most 256 characters and must not contain control characters",
		}
	}

	notifyType, ok := normalizeConfiguredEnum(settings.NotifyType, appriseNotifyTypes)
	if !ok {
		return appriseServiceConfig{}, &ProviderValidationError{Field: "apprise.notify_type", Message: "Notify type must be info, success, warning or failure"}
	}

	format, ok := normalizeConfiguredEnum(settings.Format, appriseFormats)
	if !ok {
		return appriseServiceConfig{}, &ProviderValidationError{Field: "apprise.format", Message: "Format must be text, markdown or html"}
	}

	return appriseServiceConfig{
		BaseURL:    baseURL,
		ConfigKey:  configKey,
		Tag:        tag,
		NotifyType: notifyType,
		Format:     format,
	}, nil
}

// validAppriseTag reports whether tag fits the stored display limit and holds no control characters. The
// value is otherwise passed verbatim, because Apprise tag expressions are not parsed here.
func validAppriseTag(tag string) bool {
	if utf8.RuneCountInString(tag) > appriseTagMaxLength {
		return false
	}
	for _, r := range tag {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// appriseDisplayURL derives the read-only url column value: the address Hermes posts to. Dispatch never reads it.
func appriseDisplayURL(cfg appriseServiceConfig) string {
	return cfg.BaseURL + "/notify/" + url.PathEscape(cfg.ConfigKey)
}

// parseAppriseServiceConfig decodes a stored config. It fails closed on empty or invalid JSON.
func parseAppriseServiceConfig(raw string) (appriseServiceConfig, error) {
	return parseTypedServiceConfig[appriseServiceConfig](raw, appriseProviderType)
}

// AppriseSettingsView returns the client view of a stored Apprise service config, or nil when it cannot be read.
// Basic Auth credentials and the request-only clear flag are never part of it.
func AppriseSettingsView(serviceConfig string) *models.AppriseSettings {
	cfg, err := parseAppriseServiceConfig(serviceConfig)
	if err != nil {
		return nil
	}
	return &models.AppriseSettings{
		BaseURL:    cfg.BaseURL,
		ConfigKey:  cfg.ConfigKey,
		Tag:        cfg.Tag,
		NotifyType: cfg.NotifyType,
		Format:     cfg.Format,
	}
}

// parseAppriseBasicAuth splits a requested or stored "username:password" credential on its first colon, so the
// password may contain colons. An empty token means no Basic Auth and returns ("", "", nil). Both parts are
// required, because Apprise's own Basic Auth settings expect both.
func parseAppriseBasicAuth(token string) (username, password string, err error) {
	if token == "" {
		return "", "", nil
	}
	username, password, found := strings.Cut(token, ":")
	if !found {
		return "", "", &ProviderValidationError{Field: "token", Message: "Basic Auth credentials must be username:password"}
	}
	if utf8.RuneCountInString(username) < 1 || utf8.RuneCountInString(username) > appriseUsernameMaxLength {
		return "", "", &ProviderValidationError{Field: "token", Message: "Basic Auth username must be 1-128 characters"}
	}
	if utf8.RuneCountInString(password) < 1 || utf8.RuneCountInString(password) > apprisePasswordMaxLength {
		return "", "", &ProviderValidationError{Field: "token", Message: "Basic Auth password must be 1-256 characters"}
	}
	if containsControlCharacter(username) || containsControlCharacter(password) {
		return "", "", &ProviderValidationError{Field: "token", Message: "Basic Auth credentials must not contain control characters"}
	}
	if strings.TrimRightFunc(username, unicode.IsSpace) != username || strings.TrimLeftFunc(password, unicode.IsSpace) != password {
		return "", "", &ProviderValidationError{Field: "token", Message: "Basic Auth username must not end with whitespace, and password must not start with whitespace"}
	}
	return username, password, nil
}

// containsControlCharacter reports whether s holds any Unicode control character.
func containsControlCharacter(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// validateApprisePayload checks a rendered custom template the way Hermes sends it. See parseApprisePayload.
func validateApprisePayload(rendered string) error {
	_, err := parseApprisePayload(rendered)
	return err
}

// parseApprisePayload decodes a rendered template with encoding/json, the same decoding Hermes uses, so an
// escaped key such as "\u0075rls" is seen as "urls". It requires a JSON object with a non-empty string body,
// only the keys in appriseTemplateKeys, and exact (case-sensitive) type and format values.
func parseApprisePayload(rendered string) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rendered), &payload); err != nil || payload == nil {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template must render a JSON object"}
	}
	for key := range payload {
		if !appriseTemplateKeys[key] {
			return nil, &ProviderValidationError{Field: "config", Message: "Custom template may only set body, title, type, format, tag and template"}
		}
	}
	if raw, present := payload["template"]; present {
		if _, isObject := raw.(map[string]any); !isObject {
			return nil, &ProviderValidationError{Field: "config", Message: `Custom template field "template" must be an object of names and values`}
		}
	}
	if !hasNonEmptyStringField(payload, "body") {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template must render a non-empty body field"}
	}
	if !payloadEnumValid(payload, "type", appriseNotifyTypes) {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template type must be info, success, warning or failure"}
	}
	if !payloadEnumValid(payload, "format", appriseFormats) {
		return nil, &ProviderValidationError{Field: "config", Message: "Custom template format must be text, markdown or html"}
	}
	return payload, nil
}

// validateAppriseTemplate is the Apprise branch of validateCustomProviderTemplate. It runs on save only. It
// canonicalises provider.Template in place (a blank selector becomes custom or minimal, and an unknown selector
// is an error). Step (a) is defence in depth for API callers, because the send-time guard enforces the same
// rules on every row. It then requires a non-blank config for custom. When Hermes would use the custom template
// (hermesUsesCustomTemplate), it renders the config once with the fixed preview message and checks the payload.
func validateAppriseTemplate(provider *models.NotificationProvider) error {
	selector := strings.ToLower(strings.TrimSpace(provider.Template))
	if selector == "" {
		selector = "minimal"
		if strings.TrimSpace(provider.Config) != "" {
			selector = "custom"
		}
	}
	switch selector {
	case "minimal", "detailed", "custom":
	default:
		return &ProviderValidationError{Field: "template", Message: "Template must be minimal, detailed or custom"}
	}
	provider.Template = selector

	if selector == "custom" && strings.TrimSpace(provider.Config) == "" {
		return &ProviderValidationError{Field: "config", Message: "Custom template is required when the template is custom"}
	}
	if !hermesUsesCustomTemplate(provider.Template, provider.Config) {
		return nil
	}

	previewMsg := notify.Message{Title: "Preview", Body: "Preview", EventType: "preview"}
	rendered, _, err := webhook.RenderPreview(provider.Config, previewMsg)
	if err != nil {
		return legacyProviderValidationError(fmt.Errorf("invalid custom template: %w", err))
	}
	return validateApprisePayload(rendered)
}

// storeAppriseSettings writes the server-built config and the derived display URL onto provider.
func storeAppriseSettings(provider *models.NotificationProvider, cfg appriseServiceConfig) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode apprise service config: %w", err)
	}
	provider.ServiceConfig = string(raw)
	provider.URL = appriseDisplayURL(cfg)
	return nil
}

// prepareAppriseUpdate validates Apprise settings on update and stores the server-built config. It returns
// clearCredential true when the request removes the stored Basic Auth. Otherwise a stored credential is kept
// unless a replacement is sent, and it is never sent to a different origin without being entered again.
func prepareAppriseUpdate(provider *models.NotificationProvider, existing models.NotificationProvider, replaceCredential bool, credential string, policy notifyAddressPolicy) (clearCredential bool, err error) {
	cfg, err := normalizeAppriseSettings(provider.Apprise, policy)
	if err != nil {
		return false, err
	}

	switch {
	case provider.Apprise.ClearBasicAuth:
		if replaceCredential {
			return false, &ProviderValidationError{Field: "token", Message: "Clear credentials and a new token cannot both be set"}
		}
		clearCredential = true
	case replaceCredential:
		if _, _, err := parseAppriseBasicAuth(credential); err != nil {
			return false, err
		}
	case existing.HasStoredToken():
		storedCfg, parseErr := parseAppriseServiceConfig(existing.ServiceConfig)
		if parseErr != nil || urlOrigin(storedCfg.BaseURL) != urlOrigin(cfg.BaseURL) {
			return false, &ProviderValidationError{Field: "token", Message: "Enter the Basic Auth credentials again, or remove them, when changing the server URL"}
		}
	}

	if err := storeAppriseSettings(provider, cfg); err != nil {
		return false, err
	}
	return clearCredential, nil
}

// apprisePreviewTemplate is a local copy of the built-in template of Hermes providers/apprise v0.6.2. Its minimal
// and detailed templates are identical (Decision D4), so one constant serves both selectors. The drift test pins it
// against the real sender.
const apprisePreviewTemplate = `{"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}`

// renderApprisePreview renders the payload the Hermes Apprise sender would POST for an unsaved form. The template
// is the custom one only when Hermes would use it (hermesUsesCustomTemplate, the same rule as save and send). The
// defaults come from the request's apprise settings, never from the stored ServiceConfig, and Apprise never makes a
// network request for a preview.
func renderApprisePreview(p models.NotificationProvider, data map[string]any) (resp string, parsed any, err error) {
	tmpl := apprisePreviewTemplate
	if hermesUsesCustomTemplate(p.Template, p.Config) {
		tmpl = p.Config
	}
	rendered, _, err := webhook.RenderPreview(tmpl, previewMessageFor(appriseProviderType, data))
	if err != nil {
		return "", nil, fmt.Errorf("render apprise preview: %w", err)
	}

	payload, err := parseApprisePayload(rendered)
	if err != nil {
		return "", nil, err
	}
	if defaultsErr := applyAppriseDefaults(payload, p.Apprise); defaultsErr != nil {
		return "", nil, defaultsErr
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("marshal apprise preview: %w", err)
	}
	return string(body), payload, nil
}

// applyAppriseDefaults mirrors the defaults Hermes applies at dispatch. A non-empty, trimmed provider tag always
// overwrites the payload's tag, even when the template set one. The configured type and format apply only when the
// template left them unset. Configured type and format values are lower-cased first, and an unsupported value is an
// error.
func applyAppriseDefaults(payload map[string]any, settings *models.AppriseSettings) error {
	if settings == nil {
		return nil
	}
	notifyType, ok := normalizeConfiguredEnum(settings.NotifyType, appriseNotifyTypes)
	if !ok {
		return &ProviderValidationError{Field: "apprise.notify_type", Message: "Notify type must be info, success, warning or failure"}
	}
	format, ok := normalizeConfiguredEnum(settings.Format, appriseFormats)
	if !ok {
		return &ProviderValidationError{Field: "apprise.format", Message: "Format must be text, markdown or html"}
	}
	tag := strings.TrimSpace(settings.Tag)

	if _, set := payload["type"]; !set && notifyType != "" {
		payload["type"] = notifyType
	}
	if _, set := payload["format"]; !set && format != "" {
		payload["format"] = format
	}
	if tag != "" {
		payload["tag"] = tag
	}
	return nil
}
