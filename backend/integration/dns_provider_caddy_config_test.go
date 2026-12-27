//go:build integration
// +build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/builtin"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/custom"
)

const (
	contractImageEnv     = "CHARON_CONTRACT_IMAGE"
	contractDefaultImage = "charon:local"
	contractWildcard     = "*.example.org"
	contractBaseDomain   = "example.org"
	contractSibling      = "app.example.org"
	contractProviderID   = uint(1)

	// contractStorageDir and the log directory derived from it are created inside the
	// container, where the unprivileged runtime user can write only below /tmp.
	contractStorageDir = "/tmp/charon-contract/caddy/data"
)

// contractRow is what Charon must send to Caddy for one DNS provider.
type contractRow struct {
	creds map[string]string // stored credentials, by their saved field names
	want  map[string]any    // exact module config

	// refusal is set instead of want while Caddy still refuses the provider, and holds the
	// text of that refusal. Such a row fails as soon as the provider starts to work, so it
	// has to be corrected (GitHub #2488).
	refusal string
}

// contractRows needs one row per registered provider, with every field the provider declares.
var contractRows = map[string]contractRow{
	"cloudflare": {
		creds: map[string]string{"api_token": testutil.CloudflareToken("contract")},
		want:  map[string]any{"name": "cloudflare", "api_token": testutil.CloudflareToken("contract")},
	},
	"route53": {
		creds: map[string]string{
			"access_key_id": "fake-id", "secret_access_key": "fake-secret",
			"region": "eu-west-1", "hosted_zone_id": "Z1",
		},
		want: map[string]any{
			"name": "route53", "access_key_id": "fake-id", "secret_access_key": "fake-secret",
			"region": "eu-west-1", "hosted_zone_id": "Z1",
		},
	},
	"digitalocean": {
		creds: map[string]string{"api_token": "fake-token"},
		want:  map[string]any{"name": "digitalocean", "auth_token": "fake-token"},
	},
	"googleclouddns": {
		creds: map[string]string{
			"service_account_json": `{"type":"service_account"}`, "project_id": "fake-project", // nosemgrep: generic.secrets.security.detected-google-gcm-service-account.detected-google-gcm-service-account -- fake fixture, holds no key
		},
		refusal: `unknown field "project_id"`,
	},
	"azure": {
		creds: map[string]string{
			"tenant_id": "fake-tenant", "client_id": "fake-client", "client_secret": "fake-secret",
			"subscription_id": "fake-subscription", "resource_group": "fake-group",
		},
		want: map[string]any{
			"name": "azure", "tenant_id": "fake-tenant", "client_id": "fake-client", "client_secret": "fake-secret",
			"subscription_id": "fake-subscription", "resource_group_name": "fake-group",
		},
	},
	"namecheap": {
		creds: map[string]string{"api_user": "fake-user", "api_key": "fake-key", "client_ip": "192.0.2.1"},
		want: map[string]any{
			"name": "namecheap", "user": "fake-user", "api_key": "fake-key", "client_ip": "192.0.2.1",
		},
	},
	"godaddy": {
		creds: map[string]string{"api_key": "fake-key", "api_secret": "fake-secret"},
		want:  map[string]any{"name": "godaddy", "api_token": "fake-key:fake-secret"},
	},
	"hetzner": {
		creds: map[string]string{"api_token": "fake-token"},
		want:  map[string]any{"name": "hetzner", "api_token": "fake-token"},
	},
	"vultr": {
		creds: map[string]string{"api_key": "fake-key"},
		want:  map[string]any{"name": "vultr", "api_token": "fake-key"},
	},
	"dnsimple": {
		creds: map[string]string{"api_token": "fake-token", "account_id": "12345"},
		want:  map[string]any{"name": "dnsimple", "api_access_token": "fake-token", "account_id": "12345"},
	},
	"rfc2136": {
		creds: map[string]string{
			"nameserver": "ns1.example.org", "port": "5353", "tsig_key_name": "acme.example.org",
			"tsig_key_secret": "ZmFrZS1zZWNyZXQ=", "tsig_algorithm": "hmac-sha512",
		},
		want: map[string]any{
			"name": "rfc2136", "server": "ns1.example.org:5353", "key_name": "acme.example.org",
			"key": "ZmFrZS1zZWNyZXQ=", "key_alg": "hmac-sha512",
		},
	},
	"webhook": {
		creds: map[string]string{
			"create_url": "https://hooks.example.org/create", "delete_url": "https://hooks.example.org/delete",
			"auth_header": "X-Auth", "auth_value": "fake-value", "timeout_seconds": "30", "retry_count": "3",
			"insecure_skip_verify": "false",
		},
		refusal: "unknown module: dns.providers.webhook",
	},
	"script": {
		creds:   map[string]string{"script_path": "/scripts/dns.sh", "timeout_seconds": "60", "env_vars": "KEY=value"},
		refusal: "unknown module: dns.providers.script",
	},
	"manual": {
		creds:   map[string]string{"timeout_minutes": "10", "polling_interval_seconds": "30"},
		refusal: "unknown module: dns.providers.manual",
	},
}

