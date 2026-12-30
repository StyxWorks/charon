package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"

	notify "github.com/styxworks/hermes"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// privateDestinationDisabledMessage is the base URL message when the server is private and the opt-in is off.
const privateDestinationDisabledMessage = `This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.`

// normalizeProviderBaseURL validates a typed provider's server address. Structural checks run first and the
// network check (validate) second. It returns the address without a trailing slash, or "" for a blank input.
// Blank handling belongs to the caller: a provider may treat "" as "use the default server" or as a
// required-field error. field names the setting in any ProviderValidationError.
func normalizeProviderBaseURL(raw string, policy notifyAddressPolicy, field string, validate func(string, notifyAddressPolicy) error) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}

	parsed, err := url.Parse(trimmed)
	scheme := ""
	if err == nil {
		scheme = strings.ToLower(parsed.Scheme)
	}
	httpPossible := policy.envAllowHTTP || policy.privateNetworks
	// shapeValid covers everything except the scheme, which decides whether plain HTTP is possible.
	shapeValid := err == nil &&
		parsed.Host != "" &&
		parsed.User == nil &&
		parsed.RawQuery == "" && !parsed.ForceQuery &&
		parsed.Fragment == "" && !strings.Contains(trimmed, "#")
	structurallyValid := shapeValid && (scheme == "https" || (scheme == "http" && httpPossible))
	normalized := strings.TrimRight(trimmed, "/")
	if !structurallyValid {
		// A plain-HTTP address to a private host fails here only because the opt-in is off. Name the setting.
		if shapeValid && scheme == "http" && !httpPossible && isPrivateDisabledDiagnosis(normalized, policy, validate) {
			return "", &ProviderValidationError{Field: field, Message: privateDestinationDisabledMessage}
		}
		message := "Server URL must be an HTTPS address with a host and no username, query or fragment"
		if httpPossible {
			message = "Server URL must be an http or https address with a host and no username, query or fragment"
		}
		return "", &ProviderValidationError{Field: field, Message: message}
	}

	if err := validate(normalized, policy); err != nil {
		if isPrivateDisabledDiagnosis(normalized, policy, validate) {
			return "", &ProviderValidationError{Field: field, Message: privateDestinationDisabledMessage, Err: err}
		}
		return "", &ProviderValidationError{
			Field:   field,
			Message: "Server URL could not be resolved or is not allowed",
			Err:     err,
		}
	}
	return normalized, nil
}

// isPrivateDisabledDiagnosis reports whether rawURL is refused only because it is on a private network and the
// opt-in is off. It runs the same validate hook as the network check.
func isPrivateDisabledDiagnosis(rawURL string, policy notifyAddressPolicy, validate func(string, notifyAddressPolicy) error) bool {
	return errors.Is(diagnosePrivateDestinationWith(rawURL, policy, validate), ErrPrivateDestinationDisabled)
}

// providerDestinationNetworkCheck is a test hook for the network part of the save-time address check (DNS
// resolution and private-address blocking). Production uses validateNotifyDestination, the same check the sender
// applies at dispatch. Unit tests replace it so that they never touch DNS.
var providerDestinationNetworkCheck = func(rawURL string, policy notifyAddressPolicy) error {
	_, err := validateNotifyDestination(rawURL, policy)
	return err
}

// refusedDestinationQueryKeys are the query parameters the sender refuses at dispatch because they carry
// credentials. Save refuses them too, so the form fails before a send would.
var refusedDestinationQueryKeys = map[string]bool{"token": true, "auth": true, "apikey": true, "api_key": true}

const (
	providerURLField                          = "url"
	providerDestinationBlankMessage           = "Enter the server URL"
	providerDestinationShapeMessage           = "Server URL must be an address with a host and no username"
	providerDestinationFragmentMessage        = "Server URL must not contain a fragment (the part after #). Remove it and try again."
	providerDestinationCredentialQueryMessage = "Server URL must not carry a token, auth, apikey or api_key parameter in its query string. Remove that parameter and try again." //nolint:gosec // G101: false positive; this is a user-facing message describing refused query parameter names (token, auth, apikey, api_key), not a credential
	providerDestinationSchemeMessage          = "Server URL must be an HTTPS address"
	providerDestinationRefusedMessage         = "Server URL could not be resolved or is not allowed"
)

