//go:build integration
// +build integration

package integration

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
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
	contractCredential   = "contract-credential"
	contractEmail        = "admin@example.org"

	// The authorities by their storage folders. CertMagic lowercases these, also where the URL is not lowercase.
	contractLetsEncrypt        = "acme-v02.api.letsencrypt.org-directory"
	contractLetsEncryptStaging = "acme-staging-v02.api.letsencrypt.org-directory"
	contractZeroSSL            = "acme.zerossl.com-v2-dv90"

	// The authorities by their ACME directories. Charon sends none for Let's Encrypt, which is Caddy's default.
	contractLetsEncryptCA = ""
	contractZeroSSLCA     = "https://acme.zerossl.com/v2/DV90"

	// contractStorageDir and the log directory derived from it are created inside the
	// container, where the unprivileged runtime user can write only below /tmp.
	contractStorageDir = "/tmp/charon-contract/caddy/data"

	// contractRunTimeout bounds one container. Caddy needs seconds, but a busy Docker host can take a minute to start it.
	contractRunTimeout = 3 * time.Minute
)

// contractRow is what Charon must send to Caddy for one DNS provider.
type contractRow struct {
	creds map[string]string // stored credentials, by their saved field names
	want  map[string]any    // exact module config

	// keyFile names the field of the module config that must hold the path of a private file. Its path differs in
	// every run, so the test adds it to want.
	keyFile string

	// unavailable marks a provider without a Caddy module. Charon leaves it out, and Caddy must
	// accept the rest of the config.
	unavailable bool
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
			"service_account_json": testutil.GoogleServiceAccountKey(nil), "project_id": "fake-project",
		},
		want:    map[string]any{"name": "googleclouddns", "gcp_project": "fake-project"},
		keyFile: "gcp_application_default",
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
	"tencentcloud": {
		creds: map[string]string{"secret_id": "fake-id", "secret_key": "fake-key"},
		want:  map[string]any{"name": "tencentcloud", "SecretId": "fake-id", "SecretKey": "fake-key"},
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
		unavailable: true,
	},
	"script": {
		creds:       map[string]string{"script_path": "/scripts/dns.sh", "timeout_seconds": "60", "env_vars": "KEY=value"},
		unavailable: true,
	},
	"manual": {
		creds:       map[string]string{"timeout_minutes": "10", "polling_interval_seconds": "30"},
		unavailable: true,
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
		name:     "dnsimple saved without an account ID",
		provider: "dnsimple",
		row:      contractRow{creds: map[string]string{"api_token": "fake-token"}, unavailable: true},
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
			creds:   map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(nil)},
			want:    map[string]any{"name": "googleclouddns", "gcp_project": "key-project"},
			keyFile: "gcp_application_default",
		},
	},
	{
		name:     "googleclouddns saved without any project",
		provider: "googleclouddns",
		row: contractRow{
			creds:       map[string]string{"service_account_json": testutil.GoogleServiceAccountKey(map[string]any{"project_id": nil})},
			unavailable: true,
		},
	},
	{
		name:     "tencentcloud with a saved region",
		provider: "tencentcloud",
		row: contractRow{
			creds: map[string]string{"secret_id": "fake-id", "secret_key": "fake-key", "region": "ap-guangzhou"},
			want:  map[string]any{"name": "tencentcloud", "SecretId": "fake-id", "SecretKey": "fake-key"},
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
	staging         bool
	multiCredential bool
	cas             []string // the ACME directory of each issuer

	// authorities are the issuers Caddy asks for a public name when an email is set, by the names of its storage folders.
	authorities []string
}

var contractModes = []contractMode{
	{name: "acme", sslProvider: "letsencrypt", cas: []string{contractLetsEncryptCA}, authorities: []string{contractLetsEncrypt}},
	{name: "zerossl", sslProvider: "zerossl", cas: []string{contractZeroSSLCA}, authorities: []string{contractZeroSSL}},
	{
		name: "multi-credential", multiCredential: true, cas: []string{contractLetsEncryptCA, contractZeroSSLCA},
		authorities: []string{contractLetsEncrypt, contractZeroSSL},
	},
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

	// Caddy refuses a config with a name in two policies, so an address must not reach the DNS policy too.
	t.Run("address on a wildcard host", func(t *testing.T) {
		for _, mode := range contractModes {
			t.Run(mode.name, func(t *testing.T) {
				input := contractInput{storageDir: contractStorageDir, email: contractEmail, mode: mode, address: "192.168.1.1"}
				input.useProvider("cloudflare", contractRows["cloudflare"].creds)
				config := input.generate(t)
				dnsChallenges(t, config)
				requireAccepted(t, image, config)
			})
		}
	})

	// A wildcard that cannot be renewed: skipped without a stored certificate, and kept with one, where
	// its sibling is requested on its own (GitHub #2488, #2498).
	for _, situation := range contractSituations {
		for _, mode := range contractModes {
			for _, stored := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stored=%t", situation.name, mode.name, stored), func(t *testing.T) {
					checkUnrenewableWildcard(t, image, situation, mode, stored)
				})
			}
		}
	}

	// Caddy accepts a public policy for an internal name, but then never gets a certificate for it (GitHub #2523).
	for _, host := range contractInternalHosts {
		for _, mode := range contractModes {
			for _, email := range []string{contractEmail, ""} {
				t.Run(fmt.Sprintf("%s/%s/email=%t", host.name, mode.name, email != ""), func(t *testing.T) {
					checkInternalNames(t, image, host, mode, email)
				})
			}
		}
	}

	// With a policy for the name only, Caddy asks a public authority for the address (GitHub #2504).
	for _, name := range []string{contractSibling, "nas.local"} {
		for _, address := range []string{"203.0.113.7", "2001:db8::1"} {
			for _, mode := range contractModes {
				t.Run(fmt.Sprintf("address %s next to %s/%s", address, name, mode.name), func(t *testing.T) {
					checkAddress(t, image, name, address, mode)
				})
			}
		}
	}

	for _, tt := range contractAuthorities {
		for _, provider := range []string{"", "cloudflare"} {
			t.Run(fmt.Sprintf("authorities/%s/provider=%t", tt.name, provider != ""), func(t *testing.T) {
				checkAuthorities(t, image, tt, provider)
			})
		}
	}
}