// contractVariants are further saved shapes, including fields that earlier versions offered.
var contractVariants = []struct {
	name     string
	provider string
	row      contractRow
}{
	{
		name:     "cloudflare with a saved zone_id",
		provider: "cloudflare",
		row: contractRow{
			creds: map[string]string{"api_token": testutil.CloudflareToken("contract"), "zone_id": "fake-zone"},
			want:  map[string]any{"name": "cloudflare", "api_token": testutil.CloudflareToken("contract")},
		},
	},
	{
		name:     "route53 without a region",
		provider: "route53",
		row: contractRow{
			creds: map[string]string{"access_key_id": "fake-id", "secret_access_key": "fake-secret"},
			want: map[string]any{
				"name": "route53", "access_key_id": "fake-id", "secret_access_key": "fake-secret", "region": "us-east-1",
			},
		},
	},
	{
		name:     "namecheap without a client IP",
		provider: "namecheap",
		row: contractRow{
			creds: map[string]string{"api_user": "fake-user", "api_key": "fake-key"},
			want:  map[string]any{"name": "namecheap", "user": "fake-user", "api_key": "fake-key"},
		},
	},
	{
		name:     "googleclouddns without a project ID",
		provider: "googleclouddns",
		row: contractRow{
			creds:   map[string]string{"service_account_json": `{"type":"service_account"}`}, // nosemgrep: generic.secrets.security.detected-google-gcm-service-account.detected-google-gcm-service-account -- fake fixture, holds no key
			refusal: `unknown field "service_account_json"`,
		},
	},
	{
		name:     "rfc2136 with an IPv6 server",
		provider: "rfc2136",
		row: contractRow{
			creds: map[string]string{
				"nameserver": "2001:db8::53", "tsig_key_name": "acme.example.org", "tsig_key_secret": "ZmFrZS1zZWNyZXQ=",
			},
			want: map[string]any{
				"name": "rfc2136", "server": "[2001:db8::53]:53", "key_name": "acme.example.org",
				"key": "ZmFrZS1zZWNyZXQ=", "key_alg": "hmac-sha256",
			},
		},
	},
	{
		name:     "rfc2136 with a saved zone and a port in the nameserver",
		provider: "rfc2136",
		row: contractRow{
			creds: map[string]string{
				"nameserver": "ns1.example.org:5353", "tsig_key_name": "acme.example.org",
				"tsig_key_secret": "ZmFrZS1zZWNyZXQ=", "zone": "example.org",
			},
			want: map[string]any{
				"name": "rfc2136", "server": "ns1.example.org:5353", "key_name": "acme.example.org",
				"key": "ZmFrZS1zZWNyZXQ=", "key_alg": "hmac-sha256",
			},
		},
	},
}

