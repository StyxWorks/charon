package caddy

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

const googleKeyField = "service_account_json"

var googlePathKey = dnsprovider.CredentialPathKey(googleKeyField)

// googleCredentials returns the credentials of a fake key. Different labels give different keys.
func googleCredentials(label string) map[string]string {
	return map[string]string{googleKeyField: testutil.GoogleServiceAccountKey(map[string]any{"private_key_id": label})}
}

func googleConfig(id uint, label string) DNSProviderConfig {
	return DNSProviderConfig{ID: id, ProviderType: "googleclouddns", Credentials: googleCredentials(label)}
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.Equal(t, want, info.Mode().Perm(), path)
}

// keyFiles returns the names in the key file directory.
func keyFiles(t *testing.T, configDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(configDir, CredentialFilesDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestMaterializeCredentialFiles_WritesOwnerOnlyFile(t *testing.T) {
	// A relative folder, as in the default settings: Caddy does not run in Charon's working directory.
	t.Chdir(t.TempDir())
	configDir := filepath.Join("data", "caddy")
	configs := []DNSProviderConfig{googleConfig(1, "a")}
	stored := configs[0].Credentials

	result := MaterializeCredentialFiles(configDir, configs)
	require.Empty(t, result.Failures)
	path := configs[0].Credentials[googlePathKey]
	require.Equal(t, []string{path}, slices.Collect(maps.Keys(result.Active)))
	require.True(t, filepath.IsAbs(path))
	require.Regexp(t, `/data/caddy/dns-credentials/googleclouddns-[0-9a-f]{32}\.json$`, path)
	requireMode(t, path, 0o600)
	requireMode(t, filepath.Dir(path), 0o700)
	require.NotContains(t, stored, googlePathKey, "the caller's map is not changed")

	content, err := os.ReadFile(path) // #nosec G304 -- path of the test's own file
	require.NoError(t, err)
	require.Contains(t, string(content), testutil.GoogleKeySecret)
	require.Len(t, keyFiles(t, configDir), 1, "no temporary file is left")
}

// An existing file is corrected, and replaced as a whole when it does not hold the key.
func TestMaterializeCredentialFiles_CorrectsExistingFile(t *testing.T) {
	configDir := t.TempDir()
	materialize := func() string {
		t.Helper()
		configs := []DNSProviderConfig{googleConfig(1, "a")}
		require.Empty(t, MaterializeCredentialFiles(configDir, configs).Failures)
		return configs[0].Credentials[googlePathKey]
	}
	path := materialize()
	want, err := os.ReadFile(path) // #nosec G304 -- path of the test's own file
	require.NoError(t, err)
	before, err := os.Stat(path)
	require.NoError(t, err)

	require.NoError(t, os.Chmod(path, 0o644))               // #nosec G302 -- the test loosens it on purpose
	require.NoError(t, os.Chmod(filepath.Dir(path), 0o755)) // #nosec G302 -- the test loosens it on purpose
	materialize()
	requireMode(t, path, 0o600)
	requireMode(t, filepath.Dir(path), 0o700)
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, os.SameFile(before, after), "a correct file is not written again")

	require.NoError(t, os.WriteFile(path, []byte("truncated"), 0o600))
	materialize()
	replaced, err := os.Stat(path)
	require.NoError(t, err)
	require.False(t, os.SameFile(before, replaced), "the file is replaced, not written in place")

	// A link is replaced, and the file it points to is left alone.
	outside := filepath.Join(t.TempDir(), "outside.json")
	require.NoError(t, os.WriteFile(outside, want, 0o600)) // #nosec G703 -- path in the test's own directory
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink(outside, path))
	materialize()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	got, err := os.ReadFile(path) // #nosec G304 -- path of the test's own file
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestMaterializeCredentialFiles_SharedKeyIsOneFile(t *testing.T) {
	configDir := t.TempDir()
	configs := []DNSProviderConfig{googleConfig(1, "a"), googleConfig(2, "a"), googleConfig(3, "b")}
	result := MaterializeCredentialFiles(configDir, configs)
	require.Len(t, result.Active, 2)
	require.Len(t, keyFiles(t, configDir), 2)
	require.Equal(t, configs[0].Credentials[googlePathKey], configs[1].Credentials[googlePathKey])
}

// Only the credential whose file cannot be written is left out.
func TestMaterializeCredentialFiles_FailureIsPerCredential(t *testing.T) {
	configDir := t.TempDir()
	probe := []DNSProviderConfig{googleConfig(1, "bad")}
	MaterializeCredentialFiles(configDir, probe)
	blocked := probe[0].Credentials[googlePathKey]
	require.NoError(t, os.Remove(blocked))
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "in-the-way"), 0o700))

	zones := map[string]ZoneCredential{
		"good": {Label: "Good", Credentials: googleCredentials("good")},
		"bad":  {Label: "Bad", Credentials: googleCredentials("bad")},
	}
	configs := []DNSProviderConfig{
		googleConfig(1, "bad"), googleConfig(2, "good"),
		{ID: 3, ProviderType: "googleclouddns", UseMultiCredentials: true, ZoneCredentials: zones},
	}
	result := MaterializeCredentialFiles(configDir, configs)

	require.Len(t, result.Active, 1)
	require.ElementsMatch(t, []CredentialRef{{ProviderID: 1}, {ProviderID: 3, CredentialUUID: "bad"}}, slices.Collect(maps.Keys(result.Failures)))
	for _, err := range result.Failures {
		require.NotContains(t, err.Error(), testutil.GoogleKeySecret)
	}
	require.Equal(t, issueKeyFile, configs[0].Issue)
	require.NotContains(t, configs[0].Credentials, googlePathKey)
	require.Empty(t, configs[1].Issue)
	require.NotEmpty(t, configs[1].Credentials[googlePathKey])
	require.Empty(t, configs[2].Issue)
	require.Equal(t, issueKeyFile, configs[2].ZoneCredentials["bad"].Issue)
	require.Empty(t, configs[2].ZoneCredentials["good"].Issue)
	require.NotEmpty(t, configs[2].ZoneCredentials["good"].Credentials[googlePathKey])
	require.NotContains(t, zones["good"].Credentials, googlePathKey, "the caller's map is not changed")
	require.Len(t, keyFiles(t, configDir), 2, "the temporary file of the failed write is removed")
}

