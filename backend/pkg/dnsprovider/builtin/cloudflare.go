package builtin

import (
	"errors"
	"regexp"
	"time"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// Token formats of the bundled caddy-dns/cloudflare module, which refuses the whole
// Caddy configuration when a token matches neither (GitHub #2488).
var (
	cloudflareTokenPattern         = regexp.MustCompile(`^[A-Za-z0-9_-]{35,50}$`)
	cloudflarePrefixedTokenPattern = regexp.MustCompile(`^cf(ut|at)_[A-Za-z0-9_-]{32,256}$`)
)

// CloudflareProvider implements the ProviderPlugin interface for Cloudflare DNS.
type CloudflareProvider struct{}

func (p *CloudflareProvider) Type() string {
	return "cloudflare"
}

func (p *CloudflareProvider) Metadata() dnsprovider.ProviderMetadata {
	return dnsprovider.ProviderMetadata{
		Type:             "cloudflare",
		Name:             "Cloudflare",
		Description:      "Cloudflare DNS with API Token authentication",
		DocumentationURL: "https://developers.cloudflare.com/api/tokens/create/",
		IsBuiltIn:        true,
		Version:          "1.0.0",
	}
}

func (p *CloudflareProvider) Init() error {
	return nil
}

func (p *CloudflareProvider) Cleanup() error {
	return nil
}

func (p *CloudflareProvider) RequiredCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{
		{
			Name:        "api_token",
			Label:       "API Token",
			Type:        "password",
			Placeholder: "Enter your Cloudflare API token",
			Hint:        "Token requires the Zone:Read and DNS:Edit permissions",
		},
	}
}

func (p *CloudflareProvider) OptionalCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{}
}

func (p *CloudflareProvider) ValidateCredentials(creds map[string]string) error {
	if err := requireCredentials(creds, "api_token"); err != nil {
		return err
	}
	token := credential(creds, "api_token")
	if !cloudflareTokenPattern.MatchString(token) && !cloudflarePrefixedTokenPattern.MatchString(token) {
		return errors.New("api_token does not look like a Cloudflare API token; paste only the token, without quotes or braces")
	}
	return nil
}

func (p *CloudflareProvider) TestCredentials(creds map[string]string) error {
	return p.ValidateCredentials(creds)
}

func (p *CloudflareProvider) SupportsMultiCredential() bool {
	return false
}

func (p *CloudflareProvider) BuildCaddyConfig(creds map[string]string) map[string]any {
	return map[string]any{
		"name":      "cloudflare",
		"api_token": credential(creds, "api_token"),
	}
}

func (p *CloudflareProvider) BuildCaddyConfigForZone(baseDomain string, creds map[string]string) map[string]any {
	return p.BuildCaddyConfig(creds)
}

func (p *CloudflareProvider) PropagationTimeout() time.Duration {
	return 120 * time.Second
}

func (p *CloudflareProvider) PollingInterval() time.Duration {
	return 5 * time.Second
}
