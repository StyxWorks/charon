package services

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
)

const (
	catalogGoldenPath = "testdata/notification_provider_catalog.json"
	fakeType          = "fakeservice"
)

type goldenCatalogSetting struct {
	Key          string `json:"key"`
	Type         string `json:"type"`
	Offered      bool   `json:"offered"`
	HiddenReason string `json:"hidden_reason,omitempty"`
	Secret       bool   `json:"secret"`
	Required     bool   `json:"required"`
	Destination  bool   `json:"destination"`
	Role         string `json:"role,omitempty"`
	// Default is recorded for address settings only, and is then present even when empty.
	Default    *string  `json:"default,omitempty"`
	FormerKeys []string `json:"former_keys,omitempty"`
}

type goldenCatalogType struct {
	Type           string                 `json:"type"`
	Classification string                 `json:"classification"`
	Reason         string                 `json:"reason,omitempty"`
	SelfHosted     bool                   `json:"self_hosted"`
	Settings       []goldenCatalogSetting `json:"settings"`
}

func renderCatalogGolden(t *testing.T, records []catalogRecord) string {
	t.Helper()
	types := make([]goldenCatalogType, 0, len(records))
	for _, record := range records {
		row := goldenCatalogType{
			Type:           record.Entry.Type,
			Classification: string(record.Class),
			Reason:         record.Reason,
			SelfHosted:     record.Entry.SelfHosted,
			Settings:       make([]goldenCatalogSetting, 0, len(record.Settings)),
		}
		for _, s := range record.Settings {
			setting := goldenCatalogSetting{
				Key:          s.Setting.Key,
				Type:         string(s.Setting.Type),
				Offered:      s.HiddenReason == "",
				HiddenReason: s.HiddenReason,
				Secret:       s.Setting.Secret,
				Required:     s.Setting.Required,
				Destination:  s.Setting.Destination,
				Role:         string(s.Role),
			}
			if s.Role == roleAddress {
				value := s.Setting.Default
				setting.Default = &value
			}
			for _, former := range s.Setting.FormerKeys {
				setting.FormerKeys = append(setting.FormerKeys, former.Key)
			}
			row.Settings = append(row.Settings, setting)
		}
		types = append(types, row)
	}
	raw, err := json.MarshalIndent(types, "", "  ")
	require.NoError(t, err)
	return string(raw) + "\n"
}

// TestProviderCatalog_MatchesGolden stops a module upgrade from silently changing the providers that are on
// by default: whether they are offered, which settings are secret, and where a stored credential can be sent.
// If it fails, review the difference as a security change before regenerating the file with
// CHARON_UPDATE_GOLDEN=1. Providers that start switched off are left out, so a new one needs no change here.
func TestProviderCatalog_MatchesGolden(t *testing.T) {
	records := buildProviderCatalog(notify.RegisteredTypes(), notify.Describe)
	records = slices.DeleteFunc(records, func(r catalogRecord) bool { return !r.Entry.DefaultEnabled })
	got := renderCatalogGolden(t, records)
	if os.Getenv("CHARON_UPDATE_GOLDEN") == "1" {
		require.NoError(t, os.WriteFile(catalogGoldenPath, []byte(got), 0o600))
	}
	want, err := os.ReadFile(catalogGoldenPath)
	require.NoError(t, err)
	require.Equal(t, string(want), got,
		"the provider descriptions changed: review every difference, then regenerate with CHARON_UPDATE_GOLDEN=1")
}

// identifierSettings lists, by "type.key", the settings whose name looks like a credential but that are not one.
var identifierSettings = map[string]bool{
	// The public half of the VAPID key pair, which every subscribing browser is given.
	"webpush.vapid_public_key": true,
}

var credentialKeyPattern = regexp.MustCompile(`key|token|secret|password`)

// TestProviderDescriptions_CredentialsAreSecret covers every provider, including those the golden file leaves
// out: a setting that looks like a credential must be marked secret, so it is sealed and never shown again.
func TestProviderDescriptions_CredentialsAreSecret(t *testing.T) {
	for _, providerType := range notify.RegisteredTypes() {
		description, _ := notify.Describe(providerType)
		for i := range description.Settings {
			setting := &description.Settings[i]
			name := providerType + "." + setting.Key
			if credentialKeyPattern.MatchString(setting.Key) && !identifierSettings[name] {
				assert.True(t, setting.Secret, "%s looks like a credential and is not marked secret", name)
			}
		}
	}
}

