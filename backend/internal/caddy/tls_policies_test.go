package caddy

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/custom"
)

const testProviderID = uint(1)

// planInput is one GenerateConfig call of these tests. Let's Encrypt staging is always set, an ACME email unless noEmail.
type planInput struct {
	hosts     []models.ProxyHost
	redirects []models.RedirectionHost
	providers []DNSProviderConfig
	storage   string
	options   []GenerateConfigOption
	noEmail   bool
}

// planOutput is the certificate part of a generated config.
type planOutput struct {
	config *Config
	issues map[uint]string
}

func generatePlan(t *testing.T, in planInput) planOutput {
	t.Helper()
	t.Setenv("CHARON_ENV", "")
	if in.storage == "" {
		in.storage = t.TempDir()
	}
	var out planOutput
	email := "admin@example.org"
	if in.noEmail {
		email = ""
	}
	opts := append([]GenerateConfigOption{
		WithRedirectionHosts(in.redirects),
		WithDNSIssueSink(func(issues map[uint]string) { out.issues = issues }),
	}, in.options...)
	config, err := GenerateConfig(in.hosts, in.storage, email, "", "letsencrypt",
		true, false, false, false, false, "", nil, nil, nil, nil, in.providers, opts...)
	require.NoError(t, err)
	if config.Apps.TLS != nil && config.Apps.TLS.Automation != nil {
		policies := config.Apps.TLS.Automation.Policies
		seen := make(map[string]bool)
		for i, policy := range policies {
			for _, subject := range policy.Subjects {
				require.False(t, seen[subject], "%s is in two policies", subject)
				seen[subject] = true
			}
			require.True(t, len(policy.Subjects) > 0 || i == len(policies)-1, "Caddy uses the first policy that applies, and one without subjects applies to every name")
		}
	}
	out.config = config
	return out
}

// subjects returns the subjects of the policies that use a public authority, with a DNS challenge (dns) or without one.
func (o planOutput) subjects(dns bool) []string {
	return o.subjectsWhere(func(issuer map[string]any) bool {
		_, has := issuer["challenges"]
		return issuer["module"] != "internal" && has == dns
	})
}

// localSubjects returns the subjects of the policies that use Caddy's local authority.
func (o planOutput) localSubjects() []string {
	return o.subjectsWhere(func(issuer map[string]any) bool { return issuer["module"] == "internal" })
}

// subjectsWhere returns the subjects of the policies whose first issuer matches.
func (o planOutput) subjectsWhere(match func(issuer map[string]any) bool) []string {
	var names []string
	for _, policy := range o.config.Apps.TLS.Automation.Policies {
		if match(policy.IssuersRaw[0].(map[string]any)) {
			names = append(names, policy.Subjects...)
		}
	}
	return names
}

func (o planOutput) skipped() []string {
	return o.config.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates
}

func (o planOutput) automated() []string {
	if o.config.Apps.TLS == nil || o.config.Apps.TLS.Certificates == nil {
		return nil
	}
	return o.config.Apps.TLS.Certificates.Automate
}

func planHost(domains string, providerID uint) models.ProxyHost {
	host := models.ProxyHost{UUID: domains, DomainNames: domains, ForwardHost: "upstream", ForwardPort: 8080, Enabled: true}
	if providerID != 0 {
		host.DNSProviderID = &providerID
		host.DNSProvider = &models.DNSProvider{ID: providerID}
	}
	return host
}

func cloudflareConfig(id uint) DNSProviderConfig {
	return DNSProviderConfig{ID: id, ProviderType: "cloudflare", Credentials: map[string]string{"api_token": testutil.CloudflareToken("plan")}}
}

// zoneCredentialConfig is a provider in multi-credential mode with one credential per zone, matched to the zone's own name
// and its wildcard. The credential's UUID is the zone.
func zoneCredentialConfig(id uint, providerType string, byZone map[string]map[string]string) DNSProviderConfig {
	config := DNSProviderConfig{
		ID: id, ProviderType: providerType, UseMultiCredentials: true,
		ZoneCredentials: make(map[string]ZoneCredential), DomainCredentials: make(map[string]ZoneMatch),
	}
	for zone, credentials := range byZone {
		config.ZoneCredentials[zone] = ZoneCredential{Label: zone, Credentials: credentials}
		config.DomainCredentials[zone] = ZoneMatch{CredentialUUID: zone, Zone: zone}
		config.DomainCredentials["*."+zone] = ZoneMatch{CredentialUUID: zone, Zone: zone}
	}
	return config
}

// stubProvider is a provider whose validation and config are set by the test.
type stubProvider struct {
	multiCredTestProvider
	providerType string
	validate     error
	config       map[string]any
}

