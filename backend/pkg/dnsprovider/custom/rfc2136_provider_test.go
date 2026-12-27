package custom

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

func TestNewRFC2136Provider(t *testing.T) {
	provider := NewRFC2136Provider()

	if provider == nil {
		t.Fatal("NewRFC2136Provider() returned nil")
		return
	}

	if provider.propagationTimeout != RFC2136DefaultPropagationTimeout {
		t.Errorf("propagationTimeout = %v, want %v", provider.propagationTimeout, RFC2136DefaultPropagationTimeout)
	}

	if provider.pollingInterval != RFC2136DefaultPollingInterval {
		t.Errorf("pollingInterval = %v, want %v", provider.pollingInterval, RFC2136DefaultPollingInterval)
	}
}

func TestRFC2136Provider_Type(t *testing.T) {
	provider := NewRFC2136Provider()

	if got := provider.Type(); got != "rfc2136" {
		t.Errorf("Type() = %q, want %q", got, "rfc2136")
	}
}

func TestRFC2136Provider_Metadata(t *testing.T) {
	provider := NewRFC2136Provider()
	metadata := provider.Metadata()

	if metadata.Type != "rfc2136" {
		t.Errorf("Metadata().Type = %q, want %q", metadata.Type, "rfc2136")
	}

	if metadata.Name != "RFC 2136 (Dynamic DNS)" {
		t.Errorf("Metadata().Name = %q, want %q", metadata.Name, "RFC 2136 (Dynamic DNS)")
	}

	if metadata.IsBuiltIn {
		t.Error("Metadata().IsBuiltIn = true, want false")
	}

	if metadata.Version != "1.0.0" {
		t.Errorf("Metadata().Version = %q, want %q", metadata.Version, "1.0.0")
	}

	if metadata.InterfaceVersion != dnsprovider.InterfaceVersion {
		t.Errorf("Metadata().InterfaceVersion = %q, want %q", metadata.InterfaceVersion, dnsprovider.InterfaceVersion)
	}

	if metadata.DocumentationURL == "" {
		t.Error("Metadata().DocumentationURL is empty")
	}

	if metadata.Description == "" {
		t.Error("Metadata().Description is empty")
	}
}

func TestRFC2136Provider_InitAndCleanup(t *testing.T) {
	provider := NewRFC2136Provider()

	if err := provider.Init(); err != nil {
		t.Errorf("Init() returned error: %v", err)
	}

	if err := provider.Cleanup(); err != nil {
		t.Errorf("Cleanup() returned error: %v", err)
	}
}

func TestRFC2136Provider_RequiredCredentialFields(t *testing.T) {
	provider := NewRFC2136Provider()
	fields := provider.RequiredCredentialFields()

	expectedFields := map[string]bool{
		"nameserver":      false,
		"tsig_key_name":   false,
		"tsig_key_secret": false,
	}

	if len(fields) != len(expectedFields) {
		t.Errorf("RequiredCredentialFields() returned %d fields, want %d", len(fields), len(expectedFields))
	}

	for _, field := range fields {
		if _, ok := expectedFields[field.Name]; !ok {
			t.Errorf("Unexpected required field: %q", field.Name)
		}
		expectedFields[field.Name] = true

		if field.Label == "" {
			t.Errorf("Field %q has empty label", field.Name)
		}
		if field.Type == "" {
			t.Errorf("Field %q has empty type", field.Name)
		}
	}

	for name, found := range expectedFields {
		if !found {
			t.Errorf("Missing required field: %q", name)
		}
	}
}

