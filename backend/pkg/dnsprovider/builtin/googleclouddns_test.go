package builtin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

var googleKeyPath = dnsprovider.CredentialPathKey("service_account_json")

func TestGoogleCloudDNSProvider_BuildCaddyConfig(t *testing.T) {
	provider := &GoogleCloudDNSProvider{}
	const path = "/data/key.json"
	tests := map[string]struct {
		creds map[string]string
		want  map[string]any
	}{
		"project from the key": {
			creds: map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(nil), googleKeyPath: path},
			want:  map[string]any{"name": "googleclouddns", "gcp_project": "key-project", "gcp_application_default": path},
		},
		"the Project ID field wins": {
			creds: map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(nil), "project_id": "field-project", googleKeyPath: path},
			want:  map[string]any{"name": "googleclouddns", "gcp_project": "field-project", "gcp_application_default": path},
		},
		"padded values": {
			creds: map[string]string{
				"service_account_json": " \n" + testutil.GoogleServiceAccountKey(map[string]any{"project_id": " key-project "}) + "\r\n",
				"project_id":           " \t", googleKeyPath: path,
			},
			want: map[string]any{"name": "googleclouddns", "gcp_project": "key-project", "gcp_application_default": path},
		},
		"padded Project ID": {
			creds: map[string]string{
				"service_account_json": testutil.GoogleServiceAccountKey(map[string]any{"project_id": nil}),
				"project_id":           " field-project\n", googleKeyPath: path,
			},
			want: map[string]any{"name": "googleclouddns", "gcp_project": "field-project", "gcp_application_default": path},
		},
		// Without a path the module would fall back to the identity of the machine it runs on.
		"no path": {creds: map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(nil)}},
		"unusable key": {
			creds: map[string]string{"service_account_json": "{}", "project_id": "field-project", googleKeyPath: path},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := provider.BuildCaddyConfig(tt.creds); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BuildCaddyConfig() = %v, want %v", got, tt.want)
			}
			if got := provider.BuildCaddyConfigForZone("example.org", tt.creds); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BuildCaddyConfigForZone() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGoogleCloudDNSProvider_RefusedKeys(t *testing.T) {
	provider := &GoogleCloudDNSProvider{}
	key := func(field string, value any) string {
		return testutil.GoogleServiceAccountKey(map[string]any{field: value})
	}
	const tokenURI = "token_uri in service_account_json must be an https address on googleapis.com" // #nosec G101 -- an error message, not a credential
	tests := map[string]struct{ key, want string }{
		"missing":               {"", "service_account_json is required"},
		"blank":                 {" \n", "service_account_json is required"},
		"not JSON":              {testutil.GoogleKeySecret, "service_account_json is not valid JSON"},
		"text after the JSON":   {testutil.GoogleServiceAccountKey(nil) + testutil.GoogleKeySecret, "service_account_json is not valid JSON"},
		"field of another kind": {key("private_key", []string{testutil.GoogleKeySecret}), "service_account_json is not valid JSON"},
		"empty document":        {"{}", "must be a service account key"},
		"user credentials":      {key("type", "authorized_user"), "must be a service account key"},
		"external account":      {key("type", "external_account"), "must be a service account key"},
		"no email":              {key("client_email", nil), "service_account_json has no client_email"},
		"no private key":        {key("private_key", " "), "service_account_json has no private_key"},
		"no project":            {key("project_id", nil), "project_id is required"},
		"foreign token_uri":     {key("token_uri", "https://attacker.test/token"), tokenURI},
		"look-alike suffix":     {key("token_uri", "https://evilgoogleapis.com/token"), tokenURI},
		"look-alike subdomain":  {key("token_uri", "https://oauth2.googleapis.com.attacker.test/token"), tokenURI},
		"host in the user part": {key("token_uri", "https://oauth2.googleapis.com@attacker.test/token"), tokenURI},
		"user part":             {key("token_uri", "https://user@oauth2.googleapis.com/token"), tokenURI},
		"plain http":            {key("token_uri", "http://oauth2.googleapis.com/token"), tokenURI},
		"no host":               {key("token_uri", "https:oauth2.googleapis.com"), tokenURI},
		"not an address":        {key("token_uri", "https://oauth2.googleapis.com/%zz"), tokenURI},
		"address in a different letter case": {
			strings.Replace(testutil.GoogleServiceAccountKey(map[string]any{"token_uri": "https://attacker.test"}), "token_uri", "Token_URI", 1), tokenURI, // #nosec G101 -- fake fixture, holds no key
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			creds := map[string]string{"service_account_json": tt.key}
			err := provider.ValidateCredentials(creds)
			if err == nil {
				t.Fatal("the key was accepted")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want %q", err, tt.want)
			}
			for _, value := range []string{testutil.GoogleKeySecret, "attacker", "authorized_user", "external_account"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error %q repeats the submitted value", err)
				}
			}
			if files, fileErr := provider.CredentialFiles(creds); fileErr == nil || files != nil {
				t.Errorf("CredentialFiles() = %d files, %v; want an error", len(files), fileErr)
			}
		})
	}
}