func (p *stubProvider) Type() string                                      { return p.providerType }
func (p *stubProvider) ValidateCredentials(map[string]string) error       { return p.validate }
func (p *stubProvider) SupportsMultiCredential() bool                     { return false }
func (p *stubProvider) BuildCaddyConfig(map[string]string) map[string]any { return p.config }

func registerStub(t *testing.T, provider *stubProvider) {
	t.Helper()
	require.NoError(t, dnsprovider.Global().Register(provider))
	t.Cleanup(func() { dnsprovider.Global().Unregister(provider.providerType) })
}

// Every way a provider can be unusable takes the same path (GitHub #2488).
func TestGenerateConfig_ProviderLeftOut(t *testing.T) {
	registerStub(t, &stubProvider{providerType: "stubnil"})
	registerStub(t, &stubProvider{providerType: "stubinvalid", validate: errors.New("token is required"), config: map[string]any{"name": "x"}})
	valid := map[string]string{"api_token": testutil.CloudflareToken("plan")}
	match := ZoneMatch{CredentialUUID: "z", Zone: "example.org"}
	exampleOrgMatch := map[string]ZoneMatch{"example.org": match, "*.example.org": match}

	tests := []struct {
		name      string
		providers []DNSProviderConfig
		issue     string
	}{
		{"not loaded", nil, issueNotLoaded},
		{"reason from the caller", []DNSProviderConfig{{ID: testProviderID, ProviderType: "cloudflare", Issue: issueDisabled, Credentials: valid}}, issueDisabled},
		{
			"type not registered", []DNSProviderConfig{{ID: testProviderID, ProviderType: "missing_plugin"}},
			`The provider type "missing_plugin" is not available. If it comes from a plugin, check that the plugin is loaded.`,
		},
		{"webhook", []DNSProviderConfig{{ID: testProviderID, ProviderType: "webhook"}}, issueCannotAutomate},
		{"script", []DNSProviderConfig{{ID: testProviderID, ProviderType: "script"}}, issueCannotAutomate},
		{"manual", []DNSProviderConfig{{ID: testProviderID, ProviderType: "manual"}}, issueCannotAutomate},
		{
			"invalid credentials", []DNSProviderConfig{{ID: testProviderID, ProviderType: "stubinvalid"}},
			"The saved credentials are not valid: token is required.",
		},
		{
			"dnsimple without an account ID",
			[]DNSProviderConfig{{ID: testProviderID, ProviderType: "dnsimple", Credentials: map[string]string{"api_token": "fake"}}},
			"The saved credentials are not valid: account_id is required.",
		},
		{"no config", []DNSProviderConfig{{ID: testProviderID, ProviderType: "stubnil"}}, issueNoConfig},
		{
			"no zone credential matches", []DNSProviderConfig{{ID: testProviderID, ProviderType: "cloudflare", UseMultiCredentials: true}},
			"No zone credential matches example.org.",
		},
		{
			"zone credential unreadable", []DNSProviderConfig{{
				ID: testProviderID, ProviderType: "cloudflare", UseMultiCredentials: true,
				ZoneCredentials:   map[string]ZoneCredential{"z": {Label: "Main", Issue: issueUnreadable}},
				DomainCredentials: exampleOrgMatch,
			}},
			`Zone credential "Main": ` + issueUnreadable,
		},
		{
			"zone credential invalid", []DNSProviderConfig{{
				ID: testProviderID, ProviderType: "stubinvalid", UseMultiCredentials: true,
				ZoneCredentials: map[string]ZoneCredential{"z": {Label: "Main"}}, DomainCredentials: exampleOrgMatch,
			}},
			`Zone credential "Main": The saved credentials are not valid: token is required.`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := generatePlan(t, planInput{
				hosts: []models.ProxyHost{
					planHost("example.org,*.example.org", testProviderID),
					planHost("app.example.org", 0),
					planHost("*.other.test", 2),
				},
				providers: append(slices.Clone(tt.providers), cloudflareConfig(2)),
			})
			require.Equal(t, map[uint]string{testProviderID: tt.issue}, out.issues)
			require.Equal(t, []string{"*.other.test"}, out.subjects(true), "the usable provider keeps its policy")
			require.ElementsMatch(t, []string{"app.example.org", "example.org"}, out.subjects(false))
			require.Equal(t, []string{"*.example.org"}, out.skipped())
			require.Empty(t, out.automated())

			// The plain names keep the user's certificate authority and email.
			policies := out.config.Apps.TLS.Automation.Policies
			issuer := policies[len(policies)-1].IssuersRaw[0].(map[string]any)
			require.Equal(t, "admin@example.org", issuer["email"])
			require.Equal(t, "https://acme-staging-v02.api.letsencrypt.org/directory", issuer["ca"])
		})
	}
}

