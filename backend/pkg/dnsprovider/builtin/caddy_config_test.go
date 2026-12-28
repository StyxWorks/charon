package builtin

import (
	"reflect"
	"strings"
	"testing"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// Fake tokens that pass the Cloudflare module's format check.
var (
	fakeCloudflareToken        = strings.Repeat("a", 40)
	fakeCloudflareUserToken    = "cfut_" + strings.Repeat("b", 40)
	fakeCloudflareAccountToken = "cfat_" + strings.Repeat("c", 40)
)

// TestBuildCaddyConfig_ExactFields pins the module field names: Caddy refuses the
// whole configuration when a provider sends a field its module does not know (GitHub #2488).
// It also calls TestCredentials, so a provider whose connection test uses the network has its own test.
func TestBuildCaddyConfig_ExactFields(t *testing.T) {
	tests := []struct {
		name     string
		provider dnsprovider.ProviderPlugin
		creds    map[string]string
		want     map[string]any
	}{
		{
			name:     "cloudflare ignores a saved zone_id",
			provider: &CloudflareProvider{},
			creds:    map[string]string{"api_token": fakeCloudflareToken, "zone_id": "zone-1"},
			want:     map[string]any{"name": "cloudflare", "api_token": fakeCloudflareToken},
		},
		{
			name:     "route53 defaults the region",
			provider: &Route53Provider{},
			creds:    map[string]string{"access_key_id": "id", "secret_access_key": "secret", "region": " "},
			want: map[string]any{
				"name": "route53", "access_key_id": "id", "secret_access_key": "secret", "region": "us-east-1",
			},
		},
		{
			name:     "route53 with every field",
			provider: &Route53Provider{},
			creds: map[string]string{
				"access_key_id": "id", "secret_access_key": "secret", "region": "eu-west-1", "hosted_zone_id": "Z1",
			},
			want: map[string]any{
				"name": "route53", "access_key_id": "id", "secret_access_key": "secret",
				"region": "eu-west-1", "hosted_zone_id": "Z1",
			},
		},
		{
			name:     "digitalocean",
			provider: &DigitalOceanProvider{},
			creds:    map[string]string{"api_token": "token"},
			want:     map[string]any{"name": "digitalocean", "auth_token": "token"},
		},
		{
			name:     "azure",
			provider: &AzureProvider{},
			creds: map[string]string{
				"tenant_id": "tenant", "client_id": "client", "client_secret": "secret",
				"subscription_id": "sub", "resource_group": "group",
			},
			want: map[string]any{
				"name": "azure", "tenant_id": "tenant", "client_id": "client", "client_secret": "secret",
				"subscription_id": "sub", "resource_group_name": "group",
			},
		},
		{
			name:     "namecheap without a client IP",
			provider: &NamecheapProvider{},
			creds:    map[string]string{"api_user": "user", "api_key": "key"},
			want:     map[string]any{"name": "namecheap", "user": "user", "api_key": "key"},
		},
		{
			name:     "namecheap with every field",
			provider: &NamecheapProvider{},
			creds:    map[string]string{"api_user": "user", "api_key": "key", "client_ip": "192.0.2.1"},
			want:     map[string]any{"name": "namecheap", "user": "user", "api_key": "key", "client_ip": "192.0.2.1"},
		},
		{
			name:     "godaddy joins the key and the secret",
			provider: &GoDaddyProvider{},
			creds:    map[string]string{"api_key": "key", "api_secret": "secret"},
			want:     map[string]any{"name": "godaddy", "api_token": "key:secret"},
		},
		{
			name:     "hetzner",
			provider: &HetznerProvider{},
			creds:    map[string]string{"api_token": "token"},
			want:     map[string]any{"name": "hetzner", "api_token": "token"},
		},
		{
			name:     "vultr",
			provider: &VultrProvider{},
			creds:    map[string]string{"api_key": "key"},
			want:     map[string]any{"name": "vultr", "api_token": "key"},
		},
		{
			name:     "dnsimple",
			provider: &DNSimpleProvider{},
			creds:    map[string]string{"api_token": "token", "account_id": "12345"},
			want:     map[string]any{"name": "dnsimple", "api_access_token": "token", "account_id": "12345"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.provider.BuildCaddyConfig(tt.creds); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BuildCaddyConfig() = %v, want %v", got, tt.want)
			}

			padded := make(map[string]string, len(tt.creds))
			for field, value := range tt.creds {
				padded[field] = " \t" + value + "\r\n"
			}
			if got := tt.provider.BuildCaddyConfigForZone("example.com", padded); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("BuildCaddyConfigForZone() with padded values = %v, want %v", got, tt.want)
			}
			if err := tt.provider.TestCredentials(padded); err != nil {
				t.Errorf("TestCredentials() refused padded values: %v", err)
			}
		})
	}
}