func transportSetting() notify.Setting {
	return notify.Setting{Key: "transport", Type: notify.InputObject, Required: true, HostProvided: true}
}

// fakeDescription is a valid generated type with the given settings added after transport.
func fakeDescription(settings ...notify.Setting) notify.Description {
	return notify.Description{
		Name:        fakeType,
		DisplayName: "Fake Service",
		Categories:  []notify.Category{notify.CategoryChat},
		Connection:  notify.ConnectionHTTP,
		Settings:    append([]notify.Setting{transportSetting()}, settings...),
	}
}

func offeredKeys(entry providerTypeSpec) []string {
	keys := make([]string, 0, len(entry.Settings))
	for i := range entry.Settings {
		keys = append(keys, entry.Settings[i].Key)
	}
	return keys
}

func recordedSetting(t *testing.T, record catalogRecord, key string) catalogSetting {
	t.Helper()
	for _, s := range record.Settings {
		if s.Setting.Key == key {
			return s
		}
	}
	require.Failf(t, "setting not recorded", "key %q", key)
	return catalogSetting{}
}

func TestClassifyProviderType_Generated(t *testing.T) {
	description := fakeDescription(
		notify.Setting{Key: "server", Type: notify.InputURL, Required: true, Destination: true},
		notify.Setting{Key: "token", Type: notify.InputString, Secret: true},
		notify.Setting{Key: "template", Type: notify.InputSelect},
		notify.Setting{Key: "custom_template", Type: notify.InputMultiline},
	)
	description.SelfHosted = true

	record := classifyProviderType(fakeType, description, true)

	assert.Equal(t, classGenerated, record.Class)
	assert.Empty(t, record.Reason)
	entry := record.Entry
	assert.Equal(t, fakeType, entry.Type)
	assert.Equal(t, "Fake Service", entry.DisplayName)
	assert.Equal(t, []notify.Category{notify.CategoryChat}, entry.Categories)
	assert.True(t, entry.SelfHosted)
	assert.True(t, entry.JSONTemplates)
	assert.False(t, entry.Dedicated)
	assert.False(t, entry.DefaultEnabled, "a new type arrives switched off")
	assert.False(t, entry.LegacyDetailed)
	assert.Equal(t, "feature.notifications.provider_type.fakeservice.enabled", entry.FlagKey)
	assert.Equal(t, []string{"server", "token"}, offeredKeys(entry))
}

func TestClassifyProviderType_WithoutTemplateSetting(t *testing.T) {
	record := classifyProviderType(fakeType, fakeDescription(), true)
	assert.Equal(t, classGenerated, record.Class)
	assert.False(t, record.Entry.JSONTemplates)
}

