package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// These tests pin how the save check treats each template selector today. Apprise canonicalises the selector
// and refuses an unknown one. The other types keep the selector as given, accept unknown selectors and saved
// template IDs, and check only a custom template.

const (
	selectorTestSavedTemplateID = "3f2c1a9e-7b4d-4c1e-9a8f-2d6b5e4c3a10"
	selectorTestBodyText        = `{"body": {{toJSON .Message}}}`
	// selectorTestAllTypesText carries the field each non-Apprise sender needs, so the save check accepts it for each.
	selectorTestAllTypesText = `{"content": {{toJSON .Message}}, "message": {{toJSON .Message}}, "text": {{toJSON .Message}}}`
	selectorTestPingletText  = `{"message": {{toJSON .Message}}, "priority": "normal", "level": "info"}`
)

type selectorTestCase struct {
	name     string
	selector string
	hasText  bool
}

var selectorTestCases = []selectorTestCase{
	{"blank without text", "", false},
	{"blank with text", "", true},
	{"minimal without text", "minimal", false},
	{"minimal with text", "minimal", true},
	{"detailed without text", "detailed", false},
	{"detailed with text", "detailed", true},
	{"custom without text", "custom", false},
	{"custom with text", "custom", true},
	{"unknown without text", "bogus", false},
	{"unknown with text", "bogus", true},
	{"saved template without text", selectorTestSavedTemplateID, false},
	{"saved template with text", selectorTestSavedTemplateID, true},
}

// selectorTestProvider builds a provider of the given type with the selector and, when asked, template text
// that the type accepts as a custom template.
func selectorTestProvider(providerType string, c selectorTestCase) models.NotificationProvider {
	provider := models.NotificationProvider{Type: providerType, Template: c.selector}
	if c.hasText {
		switch providerType {
		case pingletProviderType:
			provider.Config = selectorTestPingletText
		case appriseProviderType:
			provider.Config = selectorTestBodyText
		default:
			provider.Config = selectorTestAllTypesText
		}
	}
	return provider
}

func TestTemplateSelector_AppriseCurrentBehaviour(t *testing.T) {
	cases := []struct {
		selectorTestCase
		wantTemplate string
		wantField    string // empty when the save check passes
	}{
		{selectorTestCase{"blank without text", "", false}, "minimal", ""},
		{selectorTestCase{"blank with text", "", true}, "custom", ""},
		{selectorTestCase{"minimal without text", "minimal", false}, "minimal", ""},
		{selectorTestCase{"minimal with text", "minimal", true}, "minimal", ""},
		{selectorTestCase{"detailed without text", "detailed", false}, "detailed", ""},
		{selectorTestCase{"detailed with text", "detailed", true}, "detailed", ""},
		{selectorTestCase{"custom without text", "custom", false}, "custom", "config"},
		{selectorTestCase{"custom with text", "custom", true}, "custom", ""},
		{selectorTestCase{"unknown without text", "bogus", false}, "", "template"},
		{selectorTestCase{"unknown with text", "bogus", true}, "", "template"},
		{selectorTestCase{"saved template without text", selectorTestSavedTemplateID, false}, "", "template"},
		{selectorTestCase{"saved template with text", selectorTestSavedTemplateID, true}, "", "template"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := selectorTestProvider(appriseProviderType, tc.selectorTestCase)
			err := validateCustomProviderTemplate(&provider, nil)
			if tc.wantField == "" {
				require.NoError(t, err)
				assert.Equal(t, tc.wantTemplate, provider.Template)
				return
			}
			requireValidationField(t, err, tc.wantField)
		})
	}
}

// Other types never canonicalise the selector, so the stored value is what the caller sent. Only a pinglet
// custom template without text is refused, because Pinglet needs a message.
func TestTemplateSelector_OtherTypesKeepTheSelectorAsGiven(t *testing.T) {
	for _, providerType := range []string{"webhook", "ntfy", "discord", pingletProviderType} {
		for _, c := range selectorTestCases {
			t.Run(providerType+" "+c.name, func(t *testing.T) {
				provider := selectorTestProvider(providerType, c)
				err := validateCustomProviderTemplate(&provider, nil)

				assert.Equal(t, c.selector, provider.Template)
				if providerType == pingletProviderType && c.selector == "custom" && !c.hasText {
					requireValidationField(t, err, "config")
					return
				}
				require.NoError(t, err)
			})
		}
	}
}

func TestTemplateSelector_UnparseableCustomTextIsRefused(t *testing.T) {
	for _, providerType := range []string{appriseProviderType, "webhook"} {
		t.Run(providerType, func(t *testing.T) {
			provider := models.NotificationProvider{Type: providerType, Template: "custom", Config: `{"body": {{toJSON .Message}`}
			require.Error(t, validateCustomProviderTemplate(&provider, nil))
		})
	}
}

func TestCanonicalizeTemplateSelector(t *testing.T) {
	cases := []struct {
		name, selector, text, want string
		known                      bool
	}{
		{"blank without text", "", "", "minimal", true},
		{"blank whitespace text counts as none", "  ", "   ", "minimal", true},
		{"blank with text", "", `{"body":"x"}`, "custom", true},
		{"upper case and padding", " DETAILED ", "", "detailed", true},
		{"unknown word", "bogus", "", "bogus", false},
		{"saved template ID", selectorTestSavedTemplateID, "", selectorTestSavedTemplateID, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, known := canonicalizeTemplateSelector(tc.selector, tc.text)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.known, known)
		})
	}
}
