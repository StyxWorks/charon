package services

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	notify "github.com/styxworks/hermes"
)

// settingFieldPrefix starts the field name of an error about one setting: "settings.<key>".
const settingFieldPrefix = "settings."

// settingError is a refused setting, on the field that names it. message must never hold a value.
func settingError(key, message string) *ProviderValidationError {
	return &ProviderValidationError{Field: settingFieldPrefix + key, Message: message}
}

// normalizeProviderSettings checks the settings a client sent and returns them in one canonical form. Text is
// trimmed unless it may span several lines, lists drop blank items, and numbers must be whole. A blank value
// means unset and is left out. A key the type does not offer is refused, which covers host-provided settings.
// The result uses the types JSON decoding gives, so it compares equal to stored values.
func normalizeProviderSettings(spec providerTypeSpec, raw map[string]any) (map[string]any, error) {
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		if !offersSetting(spec, key) {
			return nil, settingError(key, "This provider type has no such setting")
		}
	}
	normalized := make(map[string]any, len(raw))
	for i := range spec.Settings {
		setting := &spec.Settings[i]
		value, problem := normalizeSettingValue(setting, raw[setting.Key])
		if problem != "" {
			return nil, settingError(setting.Key, problem)
		}
		if value != nil {
			normalized[setting.Key] = value
		}
	}
	return normalized, nil
}

// normalizeSettingValue returns the canonical form of one value, or nil when it is blank. problem is a fixed
// message without the value when it does not fit the setting.
func normalizeSettingValue(setting *notify.Setting, value any) (normalized any, problem string) {
	if value == nil {
		return nil, ""
	}
	switch setting.Type {
	case notify.InputList:
		return normalizeListValue(value)
	case notify.InputNumber:
		return normalizeNumberValue(value)
	case notify.InputBool:
		if on, ok := value.(bool); ok {
			return on, ""
		}
		if isBlankText(value) {
			return nil, ""
		}
		return nil, "This setting must be true or false"
	default:
		return normalizeTextValue(setting, value)
	}
}

func isBlankText(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) == ""
}

func normalizeTextValue(setting *notify.Setting, value any) (normalized any, problem string) {
	text, ok := value.(string)
	if !ok {
		return nil, "This setting must be text"
	}
	if strings.TrimSpace(text) == "" {
		return nil, ""
	}
	if setting.Type != notify.InputMultiline {
		text = strings.TrimSpace(text)
	}
	if setting.Type == notify.InputSelect &&
		!slices.ContainsFunc(setting.Choices, func(c notify.Choice) bool { return c.Value == text }) {
		return nil, "This setting must be one of the listed choices"
	}
	return text, ""
}

func normalizeListValue(value any) (normalized any, problem string) {
	if isBlankText(value) {
		return nil, ""
	}
	var items []any
	switch list := value.(type) {
	case []any:
		items = list
	case []string:
		for _, item := range list {
			items = append(items, item)
		}
	default:
		return nil, "This setting must be a list of texts"
	}
	kept := make([]any, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, "This setting must be a list of texts"
		}
		if text = strings.TrimSpace(text); text != "" {
			kept = append(kept, text)
		}
	}
	if len(kept) == 0 {
		return nil, ""
	}
	return kept, ""
}

// maxWholeNumber is the largest whole number a JSON number holds exactly.
const maxWholeNumber = 1 << 53

func normalizeNumberValue(value any) (normalized any, problem string) {
	if isBlankText(value) {
		return nil, ""
	}
	var number float64
	switch n := value.(type) {
	case float64:
		number = n
	case int:
		number = float64(n)
	case int64:
		number = float64(n)
	default:
		return nil, "This setting must be a whole number"
	}
	if number != math.Trunc(number) || math.Abs(number) > maxWholeNumber {
		return nil, "This setting must be a whole number"
	}
	return number, ""
}