// checkDestinationShape checks what a server address looks like, without a lookup: it has a host, and no user
// name, fragment or credential in its query. Every error is a *ProviderValidationError on field.
func checkDestinationShape(trimmed, field string) (*url.URL, error) {
	if trimmed == "" {
		return nil, &ProviderValidationError{Field: field, Message: providerDestinationBlankMessage}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return nil, &ProviderValidationError{Field: field, Message: providerDestinationShapeMessage}
	}
	if strings.Contains(trimmed, "#") {
		return nil, &ProviderValidationError{Field: field, Message: providerDestinationFragmentMessage}
	}
	for key := range parsed.Query() {
		if refusedDestinationQueryKeys[strings.ToLower(strings.TrimSpace(key))] {
			return nil, &ProviderValidationError{Field: field, Message: providerDestinationCredentialQueryMessage}
		}
	}
	return parsed, nil
}

// validateProviderDestination checks the server address of a self-hosted provider when it is saved, using the
// policy the sender applies at dispatch. Structural checks run first and the network check second. It does not use
// normalizeProviderBaseURL, because these addresses may legitimately carry a query string. Every error is a
// *ProviderValidationError on field.
func validateProviderDestination(raw string, policy notifyAddressPolicy, field string) error {
	trimmed := strings.TrimSpace(raw)
	parsed, err := checkDestinationShape(trimmed, field)
	if err != nil {
		return err
	}

	scheme := strings.ToLower(parsed.Scheme)
	httpPossible := policy.envAllowHTTP || policy.privateNetworks
	if scheme != "https" && (scheme != "http" || !httpPossible) {
		// Plain HTTP to a private host fails here only because the opt-in is off. Name the setting.
		if scheme == "http" && isPrivateDisabledDiagnosis(trimmed, policy, providerDestinationNetworkCheck) {
			return &ProviderValidationError{Field: field, Message: privateDestinationDisabledMessage}
		}
		return &ProviderValidationError{Field: field, Message: providerDestinationSchemeMessage}
	}

	if err := providerDestinationNetworkCheck(trimmed, policy); err != nil {
		if isPrivateDisabledDiagnosis(trimmed, policy, providerDestinationNetworkCheck) {
			return &ProviderValidationError{Field: field, Message: privateDestinationDisabledMessage, Err: err}
		}
		if scheme == "http" && !policy.envAllowHTTP {
			// A plain HTTP address that fails the network check is answered with the HTTPS requirement unless plain HTTP is enabled.
			return &ProviderValidationError{Field: field, Message: providerDestinationSchemeMessage, Err: err}
		}
		return &ProviderValidationError{Field: field, Message: providerDestinationRefusedMessage, Err: err}
	}
	return nil
}

// normalizeConfiguredEnum lower-cases and trims a configured value. An empty value means "not set" and is valid.
func normalizeConfiguredEnum(value string, allowed map[string]bool) (string, bool) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" || allowed[normalized] {
		return normalized, true
	}
	return "", false
}

// payloadEnumValid reports whether key is absent, or is a string exactly equal to an allowed value.
func payloadEnumValid(payload map[string]any, key string, allowed map[string]bool) bool {
	raw, present := payload[key]
	if !present {
		return true
	}
	s, isString := raw.(string)
	return isString && allowed[s]
}

// hasNonEmptyStringField reports whether payload holds a non-empty string under key.
func hasNonEmptyStringField(payload map[string]any, key string) bool {
	s, ok := payload[key].(string)
	return ok && s != ""
}

// previewMessageFor builds the notify.Message a preview renders for providerType from the flat preview payload. The
// message fields and the provider-specific Data are the same ones a real dispatch builds.
func previewMessageFor(providerType string, data map[string]any) notify.Message {
	return notify.Message{
		Title:     previewStringField(data, "Title"),
		Body:      previewStringField(data, "Message"),
		EventType: previewStringField(data, "EventType"),
		Data:      notifyMessageDataFor(providerType, data),
	}
}

// previewStringField reads a string value from a preview payload, or "" when it is absent.
func previewStringField(data map[string]any, key string) string {
	s, _ := data[key].(string)
	return s
}

// originChanged reports whether next has a different origin from stored. An identical URL never does; a URL with
// no readable origin always does.
func originChanged(stored, next string) bool {
	if strings.TrimSpace(stored) == strings.TrimSpace(next) {
		return false
	}
	storedOrigin := urlOrigin(stored)
	return storedOrigin == "" || storedOrigin != urlOrigin(next)
}