// A path in the stored credentials never reaches Caddy.
func TestMaterializeCredentialFiles_ClearsReservedKey(t *testing.T) {
	configs := []DNSProviderConfig{
		{ID: 1, ProviderType: "googleclouddns", Credentials: map[string]string{googleKeyField: "{}", googlePathKey: "/etc/passwd"}},
		{ID: 2, ProviderType: "cloudflare", Credentials: map[string]string{"api_token": "x", googlePathKey: "/etc/passwd"}},
		{ID: 3, ProviderType: "missing", Credentials: map[string]string{googlePathKey: "/etc/passwd"}},
		{ID: 4, ProviderType: "googleclouddns", Issue: issueUnreadable},
	}
	configDir := t.TempDir()
	result := MaterializeCredentialFiles(configDir, configs)
	require.Empty(t, result.Active)
	require.Empty(t, result.Failures)
	require.Empty(t, keyFiles(t, configDir))
	for _, config := range configs[:3] {
		require.NotContains(t, config.Credentials, googlePathKey)
		require.Empty(t, config.Issue, "GenerateConfig reports credentials that are not valid")
	}
	require.Equal(t, issueUnreadable, configs[3].Issue)
}

// fileProvider is a plugin that cannot build its file.
type fileProvider struct{ stubProvider }

func (p *fileProvider) CredentialFiles(map[string]string) (map[string][]byte, error) {
	return nil, errors.New("no file")
}

