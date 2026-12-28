package caddy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

func TestManager_DecryptCredentials(t *testing.T) {
	encryptor, err := crypto.NewEncryptionService(testCaddyEncryptionKey)
	require.NoError(t, err)
	notJSON, err := encryptor.Encrypt([]byte("not json"))
	require.NoError(t, err)

	manager := &Manager{}
	_, err = manager.decryptCredentials("anything", 1)
	require.ErrorIs(t, err, errNoEncryptionKey)
	require.Equal(t, issueNoKey, credentialIssue(err))

	manager.SetSecretCipher(testSecretCipher(t, testCaddyEncryptionKey))
	_, err = manager.decryptCredentials("", 1)
	require.ErrorIs(t, err, errNoSavedCredentials)
	require.Equal(t, issueNoCredentials, credentialIssue(err))

	_, err = manager.decryptCredentials("not-ciphertext", 1)
	require.ErrorContains(t, err, "failed to decrypt credentials")
	require.Equal(t, issueUnreadable, credentialIssue(err))

	_, err = manager.decryptCredentials(notJSON, 1)
	require.ErrorContains(t, err, "failed to parse credentials")

	credentials, err := manager.decryptCredentials(encryptCredentials(t, map[string]string{"api_token": "x"}), 1)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"api_token": "x"}, credentials)
}

// issueFixture is a manager with an ACME email, one wildcard host and the provider it uses.
type issueFixture struct {
	db       *gorm.DB
	client   *MockClient
	manager  *Manager
	provider models.DNSProvider
	host     models.ProxyHost
}

func newIssueFixture(t *testing.T, provider models.DNSProvider) *issueFixture {
	t.Helper()
	t.Setenv("CHARON_ENV", "")
	db := setupTestDB(t)
	require.NoError(t, db.Create(&models.Setting{Key: "caddy.acme_email", Value: "admin@example.org"}).Error)
	enabled := provider.Enabled
	require.NoError(t, db.Create(&provider).Error)
	if !enabled {
		// The column default replaces a false value on create.
		require.NoError(t, db.Model(&provider).Update("enabled", false).Error)
	}
	host := models.ProxyHost{UUID: "host", DomainNames: "*.example.org", ForwardHost: "upstream", ForwardPort: 8080, Enabled: true, DNSProviderID: &provider.ID}
	require.NoError(t, db.Create(&host).Error)

	client := &MockClient{}
	manager := NewManager(client, db, t.TempDir(), "", false, config.SecurityConfig{})
	manager.SetSecretCipher(testSecretCipher(t, testCaddyEncryptionKey))
	return &issueFixture{db: db, client: client, manager: manager, provider: provider, host: host}
}

func (f *issueFixture) stored(t *testing.T) models.DNSProvider {
	t.Helper()
	var provider models.DNSProvider
	require.NoError(t, f.db.First(&provider, f.provider.ID).Error)
	return provider
}

func TestApplyConfig_RecordsAndClearsConfigIssue(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "dnsimple", Enabled: true, LastError: "last test failed",
		CredentialsEncrypted: encryptCredentials(t, map[string]string{"api_token": "fake-secret-value"})})
	before := f.stored(t)

	// Nothing is recorded while Caddy refuses the config, because it keeps running the previous one.
	f.client.LoadError = errors.New("refused")
	require.Error(t, f.manager.ApplyConfig(context.Background()))
	require.Empty(t, f.stored(t).ConfigIssue)

	f.client.LoadError = nil
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	left := f.stored(t)
	require.Equal(t, "The saved credentials are not valid: account_id is required.", left.ConfigIssue)
	require.NotContains(t, left.ConfigIssue, "fake-secret-value")
	require.Equal(t, "last test failed", left.LastError)
	require.True(t, before.UpdatedAt.Equal(left.UpdatedAt), "updated_at does not change")
	require.Equal(t, []string{"*.example.org"}, f.client.LastLoadedConfig.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates)

	// A refused apply keeps the reason too.
	fixed := encryptCredentials(t, map[string]string{"api_token": "fake", "account_id": "1"})
	require.NoError(t, f.db.Model(&f.provider).Update("credentials_encrypted", fixed).Error)
	f.client.LoadError = errors.New("refused")
	require.Error(t, f.manager.ApplyConfig(context.Background()))
	require.NotEmpty(t, f.stored(t).ConfigIssue)

	f.client.LoadError = nil
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Empty(t, f.stored(t).ConfigIssue)
}

