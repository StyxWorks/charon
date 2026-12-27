package custom

import (
	"strings"
	"testing"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// TestValidationMessages_OmitSubmittedValue covers every rule that inspects a value:
// these messages are returned by the API (GitHub #2491).
func TestValidationMessages_OmitSubmittedValue(t *testing.T) {
	const marker = "s3cr3tMarker"

	// #nosec G101 -- Test fixture with a non-functional credential
	rfc2136 := map[string]string{
		"nameserver": "ns1.example.com", "tsig_key_name": "acme-key", "tsig_key_secret": "c2VjcmV0",
	}
	webhook := map[string]string{
		"create_url": "https://dns.example.com/create", "delete_url": "https://dns.example.com/delete",
	}
	script := map[string]string{"script_path": "/scripts/dns.sh"}

	tests := []struct {
		name     string
		provider dnsprovider.ProviderPlugin
		base     map[string]string
		field    string
		value    string
		want     string
	}{
		{"rfc2136 port", NewRFC2136Provider(), rfc2136, "port", marker, "port must be a number"},
		{"rfc2136 embedded port", NewRFC2136Provider(), rfc2136, "nameserver", "ns1:" + marker, "port must be a number"},
		{"rfc2136 secret", NewRFC2136Provider(), rfc2136, "tsig_key_secret", marker + "!", "tsig_key_secret must be valid base64"},
		{"rfc2136 algorithm", NewRFC2136Provider(), rfc2136, "tsig_algorithm", marker, "tsig_algorithm must be one of"},
		{"manual timeout", NewManualProvider(), nil, "timeout_minutes", marker, "timeout_minutes must be a number"},
		{"manual interval", NewManualProvider(), nil, "polling_interval_seconds", marker, "polling_interval_seconds must be a number"},
		{"script timeout", NewScriptProvider(), script, "timeout_seconds", marker, "timeout_seconds must be a number"},
		{"script path", NewScriptProvider(), script, "script_path", "/etc/" + marker, "script must be in"},
		{"script variables", NewScriptProvider(), script, "env_vars", marker, "expected KEY=VALUE"},
		{"script critical variable", NewScriptProvider(), script, "env_vars", "PATH=" + marker, "cannot override critical environment variable"},
		{"webhook timeout", NewWebhookProvider(), webhook, "timeout_seconds", marker, "timeout_seconds must be a number"},
		{"webhook retries", NewWebhookProvider(), webhook, "retry_count", marker, "retry_count must be a number"},
		{"webhook URL", NewWebhookProvider(), webhook, "create_url", "https://user:" + marker + "/x@dns.example.com", "create_url has invalid URL format"},
		{"webhook URL scheme", NewWebhookProvider(), webhook, "delete_url", marker + "://dns.example.com", "delete_url must use http or https scheme"},
		{"webhook URL credentials", NewWebhookProvider(), webhook, "delete_url", "https://user:" + marker + "@dns.example.com", "delete_url is not allowed"},
		{"webhook TLS option", NewWebhookProvider(), webhook, "insecure_skip_verify", marker, "insecure_skip_verify must be"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			creds := map[string]string{tt.field: tt.value}
			for field, value := range tt.base {
				if field != tt.field {
					creds[field] = value
				}
			}

			err := tt.provider.ValidateCredentials(creds)
			if err == nil {
				t.Fatal("invalid value accepted")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
			if strings.Contains(strings.ToLower(err.Error()), strings.ToLower(marker)) {
				t.Errorf("error repeats the submitted value: %q", err)
			}
		})
	}
}