func TestGenerateConfig_UsableProvidersReportNothing(t *testing.T) {
	out := generatePlan(t, planInput{
		hosts: []models.ProxyHost{planHost("*.example.org", testProviderID)},
		// Provider 2 is unusable, but no host needs it.
		providers: []DNSProviderConfig{cloudflareConfig(testProviderID), {ID: 2, Issue: issueDisabled}},
	})
	require.Empty(t, out.issues)
	require.Empty(t, out.skipped())
	require.Equal(t, []string{"*.example.org"}, out.subjects(true))

	raw, err := json.Marshal(out.config)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "skip_certificates")
	require.NotContains(t, string(raw), "automate\"")
}

// DNS-01 cannot issue for an IP address. Caddy refuses a config that lists an address in two policies, which happened when
// another host served the wildcard and left this one with only its address.
func TestGenerateConfig_DNSPolicyExcludesIPAddresses(t *testing.T) {
	multi := zoneCredentialConfig(testProviderID, "cloudflare", map[string]map[string]string{"example.org": cloudflareConfig(0).Credentials})
	for name, provider := range map[string]DNSProviderConfig{"one credential": cloudflareConfig(testProviderID), "zone credentials": multi} {
		t.Run(name, func(t *testing.T) {
			out := generatePlan(t, planInput{
				hosts:     []models.ProxyHost{planHost("*.example.org,192.168.1.1,2001:db8::1", testProviderID)},
				providers: []DNSProviderConfig{provider},
			})
			require.Equal(t, []string{"*.example.org"}, out.subjects(true))
			require.Empty(t, out.subjects(false))
			require.Equal(t, []string{"192.168.1.1", "2001:db8::1"}, out.localSubjects())
			require.Empty(t, out.issues)
		})
	}

	t.Run("only the address is left", func(t *testing.T) {
		out := generatePlan(t, planInput{
			hosts:     []models.ProxyHost{planHost("*.example.org,192.168.1.1", testProviderID), planHost("*.example.org", 2)},
			providers: []DNSProviderConfig{cloudflareConfig(testProviderID), cloudflareConfig(2)},
		})
		require.Equal(t, []string{"*.example.org"}, out.subjects(true))
		require.Empty(t, out.subjects(false))
		require.Equal(t, []string{"192.168.1.1"}, out.localSubjects())
	})
}

// No authority Charon uses issues for a public IP address, so Caddy's local authority does, whatever the settings are
// (GitHub #2504).
func TestGenerateConfig_AddressesGetLocalCertificates(t *testing.T) {
	prefixed := planHost("203.0.113.7", 0)
	prefixed.UUID, prefixed.PathPrefix = "prefixed", "/app"
	redirect := models.RedirectionHost{UUID: "redirect", DomainNames: "old.example.org,203.0.113.8", TargetURL: "https://app.example.org", StatusCode: 301, Enabled: true}
	disabled := planHost("off.example.org,203.0.113.9", 0)
	disabled.Enabled = false

	for _, tt := range []struct {
		name      string
		hosts     []models.ProxyHost
		redirects []models.RedirectionHost
		addresses []string
		others    []string // the subjects of the HTTP-01 policy
		skip      []string // addresses without automatic HTTPS, as on hosts with only addresses
	}{
		{name: "mixed host", hosts: []models.ProxyHost{planHost("app.example.org,203.0.113.7,2001:db8::1", 0)},
			addresses: []string{"2001:db8::1", "203.0.113.7"}, others: []string{"app.example.org"}},
		{name: "mixed redirection host", redirects: []models.RedirectionHost{redirect},
			addresses: []string{"203.0.113.8"}, others: []string{"old.example.org"}},
		{name: "next to internal names", hosts: []models.ProxyHost{planHost("nas.local,203.0.113.7", 0)},
			addresses: []string{"203.0.113.7"}},
		{name: "next to a skipped wildcard", hosts: []models.ProxyHost{planHost("*.example.org,203.0.113.7", 0)},
			addresses: []string{"203.0.113.7"}},
		{name: "same address on two hosts", hosts: []models.ProxyHost{planHost("app.example.org,203.0.113.7", 0), prefixed},
			addresses: []string{"203.0.113.7"}, others: []string{"app.example.org"}, skip: []string{"203.0.113.7"}},
		{name: "only an address", hosts: []models.ProxyHost{planHost("203.0.113.7", 0)},
			addresses: []string{"203.0.113.7"}, skip: []string{"203.0.113.7"}},
		{name: "disabled host", hosts: []models.ProxyHost{planHost("app.example.org", 0), disabled}, others: []string{"app.example.org"}},
	} {
		for _, noEmail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/email=%t", tt.name, !noEmail), func(t *testing.T) {
				out := generatePlan(t, planInput{hosts: tt.hosts, redirects: tt.redirects, noEmail: noEmail})
				require.Equal(t, tt.addresses, out.localSubjects())
				require.Equal(t, tt.others, out.subjects(false))
				require.Equal(t, tt.skip, out.config.Apps.HTTP.Servers["charon_server"].AutoHTTPS.Skip)
			})
		}
	}
}