func TestValidateCredentials_BlankRequiredFields(t *testing.T) {
	providers := []dnsprovider.ProviderPlugin{
		&CloudflareProvider{}, &Route53Provider{}, &DigitalOceanProvider{}, &AzureProvider{},
		&NamecheapProvider{}, &GoDaddyProvider{}, &HetznerProvider{}, &VultrProvider{}, &DNSimpleProvider{},
		&GoogleCloudDNSProvider{}, &TencentCloudProvider{},
	}

	for _, provider := range providers {
		for _, blank := range provider.RequiredCredentialFields() {
			t.Run(provider.Type()+"/"+blank.Name, func(t *testing.T) {
				creds := make(map[string]string)
				for _, field := range provider.RequiredCredentialFields() {
					creds[field.Name] = fakeCloudflareToken
				}
				creds[blank.Name] = "  "

				err := provider.ValidateCredentials(creds)
				if err == nil {
					t.Fatal("whitespace-only value was accepted")
				}
				if want := blank.Name + " is required"; err.Error() != want {
					t.Errorf("error = %q, want %q", err, want)
				}
			})
		}
	}
}

func TestCloudflareProvider_TokenFormat(t *testing.T) {
	provider := &CloudflareProvider{}

	accepted := map[string]string{
		"legacy, shortest": strings.Repeat("a", 35),
		"legacy, longest":  strings.Repeat("a", 50),
		"user token":       fakeCloudflareUserToken,
		"account token":    fakeCloudflareAccountToken,
		"longest prefixed": "cfut_" + strings.Repeat("a", 256),
	}
	for name, token := range accepted {
		t.Run(name, func(t *testing.T) {
			if err := provider.ValidateCredentials(map[string]string{"api_token": token}); err != nil {
				t.Errorf("token refused: %v", err)
			}
		})
	}

	refused := map[string]string{
		"too short":            strings.Repeat("a", 34),
		"too long":             strings.Repeat("a", 51),
		"unknown long prefix":  "cfxx_" + strings.Repeat("a", 60),
		"prefixed, too long":   "cfat_" + strings.Repeat("a", 257),
		"quoted":               `"` + fakeCloudflareToken + `"`,
		"bearer prefix":        "Bearer " + fakeCloudflareToken,
		"second line":          fakeCloudflareToken + "\n" + fakeCloudflareToken,
		"placeholder brackets": "{" + fakeCloudflareToken + "}",
	}
	for name, token := range refused {
		t.Run(name, func(t *testing.T) {
			err := provider.ValidateCredentials(map[string]string{"api_token": token})
			if err == nil {
				t.Fatal("malformed token accepted")
			}
			if !strings.Contains(err.Error(), "api_token") {
				t.Errorf("error %q does not name the field", err)
			}
			if strings.Contains(err.Error(), token) {
				t.Errorf("error repeats the submitted token: %q", err)
			}
		})
	}
}

func TestProviderHints(t *testing.T) {
	cloudflareHint := (&CloudflareProvider{}).RequiredCredentialFields()[0].Hint
	for _, permission := range []string{"Zone:Read", "DNS:Edit"} {
		if !strings.Contains(cloudflareHint, permission) {
			t.Errorf("Cloudflare hint %q does not mention %s", cloudflareHint, permission)
		}
	}

	// A save replaces the whole credential set, so a Project ID cannot be added on its own.
	if hint := (&GoogleCloudDNSProvider{}).OptionalCredentialFields()[0].Hint; !strings.Contains(hint, "paste the JSON key again") {
		t.Errorf("Google Project ID hint %q does not say to paste the key again", hint)
	}

	hetzner := &HetznerProvider{}
	if hint := hetzner.RequiredCredentialFields()[0].Hint; !strings.Contains(hint, "Hetzner Cloud Console") {
		t.Errorf("Hetzner hint %q does not point to the Cloud Console", hint)
	}
	if got := hetzner.Metadata().DocumentationURL; got != "https://console.hetzner.com/" {
		t.Errorf("Hetzner link = %q", got)
	}
}
