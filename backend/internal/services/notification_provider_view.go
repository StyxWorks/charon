package services

import (
	"fmt"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// storedSecretKeys names the secrets a stored row holds in its credential, without opening it.
func storedSecretKeys(spec providerTypeSpec, p models.NotificationProvider) []string {
	if !p.HasStoredToken() {
		return nil
	}
	held := legacyCredentialKeys(spec.Type)
	if p.SettingsVersion != columnSettingsVersion {
		stored, err := parseStoredSettings(p.ServiceConfig)
		if err != nil {
			return nil
		}
		held = stored.SecretKeys
	}
	var keys []string
	for i := range spec.Settings {
		if slices.Contains(held, spec.Settings[i].Key) {
			keys = append(keys, spec.Settings[i].Key)
		}
	}
	return keys
}

// storedSettingsView returns what a response may say about the stored settings of a generated type: the values
// that are not secret, and the keys of the secrets that have a value. It opens nothing. The current description
// decides what is secret, so a value stored before its setting was marked secret is still left out.
func storedSettingsView(spec providerTypeSpec, p models.NotificationProvider) (values map[string]any, secrets []string) {
	readable, err := readProviderSettings(p, "")
	if err != nil {
		readable = nil
	}
	held := storedSecretKeys(spec, p)
	values = make(map[string]any, len(spec.Settings))
	for i := range spec.Settings {
		key := spec.Settings[i].Key
		switch set := settingIsSet(readable, key); {
		case spec.Settings[i].Secret && (set || slices.Contains(held, key)):
			secrets = append(secrets, key)
		case set && !spec.Settings[i].Secret:
			values[key] = readable[key]
		case slices.Contains(held, key):
			// Stored as a secret earlier. Its value stays hidden until it is saved again.
			secrets = append(secrets, key)
		}
	}
	return values, secrets
}

// PresentProvider prepares a stored provider for an API response. It reports which secrets exist and never a
// secret itself. For a generated type the raw columns are emptied, whatever form the row is in: they could hold
// an address that is a secret.
func PresentProvider(p *models.NotificationProvider) {
	p.Token = ""
	p.OpenedSettings, p.Settings, p.StoredSecrets, p.ClearSettings = nil, nil, nil, nil
	spec, generated := lookupGeneratedEntry(p.Type)
	if generated {
		p.Settings, p.StoredSecrets = storedSettingsView(spec, *p)
		p.HasToken = len(p.StoredSecrets) > 0
	} else {
		p.HasToken = p.HasStoredToken()
	}
	if generated || p.SettingsVersion != columnSettingsVersion {
		p.URL, p.LegacyURL, p.ServiceConfig = "", "", ""
	}
}

// ProviderHasDestination reports whether a presented provider has a server address or a recipient stored.
func ProviderHasDestination(p models.NotificationProvider) bool {
	spec, generated := lookupGeneratedEntry(p.Type)
	if !generated {
		return p.URL != ""
	}
	return slices.ContainsFunc(spec.Settings, func(setting notify.Setting) bool {
		return roleOfSetting(spec.Type, &setting) != roleNone && providerHoldsSetting(p, setting.Key)
	})
}

// providerHoldsSetting reports whether a presented provider has a value stored for the setting.
func providerHoldsSetting(p models.NotificationProvider, key string) bool {
	return settingIsSet(p.Settings, key) || slices.Contains(p.StoredSecrets, key)
}

// ProviderConfigured reports whether a stored provider has every value a send needs. It opens nothing. Web Push
// has no destination of its own: it sends to the subscribed devices.
func ProviderConfigured(p models.NotificationProvider) bool {
	spec, generated := lookupGeneratedEntry(p.Type)
	if !generated {
		return normalizeProviderType(p.Type) == "webpush" || strings.TrimSpace(p.URL) != ""
	}
	p.Settings, p.StoredSecrets = storedSettingsView(spec, p)
	for i := range spec.Settings {
		if spec.Settings[i].Required && !providerHoldsSetting(p, spec.Settings[i].Key) {
			return false
		}
	}
	for _, group := range spec.ExactlyOne {
		if !slices.ContainsFunc(group, func(key string) bool { return providerHoldsSetting(p, key) }) {
			return false
		}
	}
	return true
}

// SettingsCarrySecret reports whether settings sent to an endpoint that does not store them hold a secret.
// A server address is let through although it can be a secret: those endpoints never connect to it. For a type
// with no described settings any content counts as a secret, because nothing says what it is.
func SettingsCarrySecret(providerType string, settings map[string]any) bool {
	spec, generated := lookupGeneratedEntry(providerType)
	for key := range settings {
		if !settingIsSet(settings, key) {
			continue
		}
		if !generated {
			return true
		}
		if setting, ok := findSetting(spec, key); ok && setting.Secret && roleOfSetting(spec.Type, setting) != roleAddress {
			return true
		}
	}
	return false
}

// ProviderTypeInfo describes one provider type to the client: enough to list it and draw its form.
type ProviderTypeInfo struct {
	Type              string                `json:"type"`
	DisplayName       string                `json:"display_name"`
	Categories        []string              `json:"categories"`
	Form              string                `json:"form"` // generated or dedicated
	Enabled           bool                  `json:"enabled"`
	SavedCount        int64                 `json:"saved_count"`
	SelfHosted        bool                  `json:"self_hosted"`
	SupportsTemplates bool                  `json:"supports_templates"`
	LegacyDetailed    bool                  `json:"legacy_detailed"`
	Settings          []ProviderSettingInfo `json:"settings"`
	ExactlyOne        [][]string            `json:"exactly_one"`
}

// ProviderSettingInfo describes one offered setting. It never holds a saved value.
type ProviderSettingInfo struct {
	Key         string               `json:"key"`
	Label       string               `json:"label"`
	Type        string               `json:"type"`
	Required    bool                 `json:"required"`
	Secret      bool                 `json:"secret"`
	Destination bool                 `json:"destination"`
	Advanced    bool                 `json:"advanced"`
	Help        string               `json:"help"`
	Example     string               `json:"example"`
	Default     string               `json:"default"`
	Choices     []ProviderChoiceInfo `json:"choices"`
	// Schemes are the URL schemes an address takes, when they are not http and https.
	Schemes []string `json:"schemes,omitempty"`
}

// ProviderChoiceInfo is one value of a select setting.
type ProviderChoiceInfo struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// knownCategories are the categories the client can name. Any other one is reported as categoryOther.
var knownCategories = []notify.Category{
	notify.CategoryPush, notify.CategoryChat, notify.CategoryEmail, notify.CategorySMS, notify.CategoryDevOps,
	notify.CategorySocial, notify.CategoryMedia, notify.CategoryAutomation,
}

const categoryOther = "other"

// ProviderTypes lists every type Charon can offer, by display name, with its switch and how many providers of
// it are saved.
func (s *NotificationService) ProviderTypes() ([]ProviderTypeInfo, error) {
	var rows []struct {
		Type  string
		Count int64
	}
	if err := s.DB.Model(&models.NotificationProvider{}).Select("type, COUNT(*) AS count").Group("type").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("count notification providers: %w", err)
	}
	saved := make(map[string]int64, len(rows))
	for _, row := range rows {
		saved[normalizeProviderType(row.Type)] += row.Count
	}

	types := make([]ProviderTypeInfo, 0, len(providerCatalog()))
	for _, spec := range providerCatalog() {
		info := describeProviderType(spec)
		info.Enabled = s.isDispatchEnabled(spec.Type)
		info.SavedCount = saved[spec.Type]
		types = append(types, info)
	}
	slices.SortFunc(types, func(a, b ProviderTypeInfo) int {
		if order := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); order != 0 {
			return order
		}
		return strings.Compare(a.Type, b.Type)
	})
	return types, nil
}

