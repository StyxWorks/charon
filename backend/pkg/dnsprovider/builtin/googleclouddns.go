package builtin

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// GoogleCloudDNSProvider implements the ProviderPlugin interface for Google Cloud DNS.
type GoogleCloudDNSProvider struct{}

func (p *GoogleCloudDNSProvider) Type() string {
	return "googleclouddns"
}

func (p *GoogleCloudDNSProvider) Metadata() dnsprovider.ProviderMetadata {
	return dnsprovider.ProviderMetadata{
		Type:             "googleclouddns",
		Name:             "Google Cloud DNS",
		Description:      "Google Cloud DNS with service account credentials",
		DocumentationURL: "https://cloud.google.com/dns/docs",
		IsBuiltIn:        true,
		Version:          "1.0.0",
	}
}

func (p *GoogleCloudDNSProvider) Init() error {
	return nil
}

func (p *GoogleCloudDNSProvider) Cleanup() error {
	return nil
}

func (p *GoogleCloudDNSProvider) RequiredCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{
		{
			Name:        googleKeyField,
			Label:       "Service Account JSON",
			Type:        "textarea",
			Placeholder: "Paste your service account JSON key",
			Hint:        "JSON key file content for service account with DNS admin role",
		},
	}
}

func (p *GoogleCloudDNSProvider) OptionalCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{
		{
			Name:        "project_id",
			Label:       "Project ID",
			Type:        "text",
			Placeholder: "my-gcp-project",
			Hint:        "Optional: only needed when the JSON key names no project or the DNS zone is in another project. To add it later, paste the JSON key again too",
		},
	}
}

// googleKeyField is the credential field with the service account key.
const googleKeyField = "service_account_json"

// googleServiceAccountKey holds the fields of a key file that the Caddy module uses. The file is written from these
// alone, so nothing else in the pasted text reaches Google's library, such as another service domain.
type googleServiceAccountKey struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id,omitempty"`
	PrivateKeyID string `json:"private_key_id,omitempty"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	ClientID     string `json:"client_id,omitempty"`
	TokenURI     string `json:"token_uri,omitempty"`
}

// parseGoogleKey returns the service account key and the project to use. The errors name the field at fault and never
// contain a value.
func parseGoogleKey(creds map[string]string) (key googleServiceAccountKey, project string, err error) {
	if err := requireCredentials(creds, googleKeyField); err != nil {
		return key, "", err
	}
	// The parser's own error is left out, because it can quote the text.
	if json.Unmarshal([]byte(credential(creds, googleKeyField)), &key) != nil {
		return key, "", errors.New("service_account_json is not valid JSON; paste the whole key file")
	}
	if key.Type != "service_account" {
		return key, "", errors.New("service_account_json must be a service account key; other kinds of Google credentials cannot be used")
	}
	if strings.TrimSpace(key.ClientEmail) == "" {
		return key, "", errors.New("service_account_json has no client_email; paste the whole key file")
	}
	if strings.TrimSpace(key.PrivateKey) == "" {
		return key, "", errors.New("service_account_json has no private_key; paste the whole key file")
	}
	if key.TokenURI != "" && !isGoogleTokenURI(key.TokenURI) {
		return key, "", errors.New("token_uri in service_account_json must be an https address on googleapis.com")
	}
	project = cmp.Or(credential(creds, "project_id"), strings.TrimSpace(key.ProjectID))
	if project == "" {
		return key, "", errors.New("project_id is required, because service_account_json does not name a project")
	}
	return key, project, nil
}

// legacyGoogleTokenURI is the token address in older Google key files. It is matched exactly, because the rest of that
// host is not a token endpoint.
const legacyGoogleTokenURI = "https://accounts.google.com/o/oauth2/token" // #nosec G101 -- public token endpoint, not a credential

// isGoogleTokenURI reports whether a signed request may be sent to uri. Any other host would receive a token request
// signed with the key.
func isGoogleTokenURI(uri string) bool {
	if uri == legacyGoogleTokenURI {
		return true
	}
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "googleapis.com" || strings.HasSuffix(host, ".googleapis.com")
}

func (p *GoogleCloudDNSProvider) ValidateCredentials(creds map[string]string) error {
	_, _, err := parseGoogleKey(creds)
	return err
}

func (p *GoogleCloudDNSProvider) TestCredentials(creds map[string]string) error {
	return p.ValidateCredentials(creds)
}

func (p *GoogleCloudDNSProvider) SupportsMultiCredential() bool {
	return false
}

// CredentialFiles implements dnsprovider.FileCredentialProvider: the Caddy module takes the path of the key file, not
// its content (GitHub #2488).
func (p *GoogleCloudDNSProvider) CredentialFiles(creds map[string]string) (map[string][]byte, error) {
	key, _, err := parseGoogleKey(creds)
	if err != nil {
		return nil, err
	}
	content, _ := json.Marshal(key) // #nosec G117 -- the caller writes the key owner-only; a struct of strings always marshals
	return map[string][]byte{googleKeyField: content}, nil
}

// BuildCaddyConfig returns nil without the path of the key file. The module would otherwise use the identity of the
// machine it runs on.
func (p *GoogleCloudDNSProvider) BuildCaddyConfig(creds map[string]string) map[string]any {
	path := creds[dnsprovider.CredentialPathKey(googleKeyField)]
	_, project, err := parseGoogleKey(creds)
	if path == "" || err != nil {
		return nil
	}
	return map[string]any{
		"name":                    "googleclouddns",
		"gcp_project":             project,
		"gcp_application_default": path,
	}
}

func (p *GoogleCloudDNSProvider) BuildCaddyConfigForZone(baseDomain string, creds map[string]string) map[string]any {
	return p.BuildCaddyConfig(creds)
}

func (p *GoogleCloudDNSProvider) PropagationTimeout() time.Duration {
	return 180 * time.Second
}

func (p *GoogleCloudDNSProvider) PollingInterval() time.Duration {
	return 10 * time.Second
}