// contractAuthority is a certificate authority setting without a usable ACME email.
type contractAuthority struct {
	name        string
	email       string
	mode        contractMode
	authorities []string // asked for a public name, by the names of their storage folders
}

// contractAuthorities is what each setting must do without a usable email (GitHub #2500).
var contractAuthorities = []contractAuthority{
	{name: "auto", authorities: []string{contractLetsEncrypt}},
	{name: "letsencrypt", mode: contractMode{sslProvider: "letsencrypt"}, authorities: []string{contractLetsEncrypt}},
	{name: "staging", mode: contractMode{sslProvider: "letsencrypt", staging: true}, authorities: []string{contractLetsEncryptStaging}},
	{name: "auto with staging", mode: contractMode{staging: true}, authorities: []string{contractLetsEncryptStaging}},
	{name: "zerossl", mode: contractMode{sslProvider: "zerossl"}, authorities: []string{contractLetsEncrypt}},
	{name: "email with braces", email: "{env.HOME}@example.org", authorities: []string{contractLetsEncrypt}},
}

// checkAuthorities runs Caddy with a plain name, or a wildcard when a DNS provider is given, and checks which
// authorities it asks.
func checkAuthorities(t *testing.T, image string, tt contractAuthority, provider string) {
	t.Helper()
	input := contractInput{storageDir: contractStorageDir, email: tt.email, mode: tt.mode}
	name := contractSibling
	if provider != "" {
		input.useProvider(provider, contractRows[provider].creds)
		name = contractWildcard
	}
	config := input.generateHosts(t, []models.ProxyHost{contractHost("contract-authority", name, input.provider)})
	if provider != "" {
		dnsChallenges(t, config)
	}
	run := runCaddy(t, image, config, 1)
	if got := run.refused[name]; !slices.Equal(got, tt.authorities) {
		t.Errorf("Caddy asked %v for %s, want %v\n%s", got, name, tt.authorities, run.output)
	}
}