func describeProviderType(spec providerTypeSpec) ProviderTypeInfo {
	info := ProviderTypeInfo{
		Type:              spec.Type,
		DisplayName:       spec.DisplayName,
		Categories:        make([]string, 0, len(spec.Categories)),
		Form:              string(classGenerated),
		SelfHosted:        spec.SelfHosted,
		SupportsTemplates: spec.JSONTemplates,
		LegacyDetailed:    spec.LegacyDetailed,
		Settings:          make([]ProviderSettingInfo, 0, len(spec.Settings)),
		ExactlyOne:        make([][]string, 0, len(spec.ExactlyOne)),
	}
	if spec.Dedicated {
		info.Form = string(classDedicated)
	}
	for _, category := range spec.Categories {
		name := string(category)
		if !slices.Contains(knownCategories, category) {
			name = categoryOther
		}
		if !slices.Contains(info.Categories, name) {
			info.Categories = append(info.Categories, name)
		}
	}
	if len(info.Categories) == 0 {
		info.Categories = append(info.Categories, categoryOther)
	}
	for i := range spec.Settings {
		setting := describeSetting(&spec.Settings[i])
		if direct, ok := directProviderFor(spec.Type); ok && setting.Key == direct.addressKey {
			setting.Schemes = direct.schemeNames()
		}
		info.Settings = append(info.Settings, setting)
	}
	info.ExactlyOne = append(info.ExactlyOne, spec.ExactlyOne...)
	return info
}

func describeSetting(setting *notify.Setting) ProviderSettingInfo {
	info := ProviderSettingInfo{
		Key:         setting.Key,
		Label:       setting.Label,
		Type:        string(setting.Type),
		Required:    setting.Required,
		Secret:      setting.Secret,
		Destination: setting.Destination,
		Advanced:    setting.Advanced,
		Help:        setting.Help,
		Example:     setting.Example,
		Default:     setting.Default,
		Choices:     make([]ProviderChoiceInfo, 0, len(setting.Choices)),
	}
	for _, choice := range setting.Choices {
		info.Choices = append(info.Choices, ProviderChoiceInfo{Value: choice.Value, Label: choice.Label})
	}
	return info
}