func TestClassifyProviderType_Exclusions(t *testing.T) {
	tests := []struct {
		name        string
		undescribed bool
		change      func(*notify.Description)
		reason      string
	}{
		{name: "no description", undescribed: true, reason: "no description"},
		{
			name:   "host connection",
			change: func(d *notify.Description) { d.Connection = notify.ConnectionHost },
			reason: `unsupported connection "host"`,
		},
		{
			name:   "unknown connection",
			change: func(d *notify.Description) { d.Connection = "carrier-pigeon" },
			reason: `unsupported connection "carrier-pigeon"`,
		},
		{
			name:   "direct connection of a type that is not reviewed",
			change: func(d *notify.Description) { d.Connection = notify.ConnectionDirect },
			reason: `unsupported connection "direct"`,
		},
		{
			name:   "host code",
			change: func(d *notify.Description) { d.HostCode = "Implement a Mailer." },
			reason: "needs host code",
		},
		{
			name:   "no transport",
			change: func(d *notify.Description) { d.Settings = nil },
			reason: "does not require the guarded transport",
		},
		{
			name:   "optional transport",
			change: func(d *notify.Description) { d.Settings[0].Required = false },
			reason: "does not require the guarded transport",
		},
		{
			name:   "transport not host provided",
			change: func(d *notify.Description) { d.Settings[0].HostProvided = false },
			reason: "does not require the guarded transport",
		},
		{
			name: "second required host setting",
			change: func(d *notify.Description) {
				d.Settings = append(d.Settings, notify.Setting{Key: "signer", Type: notify.InputObject, Required: true, HostProvided: true})
			},
			reason: `requires host-provided setting "signer"`,
		},
		{
			name: "object input",
			change: func(d *notify.Description) {
				d.Settings = append(d.Settings, notify.Setting{Key: "extra", Type: notify.InputObject})
			},
			reason: `setting "extra" has unsupported type "object"`,
		},
		{
			name: "unknown input",
			change: func(d *notify.Description) {
				d.Settings = append(d.Settings, notify.Setting{Key: "extra", Type: "colour"})
			},
			reason: `setting "extra" has unsupported type "colour"`,
		},
		{
			name: "invalid key",
			change: func(d *notify.Description) {
				d.Settings = append(d.Settings, notify.Setting{Key: "Bad-Key", Type: notify.InputString})
			},
			reason: `setting "Bad-Key" has an unsupported key`,
		},
		{
			name: "exactly one group fully hidden",
			change: func(d *notify.Description) {
				d.Settings = append(d.Settings, notify.Setting{Key: "encrypt", Type: notify.InputBool, Needs: "encryptor"})
				d.ExactlyOne = [][]string{{"encrypt"}}
			},
			reason: "a group of alternative settings has none that can be offered",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			description := fakeDescription()
			if tt.change != nil {
				tt.change(&description)
			}
			if tt.undescribed {
				description = notify.Description{}
			}
			describe := func(string) (notify.Description, bool) { return description, !tt.undescribed }

			records := buildProviderCatalog([]string{fakeType}, describe)

			require.Len(t, records, 1)
			assert.Equal(t, classExcluded, records[0].Class)
			assert.Equal(t, tt.reason, records[0].Reason)
			assert.Equal(t, fakeType, records[0].Entry.Type)
			assert.Empty(t, catalogEntriesByType(records), "an excluded type cannot be looked up")
		})
	}
}

func TestClassifyProviderType_HiddenSettings(t *testing.T) {
	publicOverride := notify.Setting{Key: "base_url", Type: notify.InputURL, Destination: true, Default: "https://api.example.com"}
	required := publicOverride
	required.Required = true
	withoutDefault := publicOverride
	withoutDefault.Default = ""
	notDestination := publicOverride
	notDestination.Destination = false

	tests := []struct {
		name       string
		setting    notify.Setting
		selfHosted bool
		reason     string
	}{
		{"host provided", notify.Setting{Key: "encryptor", Type: notify.InputObject, HostProvided: true}, false, hiddenHostProvided},
		{"needs a host value", notify.Setting{Key: "encrypt", Type: notify.InputBool, Needs: "encryptor"}, false, hiddenNeedsHostValue},
		{"needs transport", notify.Setting{Key: "retry", Type: notify.InputBool, Needs: "transport"}, false, ""},
		{"template", notify.Setting{Key: "template", Type: notify.InputSelect}, false, hiddenTemplate},
		{"custom template", notify.Setting{Key: "custom_template", Type: notify.InputMultiline}, false, hiddenTemplate},
		{"public address override", publicOverride, false, hiddenPublicAddress},
		{"self-hosted address", publicOverride, true, ""},
		{"required address", required, false, ""},
		{"address without default", withoutDefault, false, ""},
		{"not a destination", notDestination, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			description := fakeDescription(tt.setting)
			description.SelfHosted = tt.selfHosted

			record := classifyProviderType(fakeType, description, true)

			require.Equal(t, classGenerated, record.Class)
			assert.Equal(t, tt.reason, recordedSetting(t, record, tt.setting.Key).HiddenReason)
			if tt.reason == "" {
				assert.Equal(t, []string{tt.setting.Key}, offeredKeys(record.Entry))
			} else {
				assert.Empty(t, record.Entry.Settings)
			}
		})
	}
}

func TestClassifyProviderType_ExactlyOneKeepsOfferedKeys(t *testing.T) {
	description := fakeDescription(
		notify.Setting{Key: "user", Type: notify.InputString},
		notify.Setting{Key: "group", Type: notify.InputString},
		notify.Setting{Key: "signed", Type: notify.InputBool, Needs: "signer"},
	)
	description.ExactlyOne = [][]string{{"user", "signed", "group"}}

	record := classifyProviderType(fakeType, description, true)

	require.Equal(t, classGenerated, record.Class)
	assert.Equal(t, [][]string{{"user", "group"}}, record.Entry.ExactlyOne)
}