func TestRFC2136Provider_OptionalCredentialFields(t *testing.T) {
	provider := NewRFC2136Provider()
	fields := provider.OptionalCredentialFields()

	expectedFields := map[string]bool{
		"port":           false,
		"tsig_algorithm": false,
	}

	if len(fields) != len(expectedFields) {
		t.Errorf("OptionalCredentialFields() returned %d fields, want %d", len(fields), len(expectedFields))
	}

	for _, field := range fields {
		if _, ok := expectedFields[field.Name]; !ok {
			t.Errorf("Unexpected optional field: %q", field.Name)
		}
		expectedFields[field.Name] = true

		if field.Label == "" {
			t.Errorf("Field %q has empty label", field.Name)
		}

		// Verify tsig_algorithm has select options
		if field.Name == "tsig_algorithm" {
			if field.Type != "select" {
				t.Errorf("tsig_algorithm type = %q, want %q", field.Type, "select")
			}
			if len(field.Options) == 0 {
				t.Error("tsig_algorithm has no select options")
			}

			// Verify all valid algorithms are present
			optionValues := make(map[string]bool)
			for _, opt := range field.Options {
				optionValues[opt.Value] = true
			}
			for alg := range ValidTSIGAlgorithms {
				if !optionValues[alg] {
					t.Errorf("Missing algorithm option: %q", alg)
				}
			}
		}
	}

	for name, found := range expectedFields {
		if !found {
			t.Errorf("Missing optional field: %q", name)
		}
	}
}

func TestRFC2136Provider_ValidateCredentials(t *testing.T) {
	provider := NewRFC2136Provider()

	// Valid base64 secret (example)
	// #nosec G101 -- Test fixture with non-functional credential for validation testing
	validSecret := "c2VjcmV0a2V5MTIzNDU2Nzg5MA==" // "secretkey1234567890" in base64

	tests := []struct {
		name    string
		creds   map[string]string
		wantErr bool
		errMsg  string
	}{
		{
			name: "valid credentials with defaults",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key.example.com",
				"tsig_key_secret": validSecret,
			},
			wantErr: false,
		},
		{
			name: "valid credentials with all fields",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key.example.com",
				"tsig_key_secret": validSecret,
				"port":            "5353",
				"tsig_algorithm":  "hmac-sha512",
				"zone":            "example.com",
			},
			wantErr: false,
		},
		{
			name: "valid credentials with uppercase algorithm",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key.example.com",
				"tsig_key_secret": validSecret,
				"tsig_algorithm":  "HMAC-SHA256",
			},
			wantErr: false,
		},
		{
			name: "valid with IP address nameserver",
			creds: map[string]string{
				"nameserver":      "192.168.1.1",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
			},
			wantErr: false,
		},
		{
			name: "valid with whitespace trimming",
			creds: map[string]string{
				"nameserver":      "  ns1.example.com  ",
				"tsig_key_name":   "  acme-key  ",
				"tsig_key_secret": "  " + validSecret + "  ",
			},
			wantErr: false,
		},
		{
			name: "missing nameserver",
			creds: map[string]string{
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
			},
			wantErr: true,
			errMsg:  "nameserver is required",
		},
		{
			name: "empty nameserver",
			creds: map[string]string{
				"nameserver":      "",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
			},
			wantErr: true,
			errMsg:  "nameserver is required",
		},
		{
			name: "whitespace-only nameserver",
			creds: map[string]string{
				"nameserver":      "   ",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
			},
			wantErr: true,
			errMsg:  "nameserver is required",
		},
		{
			name: "missing tsig_key_name",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_secret": validSecret,
			},
			wantErr: true,
			errMsg:  "tsig_key_name is required",
		},
		{
			name: "empty tsig_key_name",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "",
				"tsig_key_secret": validSecret,
			},
			wantErr: true,
			errMsg:  "tsig_key_name is required",
		},
		{
			name: "missing tsig_key_secret",
			creds: map[string]string{
				"nameserver":    "ns1.example.com",
				"tsig_key_name": "acme-key",
			},
			wantErr: true,
			errMsg:  "tsig_key_secret is required",
		},
		{
			name: "empty tsig_key_secret",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": "",
			},
			wantErr: true,
			errMsg:  "tsig_key_secret is required",
		},
		{
			name: "invalid base64 secret",
			creds: map[string]string{ //nolint:gosec // test fixture with intentionally invalid base64
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": "not-valid-base64!!!",
			},
			wantErr: true,
			errMsg:  "tsig_key_secret must be valid base64",
		},
		{
			name: "invalid port - not a number",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"port":            "abc",
			},
			wantErr: true,
			errMsg:  "port must be a number",
		},
		{
			name: "invalid port - too low",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"port":            "0",
			},
			wantErr: true,
			errMsg:  "port must be between",
		},
		{
			name: "invalid port - too high",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"port":            "65536",
			},
			wantErr: true,
			errMsg:  "port must be between",
		},
		{
			name: "invalid algorithm",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"tsig_algorithm":  "invalid-algorithm",
			},
			wantErr: true,
			errMsg:  "tsig_algorithm must be one of",
		},
		{
			name:    "all empty credentials",
			creds:   map[string]string{},
			wantErr: true,
			errMsg:  "nameserver is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := provider.ValidateCredentials(tt.creds)

			if tt.wantErr {
				if err == nil {
					t.Error("ValidateCredentials() expected error but got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("ValidateCredentials() error = %q, want to contain %q", err.Error(), tt.errMsg)
				}
			} else if err != nil {
				t.Errorf("ValidateCredentials() unexpected error: %v", err)
			}
		})
	}
}