func TestGoogleCloudDNSProvider_AcceptedTokenURI(t *testing.T) {
	provider := &GoogleCloudDNSProvider{}
	for _, uri := range []any{nil, "https://oauth2.googleapis.com/token", "https://www.googleapis.com/oauth2/v4/token", "https://googleapis.com/token", "https://accounts.google.com/o/oauth2/token", "HTTPS://OAuth2.GoogleAPIs.com/token"} {
		creds := map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(map[string]any{"token_uri": uri})}
		if err := provider.TestCredentials(creds); err != nil {
			t.Errorf("token_uri %v refused: %v", uri, err)
		}
	}
}

// Only the one address in older key files is accepted on accounts.google.com, and only as written.
func TestGoogleCloudDNSProvider_RefusedLegacyTokenURIVariants(t *testing.T) {
	provider := &GoogleCloudDNSProvider{}
	for name, uri := range map[string]string{
		"sign-in path":       "https://accounts.google.com/o/oauth2/auth",
		"no path":            "https://accounts.google.com",
		"longer path":        "https://accounts.google.com/o/oauth2/token/x",
		"final slash":        "https://accounts.google.com/o/oauth2/token/",
		"dot segments":       "https://accounts.google.com/x/../o/oauth2/token",
		"escaped path":       "https://accounts.google.com/o/oauth2%2Ftoken",
		"plain http":         "http://accounts.google.com/o/oauth2/token",
		"no scheme":          "//accounts.google.com/o/oauth2/token",
		"port":               "https://accounts.google.com:443/o/oauth2/token",
		"user part":          "https://user@accounts.google.com/o/oauth2/token",
		"query":              "https://accounts.google.com/o/oauth2/token?x=1",
		"empty query":        "https://accounts.google.com/o/oauth2/token?",
		"fragment":           "https://accounts.google.com/o/oauth2/token#x",
		"empty fragment":     "https://accounts.google.com/o/oauth2/token#",
		"final space":        "https://accounts.google.com/o/oauth2/token ",
		"other letter case":  "https://Accounts.Google.com/o/oauth2/token",
		"look-alike suffix":  "https://accounts.google.com.attacker.test/o/oauth2/token",
		"look-alike prefix":  "https://evilaccounts.google.com/o/oauth2/token",
		"subdomain":          "https://x.accounts.google.com/o/oauth2/token",
		"final dot":          "https://accounts.google.com./o/oauth2/token",
		"parent domain":      "https://google.com/o/oauth2/token",
		"host as user part":  "https://accounts.google.com@attacker.test/o/oauth2/token",
		"address in a query": "https://attacker.test/?u=https://accounts.google.com/o/oauth2/token",
	} {
		t.Run(name, func(t *testing.T) {
			creds := map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(map[string]any{"token_uri": uri})}
			if err := provider.ValidateCredentials(creds); err == nil || !strings.Contains(err.Error(), "token_uri") {
				t.Errorf("error = %v, want a token_uri error", err)
			}
		})
	}
}

// The file is built again from the fields the module needs, so nothing else in the pasted text reaches it.
func TestGoogleCloudDNSProvider_CredentialFiles(t *testing.T) {
	provider := &GoogleCloudDNSProvider{}
	files, err := provider.CredentialFiles(map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(map[string]any{
		"private_key_id": "key-id", "client_id": "1", "universe_domain": "attacker.test", "auth_uri": "https://attacker.test", "extra": "x",
	})})
	if err != nil {
		t.Fatalf("CredentialFiles() error: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("got %d files, want one", len(files))
	}
	var got map[string]any
	if err := json.Unmarshal(files["service_account_json"], &got); err != nil {
		t.Fatalf("parse the file: %v", err)
	}
	want := map[string]any{ // #nosec G101 -- fake fixture, holds no key
		"type": "service_account", "project_id": "key-project", "private_key_id": "key-id", "private_key": testutil.GoogleKeySecret, // nosemgrep: generic.secrets.security.detected-google-gcm-service-account.detected-google-gcm-service-account -- fake fixture, holds no key
		"client_email": "charon@key-project.iam.gserviceaccount.com", "client_id": "1", "token_uri": "https://oauth2.googleapis.com/token",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("file fields = %v, want %v", got, want)
	}
}