// One zone of a provider can be unusable while the others work.
func TestGenerateConfig_ZoneCredentialsLeftOutSeparately(t *testing.T) {
	provider := zoneCredentialConfig(testProviderID, "cloudflare", map[string]map[string]string{"example.org": cloudflareConfig(0).Credentials})
	in := planInput{
		hosts:     []models.ProxyHost{planHost("*.example.org", 1), planHost("*.b.test", 1), planHost("*.a.test", 1)},
		providers: []DNSProviderConfig{provider},
	}
	out := generatePlan(t, in)
	require.Equal(t, []string{"*.example.org"}, out.subjects(true))
	require.Equal(t, []string{"*.a.test", "*.b.test"}, out.skipped())
	require.Equal(t, "No zone credential matches a.test. No zone credential matches b.test.", out.issues[testProviderID])
}

// deletedProviderHost still names a provider whose row is gone.
func deletedProviderHost(domains string) models.ProxyHost {
	host := planHost(domains, testProviderID)
	host.DNSProvider = nil
	return host
}

// The certificate cases of every wildcard that cannot be renewed, against files in Caddy's storage.
func TestGenerateConfig_UnrenewableWildcardByStoredCertificate(t *testing.T) {
	siblings := []models.ProxyHost{planHost("app.example.org", 0), planHost("other.test", 0)}
	withWildcard := func(host models.ProxyHost) planInput {
		return planInput{hosts: append([]models.ProxyHost{host}, siblings...)}
	}
	redirect := planInput{hosts: siblings, redirects: []models.RedirectionHost{
		{UUID: "r", DomainNames: testWildcard, TargetURL: "https://x.test", StatusCode: 301, Enabled: true},
	}}
	leftOutWithoutEmail := withWildcard(planHost(testWildcard, testProviderID))
	leftOutWithoutEmail.noEmail = true
	noneWithoutEmail := withWildcard(planHost(testWildcard, 0))
	noneWithoutEmail.noEmail = true

	scenarios := []struct {
		name   string
		input  planInput
		issues map[uint]string
	}{
		{"provider left out", withWildcard(planHost(testWildcard, testProviderID)), map[uint]string{testProviderID: issueNotLoaded}},
		{"no provider", withWildcard(planHost(testWildcard, 0)), nil},
		{"deleted provider", withWildcard(deletedProviderHost(testWildcard)), nil},
		{"redirection host without a provider", redirect, nil},
		{"no email", leftOutWithoutEmail, map[uint]string{testProviderID: issueNotLoaded}},
		{"no email and no provider", noneWithoutEmail, nil},
	}

	now := time.Now()
	expired := testCertificatePEM(t, "", now.Add(-2*time.Hour), now.Add(-time.Hour), testWildcard)
	certificates := []struct {
		name           string
		certificate    string // empty stores nothing
		otherAuthority bool
		kept           bool
	}{
		{"valid", validCertificatePEM(t, testWildcard), false, true},
		{"expired", expired, false, false},
		{"absent", "", false, false},
		{"from another authority", validCertificatePEM(t, testWildcard), true, false},
		{"unreadable", "garbage", false, true},
	}

	for _, scenario := range scenarios {
		for _, tt := range certificates {
			t.Run(scenario.name+"/"+tt.name, func(t *testing.T) {
				in := scenario.input
				in.storage = t.TempDir()
				if tt.certificate != "" {
					issuer := letsEncryptStagingFolder
					if tt.otherAuthority {
						issuer = letsEncryptFolder
					}
					storeCertificate(t, in.storage, issuer, tt.certificate)
				}
				out := generatePlan(t, in)

				if len(scenario.issues) == 0 {
					require.Empty(t, out.issues)
				} else {
					require.Equal(t, scenario.issues, out.issues)
				}
				require.Empty(t, out.subjects(true))
				plain := []string{"app.example.org", "other.test"}
				if tt.kept {
					plain = append(plain, testWildcard)
					require.Equal(t, []string{"app.example.org"}, out.automated())
					require.Empty(t, out.skipped())
				} else {
					require.Empty(t, out.automated())
					require.Equal(t, []string{testWildcard}, out.skipped())
				}
				require.Equal(t, plain, out.subjects(false))
			})
		}
	}
}

