package caddy

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// zoneFixture is a provider in multi-credential mode with zone credentials, given as UUID and zone filter. The token of
// each credential is its UUID.
type zoneFixture struct {
	*issueFixture
}

func newZoneFixture(t *testing.T, providerType string, credentials ...[2]string) zoneFixture {
	t.Helper()
	f := zoneFixture{newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: providerType, Enabled: true, UseMultiCredentials: true})}
	require.NoError(t, f.db.AutoMigrate(&models.RedirectionHost{}))
	require.NoError(t, f.db.Delete(&f.host).Error)
	for _, credential := range credentials {
		token := map[string]string{"api_token": testutil.CloudflareToken(credential[0]), "token": credential[0]}
		require.NoError(t, f.db.Create(&models.DNSProviderCredential{
			UUID: credential[0], DNSProviderID: f.provider.ID, Label: credential[0], ZoneFilter: credential[1], Enabled: true,
			PropagationTimeout: 90, CredentialsEncrypted: encryptCredentials(t, token),
		}).Error)
	}
	return f
}

func (f zoneFixture) addHost(t *testing.T, domains string) {
	t.Helper()
	require.NoError(t, f.db.Create(&models.ProxyHost{
		UUID: domains, DomainNames: domains, ForwardHost: "upstream", ForwardPort: 8080, Enabled: true, DNSProviderID: &f.provider.ID,
	}).Error)
}

func (f zoneFixture) addRedirect(t *testing.T, domains string, providerID *uint) {
	t.Helper()
	require.NoError(t, f.db.Create(&models.RedirectionHost{
		UUID: domains, DomainNames: domains, TargetURL: "https://target.test", StatusCode: 301, Enabled: true, DNSProviderID: providerID,
	}).Error)
}

// zonePolicy is one DNS-01 policy: the zone passed to the provider, the credential's token and the names.
type zonePolicy struct {
	zone, token string
	names       []string
}

// apply returns the DNS-01 policies in config order, the names of the HTTP-01 policy, and the recorded reason.
func (f zoneFixture) apply(t *testing.T) (dns []zonePolicy, plain []string, issue string) {
	t.Helper()
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	for _, policy := range f.client.LastLoadedConfig.Apps.TLS.Automation.Policies {
		issuer := policy.IssuersRaw[0].(map[string]any)
		if issuer["module"] == "internal" {
			continue
		}
		challenges, ok := issuer["challenges"].(map[string]any)
		if !ok {
			plain = append(plain, policy.Subjects...)
			continue
		}
		provider := challenges["dns"].(map[string]any)["provider"].(map[string]any)
		zone, _ := provider["zone"].(string)
		token, ok := provider["token"].(string)
		if !ok {
			token = provider["api_token"].(string)
		}
		dns = append(dns, zonePolicy{zone: zone, token: token, names: policy.Subjects})
	}
	return dns, plain, f.stored(t).ConfigIssue
}

func registerMultiCredProvider(t *testing.T) string {
	t.Helper()
	provider := &multiCredTestProvider{}
	require.NoError(t, dnsprovider.Global().Register(provider))
	t.Cleanup(func() { dnsprovider.Global().Unregister(provider.Type()) })
	return provider.Type()
}

// Every domain of a host is matched, wherever it is in the list (GitHub #2495).
func TestZoneCredentials_WildcardAnywhereInTheHost(t *testing.T) {
	token := testutil.CloudflareToken("a")
	for _, domains := range []string{
		"*.example.com,foo.example.com,bar.example.com",
		"foo.example.com,*.example.com,bar.example.com",
		"foo.example.com, bar.example.com, *.Example.com.",
	} {
		t.Run(domains, func(t *testing.T) {
			f := newZoneFixture(t, "cloudflare", [2]string{"a", "*.example.com"})
			f.addHost(t, domains)
			dns, plain, issue := f.apply(t)
			require.Len(t, dns, 1)
			require.Equal(t, token, dns[0].token)
			require.ElementsMatch(t, []string{"*.example.com", "foo.example.com", "bar.example.com"}, dns[0].names)
			require.Empty(t, plain)
			require.Empty(t, issue)
		})
	}
}

