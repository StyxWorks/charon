package services

import (
	"fmt"
	"regexp"
	"slices"
	"sync"

	"github.com/styxworks/charon/backend/internal/logger"
	notify "github.com/styxworks/hermes"
)

// The provider catalogue is built from the descriptions the notification module publishes, plus the small
// policy tables below, which hold what the module cannot know. A type is one of:
//   - dedicated: it has its own Charon screen, storage and send path, and is never drawn from a description;
//   - generated: its form and settings come entirely from its description;
//   - excluded: Charon cannot offer it, for the recorded reason.
//
// The catalogue is the single source of truth for which types Charon accepts, how their settings are stored,
// which address policy they get and which feature flag gates sending to them.

// providerTypeSpec is Charon's policy for one provider type that it can offer. Entries share memory, so treat them as read-only.
type providerTypeSpec struct {
	Type           string
	DisplayName    string
	Categories     []notify.Category
	Dedicated      bool // email, webpush, apprise, pinglet
	SelfHosted     bool // the admin types in the server address; decides the outbound address policy
	JSONTemplates  bool
	FlagKey        string
	DefaultEnabled bool             // used when the flag has no stored setting
	LegacyDetailed bool             // keeps the flat "detailed" payload shape
	Settings       []notify.Setting // offered settings only; empty for dedicated types
	ExactlyOne     [][]string       // offered keys only; empty for dedicated types

	// Dedicated types only.
	HasToken      bool
	TokenOptional bool
	TypedSettings bool
}

type catalogClass string

const (
	classGenerated catalogClass = "generated"
	classDedicated catalogClass = "dedicated"
	classExcluded  catalogClass = "excluded"
)

// settingRole says what a destination setting selects.
type settingRole string

const (
	roleNone settingRole = ""
	// roleAddress can decide which server gets the request or a credential.
	roleAddress settingRole = "address"
	// roleRecipient only selects who receives the message, on a server that another setting or the service decides.
	roleRecipient settingRole = "recipient"
)

// Reasons a setting is not offered.
const (
	hiddenHostProvided   = "supplied by Charon"
	hiddenNeedsHostValue = "needs a value Charon does not supply"
	hiddenTemplate       = "covered by Charon's template controls"
	hiddenPublicAddress  = "overrides the address of a public service"
	hiddenDedicated      = "handled by a dedicated screen"
)

const (
	transportSettingKey      = "transport"
	templateSettingKey       = "template"
	customTemplateSettingKey = "custom_template"
)

// catalogSetting is one described setting with the decision made about it.
type catalogSetting struct {
	Setting      notify.Setting
	Role         settingRole
	HiddenReason string // empty when the setting is offered
}

// catalogRecord is the full classification of one registered type, including what was left out and why.
type catalogRecord struct {
	Entry    providerTypeSpec
	Class    catalogClass
	Reason   string // why the type is excluded
	Settings []catalogSetting
}

// dedicatedCatalogEntries is Charon's own policy for the types with dedicated screens. A description never
// overrides it: Pinglet, for one, stays self-hosted for the address policy.
var dedicatedCatalogEntries = map[string]providerTypeSpec{
	"email":             {FlagKey: FlagEmailServiceEnabled},
	"webpush":           {FlagKey: FlagWebPushServiceEnabled, JSONTemplates: true, LegacyDetailed: true, HasToken: true},
	pingletProviderType: {FlagKey: FlagPingletServiceEnabled, SelfHosted: true, JSONTemplates: true, HasToken: true, TypedSettings: true},
	appriseProviderType: {FlagKey: FlagAppriseServiceEnabled, SelfHosted: true, JSONTemplates: true, HasToken: true, TokenOptional: true, TypedSettings: true},
}

// establishedGeneratedTypes maps the generated types that predate the catalogue to their flag key. They
// start switched on and keep the flat "detailed" payload. An empty key means the type had no flag, so it
// gets the derived one. For Discord that is deliberate: an old, ignored "off" value may still be stored
// under feature.notifications.service.discord.enabled, and must not take effect.
var establishedGeneratedTypes = map[string]string{
	"discord":  "",
	"slack":    FlagSlackServiceEnabled,
	"gotify":   FlagGotifyServiceEnabled,
	"webhook":  FlagWebhookServiceEnabled,
	"telegram": FlagTelegramServiceEnabled,
	"pushover": FlagPushoverServiceEnabled,
	"ntfy":     FlagNtfyServiceEnabled,
}