// checkAddress runs Caddy with a host that has a name and an IP address, and checks that only the local authority issues
// for the address.
func checkAddress(t *testing.T, image, name, address string, mode contractMode) {
	t.Helper()
	input := contractInput{storageDir: contractStorageDir, email: contractEmail, mode: mode}
	config := input.generateHosts(t, []models.ProxyHost{contractHost("contract-address", name+","+address, nil)})

	run := runCaddy(t, image, config, 2)
	// CertMagic replaces the colons of an IPv6 address in the path.
	if got := run.stored[strings.ReplaceAll(address, ":", "-")]; !slices.Equal(got, []string{"local"}) {
		t.Errorf("%s has certificates from %v, want one from the local authority", address, got)
	}
	if got := run.refused[address]; got != nil {
		t.Errorf("Caddy asked %v for %s, want only the local authority", got, address)
	}
	if t.Failed() {
		t.Logf("Caddy output:\n%s", run.output)
	}
}

// contractInternal is a host with home-network names, which need a certificate from Caddy's local authority.
type contractInternal struct {
	name     string
	internal []string
	public   string // a public name on the same host, if any
	provider bool   // whether the host has a DNS provider, which it uses only when it has a wildcard
}

// contractInternalNames has every ending Caddy never requests a public certificate for. No wildcard covers another
// name, because Caddy would then not request that name.
var contractInternalNames = []string{"localhost", "app.localhost", "nas.local", "nas.internal", "nas.home.arpa", "*.app.internal", "*.lan"}

var contractInternalHosts = []contractInternal{
	{name: "one internal name", internal: []string{"nas.local"}},
	{name: "internal and public names", internal: contractInternalNames, public: contractSibling},
	{name: "internal and public names with a provider", internal: contractInternalNames, public: contractWildcard, provider: true},
	{name: "only internal names with a provider", internal: contractInternalNames, provider: true},
}

// checkInternalNames runs Caddy and checks which authority each name gets its certificate from.
func checkInternalNames(t *testing.T, image string, host contractInternal, mode contractMode, email string) {
	t.Helper()
	input := contractInput{storageDir: contractStorageDir, email: email, mode: mode}
	if host.provider {
		input.useProvider("cloudflare", contractRows["cloudflare"].creds)
	}
	names := slices.Clone(host.internal)
	if host.public != "" {
		names = append(names, host.public)
	}
	config := input.generateHosts(t, []models.ProxyHost{contractHost("contract-internal", strings.Join(names, ","), input.provider)})

	var authorities []string // asked for the public name
	switch {
	case host.public == "":
	case email != "":
		authorities = mode.authorities
	default:
		authorities = []string{contractLetsEncrypt} // ZeroSSL needs an email.
	}
	requireNoInternalSubjects(t, config, host)

	run := runCaddy(t, image, config, len(names))
	for _, name := range host.internal {
		if got := run.stored[name]; !slices.Equal(got, []string{"local"}) {
			t.Errorf("%s has certificates from %v, want one from the local authority", name, got)
		}
		if got := run.refused[name]; got != nil {
			t.Errorf("Caddy asked %v for %s, want only the local authority", got, name)
		}
	}
	if host.public != "" {
		if got := run.refused[host.public]; !slices.Equal(got, authorities) {
			t.Errorf("Caddy asked %v for %s, want %v", got, host.public, authorities)
		}
		if got := run.stored[host.public]; got != nil {
			t.Errorf("%s has certificates from %v without network access", host.public, got)
		}
	}
	if t.Failed() {
		t.Logf("Caddy output:\n%s", run.output)
	}
}

// requireNoInternalSubjects checks that the config has one policy: for the public name, or without subjects when there
// is none.
func requireNoInternalSubjects(t *testing.T, config map[string]any, host contractInternal) {
	t.Helper()
	if host.public != "" && host.provider {
		dnsChallenges(t, config)
		policies, _ := jsonPath(t, config, "apps", "tls", "automation")["policies"].([]any)
		if len(policies) != 1 || !reflect.DeepEqual(jsonObject(t, policies[0])["subjects"], []any{host.public}) {
			t.Errorf("TLS policies = %v, want only one for %s", policies, host.public)
		}
		return
	}
	var want any
	if host.public != "" {
		want = []any{host.public}
	}
	if got := plainSubjects(t, config); !reflect.DeepEqual(got, want) {
		t.Errorf("HTTP-01 subjects = %v, want %v", got, want)
	}
}

// contractSituation is a reason why Caddy cannot renew the wildcard certificate.
type contractSituation struct {
	name     string
	provider string // empty for a host without a DNS provider
	noEmail  bool
}