// A filter without a wildcard covers only its own zone name, so the plain names use HTTP-01. Caddy serves
// foo.example.com with the managed wildcard certificate, so only the names that no wildcard covers are reported.
func TestZoneCredentials_DomainsWithoutAMatchAreLeftOut(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "example.com"})
	f.addHost(t, "foo.example.com,*.example.com,deep.foo.example.com,*.other.test,app.other.test,192.0.2.1")
	dns, plain, issue := f.apply(t)
	require.Equal(t, []zonePolicy{{token: testutil.CloudflareToken("a"), names: []string{"*.example.com"}}}, dns)
	require.ElementsMatch(t, []string{"foo.example.com", "deep.foo.example.com", "app.other.test"}, plain)
	require.Equal(t, "No zone credential matches app.other.test. No zone credential matches deep.foo.example.com. "+
		"No zone credential matches other.test.", issue)
	require.Equal(t, []string{"*.other.test"}, f.client.LastLoadedConfig.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates)
}

// The name stays in the HTTP-01 policy, which keeps the user's certificate authority if the wildcard goes away.
func TestZoneCredentials_NameServedByTheWildcardIsNotReported(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "example.com"})
	f.addHost(t, "foo.example.com,*.example.com")
	dns, plain, issue := f.apply(t)
	require.Equal(t, []zonePolicy{{token: testutil.CloudflareToken("a"), names: []string{"*.example.com"}}}, dns)
	require.Equal(t, []string{"foo.example.com"}, plain)
	require.Empty(t, issue)
}

// A wildcard whose credential cannot be used serves nothing, so the name below it is still reported.
func TestZoneCredentials_NameBelowAnUnusableWildcardIsReported(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "example.com"})
	require.NoError(t, f.db.Model(&models.DNSProviderCredential{}).Where("uuid = ?", "a").Update("credentials_encrypted", "not-ciphertext").Error)
	f.addHost(t, "foo.example.com,*.example.com")
	dns, _, issue := f.apply(t)
	require.Empty(t, dns)
	require.Equal(t, `No zone credential matches foo.example.com. Zone credential "a": `+issueUnreadable, issue)
}

func TestZoneCredentials_TwoCredentialsOnOneHost(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"b", "example.org"}, [2]string{"a", "example.com"})
	f.addHost(t, "*.example.org,example.org,*.example.com")
	dns, _, issue := f.apply(t)
	require.Equal(t, []zonePolicy{
		{token: testutil.CloudflareToken("a"), names: []string{"*.example.com"}},
		{token: testutil.CloudflareToken("b"), names: []string{"*.example.org", "example.org"}},
	}, dns)
	require.Empty(t, issue)
}

// One credential for two zones and a catch-all for the rest. Only a provider that takes a zone gets a policy per zone.
func TestZoneCredentials_OneCredentialWithTwoZones(t *testing.T) {
	const hosts = "*.example.org,example.org,*.sub.example.com,*.rest.test,*.more.test"
	credentials := [][2]string{{"a", "example.org,*.example.com"}, {"b", ""}}

	t.Run("provider without zone support", func(t *testing.T) {
		f := newZoneFixture(t, "cloudflare", credentials...)
		f.addHost(t, hosts)
		dns, _, issue := f.apply(t)
		require.Equal(t, []zonePolicy{
			{token: testutil.CloudflareToken("a"), names: []string{"*.example.org", "example.org", "*.sub.example.com"}},
			{token: testutil.CloudflareToken("b"), names: []string{"*.rest.test", "*.more.test"}},
		}, dns)
		require.Empty(t, issue)
	})
	t.Run("provider with zone support", func(t *testing.T) {
		f := newZoneFixture(t, registerMultiCredProvider(t), credentials...)
		f.addHost(t, hosts)
		dns, _, issue := f.apply(t)
		require.Equal(t, []zonePolicy{
			{zone: "example.com", token: "a", names: []string{"*.sub.example.com"}},
			{zone: "example.org", token: "a", names: []string{"*.example.org", "example.org"}},
			{zone: "more.test", token: "b", names: []string{"*.more.test"}},
			{zone: "rest.test", token: "b", names: []string{"*.rest.test"}},
		}, dns)
		require.Empty(t, issue)
	})
}