func TestRFC2136Provider_TestCredentials(t *testing.T) {
	provider := NewRFC2136Provider()

	// #nosec G101 -- Test fixture with non-functional credential for validation testing
	validSecret := "c2VjcmV0a2V5MTIzNDU2Nzg5MA=="

	// TestCredentials should behave the same as ValidateCredentials
	validCreds := map[string]string{
		"nameserver":      "ns1.example.com",
		"tsig_key_name":   "acme-key",
		"tsig_key_secret": validSecret,
	}

	if err := provider.TestCredentials(validCreds); err != nil {
		t.Errorf("TestCredentials() with valid creds returned error: %v", err)
	}

	invalidCreds := map[string]string{
		"nameserver": "ns1.example.com",
	}

	if err := provider.TestCredentials(invalidCreds); err == nil {
		t.Error("TestCredentials() with invalid creds expected error but got nil")
	}
}

func TestRFC2136Provider_SupportsMultiCredential(t *testing.T) {
	provider := NewRFC2136Provider()

	if !provider.SupportsMultiCredential() {
		t.Error("SupportsMultiCredential() = false, want true")
	}
}

func TestRFC2136Provider_BuildCaddyConfig(t *testing.T) {
	provider := NewRFC2136Provider()

	// #nosec G101 -- Test fixture with non-functional credential for validation testing
	validSecret := "c2VjcmV0a2V5MTIzNDU2Nzg5MA=="

	tests := []struct {
		name     string
		creds    map[string]string
		expected map[string]any
	}{
		{
			name: "minimal config with defaults",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
			},
			expected: map[string]any{
				"name":     "rfc2136",
				"server":   "ns1.example.com:53",
				"key_name": "acme-key",
				"key_alg":  "hmac-sha256",
				"key":      validSecret,
			},
		},
		{
			name: "full config with all options",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"port":            "5353",
				"tsig_algorithm":  "hmac-sha512",
				"zone":            "example.com",
			},
			expected: map[string]any{
				"name":     "rfc2136",
				"server":   "ns1.example.com:5353",
				"key_name": "acme-key",
				"key_alg":  "hmac-sha512",
				"key":      validSecret,
			},
		},
		{
			name: "algorithm normalization to lowercase",
			creds: map[string]string{
				"nameserver":      "ns1.example.com",
				"tsig_key_name":   "acme-key",
				"tsig_key_secret": validSecret,
				"tsig_algorithm":  "HMAC-SHA384",
			},
			expected: map[string]any{
				"name":     "rfc2136",
				"server":   "ns1.example.com:53",
				"key_name": "acme-key",
				"key_alg":  "hmac-sha384",
				"key":      validSecret,
			},
		},
		{
			name: "whitespace trimming",
			creds: map[string]string{
				"nameserver":      "  ns1.example.com  ",
				"tsig_key_name":   "  acme-key  ",
				"tsig_key_secret": "  " + validSecret + "  ",
				"port":            "  5353  ",
				"zone":            "  example.com  ",
			},
			expected: map[string]any{
				"name":     "rfc2136",
				"server":   "ns1.example.com:5353",
				"key_name": "acme-key",
				"key_alg":  "hmac-sha256",
				"key":      validSecret,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := provider.BuildCaddyConfig(tt.creds)

			for key, expectedValue := range tt.expected {
				actualValue, ok := config[key]
				if !ok {
					t.Errorf("BuildCaddyConfig() missing key %q", key)
					continue
				}
				if actualValue != expectedValue {
					t.Errorf("BuildCaddyConfig()[%q] = %v, want %v", key, actualValue, expectedValue)
				}
			}

			// Check no unexpected keys
			for key := range config {
				if _, ok := tt.expected[key]; !ok {
					t.Errorf("BuildCaddyConfig() unexpected key %q", key)
				}
			}
		})
	}
}