func TestGenerateConfig_NoProviderSplitsMixedHost(t *testing.T) {
	out := generatePlan(t, planInput{hosts: []models.ProxyHost{
		planHost("example.org,*.example.org,nas.local,192.0.2.7", 0), planHost("*.other.test", 2),
	}, providers: []DNSProviderConfig{cloudflareConfig(2)}})
	require.Empty(t, out.issues)
	require.Equal(t, []string{"*.example.org"}, out.skipped())
	require.Equal(t, []string{"*.other.test"}, out.subjects(true))
	require.Equal(t, []string{"example.org"}, out.subjects(false))
	require.Equal(t, []string{"192.0.2.7"}, out.localSubjects())

	policy := out.config.Apps.TLS.Automation.Policies[1]
	issuer := policy.IssuersRaw[0].(map[string]any)
	require.Equal(t, "admin@example.org", issuer["email"])
	require.Equal(t, "https://acme-staging-v02.api.letsencrypt.org/directory", issuer["ca"])
}

// Two hosts claim one wildcard: only the owner's provider counts.
func TestGenerateConfig_NoProviderWildcardClaimedTwice(t *testing.T) {
	with, without := planHost(testWildcard, 2), planHost(testWildcard, 0)
	providers := []DNSProviderConfig{cloudflareConfig(2)}

	out := generatePlan(t, planInput{hosts: []models.ProxyHost{without, with}, providers: providers})
	require.Equal(t, []string{testWildcard}, out.subjects(true))
	require.Empty(t, out.skipped())

	out = generatePlan(t, planInput{hosts: []models.ProxyHost{with, without}, providers: providers})
	require.Empty(t, out.subjects(true))
	require.Equal(t, []string{testWildcard}, out.skipped())
}

// DNS providers do not need an ACME email (GitHub #2500).
func TestGenerateConfig_NoEmailUsesDNSProviders(t *testing.T) {
	out := generatePlan(t, planInput{
		noEmail: true,
		hosts:   []models.ProxyHost{planHost("*.example.org", 1), planHost("*.other.test", 2), planHost("plain.test", 3)},
		providers: []DNSProviderConfig{
			cloudflareConfig(1), {ID: 2, ProviderType: "cloudflare", Issue: issueDisabled}, cloudflareConfig(3), cloudflareConfig(4),
		},
	})
	require.Equal(t, map[uint]string{2: issueDisabled}, out.issues)
	require.Equal(t, []string{"*.example.org"}, out.subjects(true))
	require.Equal(t, []string{"plain.test"}, out.subjects(false))
	require.Equal(t, []string{"*.other.test"}, out.skipped())
}

// The host has no provider to flag, so one log line names every wildcard that needs one.
func TestGenerateConfig_WarnsOnceAboutWildcardsWithoutProvider(t *testing.T) {
	const message = "Wildcard domains without a DNS provider"
	custom := planHost("*.custom.test", 0)
	custom.CertificateID = mustProviderID(7)
	custom.Certificate = &models.SSLCertificate{
		ID: 7, UUID: "custom", Provider: "custom", PrivateKey: "fake key", Certificate: validCertificatePEM(t, "*.custom.test"),
	}
	fine := []models.ProxyHost{custom, planHost("*.lan", 0), planHost("app.example.org", 0)}

	logs := captureCaddyLogs(t)
	out := generatePlan(t, planInput{hosts: fine})
	require.NotContains(t, logs.String(), message)
	require.Equal(t, []string{"*.custom.test"}, out.skipped())
	require.Len(t, out.config.Apps.TLS.Certificates.LoadPEM, 1, "the custom certificate is still served")

	generatePlan(t, planInput{hosts: append(fine, planHost("*.b.test", 0), deletedProviderHost("*.a.test"))})
	require.Equal(t, 1, strings.Count(logs.String(), message))
	require.Contains(t, logs.String(), `domains="[*.b.test *.a.test]"`)
}

func everythingStored(string, []string) bool { return true }