func TestZoneCredentials_RedirectionHostOnly(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "example.com"})
	f.addRedirect(t, "*.example.com", &f.provider.ID)
	dns, _, issue := f.apply(t)
	require.Equal(t, []zonePolicy{{token: testutil.CloudflareToken("a"), names: []string{"*.example.com"}}}, dns)
	require.Empty(t, issue)
}

// A redirection host owns the certificate of a domain it shares with a proxy host, so the proxy host's provider neither
// serves nor reports it.
func TestZoneCredentials_DomainOwnedByAnotherHost(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "example.com"})
	f.addRedirect(t, "app.other.test", nil)
	f.addHost(t, "*.example.com,app.other.test")
	dns, plain, issue := f.apply(t)
	require.Equal(t, []zonePolicy{{token: testutil.CloudflareToken("a"), names: []string{"*.example.com"}}}, dns)
	require.Equal(t, []string{"app.other.test"}, plain)
	require.Empty(t, issue)
}

// Hosts store punycode, while a zone filter may hold the Unicode form.
func TestZoneCredentials_InternationalName(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "Пример.рф"})
	f.addHost(t, "*.xn--e1afmkfd.xn--p1ai")
	dns, _, issue := f.apply(t)
	require.Equal(t, []zonePolicy{{token: testutil.CloudflareToken("a"), names: []string{"*.xn--e1afmkfd.xn--p1ai"}}}, dns)
	require.Empty(t, issue)
}

// One reason covers every zone of a credential that cannot be used.
func TestZoneCredentials_UnusableCredentialReportedOnce(t *testing.T) {
	f := newZoneFixture(t, registerMultiCredProvider(t), [2]string{"a", "example.com,example.org"})
	require.NoError(t, f.db.Model(&models.DNSProviderCredential{}).Where("uuid = ?", "a").Update("credentials_encrypted", "not-ciphertext").Error)
	f.addHost(t, "*.example.com,*.example.org")
	dns, plain, issue := f.apply(t)
	require.Empty(t, dns)
	require.Empty(t, plain)
	require.Equal(t, `Zone credential "a": `+issueUnreadable, issue)
}

// Zone credentials kept from earlier are not used while multi-credential mode is off (GitHub #2497).
func TestZoneCredentials_NotUsedWithTheModeOff(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"zone", "*.example.com"}, [2]string{"all", ""})
	own := testutil.CloudflareToken("own")
	require.NoError(t, f.db.Model(&f.provider).UpdateColumns(map[string]any{
		"use_multi_credentials": false, "credentials_encrypted": encryptCredentials(t, map[string]string{"api_token": own}),
	}).Error)
	f.addHost(t, "*.example.com")

	dns, _, issue := f.apply(t)
	require.Empty(t, issue)
	require.Len(t, dns, 1)
	require.Equal(t, own, dns[0].token)
}

func TestZoneCredentials_SameOutputOnRepeatedRuns(t *testing.T) {
	f := newZoneFixture(t, registerMultiCredProvider(t), [2]string{"d", "d.test"}, [2]string{"c", "c.test,cc.test"}, [2]string{"b", "b.test"}, [2]string{"a", "*.a.test"})
	f.addHost(t, "*.d.test,*.x.a.test,*.cc.test,*.none2.test")
	f.addHost(t, "*.b.test,*.c.test,*.none1.test")
	var first string
	for range 20 {
		_, _, issue := f.apply(t)
		raw, err := json.Marshal(f.client.LastLoadedConfig.Apps.TLS)
		require.NoError(t, err)
		if first == "" {
			first = string(raw) + issue
		}
		require.Equal(t, first, string(raw)+issue)
	}
}