// reviewedRecipientSettings lists, by "type.key", the destination settings a person has checked to select
// only a recipient. Every other destination setting counts as an address, whatever its input type.
var reviewedRecipientSettings = map[string]bool{
	"telegram.chat_id": true,
	// Selects which application on the server at base_url shows the message. The server itself is base_url.
	"gotify.token":         true,
	"pushover.user_key":    true,
	"matrix.room_id":       true,
	"notifiarr.channel_id": true,
	// The broker is broker_url.
	"mqtt.topic": true,
}

// offerableInputTypes are the input types a generated form can draw.
var offerableInputTypes = map[notify.InputType]bool{
	notify.InputString:    true,
	notify.InputMultiline: true,
	notify.InputURL:       true,
	notify.InputSelect:    true,
	notify.InputList:      true,
	notify.InputNumber:    true,
	notify.InputBool:      true,
}

var settingKeyPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// providerCatalog builds the catalogue on first use, after every provider package has registered itself.
var providerCatalog = sync.OnceValue(func() map[string]providerTypeSpec {
	return catalogEntriesByType(buildProviderCatalog(notify.RegisteredTypes(), notify.Describe))
})

// lookupProviderType returns the policy for a provider type, ignoring case and surrounding space. The legacy
// "generic" alias is not a supported type here; see lookupGeneratedEntry.
func lookupProviderType(providerType string) (providerTypeSpec, bool) {
	entry, ok := providerCatalog()[normalizeProviderType(providerType)]
	return entry, ok
}

// catalogEntriesByType indexes the types Charon can offer and logs each one it cannot.
func catalogEntriesByType(records []catalogRecord) map[string]providerTypeSpec {
	entries := make(map[string]providerTypeSpec, len(records))
	for i := range records {
		record := &records[i]
		if record.Class == classExcluded {
			logger.Log().WithField("provider_type", record.Entry.Type).WithField("reason", record.Reason).
				Info("Notification provider type is not offered")
			continue
		}
		entries[record.Entry.Type] = record.Entry
	}
	return entries
}

// buildProviderCatalog classifies every given type, in order.
func buildProviderCatalog(types []string, describe func(string) (notify.Description, bool)) []catalogRecord {
	records := make([]catalogRecord, 0, len(types))
	for _, providerType := range types {
		description, described := describe(providerType)
		records = append(records, classifyProviderType(normalizeProviderType(providerType), description, described))
	}
	return records
}

// classifyProviderType decides whether and how Charon offers one provider type.
func classifyProviderType(providerType string, description notify.Description, described bool) catalogRecord {
	entry, dedicated := dedicatedCatalogEntries[providerType]
	entry.Type = providerType
	entry.DisplayName = description.DisplayName
	if entry.DisplayName == "" {
		entry.DisplayName = providerType
	}
	entry.Categories = description.Categories

	if dedicated {
		entry.Dedicated = true
		entry.DefaultEnabled = true
		settings := classifySettings(providerType, entry.SelfHosted, description.Settings)
		for i := range settings {
			if settings[i].HiddenReason == "" {
				settings[i].HiddenReason = hiddenDedicated
			}
		}
		return catalogRecord{Entry: entry, Class: classDedicated, Settings: settings}
	}

	flagKey, established := establishedGeneratedTypes[providerType]
	if flagKey == "" {
		flagKey = "feature.notifications.provider_type." + providerType + ".enabled"
	}
	entry.FlagKey = flagKey
	entry.DefaultEnabled = established
	entry.LegacyDetailed = established
	entry.SelfHosted = description.SelfHosted

	settings := classifySettings(providerType, entry.SelfHosted, description.Settings)
	for i := range settings {
		if settings[i].Setting.Key == templateSettingKey {
			entry.JSONTemplates = true
		}
		if settings[i].HiddenReason == "" {
			entry.Settings = append(entry.Settings, settings[i].Setting)
		}
	}
	entry.ExactlyOne = offeredGroups(description.ExactlyOne, entry.Settings)

	record := catalogRecord{Entry: entry, Class: classGenerated, Settings: settings}
	if !described {
		record.Reason = "no description"
	} else {
		record.Reason = exclusionReason(&description, &entry)
	}
	if record.Reason != "" {
		record.Class = classExcluded
	}
	return record
}

