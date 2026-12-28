package caddy

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
)

func TestUsableACMEEmail(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		usable bool
	}{
		{"plain", "admin@example.org", "admin@example.org", true},
		{"spaces around it", " admin@example.org\n", "admin@example.org", true},
		{"plus tag", "admin+tls@example.org", "admin+tls@example.org", true},
		{"empty", "", "", false},
		{"only spaces", "  ", "", false},
		{"no domain", "admin", "", false},
		{"display name", "Admin <admin@example.org>", "", false},
		{"angle brackets", "<admin@example.org>", "", false},
		{"two addresses", "a@example.org,b@example.org", "", false},
		{"placeholder", "{env.HOME}@example.org", "", false},
		{"opening brace", "a{b@example.org", "", false},
		{"closing brace", "a}b@example.org", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, usable := UsableACMEEmail(tt.raw)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.usable, usable)
		})
	}
}

// Each apply says why the certificate authority or the address is not the saved one, without the address.
func TestApplyConfig_EmailWarnings(t *testing.T) {
	const (
		zeroSSLWarning  = "ZeroSSL needs an ACME email"
		unusableWarning = "The saved ACME email cannot be used"
		stagingWarning  = "Staging certificates are in use"
		unusable        = "{secret-part}@example.org"
	)
	tests := []struct {
		name       string
		email      string
		provider   string
		envStaging bool
		want       map[string]int // the number of times two applies log each warning
	}{
		{"usable email", "admin@example.org", "zerossl", true, nil},
		{"usable email with staging", "admin@example.org", "letsencrypt-staging", false, nil},
		{"no email", "", "auto", false, nil},
		{"zerossl without an email", "", "zerossl", false, map[string]int{zeroSSLWarning: 2}},
		{"unusable email", unusable, "auto", false, map[string]int{unusableWarning: 2}},
		{"zerossl with an unusable email", unusable, "zerossl", false, map[string]int{unusableWarning: 2, zeroSSLWarning: 2}},
		{"staging setting", "", "letsencrypt-staging", false, map[string]int{stagingWarning: 1}},
		{"staging from the environment", "", "", true, map[string]int{stagingWarning: 1}},
		{"environment overridden by the setting", "", "letsencrypt-prod", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHARON_ENV", "")
			db := setupTestDB(t)
			for key, value := range map[string]string{"caddy.acme_email": tt.email, "caddy.ssl_provider": tt.provider} {
				if value != "" {
					require.NoError(t, db.Create(&models.Setting{Key: key, Value: value}).Error)
				}
			}
			manager := NewManager(&MockClient{}, db, t.TempDir(), "", tt.envStaging, config.SecurityConfig{})

			logs := captureCaddyLogs(t)
			require.NoError(t, manager.ApplyConfig(context.Background()))
			require.NoError(t, manager.ApplyConfig(context.Background()))
			for _, warning := range []string{zeroSSLWarning, unusableWarning, stagingWarning} {
				require.Equal(t, tt.want[warning], strings.Count(logs.String(), warning), warning)
			}
			require.NotContains(t, logs.String(), "secret-part")
		})
	}
}