// Only the domains of enabled hosts that use the provider are matched, and only the credentials they need are read.
func TestLoadDNSProviders_ZoneCredentials(t *testing.T) {
	f := newZoneFixture(t, "cloudflare", [2]string{"a", "*.example.org"}, [2]string{"unused", "unused.test"}, [2]string{"off", "off.test"})
	require.NoError(t, f.db.Model(&models.DNSProviderCredential{}).Where("uuid = ?", "off").Update("enabled", false).Error)

	other := uint(99)
	disabled, foreign, none := f.host, f.host, f.host
	disabled.Enabled, disabled.DomainNames = false, "*.x.example.org"
	foreign.DNSProviderID, foreign.DomainNames = &other, "*.y.example.org"
	none.DNSProviderID, none.DomainNames = nil, "*.z.example.org"
	used := f.host
	used.DomainNames = "*.Example.org, app.example.org.,*.off.test,https://bad.example.org"
	redirect := models.RedirectionHost{DomainNames: "*.r.example.org", Enabled: true, DNSProviderID: &f.provider.ID}

	_, configs := f.manager.loadDNSProviders([]models.ProxyHost{disabled, foreign, none, used}, []models.RedirectionHost{redirect})
	require.Len(t, configs, 1)
	match := ZoneMatch{CredentialUUID: "a", Zone: "example.org"}
	require.Equal(t, map[string]ZoneMatch{"*.example.org": match, "app.example.org": match, "*.r.example.org": match}, configs[0].DomainCredentials)
	require.Equal(t, map[string]ZoneCredential{"a": {
		Label: "a", PropagationTimeout: 90,
		Credentials: map[string]string{"api_token": testutil.CloudflareToken("a"), "token": "a"},
	}}, configs[0].ZoneCredentials)
}

// The propagation timeout is the zone credential's, else the provider's, else the plugin default (GitHub #2490).
func TestGenerateConfig_PropagationTimeoutPrecedence(t *testing.T) {
	plugin, ok := dnsprovider.Global().Get("cloudflare")
	require.True(t, ok)
	recommended := int64(plugin.PropagationTimeout().Seconds())

	for _, tc := range []struct {
		name           string
		zone, provider int
		multi          bool
		want           int64
	}{
		{"provider", 0, 200, false, 200},
		{"plugin default", 0, 0, false, recommended},
		{"negative provider", 0, -5, false, recommended},
		{"zone credential", 45, 200, true, 45},
		{"zone credential without a value", 0, 200, true, 200},
		{"neither", 0, 0, true, recommended},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credentials := map[string]string{"api_token": testutil.CloudflareToken("t")}
			policies, unusable, issue := buildDNSPolicies(DNSProviderConfig{
				ProviderType: "cloudflare", PropagationTimeout: tc.provider, Credentials: credentials, UseMultiCredentials: tc.multi,
				ZoneCredentials:   map[string]ZoneCredential{"a": {Credentials: credentials, PropagationTimeout: tc.zone}},
				DomainCredentials: map[string]ZoneMatch{"*.example.com": {CredentialUUID: "a", Zone: "example.com"}},
			}, []string{"*.example.com"}, issuerSettings{acmeEmail: "a@example.com", sslProvider: "letsencrypt"})
			require.Empty(t, issue)
			require.Empty(t, unusable)
			require.Len(t, policies, 1)
			dns := policies[0].IssuersRaw[0].(map[string]any)["challenges"].(map[string]any)["dns"].(map[string]any)
			require.Equal(t, tc.want*1_000_000_000, dns["propagation_timeout"])
		})
	}
}