// TestClassifyProviderType_DedicatedNeverGenerated: whatever a description claims, the types with their
// own screens keep them, and keep Charon's policy.
func TestClassifyProviderType_DedicatedNeverGenerated(t *testing.T) {
	for _, providerType := range []string{"email", "webpush", "apprise", "pinglet"} {
		for _, described := range []bool{true, false} {
			description := notify.Description{}
			if described {
				description = fakeDescription(notify.Setting{Key: "server", Type: notify.InputURL, Required: true, Destination: true})
				description.Name = providerType
			}
			for _, selfHosted := range []bool{true, false} {
				description.SelfHosted = selfHosted

				record := classifyProviderType(providerType, description, described)

				assert.Equal(t, classDedicated, record.Class, providerType)
				assert.True(t, record.Entry.Dedicated, providerType)
				assert.Empty(t, record.Entry.Settings, providerType)
				assert.Empty(t, record.Entry.ExactlyOne, providerType)
				assert.NotEmpty(t, record.Entry.DisplayName, providerType)
				assert.Equal(t, dedicatedCatalogEntries[providerType].SelfHosted, record.Entry.SelfHosted, "%s keeps Charon's address policy", providerType)
				for _, s := range record.Settings {
					assert.NotEmpty(t, s.HiddenReason, "%s.%s", providerType, s.Setting.Key)
				}
			}
		}
	}
}

func TestSettingRole(t *testing.T) {
	tests := []struct {
		name         string
		providerType string
		setting      notify.Setting
		want         settingRole
	}{
		{"not a destination", fakeType, notify.Setting{Key: "server", Type: notify.InputURL}, roleNone},
		{"url destination", fakeType, notify.Setting{Key: "server", Type: notify.InputURL, Destination: true}, roleAddress},
		{"unreviewed text destination", fakeType, notify.Setting{Key: "region", Type: notify.InputString, Destination: true}, roleAddress},
		{"unreviewed select destination", fakeType, notify.Setting{Key: "region", Type: notify.InputSelect, Destination: true}, roleAddress},
		{"telegram chat", "telegram", notify.Setting{Key: "chat_id", Destination: true}, roleRecipient},
		{"gotify application token", "gotify", notify.Setting{Key: "token", Secret: true, Destination: true}, roleRecipient},
		{"pushover user", "pushover", notify.Setting{Key: "user_key", Destination: true}, roleRecipient},
		{"matrix room", "matrix", notify.Setting{Key: "room_id", Destination: true}, roleRecipient},
		{"mqtt topic", "mqtt", notify.Setting{Key: "topic", Destination: true}, roleRecipient},
		{"notifiarr channel", "notifiarr", notify.Setting{Key: "channel_id", Destination: true}, roleRecipient},
		{"reviewed key on another type", fakeType, notify.Setting{Key: "chat_id", Destination: true}, roleAddress},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, roleOfSetting(tt.providerType, &tt.setting))
		})
	}
}

// TestClassifyProviderType_UnreviewedDestinationIsHiddenLikeAnAddress checks that the fail-closed role
// also drives which settings are offered.
func TestClassifyProviderType_UnreviewedDestinationIsHiddenLikeAnAddress(t *testing.T) {
	record := classifyProviderType(fakeType, fakeDescription(
		notify.Setting{Key: "region", Type: notify.InputSelect, Destination: true, Default: "eu"},
	), true)
	assert.Equal(t, hiddenPublicAddress, recordedSetting(t, record, "region").HiddenReason)
}

func TestLookupProviderType_Catalogue(t *testing.T) {
	for _, raw := range []string{"gotify", "Gotify", " ntfy ", "\tslack\n", "EMAIL"} {
		entry, ok := lookupProviderType(raw)
		assert.True(t, ok, "lookupProviderType(%q)", raw)
		assert.Equal(t, normalizeProviderType(raw), entry.Type)
	}
	for _, raw := range []string{"", "generic", "unknown"} {
		entry, ok := lookupProviderType(raw)
		assert.False(t, ok, "lookupProviderType(%q)", raw)
		assert.Empty(t, entry)
	}
	for _, providerType := range []string{"matrix", "notifiarr"} {
		entry, ok := lookupProviderType(providerType)
		require.True(t, ok, providerType)
		assert.False(t, entry.DefaultEnabled, providerType)
		assert.False(t, entry.LegacyDetailed, providerType)
		assert.Equal(t, "feature.notifications.provider_type."+providerType+".enabled", entry.FlagKey)
	}
}
