package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
)

// inventedSpec has a setting of every input type, which no real provider has yet.
func inventedSpec() providerTypeSpec {
	return providerTypeSpec{
		Type: "invented",
		Settings: []notify.Setting{
			{Key: "text", Label: "Text", Type: notify.InputString, Required: true, Example: "sample"},
			{Key: "notes", Type: notify.InputMultiline},
			{Key: "level", Type: notify.InputSelect, Choices: []notify.Choice{{Value: "low"}, {Value: "high"}}},
			{Key: "tags", Type: notify.InputList},
			{Key: "count", Type: notify.InputNumber},
			{Key: "loud", Type: notify.InputBool},
			{Key: "user", Label: "User", Type: notify.InputString},
			{Key: "group", Label: "Group", Type: notify.InputString},
		},
		ExactlyOne: [][]string{{"user", "group"}},
	}
}

func TestNormalizeProviderSettings_CanonicalValues(t *testing.T) {
	got, err := normalizeProviderSettings(inventedSpec(), map[string]any{
		"text": "  trimmed ", "notes": " kept\n", "level": "low", "tags": []any{" a ", "", "b"}, "count": float64(3), "loud": false, "user": nil,
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"text": "trimmed", "notes": " kept\n", "level": "low", "tags": []any{"a", "b"}, "count": float64(3), "loud": false,
	}, got)

	got, err = normalizeProviderSettings(inventedSpec(), map[string]any{
		"text": " ", "notes": "\n", "level": "", "tags": []any{" "}, "count": "", "loud": "", "user": "",
	})
	require.NoError(t, err)
	assert.Empty(t, got, "blank means unset for every type")

	got, err = normalizeProviderSettings(inventedSpec(), map[string]any{"tags": []string{"a"}, "count": 4})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"tags": []any{"a"}, "count": float64(4)}, got)
	got, err = normalizeProviderSettings(inventedSpec(), map[string]any{"tags": "", "count": int64(4)})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"count": float64(4)}, got)
}

func TestNormalizeProviderSettings_RefusesTheWrongType(t *testing.T) {
	for name, tt := range map[string]struct {
		key   string
		value any
	}{
		"text from a number":     {"text", 1.0},
		"choice not listed":      {"level", "medium"},
		"list from a text":       {"tags", "a"},
		"list of numbers":        {"tags", []any{1.0}},
		"number from a text":     {"count", "3"},
		"fraction":               {"count", 1.5},
		"number too big to keep": {"count", 1e300},
		"yes for a switch":       {"loud", "yes"},
		"unknown key":            {"nope", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := normalizeProviderSettings(inventedSpec(), map[string]any{tt.key: tt.value})
			requireValidationField(t, err, "settings."+tt.key)
		})
	}
}

func TestSettingsEqual_KeepsAValueThatNoLongerFits(t *testing.T) {
	spec := inventedSpec()
	old := map[string]any{"level": "gone"}
	assert.True(t, settingsEqual(spec, old, map[string]any{"level": "gone", "text": " "}))
	assert.False(t, settingsEqual(spec, old, map[string]any{"level": "low"}))
	assert.True(t, settingsEqual(spec, map[string]any{"count": 3}, map[string]any{"count": 3.0}))
}

func TestCheckRequiredSettings(t *testing.T) {
	spec := inventedSpec()
	err := checkRequiredSettings(spec, map[string]any{"user": "u"})
	requireValidationField(t, err, "settings.text")
	assert.Contains(t, err.Error(), "Text is required")

	for name, values := range map[string]map[string]any{
		"none": {"text": "t"},
		"both": {"text": "t", "user": "u", "group": "g"},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkRequiredSettings(spec, values)
			requireValidationField(t, err, "settings.user")
			assert.Contains(t, err.Error(), "exactly one of: User, Group")
		})
	}
	assert.NoError(t, checkRequiredSettings(spec, map[string]any{"text": "t", "group": "g"}))
}

func TestMergeSettings_SwapsInsideAGroup(t *testing.T) {
	spec := inventedSpec()
	spec.Settings[6].Secret, spec.Settings[7].Secret = true, true
	current := &currentSettings{values: map[string]any{"text": "t", "user": "u"}}
	req := &settingsRequest{replace: true, values: map[string]any{"text": "t", "group": "g"}, clear: []string{"user"}}
	merged, changed, err := mergeSettings(spec, current, req)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, map[string]any{"text": "t", "group": "g"}, merged)
	assert.NoError(t, checkRequiredSettings(spec, merged))
}

func TestExampleSettings_FillsRequiredOnesOfEveryInputType(t *testing.T) {
	spec := inventedSpec()
	assert.Equal(t, map[string]any{"text": "sample", "user": "example"}, exampleSettings(spec))

	for i := range spec.Settings {
		spec.Settings[i].Required = true
	}
	spec.Settings[4].Default = "7"
	examples := exampleSettings(spec)
	assert.Equal(t, "low", examples["level"])
	assert.Equal(t, []any{""}, examples["tags"])
	assert.Equal(t, float64(7), examples["count"])
	assert.Equal(t, false, examples["loud"])
}