func TestRFC2136Provider_BuildCaddyConfigForZone(t *testing.T) {
	provider := NewRFC2136Provider()
	// #nosec G101 -- Test fixture with a non-functional credential
	creds := map[string]string{
		"nameserver":      "ns1.example.com",
		"tsig_key_name":   "acme-key",
		"tsig_key_secret": "c2VjcmV0a2V5MTIzNDU2Nzg5MA==",
		"zone":            "custom.zone.com",
	}

	// The Caddy module has no zone setting (GitHub #2488).
	got := provider.BuildCaddyConfigForZone("example.org", creds)
	if want := provider.BuildCaddyConfig(creds); !reflect.DeepEqual(got, want) {
		t.Errorf("BuildCaddyConfigForZone() = %v, want %v", got, want)
	}
}

func TestRFC2136Provider_ServerAddress(t *testing.T) {
	provider := NewRFC2136Provider()

	tests := []struct {
		name, nameserver, port, want string
	}{
		{"host name, default port", "ns1.example.com", "", "ns1.example.com:53"},
		{"IPv4 with a port", "192.0.2.1", "5353", "192.0.2.1:5353"},
		{"embedded port", "ns1.example.com:5353", "", "ns1.example.com:5353"},
		{"explicit port wins", "ns1.example.com:5353", "8053", "ns1.example.com:8053"},
		{"IPv6", "2001:db8::1", "", "[2001:db8::1]:53"},
		{"IPv6 with a port", "2001:db8::1", "5353", "[2001:db8::1]:5353"},
		{"bracketed IPv6", "[2001:db8::1]", "", "[2001:db8::1]:53"},
		{"bracketed IPv6 with an embedded port", "[2001:db8::1]:5353", "", "[2001:db8::1]:5353"},
		{"trailing colon", "ns1.example.com:", "", "ns1.example.com:53"},
		{"whitespace", "  ns1.example.com:5353 ", " ", "ns1.example.com:5353"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// #nosec G101 -- Test fixture with a non-functional credential
			creds := map[string]string{
				"nameserver": tt.nameserver, "port": tt.port,
				"tsig_key_name": "acme-key", "tsig_key_secret": "c2VjcmV0",
			}
			if got := provider.BuildCaddyConfig(creds)["server"]; got != tt.want {
				t.Errorf("server = %v, want %v", got, tt.want)
			}
			if err := provider.ValidateCredentials(creds); err != nil {
				t.Errorf("ValidateCredentials() refused %q: %v", tt.nameserver, err)
			}
		})
	}
}