func TestMaterializeCredentialFiles_PluginError(t *testing.T) {
	provider := &fileProvider{stubProvider{providerType: "teststubfile"}}
	require.NoError(t, dnsprovider.Global().Register(provider))
	t.Cleanup(func() { dnsprovider.Global().Unregister(provider.Type()) })
	configs := []DNSProviderConfig{{ID: 1, ProviderType: provider.Type()}}
	result := MaterializeCredentialFiles(t.TempDir(), configs)
	require.ErrorContains(t, result.Failures[CredentialRef{ProviderID: 1}], "no file")
	require.Equal(t, issueKeyFile, configs[0].Issue)
}

func TestCredentialFiles_UnusableDirectory(t *testing.T) {
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep.json")
	require.NoError(t, os.WriteFile(keep, []byte("{}"), 0o600))

	linked := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(linked, CredentialFilesDir)))
	blocked := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))

	for name, configDir := range map[string]string{"a link": linked, "below a file": blocked} {
		t.Run(name, func(t *testing.T) {
			configs := []DNSProviderConfig{googleConfig(1, "a")}
			require.Len(t, MaterializeCredentialFiles(configDir, configs).Failures, 1)
			require.Error(t, pruneCredentialFiles(configDir, nil))
		})
	}
	require.FileExists(t, keep)
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	require.Error(t, replaceFile(filepath.Join(outside, "missing", "key.json"), credentialTempPattern, nil))
}

func TestCredentialFiles_DirectoryModeCannotBeCorrected(t *testing.T) {
	configDir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(configDir, CredentialFilesDir), 0o755)) // #nosec G301 -- the test needs a loose mode
	original := chmodFunc
	t.Cleanup(func() { chmodFunc = original })
	chmodFunc = func(string, os.FileMode) error { return errors.New("denied") }
	require.Len(t, MaterializeCredentialFiles(configDir, []DNSProviderConfig{googleConfig(1, "a")}).Failures, 1)
}

func TestPruneCredentialFiles(t *testing.T) {
	configDir := t.TempDir()
	require.NoError(t, pruneCredentialFiles(configDir, nil), "no directory is not an error")

	configs := []DNSProviderConfig{googleConfig(1, "a"), googleConfig(2, "b")}
	MaterializeCredentialFiles(configDir, configs)
	kept := configs[0].Credentials[googlePathKey]
	leftover := filepath.Join(filepath.Dir(kept), ".key-1")
	require.NoError(t, os.WriteFile(leftover, nil, 0o600))
	require.NoError(t, pruneCredentialFiles(configDir, map[string]struct{}{kept: {}}))
	require.Equal(t, []string{filepath.Base(kept)}, keyFiles(t, configDir))

	original := removeFileFunc
	t.Cleanup(func() { removeFileFunc = original })
	removeFileFunc = func(string) error { return errors.New("denied") }
	require.ErrorContains(t, pruneCredentialFiles(configDir, nil), "denied")

	original2 := readDirFunc
	t.Cleanup(func() { readDirFunc = original2 })
	readDirFunc = func(string) ([]os.DirEntry, error) { return nil, errors.New("unreadable") }
	require.ErrorContains(t, pruneCredentialFiles(configDir, nil), "unreadable")
}

// loadedKeyPath returns the key file path in the config Caddy accepted last.
func (f *issueFixture) loadedKeyPath(t *testing.T) string {
	t.Helper()
	challenges := f.client.LastLoadedConfig.Apps.TLS.Automation.Policies[0].IssuersRaw[0].(map[string]any)["challenges"].(map[string]any)
	path, ok := challenges["dns"].(map[string]any)["provider"].(map[string]any)["gcp_application_default"].(string)
	require.True(t, ok)
	return path
}

func (f *issueFixture) saveCredentials(t *testing.T, creds map[string]string) {
	t.Helper()
	require.NoError(t, f.db.Model(&f.provider).Update("credentials_encrypted", encryptCredentials(t, creds)).Error)
}

func newGoogleFixture(t *testing.T) *issueFixture {
	t.Helper()
	return newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "googleclouddns", Enabled: true,
		CredentialsEncrypted: encryptCredentials(t, googleCredentials("old"))})
}

