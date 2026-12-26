package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// errProviderSettingsNotOpened reports a stored row whose credential was never opened. It is a programming
// error: the caller must pass the row through providerWithCredential first.
var errProviderSettingsNotOpened = errors.New("notification provider settings were read before the stored credential was opened")

// lookupGeneratedEntry returns the catalogue entry of a type whose settings come from its description. The
// "generic" alias resolves to webhook. Dedicated and unknown types return false.
func lookupGeneratedEntry(providerType string) (catalogEntry, bool) {
	entry, ok := lookupCatalogEntry(registryTypeForProvider(providerType))
	return entry, ok && !entry.Dedicated
}

// offersSetting reports whether a form drawn from entry has a setting with this key.
func offersSetting(entry catalogEntry, key string) bool {
	return slices.ContainsFunc(entry.Settings, func(s notify.Setting) bool { return s.Key == key })
}

// legacyProviderSettings maps the url and token columns of a stored row to the setting keys of its type. Which
// column holds which setting is a fact about how Charon stored providers, so no description can supply it. Slack
// keeps its webhook URL as the credential, and its url column is an unused placeholder. A type that never used
// these columns has no settings here.
func legacyProviderSettings(providerType, url, token string) map[string]any {
	switch registryTypeForProvider(providerType) {
	case "discord":
		return map[string]any{"webhook_url": url}
	case "slack":
		return map[string]any{"webhook_url": token}
	case "gotify":
		return map[string]any{"base_url": url, "token": token}
	case "webhook":
		return map[string]any{"url": url}
	case "telegram":
		return map[string]any{"bot_token": token, "chat_id": url}
	case "pushover":
		return map[string]any{"user_key": url, "api_token": token}
	case "ntfy":
		return map[string]any{"url": url, "token": token}
	default:
		return map[string]any{}
	}
}

// readProviderSettings merges service_config, the given credential and the url column into one settings map. It
// does no I/O and changes nothing. A filled column always wins. From service_config only offered settings are
// taken, so a stored value can never override the address of a public service. No writer fills service_config
// for these types and the columns are complete without it, so content that is not a JSON object is ignored.
func readProviderSettings(p models.NotificationProvider, credential string) (map[string]any, error) {
	entry, ok := lookupGeneratedEntry(p.Type)
	if !ok {
		return nil, fmt.Errorf("provider type %q has no generated settings", normalizeProviderType(p.Type))
	}
	settings := legacyProviderSettings(p.Type, p.URL, credential)

	var stored map[string]any
	if err := json.Unmarshal([]byte(p.ServiceConfig), &stored); err != nil {
		return settings, nil
	}
	for key, value := range stored {
		if offersSetting(entry, key) && settingText(settings, key) == "" {
			settings[key] = value
		}
	}
	return settings, nil
}

// providerSettings returns the settings of a generated provider type, secrets included. Every reader uses it
// instead of the url, token and service_config columns. A row opened by providerWithCredential returns what was
// opened. A form or preview row, which has no stored credential, is read from its own fields. A stored row that
// was not opened is errProviderSettingsNotOpened. Callers must not change the returned map.
func providerSettings(p models.NotificationProvider) (map[string]any, error) {
	if p.OpenedSettings != nil {
		return p.OpenedSettings, nil
	}
	if p.Token == "" && p.HasStoredToken() {
		return nil, errProviderSettingsNotOpened
	}
	return readProviderSettings(p, p.Token)
}

// withRequestSettings returns a copy of a row built from a request, with its settings read from the request alone.
// Any stored credential on it is not opened, so use it only for checks that do not depend on the credential.
func withRequestSettings(p models.NotificationProvider) (models.NotificationProvider, error) {
	settings, err := readProviderSettings(p, p.Token)
	if err != nil {
		return p, err
	}
	p.OpenedSettings = settings
	return p, nil
}

// settingText returns a text setting without surrounding space, or "" when it is missing or not text.
func settingText(settings map[string]any, key string) string {
	text, _ := settings[key].(string)
	return strings.TrimSpace(text)
}

// addressSetting returns the server address among the settings of a generated type, or "" when it has none.
func addressSetting(providerType string, settings map[string]any) string {
	entry, ok := lookupGeneratedEntry(providerType)
	if !ok {
		return ""
	}
	for i := range entry.Settings {
		if roleOfSetting(entry.Type, &entry.Settings[i]) != roleAddress {
			continue
		}
		if address := settingText(settings, entry.Settings[i].Key); address != "" {
			return address
		}
	}
	return ""
}

// requestAddress returns the server address of a generated provider without its credential. It is "" for a type
// whose address is the credential.
func requestAddress(p models.NotificationProvider) string {
	settings, err := readProviderSettings(p, "")
	if err != nil {
		return ""
	}
	return addressSetting(p.Type, settings)
}

// ProviderAddressConfigured reports whether a stored provider has the destination it keeps outside its credential:
// a server address, a chat or a user. It opens nothing. Slack and Web Push keep no such destination.
func ProviderAddressConfigured(p models.NotificationProvider) bool {
	settings, err := readProviderSettings(p, "")
	if err != nil {
		return strings.TrimSpace(p.URL) != ""
	}
	for key := range settings {
		if settingText(settings, key) != "" {
			return true
		}
	}
	return false
}