// urlOrigin returns the canonical origin "scheme://host[:port]" of raw, the way a browser's URL.origin does.
// The scheme and host are lower-cased, an IDN host is converted to its ASCII form, an IPv6 literal is
// canonicalized, and the scheme's default port is dropped. Path, query and fragment are never included.
// It returns "" when raw cannot be parsed or has no host.
func urlOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	hostname := parsed.Hostname()
	if hostname == "" {
		return ""
	}

	var host string
	if strings.Contains(hostname, ":") {
		// A colon can only appear in an IPv6 literal, which is re-bracketed in canonical form.
		addr, parseErr := netip.ParseAddr(hostname)
		if parseErr != nil {
			return ""
		}
		host = "[" + addr.String() + "]"
	} else {
		ascii, idnaErr := idna.Lookup.ToASCII(strings.ToLower(hostname))
		if idnaErr != nil || ascii == "" {
			return ""
		}
		host = ascii
	}

	origin := scheme + "://" + host
	if port := parsed.Port(); port != "" && !isSchemeDefaultPort(scheme, port) {
		origin += ":" + port
	}
	return origin
}

// isSchemeDefaultPort reports whether port is the default for scheme: http, https or one of a direct provider's.
// The port is compared numerically, so "080" matches 80.
func isSchemeDefaultPort(scheme, port string) bool {
	number, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	switch scheme {
	case "http":
		return number == 80
	case "https":
		return number == 443
	}
	for _, direct := range directProviders {
		for _, known := range direct.schemes {
			if known.name == scheme {
				return strconv.Itoa(number) == known.port
			}
		}
	}
	return false
}

// parseTypedServiceConfig decodes a stored typed service config into T. It fails closed on empty or invalid JSON.
// providerType names the provider in the error text.
func parseTypedServiceConfig[T any](raw, providerType string) (T, error) {
	var zero T
	if strings.TrimSpace(raw) == "" {
		return zero, fmt.Errorf("%s service config is empty", providerType)
	}
	var cfg T
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return zero, fmt.Errorf("parse %s service config: %w", providerType, err)
	}
	return cfg, nil
}

// canonicalizeTemplateSelector returns the trimmed, lower-case selector. A blank selector becomes custom when
// there is template text and minimal otherwise. known reports whether the result is a built-in name (minimal,
// detailed or custom). A saved-template ID or any other word is not known. Each caller decides whether that is
// refused. Save refuses an unknown selector on create or when the selection changes (E3.9), unless it is a legacy
// inline selector with text (isLegacyInlineSelector).
func canonicalizeTemplateSelector(selector, customTemplate string) (canonical string, known bool) {
	canonical = strings.ToLower(strings.TrimSpace(selector))
	if canonical == "" {
		canonical = "minimal"
		if strings.TrimSpace(customTemplate) != "" {
			canonical = "custom"
		}
	}
	switch canonical {
	case "minimal", "detailed", "custom":
		return canonical, true
	}
	return canonical, false
}

// hermesUsesCustomTemplate reports whether Hermes's render.SelectTemplate would use the custom template for
// selector/customTemplate: true for any selector other than exactly "minimal" or "detailed" (trimmed,
// case-insensitive) when customTemplate is non-empty. The emptiness test is exact and untrimmed, as in Hermes
// (`if custom == ""`), so a whitespace-only template counts as present; it then fails payload validation.
// Every caller shares this check, so save and send agree on which rows carry a custom payload.
func hermesUsesCustomTemplate(selector, customTemplate string) bool {
	s := strings.ToLower(strings.TrimSpace(selector))
	return s != "minimal" && s != "detailed" && customTemplate != ""
}

// ntfyTopicMessage answers an ntfy provider whose URL gives no usable topic. It never quotes the URL, token or template.
const ntfyTopicMessage = "Server URL must end in the ntfy topic name (letters, digits, - and _, up to 64 characters). If the template sets the topic, the URL must be the server root or end in /"

// ntfyTemplateTopicMessage answers a saved template edit that would leave a linked ntfy provider with no usable topic.
// It is also true when the template sets an invalid topic.
const ntfyTemplateTopicMessage = "This template sets no usable ntfy topic, and the server URL of a linked provider gives none"

// errNtfyTopicUnusable marks the topic refusal in an error chain, so a caller can tell it from a template refusal.
var errNtfyTopicUnusable = errors.New("ntfy provider has no usable topic")

// ntfyTopicRefusalPrefix starts every topic error Hermes's ntfy sender returns: "ntfy topic URL has no topic",
// "ntfy topic is invalid" and the rest. Only the prefix is matched; the rest of each message is never shown.
const ntfyTopicRefusalPrefix = "ntfy topic"