// contractMode is one way Charon can wrap a provider's config.
type contractMode struct {
	name            string
	sslProvider     string
	multiCredential bool
	issuers         []string
}

var contractModes = []contractMode{
	{name: "acme", sslProvider: "letsencrypt", issuers: []string{"acme"}},
	{name: "zerossl", sslProvider: "zerossl", issuers: []string{"zerossl"}},
	{name: "multi-credential", multiCredential: true, issuers: []string{"acme", "zerossl"}},
}

// TestDNSProviderCaddyConfig checks the config Charon generates for every registered DNS
// provider against the Caddy binary Charon ships. Caddy loads a config all or nothing, so
// one wrong field name blocks every proxy change (GitHub #2488).
func TestDNSProviderCaddyConfig(t *testing.T) {
	// The e2e value replaces every DNS policy with the internal issuer, which would hide the provider config.
	t.Setenv("CHARON_ENV", "")
	image := contractImage(t)

	t.Run("every provider has a row", checkContractRows)

	for _, plugin := range dnsprovider.Global().List() {
		row, ok := contractRows[plugin.Type()]
		if !ok {
			continue // Reported by the row check above.
		}
		t.Run(plugin.Type(), func(t *testing.T) { checkContractRow(t, image, plugin, row) })
	}

	for _, variant := range contractVariants {
		t.Run("variant/"+variant.name, func(t *testing.T) {
			plugin, ok := dnsprovider.Global().Get(variant.provider)
			if !ok {
				t.Fatalf("provider %q is not registered", variant.provider)
			}
			checkContractRow(t, image, plugin, variant.row)
		})
	}

	// PowerDNS is an external plugin and not in the registry. Its own test compares
	// BuildCaddyConfig with this file.
	t.Run("powerdns plugin", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "powerdns", "testdata", "caddy_config.json"))
		if err != nil {
			t.Fatalf("read the plugin's expected config: %v", err)
		}
		var provider map[string]any
		if err := json.Unmarshal(raw, &provider); err != nil {
			t.Fatalf("parse the plugin's expected config: %v", err)
		}
		for _, mode := range contractModes {
			t.Run(mode.name, func(t *testing.T) {
				config := workingContractConfig(t, mode)
				for _, challenge := range dnsChallenges(t, config) {
					challenge["provider"] = provider
				}
				requireAccepted(t, image, config)
			})
		}
	})

	// Without this, a check that never reaches Caddy would look like a pass.
	t.Run("negative control", func(t *testing.T) {
		for _, mode := range contractModes {
			t.Run(mode.name, func(t *testing.T) {
				config := workingContractConfig(t, mode)
				for _, challenge := range dnsChallenges(t, config) {
					jsonObject(t, challenge["provider"])["not_a_field"] = "x"
				}
				requireRefused(t, image, config, `unknown field "not_a_field"`)
			})
		}
	})

	// The two settings that keep sibling hosts working when a wildcard cannot be issued.
	t.Run("skip_certificates", func(t *testing.T) {
		config := workingContractConfig(t, contractModes[0])
		servers := jsonObject(t, jsonPath(t, config, "apps", "http")["servers"])
		if len(servers) == 0 {
			t.Fatal("generated config has no server")
		}
		for _, server := range servers {
			// The server may already carry other automatic HTTPS settings.
			settings, ok := jsonObject(t, server)["automatic_https"].(map[string]any)
			if !ok {
				settings = map[string]any{}
				jsonObject(t, server)["automatic_https"] = settings
			}
			settings["skip_certificates"] = []any{contractWildcard}
		}
		requireAccepted(t, image, config)
	})
	t.Run("automate", func(t *testing.T) {
		config := workingContractConfig(t, contractModes[0])
		jsonPath(t, config, "apps", "tls")["certificates"] = map[string]any{"automate": []any{contractSibling}}
		requireAccepted(t, image, config)
	})
}