var contractSituations = []contractSituation{
	{name: "left-out provider", provider: "manual"},
	{name: "no provider"},
	{name: "left-out provider without an email", provider: "manual", noEmail: true},
	{name: "no provider and no email", noEmail: true},
}

// checkUnrenewableWildcard compares the names Charon hands to Caddy with the situation, then asks Caddy.
func checkUnrenewableWildcard(t *testing.T, image string, situation contractSituation, mode contractMode, stored bool) {
	t.Helper()
	root := t.TempDir()
	storageDir := filepath.Join(root, "caddy", "data")
	if stored {
		storeContractCertificate(t, storageDir)
	}
	input := contractInput{storageDir: storageDir, email: contractEmail, mode: mode}
	if situation.noEmail {
		input.email = ""
	}
	if situation.provider != "" {
		input.useProvider(situation.provider, contractRows[situation.provider].creds)
	}
	config := input.generate(t)

	if stored {
		if got := jsonPath(t, config, "apps", "tls", "certificates")["automate"]; !reflect.DeepEqual(got, []any{contractSibling}) {
			t.Errorf("automate = %v, want %s", got, contractSibling)
		}
		if got := skippedCertificates(t, config); got != nil {
			t.Errorf("skip_certificates = %v, want none", got)
		}
		if got := plainSubjects(t, config); !reflect.DeepEqual(got, []any{contractSibling, contractWildcard}) {
			t.Errorf("HTTP-01 subjects = %v, want the sibling and the wildcard", got)
		}
	} else {
		requireLeftOut(t, config)
	}

	// The test directory does not exist in the container.
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal the config: %v", err)
	}
	var inContainer map[string]any
	if err := json.Unmarshal(bytes.ReplaceAll(raw, []byte(root), []byte("/tmp/charon-contract")), &inContainer); err != nil {
		t.Fatalf("parse the config: %v", err)
	}
	requireAccepted(t, image, inContainer)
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
	if (row.want != nil) == row.unavailable {
		t.Fatal("a row needs exactly one of want and unavailable")
	}
	if row.want != nil {
		if err := plugin.ValidateCredentials(row.creds); err != nil {
			t.Fatalf("Charon refuses the credentials of this row: %v", err)
		}
	}

	for _, mode := range contractModes {
		t.Run(mode.name, func(t *testing.T) {
			config := generateContractConfig(t, plugin.Type(), row.creds, mode)
			if row.unavailable {
				requireLeftOut(t, config)
				requireAccepted(t, image, config)
				return
			}
			challenges := dnsChallenges(t, config)
			if cas := slices.Sorted(maps.Keys(challenges)); !slices.Equal(cas, mode.cas) {
				t.Fatalf("DNS challenge set for ACME directories %q, want %q", cas, mode.cas)
			}

			for ca, challenge := range challenges {
				want := maps.Clone(row.want)
				if row.keyFile != "" {
					want[row.keyFile] = requireKeyFile(t, jsonObject(t, challenge["provider"])[row.keyFile])
				}
				if !reflect.DeepEqual(challenge["provider"], any(want)) {
					t.Errorf("provider config for ACME directory %q = %v, want %v", ca, challenge["provider"], want)
				}
			}
			requireAccepted(t, image, config)
		})
	}
}

// requireKeyFile checks that value is the absolute path of a file only its owner can read, and returns it.
func requireKeyFile(t *testing.T, value any) string {
	t.Helper()
	path, _ := value.(string)
	if !filepath.IsAbs(path) {
		t.Fatalf("key file = %v, want an absolute path", value)
	}
	for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): os.ModeDir | 0o700} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatalf("check the key file: %v", err)
		}
		if info.Mode() != want {
			t.Errorf("mode of %s = %v, want %v", name, info.Mode(), want)
		}
	}
	return path
}

// requireLeftOut checks that the wildcard has no policy and is not requested, and that the sibling is.
func requireLeftOut(t *testing.T, config map[string]any) {
	t.Helper()
	if got := skippedCertificates(t, config); !reflect.DeepEqual(got, []any{contractWildcard}) {
		t.Errorf("skip_certificates = %v, want %s", got, contractWildcard)
	}
	if got := plainSubjects(t, config); !reflect.DeepEqual(got, []any{contractSibling}) {
		t.Errorf("policy subjects = %v, want only %s", got, contractSibling)
	}
}

