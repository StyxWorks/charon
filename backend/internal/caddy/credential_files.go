package caddy

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

const (
	// CredentialFilesDir is the folder in the Caddy config directory for the DNS credentials Caddy reads from a file. It
	// holds decrypted secrets, so backups leave it out.
	CredentialFilesDir = "dns-credentials"
	// credentialFileMode restricts key files to their owner. Caddy runs as the same user as Charon.
	credentialFileMode os.FileMode = 0o600
	// credentialTempPattern names a key file while it is written.
	credentialTempPattern = ".key-*"
)

// CredentialRef names a set of credentials: a provider's own, or one of its zone credentials.
type CredentialRef struct {
	ProviderID     uint
	CredentialUUID string // empty for the provider's own credentials
}

// CredentialFileResult is the outcome of MaterializeCredentialFiles.
type CredentialFileResult struct {
	Active   map[string]struct{}     // paths the new config may use
	Failures map[CredentialRef]error // credentials whose file could not be written
}

// MaterializeCredentialFiles writes the key files of the providers whose Caddy module reads a credential from a file
// and are in use (GitHub #2488), and puts each path in the credentials under its reserved key. A failure becomes the Issue of that
// provider or zone credential alone. The entries of cfgs are changed, but not the credential maps they came with, so a
// path is never stored. Credentials the provider does not accept get no file: GenerateConfig reports those.
//
// Nothing is removed here, because Caddy may still run, or roll back to, a config that uses an older file.
func MaterializeCredentialFiles(configDir string, cfgs []DNSProviderConfig) CredentialFileResult {
	result := CredentialFileResult{Active: make(map[string]struct{}), Failures: make(map[CredentialRef]error)}
	materialize := func(providerType string, ref CredentialRef, credentials *map[string]string, issue *string) {
		if *issue != "" {
			return
		}
		updated, paths, err := writeCredentialFiles(configDir, providerType, *credentials)
		*credentials = updated
		if err != nil {
			result.Failures[ref] = err
			*issue = issueKeyFile
			return
		}
		for _, path := range paths {
			result.Active[path] = struct{}{}
		}
	}

	for i := range cfgs {
		config := &cfgs[i]
		if config.Unused {
			continue
		}
		materialize(config.ProviderType, CredentialRef{ProviderID: config.ID}, &config.Credentials, &config.Issue)
		config.ZoneCredentials = maps.Clone(config.ZoneCredentials)
		for id, zone := range config.ZoneCredentials {
			materialize(config.ProviderType, CredentialRef{ProviderID: config.ID, CredentialUUID: id}, &zone.Credentials, &zone.Issue)
			config.ZoneCredentials[id] = zone
		}
	}
	return result
}

// writeCredentialFiles returns a copy of the credentials in which the reserved keys hold the paths of the files it wrote,
// and nothing that was stored there before.
func writeCredentialFiles(configDir, providerType string, stored map[string]string) (credentials map[string]string, paths []string, err error) {
	credentials = maps.Clone(stored)
	maps.DeleteFunc(credentials, func(key, _ string) bool { return dnsprovider.IsCredentialPathKey(key) })

	provider, _ := dnsprovider.Global().Get(providerType)
	files, ok := provider.(dnsprovider.FileCredentialProvider)
	if !ok || provider.ValidateCredentials(credentials) != nil {
		return credentials, nil, nil
	}
	contents, err := files.CredentialFiles(credentials)
	if err != nil {
		return credentials, nil, fmt.Errorf("build credential files: %w", err)
	}
	for field, content := range contents {
		path, err := writeCredentialFile(configDir, provider.Type(), content)
		if err != nil {
			return credentials, nil, err
		}
		credentials[dnsprovider.CredentialPathKey(field)] = path
		paths = append(paths, path)
	}
	return credentials, paths, nil
}

// writeCredentialFile stores content under a name made from its hash, so a changed key never overwrites the file of the
// running config. It corrects the permissions of a file that is already there.
func writeCredentialFile(configDir, providerType string, content []byte) (string, error) {
	// Caddy does not run in Charon's working directory, and the config directory may be relative.
	dir, err := filepath.Abs(filepath.Join(configDir, CredentialFilesDir))
	if err == nil {
		err = mkdirAllFunc(dir, configDirMode)
	}
	if err == nil {
		err = requirePlainDirectory(dir)
	}
	if err != nil {
		return "", fmt.Errorf("prepare credential directory: %w", err)
	}
	if err := chmodIfNeeded(dir, configDirMode); err != nil {
		return "", err
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(content))
	path := filepath.Join(dir, fmt.Sprintf("%s-%s.json", providerType, hash[:32]))
	if holdsContent(path, content) && chmodIfNeeded(path, credentialFileMode) == nil {
		return path, nil
	}
	if err := replaceFile(path, credentialTempPattern, content); err != nil {
		return path, fmt.Errorf("write credential file: %w", err)
	}
	return path, nil
}

// holdsContent reports whether path is a regular file, not a link, with exactly this content.
func holdsContent(path string, content []byte) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	existing, err := os.ReadFile(path) // #nosec G304 -- the name is a hash in Charon's own directory
	return err == nil && bytes.Equal(existing, content)
}

// replaceFile writes content to a temporary file next to path and renames it, so path never names half a file. Only the
// owner can read the file. tempPattern names the temporary file, as in os.CreateTemp.
func replaceFile(path, tempPattern string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), tempPattern)
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	// CreateTemp set the mode to 0600, and writing to the existing file keeps it. Sync covers this write too.
	err = writeFileFunc(tmp.Name(), content, credentialFileMode)
	err = errors.Join(err, tmp.Sync(), tmp.Close())
	if err == nil {
		err = renameFunc(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// requirePlainDirectory refuses a link, so key files are neither written to nor removed from another place.
func requirePlainDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("check credential directory: %w", err)
	}
	if !info.IsDir() {
		return errors.New("the credential directory is not a plain directory")
	}
	return nil
}

// pruneCredentialFiles removes the key files that are not in active, and temporary files a crash left behind. Call it
// only after Caddy has loaded the config that uses the active ones.
func pruneCredentialFiles(configDir string, active map[string]struct{}) error {
	dir, err := filepath.Abs(filepath.Join(configDir, CredentialFilesDir))
	if err == nil {
		err = requirePlainDirectory(dir)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := readDirFunc(dir)
	if err != nil {
		return fmt.Errorf("read credential directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if _, inUse := active[path]; inUse || entry.IsDir() {
			continue
		}
		if err := removeFileFunc(path); err != nil {
			failures = append(failures, fmt.Errorf("remove credential file: %w", err))
		}
	}
	return errors.Join(failures...)
}