func TestGenerateConfig_AutomatesOnlyNamesUnderKeptWildcard(t *testing.T) {
	disabled := planHost("disabled.example.org", 0)
	disabled.Enabled = false
	customExact := planHost("exact.example.org", 0)
	customExact.CertificateID = mustProviderID(7)
	customExact.Certificate = &models.SSLCertificate{
		ID: 7, UUID: "custom", Provider: "custom", PrivateKey: "fake key", Certificate: validCertificatePEM(t, "exact.example.org"),
	}
	out := generatePlan(t, planInput{
		hosts: []models.ProxyHost{
			planHost("*.example.org", testProviderID),
			planHost("b.example.org,example.org,deep.app.example.org,192.0.2.7", 0),
			planHost("*.sub.example.org,sub.example.org", 2),
			disabled, customExact,
		},
		redirects: []models.RedirectionHost{{UUID: "r", DomainNames: "a.example.org", TargetURL: "https://x.test", StatusCode: 301, Enabled: true}},
		providers: []DNSProviderConfig{cloudflareConfig(2)},
		options:   []GenerateConfigOption{withStoredCertificates(everythingStored)},
	})
	require.Equal(t, []string{"a.example.org", "b.example.org", "sub.example.org"}, out.automated())
	require.Len(t, out.config.Apps.TLS.Certificates.LoadPEM, 1, "automate and load_pem exist together")
}

func TestGenerateConfig_CustomWildcardCertificateStopsAutomate(t *testing.T) {
	host := planHost("*.example.org", testProviderID)
	host.CertificateID = mustProviderID(7)
	host.Certificate = &models.SSLCertificate{
		ID: 7, UUID: "custom", Provider: "custom", PrivateKey: "fake key", Certificate: validCertificatePEM(t, testWildcard),
	}
	out := generatePlan(t, planInput{
		hosts:   []models.ProxyHost{host, planHost("app.example.org", 0)},
		options: []GenerateConfigOption{withStoredCertificates(everythingStored)},
	})
	require.Empty(t, out.automated())
	require.Len(t, out.config.Apps.TLS.Certificates.LoadPEM, 1)
}

// Caddy's local authority serves these names only while no policy lists them and they are not skipped.
func TestGenerateConfig_LeftOutInternalNamesStayWithCaddy(t *testing.T) {
	for _, stored := range []bool{true, false} {
		out := generatePlan(t, planInput{
			hosts: []models.ProxyHost{
				planHost("*.home.arpa,nas.home.arpa,*.lan,app.lan,*.example.lan,localhost,192.0.2.7", testProviderID),
			},
			options: []GenerateConfigOption{withStoredCertificates(func(string, []string) bool { return stored })},
		})
		if stored {
			require.Equal(t, []string{"*.example.lan", "app.lan"}, sortedUnique(out.subjects(false)))
			require.Empty(t, out.skipped())
			continue
		}
		require.Equal(t, []string{"app.lan"}, out.subjects(false))
		require.Equal(t, []string{"*.example.lan"}, out.skipped())
	}
}

// The same wildcards of a host without a provider, with and without an email.
func TestGenerateConfig_InternalWildcardsWithoutProviderStayWithCaddy(t *testing.T) {
	for _, noEmail := range []bool{true, false} {
		out := generatePlan(t, planInput{
			noEmail: noEmail,
			hosts:   []models.ProxyHost{planHost("*.home.arpa,*.lan,*.example.lan", 0)},
			options: []GenerateConfigOption{withStoredCertificates(everythingStored)},
		})
		require.Empty(t, out.skipped())
		require.Equal(t, []string{"*.example.lan"}, out.subjects(false))
	}
}

// A public policy that lists an internal name leaves it without a certificate (GitHub #2523).
func TestGenerateConfig_InternalNamesAreInNoPolicy(t *testing.T) {
	credentials := cloudflareConfig(0).Credentials
	matched := zoneCredentialConfig(testProviderID, "cloudflare", map[string]map[string]string{"example.org": credentials})
	internalNames := []string{
		"localhost", "app.localhost", "nas.local", "nas.internal", "nas.home.arpa", "*.local", "*.home.arpa", "*.app.internal", "*.lan",
	}
	catchAll := zoneCredentialConfig(testProviderID, "cloudflare", map[string]map[string]string{"example.org": credentials})
	for _, name := range internalNames {
		catchAll.DomainCredentials[name] = ZoneMatch{CredentialUUID: "example.org"}
	}

	// A host uses its provider only when it has a wildcard.
	setups := []struct {
		name       string
		public     string
		providerID uint
		providers  []DNSProviderConfig
	}{
		{"no provider", "example.org", 0, nil},
		{"one credential", testWildcard, testProviderID, []DNSProviderConfig{cloudflareConfig(testProviderID)}},
		{"zone credentials", testWildcard, testProviderID, []DNSProviderConfig{matched}},
		{"zone credentials that match every name", testWildcard, testProviderID, []DNSProviderConfig{catchAll}},
	}
	for _, setup := range setups {
		dns := setup.providerID != 0
		for _, name := range internalNames {
			t.Run(setup.name+"/"+name, func(t *testing.T) {
				out := generatePlan(t, planInput{
					hosts:     []models.ProxyHost{planHost(name+","+setup.public, setup.providerID)},
					providers: setup.providers,
				})
				require.Equal(t, []string{setup.public}, out.subjects(dns))
				require.Empty(t, out.subjects(!dns))
				require.Empty(t, out.skipped())
				require.Empty(t, out.issues)
			})
		}

		t.Run(setup.name+"/only internal names", func(t *testing.T) {
			for _, noEmail := range []bool{false, true} {
				out := generatePlan(t, planInput{
					hosts:     []models.ProxyHost{planHost(strings.Join(internalNames, ","), setup.providerID)},
					providers: setup.providers,
					noEmail:   noEmail,
				})
				require.Len(t, out.config.Apps.TLS.Automation.Policies, 1)
				require.Empty(t, out.subjects(false))
				require.NotContains(t, out.config.Apps.TLS.Automation.Policies[0].IssuersRaw[0], "challenges")
				require.Empty(t, out.skipped())
				require.Empty(t, out.issues)
			}
		})
	}
}