// skippedCertificates returns the skip_certificates list of the generated server.
func skippedCertificates(t *testing.T, config map[string]any) any {
	t.Helper()
	return jsonPath(t, config, "apps", "http", "servers", "charon_server", "automatic_https")["skip_certificates"]
}

// plainSubjects returns the subjects of the only policy, which must not have a DNS challenge.
func plainSubjects(t *testing.T, config map[string]any) any {
	t.Helper()
	policies, _ := jsonPath(t, config, "apps", "tls", "automation")["policies"].([]any)
	if len(policies) != 1 {
		t.Fatalf("got %d TLS policies, want only the HTTP-01 policy", len(policies))
	}
	policy := jsonObject(t, policies[0])
	issuers, _ := policy["issuers"].([]any)
	for _, raw := range issuers {
		issuer := jsonObject(t, raw)
		if issuer["challenges"] != nil {
			t.Errorf("the issuer for ACME directory %v has a DNS challenge", issuer["ca"])
		}
	}
	return policy["subjects"]
}

// storeContractCertificate writes a valid wildcard certificate where Caddy keeps those of each issuer.
func storeContractCertificate(t *testing.T, storageDir string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{contractWildcard},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create the certificate: %v", err)
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for _, issuer := range []string{contractLetsEncrypt, contractZeroSSL} {
		dir := filepath.Join(storageDir, "certificates", issuer, "wildcard_."+contractBaseDomain)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create the storage directory: %v", err)
		}
		for extension, content := range map[string][]byte{".crt": certificate, ".key": []byte("fake"), ".json": []byte("{}")} {
			if err := os.WriteFile(filepath.Join(dir, "wildcard_."+contractBaseDomain+extension), content, 0o600); err != nil {
				t.Fatalf("store the certificate: %v", err)
			}
		}
	}
}

// contractInput is a wildcard host next to a plain host, and the settings they are generated with.
type contractInput struct {
	storageDir string
	email      string
	mode       contractMode
	provider   *caddy.DNSProviderConfig // nil for a wildcard host without a DNS provider
	address    string                   // optional IP address of the wildcard host, whose wildcard a newer host then serves
}

// useProvider makes the wildcard host use a DNS provider with these credentials.
func (in *contractInput) useProvider(providerType string, creds map[string]string) {
	in.provider = &caddy.DNSProviderConfig{ID: contractProviderID, ProviderType: providerType}
	if in.mode.multiCredential {
		in.provider.UseMultiCredentials = true
		in.provider.ZoneCredentials = map[string]caddy.ZoneCredential{contractCredential: {Label: "Contract", Credentials: creds}}
		in.provider.DomainCredentials = map[string]caddy.ZoneMatch{
			contractWildcard: {CredentialUUID: contractCredential, Zone: contractBaseDomain},
		}
	} else {
		in.provider.Credentials = creds
	}
}

// generateContractConfig returns the document for a wildcard host that uses the provider.
func generateContractConfig(t *testing.T, providerType string, creds map[string]string, mode contractMode) map[string]any {
	t.Helper()
	input := contractInput{storageDir: contractStorageDir, email: contractEmail, mode: mode}
	input.useProvider(providerType, creds)
	return input.generate(t)
}

// generate runs the real generator and returns the JSON document Caddy would receive.
func (in contractInput) generate(t *testing.T) map[string]any {
	t.Helper()
	wildcard := contractHost("contract-wildcard", contractWildcard, in.provider)
	hosts := []models.ProxyHost{wildcard, contractHost("contract-sibling", contractSibling, nil)}
	if in.address != "" {
		newer := wildcard
		newer.UUID = "contract-newer"
		hosts[0].DomainNames += "," + in.address
		hosts = append(hosts, newer)
	}
	return in.generateHosts(t, hosts)
}

// contractHost returns an enabled host, with a DNS provider unless provider is nil.
func contractHost(uuid, domains string, provider *caddy.DNSProviderConfig) models.ProxyHost {
	host := models.ProxyHost{UUID: uuid, DomainNames: domains, ForwardHost: "upstream", ForwardPort: 8080, Enabled: true}
	if provider != nil {
		host.DNSProviderID = &provider.ID
		host.DNSProvider = &models.DNSProvider{ID: provider.ID, ProviderType: provider.ProviderType}
	}
	return host
}