func TestApplyConfig_DisabledProviderIssueOnlyWhileInUse(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "cloudflare",
		CredentialsEncrypted: encryptCredentials(t, map[string]string{"api_token": testutil.CloudflareToken("x")})})
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Equal(t, issueDisabled, f.stored(t).ConfigIssue)

	require.NoError(t, f.db.Model(&f.host).Update("enabled", false).Error)
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Empty(t, f.stored(t).ConfigIssue)
}

func TestApplyConfig_ConfigIssueWriteFailureKeepsApply(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "manual", Enabled: true,
		CredentialsEncrypted: encryptCredentials(t, map[string]string{})})
	require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:fail_issue", func(tx *gorm.DB) {
		if tx.Statement.Table == "dns_providers" {
			_ = tx.AddError(errors.New("disk full"))
		}
	}))
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Empty(t, f.stored(t).ConfigIssue)
}

func TestApplyConfig_ZoneCredentialIssues(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "cloudflare", Enabled: true, UseMultiCredentials: true})
	apply := func() string {
		t.Helper()
		require.NoError(t, f.manager.ApplyConfig(context.Background()))
		return f.stored(t).ConfigIssue
	}
	require.Equal(t, "No zone credential matches example.org.", apply())

	zone := models.DNSProviderCredential{UUID: "z", DNSProviderID: f.provider.ID, Label: "Main", ZoneFilter: "example.org", Enabled: true,
		CredentialsEncrypted: "not-ciphertext"}
	require.NoError(t, f.db.Create(&zone).Error)
	require.Equal(t, `Zone credential "Main": `+issueUnreadable, apply())

	invalid := encryptCredentials(t, map[string]string{"api_token": "short-secret"})
	require.NoError(t, f.db.Model(&zone).Update("credentials_encrypted", invalid).Error)
	issue := apply()
	require.Contains(t, issue, `Zone credential "Main": The saved credentials are not valid: `)
	require.NotContains(t, issue, "short-secret")

	valid := encryptCredentials(t, map[string]string{"api_token": testutil.CloudflareToken("x")})
	require.NoError(t, f.db.Model(&zone).Update("credentials_encrypted", valid).Error)
	require.Empty(t, apply())

	require.NoError(t, f.db.Migrator().DropTable(&models.DNSProviderCredential{}))
	require.Equal(t, issueZonesNotLoaded, apply())
}

func TestApplyConfig_KeepsStoredWildcardFromCaddyStorage(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "manual", Enabled: true,
		CredentialsEncrypted: encryptCredentials(t, map[string]string{})})
	storeCertificate(t, f.manager.configDir+"/data", letsEncryptFolder,
		testCertificatePEM(t, "", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), testWildcard))
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Equal(t, issueCannotAutomate, f.stored(t).ConfigIssue)
	require.Empty(t, f.client.LastLoadedConfig.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates)
	require.Equal(t, []string{testWildcard}, f.client.LastLoadedConfig.Apps.TLS.Automation.Policies[0].Subjects)
}

func TestLoadDNSProviders_ReadFailure(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "cloudflare", Enabled: true})
	require.NoError(t, f.db.Migrator().DropTable(&models.DNSProvider{}))
	providers, configs := f.manager.loadDNSProviders(nil, nil)
	require.Empty(t, providers)
	require.Empty(t, configs)
}

// A DNS provider is used with and without an ACME email (GitHub #2500).
func TestApplyConfig_DNSProviderWithoutEmail(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "cloudflare", Enabled: true,
		CredentialsEncrypted: encryptCredentials(t, map[string]string{"api_token": testutil.CloudflareToken("x")})})
	for _, value := range []string{"", "admin@example.org"} {
		require.NoError(t, f.db.Model(&models.Setting{}).Where("key = ?", "caddy.acme_email").Update("value", value).Error)
		require.NoError(t, f.manager.ApplyConfig(context.Background()))
		require.Empty(t, f.stored(t).ConfigIssue)
		policies := f.client.LastLoadedConfig.Apps.TLS.Automation.Policies
		require.Len(t, policies, 1)
		require.Equal(t, []string{testWildcard}, policies[0].Subjects)
	}
}