// Names without an internal ending stay public, because Caddy treats them so.
func TestGenerateConfig_OtherHomeNamesKeepTheirPolicy(t *testing.T) {
	out := generatePlan(t, planInput{hosts: []models.ProxyHost{planHost("nas,nas.lan", 0)}})
	require.Equal(t, []string{"nas", "nas.lan"}, out.subjects(false))
}

// The provider is not needed for a host with only internal names, so its state is not reported.
func TestGenerateConfig_UnusableProviderWithOnlyInternalNames(t *testing.T) {
	out := generatePlan(t, planInput{hosts: []models.ProxyHost{planHost("nas.local,*.home.arpa", testProviderID)}})
	require.Empty(t, out.issues)
	require.Empty(t, out.skipped())
	require.Empty(t, out.subjects(false))
}

// With nothing left to name, one policy without subjects still carries the user's settings.
func TestGenerateConfig_OnlySkippedWildcardKeepsDefaultPolicy(t *testing.T) {
	out := generatePlan(t, planInput{hosts: []models.ProxyHost{planHost("*.example.org", testProviderID)}})
	policies := out.config.Apps.TLS.Automation.Policies
	require.Len(t, policies, 1)
	require.Empty(t, policies[0].Subjects)
	require.Equal(t, []string{"*.example.org"}, out.skipped())
}

func TestGenerateConfig_LeftOutIgnoresWildcardOwnedByAnotherHost(t *testing.T) {
	out := generatePlan(t, planInput{
		// The newer host owns the wildcard and its provider works.
		hosts:     []models.ProxyHost{planHost("*.example.org", testProviderID), planHost("*.example.org", 2)},
		providers: []DNSProviderConfig{cloudflareConfig(2)},
	})
	require.Empty(t, out.issues)
	require.Empty(t, out.skipped())
	require.Equal(t, []string{"*.example.org"}, out.subjects(true))
}

func TestGenerateConfig_E2EModeSkipsNothing(t *testing.T) {
	t.Setenv("CHARON_ENV", "e2e")
	var issues map[uint]string
	config, err := GenerateConfig(
		[]models.ProxyHost{planHost("*.example.org", 2), planHost("*.a.test", 1), planHost("app.example.org", 0)},
		t.TempDir(), "", "", "", false, false, false, false, false, "", nil, nil, nil, nil, nil,
		withStoredCertificates(everythingStored), WithDNSIssueSink(func(reported map[uint]string) { issues = reported }))
	require.NoError(t, err)
	var subjects []string
	for _, policy := range config.Apps.TLS.Automation.Policies {
		require.Equal(t, []any{map[string]any{"module": "internal"}}, policy.IssuersRaw)
		subjects = append(subjects, policy.Subjects...)
	}
	require.Equal(t, []string{"*.a.test", "*.example.org", "app.example.org"}, subjects)
	require.Empty(t, config.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates)
	require.Nil(t, config.Apps.TLS.Certificates)
	require.Empty(t, issues)
}

func TestGenerateConfig_LeftOutOutputIsStable(t *testing.T) {
	hosts := make([]models.ProxyHost, 0, 14)
	for i, letter := range strings.Split("gfedcba", "") {
		hosts = append(hosts, planHost("*."+letter+".test,"+letter+".test", uint(i+1)))
		custom := planHost(letter+".custom.test", 0)
		custom.CertificateID = mustProviderID(uint(i + 1))
		custom.Certificate = &models.SSLCertificate{UUID: letter, Provider: "custom", PrivateKey: "fake key", Certificate: "fake certificate " + letter}
		hosts = append(hosts, custom)
	}
	storage := t.TempDir()
	providers := []DNSProviderConfig{cloudflareConfig(2), cloudflareConfig(4), cloudflareConfig(6)}
	first, err := json.Marshal(generatePlan(t, planInput{hosts: hosts, providers: providers, storage: storage}).config)
	require.NoError(t, err)
	for range 20 {
		again, err := json.Marshal(generatePlan(t, planInput{hosts: hosts, providers: providers, storage: storage}).config)
		require.NoError(t, err)
		require.Equal(t, string(first), string(again))
	}
}