// comparableSettings returns values in canonical form without refusing any. A stored value that no longer fits
// its setting is kept as it is, so a provider with an old invalid value compares equal to itself.
func comparableSettings(spec providerTypeSpec, values map[string]any) map[string]any {
	canonical := make(map[string]any, len(values))
	for i := range spec.Settings {
		key := spec.Settings[i].Key
		value, problem := normalizeSettingValue(&spec.Settings[i], values[key])
		if problem != "" {
			value = values[key]
		}
		if value != nil {
			canonical[key] = value
		}
	}
	return canonical
}

// settingsEqual reports whether two sets of settings mean the same for the type.
func settingsEqual(spec providerTypeSpec, a, b map[string]any) bool {
	return reflect.DeepEqual(comparableSettings(spec, a), comparableSettings(spec, b))
}

// settingIsSet reports whether values holds a value for key that is not blank.
func settingIsSet(values map[string]any, key string) bool {
	value, ok := values[key]
	return ok && value != nil && !isBlankText(value)
}

// findSetting returns the offered setting with this key.
func findSetting(spec providerTypeSpec, key string) (*notify.Setting, bool) {
	for i := range spec.Settings {
		if spec.Settings[i].Key == key {
			return &spec.Settings[i], true
		}
	}
	return nil, false
}

// settingLabel is the name of a setting in a message.
func settingLabel(spec providerTypeSpec, key string) string {
	if setting, ok := findSetting(spec, key); ok && setting.Label != "" {
		return setting.Label
	}
	return key
}

// checkRequiredSettings refuses settings that lack a required one, or that do not hold exactly one setting of
// each group of alternatives.
func checkRequiredSettings(spec providerTypeSpec, values map[string]any) error {
	for i := range spec.Settings {
		setting := &spec.Settings[i]
		if !setting.Required || settingIsSet(values, setting.Key) {
			continue
		}
		if spec.SelfHosted && setting.Type == notify.InputURL && roleOfSetting(spec.Type, setting) == roleAddress {
			return settingError(setting.Key, providerDestinationBlankMessage)
		}
		return settingError(setting.Key, settingLabel(spec, setting.Key)+" is required")
	}
	for _, group := range spec.ExactlyOne {
		set := 0
		labels := make([]string, 0, len(group))
		for _, key := range group {
			if settingIsSet(values, key) {
				set++
			}
			labels = append(labels, settingLabel(spec, key))
		}
		if set != 1 {
			return settingError(group[0], "Fill in exactly one of: "+strings.Join(labels, ", "))
		}
	}
	return nil
}

// exampleSettings returns the settings a preview uses in place of real ones: the example of every setting a
// send needs. Optional settings stay unset, as they do in a real send that does not use them. Examples are
// obviously fake, so a preview reads no credential and names no real server.
func exampleSettings(spec providerTypeSpec) map[string]any {
	examples := make(map[string]any, len(spec.Settings))
	for i := range spec.Settings {
		if spec.Settings[i].Required {
			examples[spec.Settings[i].Key] = exampleValue(&spec.Settings[i])
		}
	}
	for _, group := range spec.ExactlyOne {
		if slices.ContainsFunc(group, func(key string) bool { return settingIsSet(examples, key) }) {
			continue
		}
		if setting, ok := findSetting(spec, group[0]); ok {
			examples[setting.Key] = exampleValue(setting)
		}
	}
	return examples
}

// exampleValue converts a setting's example, which is text, to the type the setting takes.
func exampleValue(setting *notify.Setting) any {
	text := setting.Example
	if text == "" {
		text = setting.Default
	}
	switch setting.Type {
	case notify.InputList:
		return []any{text}
	case notify.InputNumber:
		number, _ := strconv.ParseInt(text, 10, 64)
		return float64(number)
	case notify.InputBool:
		return text == "true"
	case notify.InputSelect:
		if text == "" && len(setting.Choices) > 0 {
			return setting.Choices[0].Value
		}
	}
	if text == "" {
		return "example"
	}
	return text
}

// addressText returns the value that decides where an address setting sends to: the one set, or the default.
func addressText(setting *notify.Setting, values map[string]any) string {
	if settingIsSet(values, setting.Key) {
		return strings.TrimSpace(fmt.Sprint(values[setting.Key]))
	}
	return setting.Default
}