// contractImage returns the image to check against. A missing Docker or image fails the
// test: a skip would let CI pass without checking anything.
func contractImage(t *testing.T) string {
	t.Helper()
	image := os.Getenv(contractImageEnv)
	if image == "" {
		image = contractDefaultImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput(); err != nil {
		t.Fatalf("image %q is not available (build or pull it, or set %s): %v\n%s", image, contractImageEnv, err, out)
	}
	return image
}

// checkContractRows keeps rows and registered providers in step, and each row complete.
func checkContractRows(t *testing.T) {
	registered := make(map[string]bool)
	for _, plugin := range dnsprovider.Global().List() {
		registered[plugin.Type()] = true
		row, ok := contractRows[plugin.Type()]
		if !ok {
			t.Errorf("provider %q has no contract row", plugin.Type())
			continue
		}

		declared := make(map[string]bool)
		for _, field := range slices.Concat(plugin.RequiredCredentialFields(), plugin.OptionalCredentialFields()) {
			declared[field.Name] = true
			if row.creds[field.Name] == "" {
				t.Errorf("the row for %q does not set the field %q", plugin.Type(), field.Name)
			}
		}
		for field := range row.creds {
			if !declared[field] {
				t.Errorf("the row for %q sets %q, which the provider does not declare", plugin.Type(), field)
			}
		}
	}
	if len(registered) == 0 {
		t.Error("no DNS provider is registered")
	}
	for providerType := range contractRows {
		if !registered[providerType] {
			t.Errorf("the contract row %q has no registered provider", providerType)
		}
	}
}

// checkContractRow compares the generated provider config with the row, then asks Caddy.
func checkContractRow(t *testing.T, image string, plugin dnsprovider.ProviderPlugin, row contractRow) {
	t.Helper()
	if (row.want == nil) == (row.refusal == "") {
		t.Fatal("a row needs either want or refusal")
	}
	if row.want != nil {
		if err := plugin.ValidateCredentials(row.creds); err != nil {
			t.Fatalf("Charon refuses the credentials of this row: %v", err)
		}
	}

	for _, mode := range contractModes {
		t.Run(mode.name, func(t *testing.T) {
			config := generateContractConfig(t, plugin.Type(), row.creds, mode)
			challenges := dnsChallenges(t, config)
			issuers := make([]string, 0, len(challenges))
			for issuer := range challenges {
				issuers = append(issuers, issuer)
			}
			slices.Sort(issuers)
			if !slices.Equal(issuers, mode.issuers) {
				t.Fatalf("DNS challenge set for issuers %v, want %v", issuers, mode.issuers)
			}

			if row.refusal != "" {
				requireRefused(t, image, config, row.refusal)
				return
			}
			for issuer, challenge := range challenges {
				if !reflect.DeepEqual(challenge["provider"], any(row.want)) {
					t.Errorf("%s provider config = %v, want %v", issuer, challenge["provider"], row.want)
				}
			}
			requireAccepted(t, image, config)
		})
	}
}

// generateContractConfig runs the real generator for a wildcard host that uses the provider,
// next to a plain host, and returns the JSON document Caddy would receive.
func generateContractConfig(t *testing.T, providerType string, creds map[string]string, mode contractMode) map[string]any {
	t.Helper()
	providerID := contractProviderID
	hosts := []models.ProxyHost{
		{
			UUID: "contract-wildcard", DomainNames: contractWildcard, ForwardHost: "upstream", ForwardPort: 8080, Enabled: true,
			DNSProviderID: &providerID, DNSProvider: &models.DNSProvider{ID: providerID, ProviderType: providerType},
		},
		{UUID: "contract-sibling", DomainNames: contractSibling, ForwardHost: "upstream", ForwardPort: 8080, Enabled: true},
	}
	provider := caddy.DNSProviderConfig{ID: providerID, ProviderType: providerType}
	if mode.multiCredential {
		provider.UseMultiCredentials = true
		provider.ZoneCredentials = map[string]map[string]string{contractBaseDomain: creds}
	} else {
		provider.Credentials = creds
	}

	config, err := caddy.GenerateConfig(hosts, contractStorageDir, "admin@example.org", "", mode.sslProvider,
		false, false, false, false, false, "", nil, nil, nil, nil, []caddy.DNSProviderConfig{provider})
	if err != nil {
		t.Fatalf("GenerateConfig() error: %v", err)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal the generated config: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("parse the generated config: %v", err)
	}
	return document
}

// workingContractConfig returns a config Caddy accepts, for checks that change one part of it.
func workingContractConfig(t *testing.T, mode contractMode) map[string]any {
	t.Helper()
	return generateContractConfig(t, "cloudflare", contractRows["cloudflare"].creds, mode)
}

// dnsChallenges returns the DNS challenge object of each issuer in the wildcard's policy, by issuer module.
func dnsChallenges(t *testing.T, config map[string]any) map[string]map[string]any {
	t.Helper()
	policies, ok := jsonPath(t, config, "apps", "tls", "automation")["policies"].([]any)
	if !ok {
		t.Fatal("generated config has no TLS policies")
	}
	challenges := make(map[string]map[string]any)
	for _, policy := range policies {
		subjects, _ := jsonObject(t, policy)["subjects"].([]any)
		if !slices.Contains(subjects, any(contractWildcard)) {
			continue
		}
		issuers, _ := jsonObject(t, policy)["issuers"].([]any)
		for _, raw := range issuers {
			issuer := jsonObject(t, raw)
			module := fmt.Sprint(issuer["module"])
			if _, seen := challenges[module]; seen {
				t.Fatalf("%s covers the wildcard twice", module)
			}
			switch module {
			case "acme":
				challenges[module] = jsonPath(t, issuer, "challenges", "dns")
			case "zerossl":
				challenges[module] = jsonPath(t, issuer, "cname_validation")
			default:
				t.Fatalf("unexpected issuer %q for the wildcard", module)
			}
		}
	}
	if len(challenges) == 0 {
		t.Fatalf("no DNS challenge for %s in the generated config", contractWildcard)
	}
	return challenges
}

func jsonObject(t *testing.T, value any) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("expected a JSON object, got %T", value)
	}
	return object
}

