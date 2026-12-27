package caddy

import (
	"encoding/json"
	"errors"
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

// planInput is one GenerateConfig call of these tests: an ACME email and Let's Encrypt staging are always set.
type planInput struct {
	hosts     []models.ProxyHost
	redirects []models.RedirectionHost
	providers []DNSProviderConfig
	storage   string
	options   []GenerateConfigOption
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
	opts := append([]GenerateConfigOption{
		WithRedirectionHosts(in.redirects),
		WithDNSIssueSink(func(issues map[uint]string) { out.issues = issues }),
	}, in.options...)
	config, err := GenerateConfig(in.hosts, in.storage, "admin@example.org", "", "letsencrypt",
		true, false, false, false, false, "", nil, nil, nil, nil, in.providers, opts...)
	require.NoError(t, err)
	out.config = config
	return out
}

// subjects returns the subjects of the policies whose first issuer sets a DNS challenge (dns) or not.
func (o planOutput) subjects(dns bool) []string {
	var names []string
	for _, policy := range o.config.Apps.TLS.Automation.Policies {
		if _, has := policy.IssuersRaw[0].(map[string]any)["challenges"]; has == dns {
			names = append(names, policy.Subjects...)
		}
	}
	return names
}

func (o planOutput) skipped() []string {
	return o.config.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates
}

func (o planOutput) automated() []string {
	if o.config.Apps.TLS.Certificates == nil {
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
				ZoneIssues: map[string]string{"example.org": "Zone credential \"Main\": unreadable"},
			}},
			`Zone credential "Main": unreadable`,
		},
		{
			"zone credential invalid", []DNSProviderConfig{{
				ID: testProviderID, ProviderType: "stubinvalid", UseMultiCredentials: true,
				ZoneCredentials: map[string]map[string]string{"example.org": {}}, ZoneLabels: map[string]string{"example.org": "Main"},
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

// One zone of a provider can be unusable while the others work.
func TestGenerateConfig_ZoneCredentialsLeftOutSeparately(t *testing.T) {
	provider := cloudflareConfig(testProviderID)
	provider.UseMultiCredentials = true
	provider.ZoneCredentials = map[string]map[string]string{"example.org": provider.Credentials}
	in := planInput{
		hosts:     []models.ProxyHost{planHost("*.example.org", 1), planHost("*.b.test", 1), planHost("*.a.test", 1)},
		providers: []DNSProviderConfig{provider},
	}
	out := generatePlan(t, in)
	require.Equal(t, []string{"*.example.org"}, out.subjects(true))
	require.Equal(t, []string{"*.a.test", "*.b.test"}, out.skipped())
	require.Equal(t, "No zone credential matches a.test. No zone credential matches b.test.", out.issues[testProviderID])
}

// The four certificate cases of a left-out provider, against files in Caddy's storage.
func TestGenerateConfig_LeftOutWildcardByStoredCertificate(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name  string
		store func(t *testing.T, storage string)
		kept  bool
	}{
		{"valid", func(t *testing.T, storage string) {
			storeCertificate(t, storage, letsEncryptStagingFolder, validCertificatePEM(t, testWildcard))
		}, true},
		{"expired", func(t *testing.T, storage string) {
			storeCertificate(t, storage, letsEncryptStagingFolder, testCertificatePEM(t, "", now.Add(-2*time.Hour), now.Add(-time.Hour), testWildcard))
		}, false},
		{"absent", func(*testing.T, string) {}, false},
		{"from another authority", func(t *testing.T, storage string) {
			storeCertificate(t, storage, letsEncryptFolder, validCertificatePEM(t, testWildcard))
		}, false},
		{"unreadable", func(t *testing.T, storage string) {
			storeCertificate(t, storage, letsEncryptStagingFolder, "garbage")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := t.TempDir()
			tt.store(t, storage)
			out := generatePlan(t, planInput{
				hosts:   []models.ProxyHost{planHost("*.example.org", testProviderID), planHost("app.example.org", 0), planHost("other.test", 0)},
				storage: storage,
			})
			require.Equal(t, issueNotLoaded, out.issues[testProviderID])
			if tt.kept {
				require.Equal(t, []string{"app.example.org", "other.test", "*.example.org"}, out.subjects(false))
				require.Equal(t, []string{"app.example.org"}, out.automated())
				require.Empty(t, out.skipped())
				return
			}
			require.Equal(t, []string{"app.example.org", "other.test"}, out.subjects(false))
			require.Empty(t, out.automated())
			require.Equal(t, []string{"*.example.org"}, out.skipped())
		})
	}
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