// generateHosts is generate for the given hosts.
func (in contractInput) generateHosts(t *testing.T, hosts []models.ProxyHost) map[string]any {
	t.Helper()
	var providers []caddy.DNSProviderConfig
	if in.provider != nil {
		providers = append(providers, *in.provider)

		// Caddy does not read the file while it validates, so the container does not need it.
		if files := caddy.MaterializeCredentialFiles(t.TempDir(), providers); len(files.Failures) > 0 {
			t.Fatalf("write the credential files: %v", files.Failures)
		}
	}

	config, err := caddy.GenerateConfig(hosts, in.storageDir, in.email, "", in.mode.sslProvider,
		in.mode.staging, false, false, false, false, "", nil, nil, nil, nil, providers)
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

// dnsChallenges returns the DNS challenge object of each issuer in the wildcard's policy, by the issuer's ACME
// directory.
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
			if issuer["module"] != "acme" {
				t.Fatalf("unexpected issuer %q for the wildcard", issuer["module"])
			}
			ca, _ := issuer["ca"].(string)
			if _, seen := challenges[ca]; seen {
				t.Fatalf("ACME directory %q covers the wildcard twice", ca)
			}
			challenges[ca] = jsonPath(t, issuer, "challenges", "dns")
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
	ctx, cancel := context.WithTimeout(context.Background(), contractRunTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", "run", "-i", "--rm", "--network", "none",
		"--entrypoint", "/usr/bin/caddy", image, "validate", "--config", "-")
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// caddyRun is what Caddy did with the names it manages. Both maps hold the issuers by name.
type caddyRun struct {
	stored  map[string][]string // issuers of the certificates in Caddy's storage
	refused map[string][]string // issuers Caddy asked without success, in that order
	output  string
}

// runCaddyScript runs Caddy until it has finished with $1 names, then prints its log and the paths of the stored
// certificates below $2. Caddy tries a failed name again after a minute, so each name counts once.
//
// On start, Caddy cleans its storage in the background and deletes empty certificate folders, including one it has just
// made for a new certificate. That name then fails until the retry. A current last_clean.json makes Caddy skip the
// cleaning.
const runCaddyScript = `
cat > /tmp/config.json
mkdir -p "$2"
printf '{"tls":{"timestamp":"%s"}}' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$2/last_clean.json"
/usr/bin/caddy run --config /tmp/config.json > /tmp/caddy.log 2>&1 &
for _ in $(seq 40); do
	[ "$(grep -cE '"msg":"(certificate obtained successfully|will retry)"' /tmp/caddy.log)" -ge "$1" ] && break
	kill -0 $! 2>/dev/null || break
	sleep 0.5
done
cat /tmp/caddy.log
cd "$2/certificates" 2>/dev/null && find . -name '*.crt'
exit 0
`

// runCaddy runs Caddy with the config. "caddy validate" does not show which issuer a name gets. The container has no
// network, so no certificate authority is ever contacted.
func runCaddy(t *testing.T, image string, config map[string]any, names int) caddyRun {
	t.Helper()
	// The admin socket is in a directory of this machine, which the container does not have.
	config = maps.Clone(config)
	config["admin"] = map[string]any{"disabled": true}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal the config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), contractRunTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", "run", "-i", "--rm", "--network", "none", "--entrypoint", "/bin/sh",
		image, "-c", runCaddyScript, "sh", fmt.Sprint(names), contractStorageDir)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run Caddy: %v\n%s", err, out)
	}

	run := caddyRun{stored: make(map[string][]string), refused: make(map[string][]string), output: string(out)}
	for line := range strings.Lines(run.output) {
		line = strings.TrimSpace(line)
		if path, found := strings.CutPrefix(line, "./"); found {
			// <issuer>/<name>/<name>.crt, where the name of a wildcard starts with "wildcard_".
			issuer, file, _ := strings.Cut(path, "/")
			name := strings.Replace(filepath.Dir(file), "wildcard_", "*", 1)
			run.stored[name] = append(run.stored[name], issuer)
			continue
		}
		var entry struct {
			Message    string `json:"msg"`
			Identifier string `json:"identifier"`
			Issuer     string `json:"issuer"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Message == "could not get certificate from issuer" {
			// The log has the case of the URL. Lowercase, as in the storage folder.
			run.refused[entry.Identifier] = append(run.refused[entry.Identifier], strings.ToLower(entry.Issuer))
		}
	}
	return run
}