// checkNtfyTopic checks that an ntfy provider gives Hermes a usable topic for at least one of messages, with the
// provider's own URL and resolved template. A template may set the topic only for some event types, so a caller
// passes every real event type (E8.3), or only the test message for Send Test (E8.4). Each message is sent once
// through the capturing transport, so nothing leaves the process and no name is resolved. Hermes decides what a usable
// topic is: a message whose send fails with a topic error gives no topic, and any other outcome counts as usable,
// because the template checks, which run first on every save and send, own those failures. When no message gets a
// usable topic, the error is answered with ntfyTopicMessage on the url field. A saved template that cannot be
// resolved returns that error unchanged, so it keeps its own field. A stored row must be opened first: one that was not is
// errProviderSettingsNotOpened, never a usable topic. messages must not be empty.
func (s *NotificationService) checkNtfyTopic(provider models.NotificationProvider, messages []notify.Message) error {
	resolved, err := s.resolveSavedTemplate(provider)
	if err != nil {
		return err
	}
	w, _ := newPreviewCaptureWrapper()
	sender, err := buildNotifySender(resolved, w)
	if err != nil {
		if errors.Is(err, errProviderSettingsNotOpened) {
			return err
		}
		if isNtfyURLSettingError(err) {
			return ntfyTopicRefusal()
		}
		return nil
	}
	for _, msg := range messages {
		if err := sender.Send(context.Background(), msg); err == nil || !isNtfyTopicFailure(err) {
			return nil
		}
	}
	return ntfyTopicRefusal()
}

// ntfyTopicRefusal is the save, preview and send refusal for an ntfy URL with no usable topic.
func ntfyTopicRefusal() error {
	return &ProviderValidationError{Field: providerURLField, Message: ntfyTopicMessage, Err: errNtfyTopicUnusable}
}

// isNtfyURLSettingError reports whether building the sender refused the ntfy URL. Hermes refuses the URL when the topic
// is missing under a built-in template, or when the URL is not a usable topic address at all, so both are the topic refusal.
func isNtfyURLSettingError(err error) bool {
	var settingErr *notify.SettingError
	return errors.As(err, &settingErr) && settingErr.Provider == "ntfy" && settingErr.Key == "url"
}

// CheckProviderTopic checks the topic of an ntfy form before Preview renders it, with every real event type (E8.2,
// E8.3). A form with no address but with the ID of a stored ntfy provider is checked with the saved address, so a
// preview does not hide a broken one. A form of another type, or one with no address at all, is not checked here.
func (s *NotificationService) CheckProviderTopic(provider models.NotificationProvider) error {
	spec, ok := lookupProviderType(provider.Type)
	if !ok || spec.Type != "ntfy" {
		return nil
	}
	settings, err := formSettings(provider)
	if err != nil {
		return err
	}
	if addressSetting(spec.Type, settings) == "" {
		settings, err = s.savedNtfySettings(provider.ID)
		if err != nil || settings == nil {
			return err
		}
	}
	form := provider
	form.OpenedSettings = settings
	return requestFieldError(spec, provider.Settings == nil, s.checkNtfyTopic(form, realisticProbeMessages(form.Type)))
}

// savedNtfySettings returns the opened settings of a stored ntfy provider. They are nil when there is no
// such provider with an address.
func (s *NotificationService) savedNtfySettings(id string) (map[string]any, error) {
	stored, err := s.savedProvider(id)
	if err != nil || stored == nil || normalizeProviderType(stored.Type) != "ntfy" {
		return nil, err
	}
	opened, err := s.providerWithCredential(*stored)
	if err != nil {
		return nil, err
	}
	if addressSetting(opened.Type, opened.OpenedSettings) == "" {
		return nil, nil
	}
	return opened.OpenedSettings, nil
}

// savedProvider returns the stored provider with this ID, or nil when there is none.
func (s *NotificationService) savedProvider(id string) (*models.NotificationProvider, error) {
	if id == "" {
		return nil, nil
	}
	var stored models.NotificationProvider
	err := s.DB.Where("id = ?", id).First(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load notification provider: %w", err)
	}
	return &stored, nil
}

// isNtfyTopicFailure reports whether a send error is one of Hermes's ntfy topic errors.
func isNtfyTopicFailure(err error) bool {
	return strings.HasPrefix(err.Error(), ntfyTopicRefusalPrefix)
}
