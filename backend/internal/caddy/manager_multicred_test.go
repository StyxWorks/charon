package caddy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestExtractBaseDomain tests the domain extraction logic
func TestExtractBaseDomain(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "wildcard domain",
			input:    "*.example.com",
			expected: "example.com",
		},
		{
			name:     "normal domain",
			input:    "example.com",
			expected: "example.com",
		},
		{
			name:     "multiple domains",
			input:    "*.example.com,example.com",
			expected: "example.com",
		},
		{
			name:     "empty",
			input:    "",
			expected: "",
		},
		{
			name:     "with spaces",
			input:    "  *.example.com  ",
			expected: "example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractBaseDomain(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestMatchesZoneFilter tests the zone matching logic
func TestMatchesZoneFilter(t *testing.T) {
	tests := []struct {
		name       string
		zoneFilter string
		domain     string
		exactOnly  bool
		expected   bool
	}{
		{
			name:       "exact match",
			zoneFilter: "example.com",
			domain:     "example.com",
			exactOnly:  true,
			expected:   true,
		},
		{
			name:       "exact match (not exact only)",
			zoneFilter: "example.com",
			domain:     "example.com",
			exactOnly:  false,
			expected:   true,
		},
		{
			name:       "wildcard match",
			zoneFilter: "*.example.com",
			domain:     "app.example.com",
			exactOnly:  false,
			expected:   true,
		},
		{
			name:       "wildcard no match (exact only)",
			zoneFilter: "*.example.com",
			domain:     "app.example.com",
			exactOnly:  true,
			expected:   false,
		},
		{
			name:       "wildcard base domain match",
			zoneFilter: "*.example.com",
			domain:     "example.com",
			exactOnly:  false,
			expected:   true,
		},
		{
			name:       "no match",
			zoneFilter: "example.com",
			domain:     "other.com",
			exactOnly:  false,
			expected:   false,
		},
		{
			name:       "comma-separated zones",
			zoneFilter: "example.com,example.org",
			domain:     "example.org",
			exactOnly:  true,
			expected:   true,
		},
		{
			name:       "empty filter",
			zoneFilter: "",
			domain:     "example.com",
			exactOnly:  false,
			expected:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := matchesZoneFilter(tt.zoneFilter, tt.domain, tt.exactOnly)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestExtractBaseDomain_EmptyAfterSplit tests edge case where split results in empty string
func TestExtractBaseDomain_EmptyAfterSplit(t *testing.T) {
	result := extractBaseDomain("  ,  ,  ")
	assert.Equal(t, "", result, "Should return empty string for whitespace-only comma-separated input")
}

// TestMatchesZoneFilter_WhitespaceInFilter tests zone filter with extra whitespace
func TestMatchesZoneFilter_WhitespaceInFilter(t *testing.T) {
	assert.True(t, matchesZoneFilter("  example.com  ,  example.org  ", "example.org", true))
	assert.False(t, matchesZoneFilter("  example.com  ", "other.com", true))
}

// TestMatchesZoneFilter_CaseInsensitive tests case-insensitive matching
func TestMatchesZoneFilter_CaseInsensitive(t *testing.T) {
	assert.True(t, matchesZoneFilter("Example.COM", "example.com", true))
	assert.True(t, matchesZoneFilter("*.Example.COM", "app.example.com", false))
}