// The file lives as long as a config that Caddy runs, or falls back to, needs it (GitHub #2488).
func TestApplyConfig_CredentialFileLifecycle(t *testing.T) {
	logs := &testutil.SyncBuffer{}
	logger.Init(true, logs)
	t.Cleanup(func() { logger.Init(false, os.Stdout) })
	f := newGoogleFixture(t)
	configDir := f.manager.configDir
	apply := func() error { return f.manager.ApplyConfig(context.Background()) }

	require.NoError(t, apply())
	require.Empty(t, f.stored(t).ConfigIssue)
	oldKey := f.loadedKeyPath(t)
	require.FileExists(t, oldKey)

	// A refused apply removes nothing: the rollback loads the config that uses the old key.
	f.saveCredentials(t, googleCredentials("new"))
	f.client.LoadError = errors.New("refused")
	require.Error(t, apply())
	require.FileExists(t, oldKey)
	require.Len(t, keyFiles(t, configDir), 2)

	f.client.LoadError = nil
	require.NoError(t, apply())
	newKey := f.loadedKeyPath(t)
	require.NotEqual(t, oldKey, newKey)
	require.Equal(t, []string{filepath.Base(newKey)}, keyFiles(t, configDir))

	// A key that no longer passes is named, and its file goes away.
	f.saveCredentials(t, map[string]string{googleKeyField: testutil.GoogleServiceAccountKey(map[string]any{"token_uri": "https://attacker.test"})}) // #nosec G101 -- fake fixture, holds no key
	require.NoError(t, apply())
	require.Contains(t, f.stored(t).ConfigIssue, "token_uri")
	require.NotContains(t, f.stored(t).ConfigIssue, "attacker")
	require.Empty(t, keyFiles(t, configDir))

	// No host uses the provider any more.
	f.saveCredentials(t, googleCredentials("new"))
	require.NoError(t, apply())
	require.Len(t, keyFiles(t, configDir), 1)
	require.NoError(t, f.db.Model(&f.host).Update("enabled", false).Error)
	require.NoError(t, apply())
	require.Empty(t, keyFiles(t, configDir))

	snapshots, err := f.manager.listSnapshots()
	require.NoError(t, err)
	for _, snapshot := range snapshots {
		raw, readErr := os.ReadFile(snapshot) // #nosec G304 -- path of the test's own file
		require.NoError(t, readErr)
		require.NotContains(t, string(raw), testutil.GoogleKeySecret)
	}
	require.NotContains(t, logs.String(), testutil.GoogleKeySecret)
}

func TestApplyConfig_CredentialFileFailureLeavesOutTheProvider(t *testing.T) {
	f := newGoogleFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.manager.configDir, CredentialFilesDir), nil, 0o600))
	require.NoError(t, f.manager.ApplyConfig(context.Background()), "neither the write nor the clean-up fails the apply")
	require.Equal(t, issueKeyFile, f.stored(t).ConfigIssue)
	require.Equal(t, []string{"*.example.org"}, f.client.LastLoadedConfig.Apps.HTTP.Servers["charon_server"].AutoHTTPS.SkipCertificates)
}

func TestApplyConfig_ZoneCredentialFiles(t *testing.T) {
	f := newIssueFixture(t, models.DNSProvider{UUID: "p", ProviderType: "googleclouddns", Enabled: true, UseMultiCredentials: true})
	require.NoError(t, f.db.Create(&models.DNSProviderCredential{UUID: "z", DNSProviderID: f.provider.ID, Label: "Main", ZoneFilter: "example.org",
		Enabled: true, CredentialsEncrypted: encryptCredentials(t, googleCredentials("zone"))}).Error)
	require.NoError(t, f.manager.ApplyConfig(context.Background()))
	require.Empty(t, f.stored(t).ConfigIssue)
	require.FileExists(t, f.loadedKeyPath(t))
}