// exclusionReason says why a described type cannot be generated, or returns "" if it can.
func exclusionReason(description *notify.Description, entry *providerTypeSpec) string {
	// What Charon supplies to make the connection: the guarded transport, or the guarded dialer of a reviewed
	// direct type, which its description lists as host code.
	guard := transportSettingKey
	_, reviewedDirect := directProviders[entry.Type]
	switch {
	case description.Connection == notify.ConnectionDirect && reviewedDirect:
		guard = dialerSettingKey
	case description.Connection != notify.ConnectionHTTP:
		return fmt.Sprintf("unsupported connection %q", description.Connection)
	case description.HostCode != "":
		return "needs host code"
	}

	usesGuard := false
	for i := range description.Settings {
		setting := &description.Settings[i]
		if !setting.Required || !setting.HostProvided {
			continue
		}
		if setting.Key != guard {
			return fmt.Sprintf("requires host-provided setting %q", setting.Key)
		}
		usesGuard = true
	}
	if !usesGuard {
		return "does not require the guarded " + guard
	}

	for i := range entry.Settings {
		setting := &entry.Settings[i]
		if !offerableInputTypes[setting.Type] {
			return fmt.Sprintf("setting %q has unsupported type %q", setting.Key, setting.Type)
		}
		if !settingKeyPattern.MatchString(setting.Key) {
			return fmt.Sprintf("setting %q has an unsupported key", setting.Key)
		}
	}
	for _, group := range entry.ExactlyOne {
		if len(group) == 0 {
			return "a group of alternative settings has none that can be offered"
		}
	}
	return ""
}

// classifySettings decides the role and visibility of each described setting.
func classifySettings(providerType string, selfHosted bool, settings []notify.Setting) []catalogSetting {
	classified := make([]catalogSetting, 0, len(settings))
	for i := range settings {
		role := roleOfSetting(providerType, &settings[i])
		classified = append(classified, catalogSetting{
			Setting:      settings[i],
			Role:         role,
			HiddenReason: hiddenReason(&settings[i], role, selfHosted),
		})
	}
	return classified
}

// roleOfSetting fails closed: a destination setting is an address until it is reviewed.
func roleOfSetting(providerType string, setting *notify.Setting) settingRole {
	switch {
	case !setting.Destination:
		return roleNone
	case reviewedRecipientSettings[providerType+"."+setting.Key]:
		return roleRecipient
	default:
		return roleAddress
	}
}

// hiddenReason says why a setting is not offered, or returns "" if it is.
func hiddenReason(setting *notify.Setting, role settingRole, selfHosted bool) string {
	switch {
	case setting.HostProvided:
		return hiddenHostProvided
	case setting.Needs != "" && setting.Needs != transportSettingKey:
		return hiddenNeedsHostValue
	case setting.Key == templateSettingKey || setting.Key == customTemplateSettingKey:
		return hiddenTemplate
	case role == roleAddress && !setting.Required && setting.Default != "" && !selfHosted:
		// The credential is sent to this address, and the real service never needs it changed.
		return hiddenPublicAddress
	default:
		return ""
	}
}

// offeredGroups reduces each group of alternatives to its offered keys. A group may end up empty.
func offeredGroups(groups [][]string, offered []notify.Setting) [][]string {
	reduced := make([][]string, 0, len(groups))
	for _, group := range groups {
		keys := make([]string, 0, len(group))
		for _, key := range group {
			if slices.ContainsFunc(offered, func(s notify.Setting) bool { return s.Key == key }) {
				keys = append(keys, key)
			}
		}
		reduced = append(reduced, keys)
	}
	return reduced
}
