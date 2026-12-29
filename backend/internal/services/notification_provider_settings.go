package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/models"
)

// errProviderSettingsNotOpened reports a stored row whose credential was never opened. It is a programming
// error: the caller must pass the row through providerWithCredential first.
var errProviderSettingsNotOpened = errors.New("notification provider settings were read before the stored credential was opened")

// lookupGeneratedEntry returns the catalogue entry of a type whose settings come from its description. The
// "generic" alias resolves to webhook. Dedicated and unknown types return false.
func lookupGeneratedEntry(providerType string) (providerTypeSpec, bool) {
	entry, ok := lookupProviderType(registryTypeForProvider(providerType))
	return entry, ok && !entry.Dedicated
}

// offersSetting reports whether a form drawn from entry has a setting with this key.
func offersSetting(entry providerTypeSpec, key string) bool {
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

// Stored forms of a generated type's settings (NotificationProvider.SettingsVersion).
const (
	// columnSettingsVersion keeps the settings in the url and credential columns.
	columnSettingsVersion = 0
	// sealedSettingsVersion keeps non-secret settings in service_config and secret ones in the credential column.
	sealedSettingsVersion = 1
	// encryptedSettingsVersion is the sealed form of a provider whose messages are end-to-end encrypted.
	// Releases that do not know it send nothing for such a row.
	encryptedSettingsVersion = 2
	// sealedSettingsMarker is the "v" of the sealed JSON object. It tells the object apart from a plain
	// credential that an older version of Charon stored.
	sealedSettingsMarker = 1
)

// storedSettings is the service_config of a generated type. SecretKeys names the settings held in the sealed
// credential, never their values, so they can be reported without decrypting anything.
type storedSettings struct {
	Values     map[string]any `json:"values"`
	SecretKeys []string       `json:"secret_keys"`
}

// sealedSettings is the plaintext of a generated type's credential.
type sealedSettings struct {
	Version  int            `json:"v"`
	Settings map[string]any `json:"settings"`
}

// parseStoredSettings decodes the service_config of a sealed-form row.
func parseStoredSettings(serviceConfig string) (storedSettings, error) {
	var stored storedSettings
	if strings.TrimSpace(serviceConfig) == "" {
		return stored, nil
	}
	if err := json.Unmarshal([]byte(serviceConfig), &stored); err != nil {
		return storedSettings{}, fmt.Errorf("parse stored notification settings: %w", err)
	}
	return stored, nil
}

// parseSealedSettings returns the secret settings in an opened credential. It returns false for a plain credential.
func parseSealedSettings(credential string) (map[string]any, bool) {
	var sealed sealedSettings
	if err := json.Unmarshal([]byte(credential), &sealed); err != nil {
		return nil, false
	}
	return sealed.Settings, sealed.Version == sealedSettingsMarker && sealed.Settings != nil
}

// readProviderSettings returns the settings of a generated type from a stored row and its opened credential. It
// does no I/O and changes nothing. Only offered settings are returned, so a stored value can never override the
// address of a public service.
func readProviderSettings(p models.NotificationProvider, credential string) (map[string]any, error) {
	entry, ok := lookupGeneratedEntry(p.Type)
	if !ok {
		return nil, fmt.Errorf("provider type %q has no generated settings", normalizeProviderType(p.Type))
	}
	switch p.SettingsVersion {
	case columnSettingsVersion:
		return readColumnSettings(p, entry, credential), nil
	case sealedSettingsVersion, encryptedSettingsVersion:
		return readSealedSettings(p, entry, credential)
	default:
		return nil, fmt.Errorf("notification provider settings have unknown version %d", p.SettingsVersion)
	}
}

// readColumnSettings reads a row whose settings are in the url and credential columns. A filled column always
// wins over service_config. No writer fills service_config for these types and the columns are complete without
// it, so content that is not a JSON object is ignored.
func readColumnSettings(p models.NotificationProvider, entry providerTypeSpec, credential string) map[string]any {
	settings := legacyProviderSettings(p.Type, p.URL, credential)

	var stored map[string]any
	if err := json.Unmarshal([]byte(p.ServiceConfig), &stored); err != nil {
		return settings
	}
	for key, value := range stored {
		if offersSetting(entry, key) && settingText(settings, key) == "" {
			settings[key] = value
		}
	}
	return settings
}

// readSealedSettings reads a sealed-form row. An older version of Charon does not know that form: after a
// downgrade it writes a plain url and credential into the same row. Those can only be newer than the sealed
// form, so a filled url and a plain credential win.
func readSealedSettings(p models.NotificationProvider, entry providerTypeSpec, credential string) (map[string]any, error) {
	stored, err := parseStoredSettings(p.ServiceConfig)
	if err != nil {
		return nil, err
	}
	plain := credential
	sealed, isSealed := parseSealedSettings(credential)
	if isSealed {
		plain = ""
	}

	settings := make(map[string]any, len(entry.Settings))
	for i := range entry.Settings {
		key := entry.Settings[i].Key
		if value, ok := stored.Values[key]; ok {
			settings[key] = value
		}
		if value, ok := sealed[key]; ok && isSealed {
			settings[key] = value
		}
	}
	for key, value := range legacyProviderSettings(p.Type, p.URL, plain) {
		if value != "" {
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
	if p.SettingsVersion != columnSettingsVersion || (p.Token == "" && p.HasStoredToken()) {
		return nil, errProviderSettingsNotOpened
	}
	return readProviderSettings(p, p.Token)
}

// sealSettingsIntoColumns writes values into p in the sealed form and empties every column that held them
// before, and marks p with version. Only the current description decides which settings are secret. Values the
// type does not offer, and empty ones, are left out.
func sealSettingsIntoColumns(cipher crypto.VersionedCipher, p *models.NotificationProvider, values map[string]any, version int) error {
	// The secrets of an encrypted provider are never written in clear.
	if version == encryptedSettingsVersion && cipher == nil {
		return noEncryptionKeyError()
	}
	entry, ok := lookupGeneratedEntry(p.Type)
	if !ok {
		return fmt.Errorf("provider type %q has no generated settings", normalizeProviderType(p.Type))
	}
	plain := storedSettings{Values: map[string]any{}, SecretKeys: []string{}}
	secret := sealedSettings{Version: sealedSettingsMarker, Settings: map[string]any{}}
	for i := range entry.Settings {
		key := entry.Settings[i].Key
		value, set := values[key]
		if !set || value == nil || value == "" {
			continue
		}
		if entry.Settings[i].Secret {
			secret.Settings[key] = value
			plain.SecretKeys = append(plain.SecretKeys, key)
		} else {
			plain.Values[key] = value
		}
	}

	serviceConfig, err := json.Marshal(plain)
	if err != nil {
		return fmt.Errorf("encode notification settings: %w", err)
	}
	var credential sealedValue
	if len(secret.Settings) > 0 {
		raw, err := json.Marshal(secret)
		if err != nil {
			return fmt.Errorf("encode secret notification settings: %w", err)
		}
		if credential, err = sealValue(cipher, string(raw)); err != nil {
			return fmt.Errorf("seal notification settings: %w", err)
		}
	}

	p.ServiceConfig = string(serviceConfig)
	p.TokenEnc, p.TokenKeyVersion, p.LegacyToken = credential.Cipher, credential.Version, credential.Legacy
	p.SettingsVersion = version
	p.URL, p.LegacyURL, p.Token = "", "", ""
	return nil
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