func TestRFC2136Provider_RefusesUnusableNameserver(t *testing.T) {
	provider := NewRFC2136Provider()

	for nameserver, want := range map[string]string{
		":53":                   "nameserver is required",
		"ns1.example.com:70000": "port must be between 1 and 65535",
		"ns1.example.com:dns-x": "port must be a number",
	} {
		// #nosec G101 -- Test fixture with a non-functional credential
		err := provider.ValidateCredentials(map[string]string{
			"nameserver": nameserver, "tsig_key_name": "acme-key", "tsig_key_secret": "c2VjcmV0",
		})
		if err == nil || err.Error() != want {
			t.Errorf("nameserver %q: error = %v, want %q", nameserver, err, want)
		}
	}
}

func TestRFC2136Provider_RefusesMD5AndListsAlternatives(t *testing.T) {
	// #nosec G101 -- Test fixture with a non-functional credential
	err := NewRFC2136Provider().ValidateCredentials(map[string]string{
		"nameserver": "ns1.example.com", "tsig_key_name": "acme-key",
		"tsig_key_secret": "c2VjcmV0", "tsig_algorithm": "hmac-md5",
	})
	if err == nil {
		t.Fatal("hmac-md5 accepted")
	}
	if want := "tsig_algorithm must be one of: hmac-sha1, hmac-sha256, hmac-sha384, hmac-sha512"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestRFC2136Provider_PropagationTimeout(t *testing.T) {
	provider := NewRFC2136Provider()

	timeout := provider.PropagationTimeout()

	if timeout != 60*time.Second {
		t.Errorf("PropagationTimeout() = %v, want %v", timeout, 60*time.Second)
	}
}

func TestRFC2136Provider_PollingInterval(t *testing.T) {
	provider := NewRFC2136Provider()

	interval := provider.PollingInterval()

	if interval != 2*time.Second {
		t.Errorf("PollingInterval() = %v, want %v", interval, 2*time.Second)
	}
}

func TestRFC2136Provider_GetAlgorithm(t *testing.T) {
	provider := NewRFC2136Provider()

	tests := []struct {
		name     string
		creds    map[string]string
		expected string
	}{
		{
			name:     "default algorithm when not set",
			creds:    map[string]string{},
			expected: "hmac-sha256",
		},
		{
			name:     "default algorithm when empty",
			creds:    map[string]string{"tsig_algorithm": ""},
			expected: "hmac-sha256",
		},
		{
			name:     "custom algorithm",
			creds:    map[string]string{"tsig_algorithm": "hmac-sha512"},
			expected: "hmac-sha512",
		},
		{
			name:     "uppercase algorithm normalized",
			creds:    map[string]string{"tsig_algorithm": "HMAC-SHA384"},
			expected: "hmac-sha384",
		},
		{
			name:     "algorithm with whitespace",
			creds:    map[string]string{"tsig_algorithm": "  hmac-sha1  "},
			expected: "hmac-sha1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			algorithm := provider.GetAlgorithm(tt.creds)
			if algorithm != tt.expected {
				t.Errorf("GetAlgorithm() = %q, want %q", algorithm, tt.expected)
			}
		})
	}
}

func TestRFC2136Provider_ValidTSIGAlgorithms(t *testing.T) {
	expectedAlgorithms := []string{
		"hmac-sha256",
		"hmac-sha384",
		"hmac-sha512",
		"hmac-sha1",
	}

	for _, alg := range expectedAlgorithms {
		if !ValidTSIGAlgorithms[alg] {
			t.Errorf("ValidTSIGAlgorithms missing %q", alg)
		}
	}

	if len(ValidTSIGAlgorithms) != len(expectedAlgorithms) {
		t.Errorf("ValidTSIGAlgorithms has %d entries, want %d", len(ValidTSIGAlgorithms), len(expectedAlgorithms))
	}
}

func TestRFC2136Provider_ImplementsInterface(t *testing.T) {
	provider := NewRFC2136Provider()

	// Compile-time interface check
	var _ dnsprovider.ProviderPlugin = provider
}