func jsonPath(t *testing.T, object map[string]any, keys ...string) map[string]any {
	t.Helper()
	for _, key := range keys {
		next, ok := object[key].(map[string]any)
		if !ok {
			t.Fatalf("no JSON object at %q", key)
		}
		object = next
	}
	return object
}

func requireAccepted(t *testing.T, image string, config map[string]any) {
	t.Helper()
	if out, err := caddyValidate(t, image, config); err != nil {
		t.Errorf("Caddy refused the config: %v\n%s", err, out)
	}
}

// requireRefused also checks the reason, so a Docker failure does not count as a refusal.
func requireRefused(t *testing.T, image string, config map[string]any, reason string) {
	t.Helper()
	out, err := caddyValidate(t, image, config)
	if err == nil {
		t.Errorf("Caddy accepted the config, want a refusal with %q", reason)
		return
	}
	// Caddy's log lines are JSON, which escapes the quotes of the message.
	if !strings.Contains(strings.ReplaceAll(out, `\"`, `"`), reason) {
		t.Errorf("Caddy did not refuse with %q: %v\n%s", reason, err, out)
	}
}

// caddyValidate pipes the config in. The image's unprivileged user could not read a mounted owner-only file.
func caddyValidate(t *testing.T, image string, config map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal the config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", "run", "-i", "--rm", "--network", "none",
		"--entrypoint", "/usr/bin/caddy", image, "validate", "--config", "-")
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