func TestPlanInternalCertificates_WithoutNamesCoversEverything(t *testing.T) {
	plan := planInternalCertificates(nil)
	require.Len(t, plan.policies, 1)
	require.Empty(t, plan.policies[0].Subjects)
}

// Both authorities are ACME services, so they take the same DNS-01 challenge (GitHub #2521). Without a usable email the
// setting still applies, except for ZeroSSL, which needs one (GitHub #2500).
func TestGenerateConfig_CertificateAuthorities(t *testing.T) {
	const (
		email     = "admin@example.org"
		unusable  = "{env.HOME}@example.org"
		stagingCA = "https://acme-staging-v02.api.letsencrypt.org/directory"
		zeroSSLCA = "https://acme.zerossl.com/v2/DV90"
	)
	t.Setenv("CHARON_ENV", "")
	settings := []struct {
		name        string
		email       string
		sslProvider string
		staging     bool
		cas         []string // empty for Let's Encrypt production, which is Caddy's default
	}{
		{"letsencrypt", email, "letsencrypt", false, []string{""}},
		{"letsencrypt staging", email, "letsencrypt", true, []string{stagingCA}},
		{"zerossl", email, "zerossl", false, []string{zeroSSLCA}},
		{"both", email, "both", false, []string{"", zeroSSLCA}},
		{"unset", email, "", false, []string{"", zeroSSLCA}},
		// A test system must not get trusted certificates from the fallback.
		{"unset staging", email, "", true, []string{stagingCA}},
		{"no email/letsencrypt", "", "letsencrypt", false, []string{""}},
		{"no email/letsencrypt staging", "", "letsencrypt", true, []string{stagingCA}},
		{"no email/zerossl", "", "zerossl", false, []string{""}},
		{"no email/both", "", "both", false, []string{""}},
		{"no email/unset", "", "", false, []string{""}},
		{"no email/unset staging", "", "", true, []string{stagingCA}},
		{"unusable email/letsencrypt staging", unusable, "letsencrypt", true, []string{stagingCA}},
		{"unusable email/zerossl", unusable, "zerossl", false, []string{""}},
		{"unusable email/unset", unusable, "", false, []string{""}},
	}

	credentials := map[string]string{"api_token": testutil.CloudflareToken("authority")}
	single := DNSProviderConfig{ID: testProviderID, ProviderType: "cloudflare", Credentials: credentials, PropagationTimeout: 5}
	multi := zoneCredentialConfig(testProviderID, "cloudflare", map[string]map[string]string{"example.org": credentials})
	multi.PropagationTimeout = 5
	challenges := map[string]any{"dns": map[string]any{
		"provider":            map[string]any{"name": "cloudflare", "api_token": credentials["api_token"]},
		"propagation_timeout": int64(5_000_000_000),
	}}
	shapes := []struct {
		name       string
		domains    string
		providerID uint
		providers  []DNSProviderConfig
		challenges map[string]any
	}{
		{"plain name", "app.example.org", 0, nil, nil},
		{"no public name", "nas.local", 0, nil, nil},
		{"DNS-01", testWildcard, testProviderID, []DNSProviderConfig{single}, challenges},
		{"DNS-01 with zone credentials", testWildcard, testProviderID, []DNSProviderConfig{multi}, challenges},
	}

	for _, setting := range settings {
		for _, shape := range shapes {
			t.Run(setting.name+"/"+shape.name, func(t *testing.T) {
				var want []any
				for _, ca := range setting.cas {
					issuer := map[string]any{"module": "acme"}
					if setting.email == email {
						issuer["email"] = email
					}
					if ca != "" {
						issuer["ca"] = ca
					}
					if shape.challenges != nil {
						issuer["challenges"] = shape.challenges
					}
					want = append(want, issuer)
				}

				config, err := GenerateConfig([]models.ProxyHost{planHost(shape.domains, shape.providerID)}, t.TempDir(), setting.email, "",
					setting.sslProvider, setting.staging, false, false, false, false, "", nil, nil, nil, nil, shape.providers)
				require.NoError(t, err)
				require.Len(t, config.Apps.TLS.Automation.Policies, 1)
				require.Equal(t, want, config.Apps.TLS.Automation.Policies[0].IssuersRaw)
			})
		}
	}
}
