package builtin

import (
	"time"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// DNSimpleProvider implements the ProviderPlugin interface for DNSimple.
type DNSimpleProvider struct{}

func (p *DNSimpleProvider) Type() string {
	return "dnsimple"
}

func (p *DNSimpleProvider) Metadata() dnsprovider.ProviderMetadata {
	return dnsprovider.ProviderMetadata{
		Type:             "dnsimple",
		Name:             "DNSimple",
		Description:      "DNSimple DNS with API token authentication",
		DocumentationURL: "https://developer.dnsimple.com/",
		IsBuiltIn:        true,
		Version:          "1.0.0",
	}
}

func (p *DNSimpleProvider) Init() error {
	return nil
}

func (p *DNSimpleProvider) Cleanup() error {
	return nil
}

func (p *DNSimpleProvider) RequiredCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{
		{
			Name:        "api_token",
			Label:       "API Token",
			Type:        "password",
			Placeholder: "Enter your DNSimple API token",
			Hint:        "OAuth token or Account API token",
		},
		{
			Name:        "account_id",
			Label:       "Account ID",
			Type:        "text",
			Placeholder: "12345",
			Hint:        "The number after /a/ in the address bar when you are signed in to DNSimple",
		},
	}
}

func (p *DNSimpleProvider) OptionalCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{}
}

// ValidateCredentials requires the Account ID because the Caddy module can panic when it has to
// look the ID up from the token (GitHub #2496).
func (p *DNSimpleProvider) ValidateCredentials(creds map[string]string) error {
	return requireCredentials(creds, "api_token", "account_id")
}

func (p *DNSimpleProvider) TestCredentials(creds map[string]string) error {
	return p.ValidateCredentials(creds)
}

func (p *DNSimpleProvider) SupportsMultiCredential() bool {
	return false
}

func (p *DNSimpleProvider) BuildCaddyConfig(creds map[string]string) map[string]any {
	return map[string]any{
		"name":             "dnsimple",
		"api_access_token": credential(creds, "api_token"),
		"account_id":       credential(creds, "account_id"),
	}
}

func (p *DNSimpleProvider) BuildCaddyConfigForZone(baseDomain string, creds map[string]string) map[string]any {
	return p.BuildCaddyConfig(creds)
}

func (p *DNSimpleProvider) PropagationTimeout() time.Duration {
	return 120 * time.Second
}

func (p *DNSimpleProvider) PollingInterval() time.Duration {
	return 5 * time.Second
}
