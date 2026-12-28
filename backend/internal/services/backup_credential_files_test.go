package services

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/caddy"
)

// The key files hold decrypted credentials, and the next apply writes them again (GitHub #2488).
func TestBackup_LeavesOutCredentialFiles(t *testing.T) {
	svc := newOptionsTestService(t, nil)
	caddyDir := filepath.Join(svc.DataDir, "caddy")
	for _, name := range []string{
		"config-1.json",
		filepath.Join(caddy.CredentialFilesDir, "googleclouddns-1.json"),
		filepath.Join(caddy.CredentialFilesDir, "nested", "key.json"),
		filepath.Join("data", caddy.CredentialFilesDir, "kept.json"),
	} {
		path := filepath.Join(caddyDir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	}

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	archive, err := zip.OpenReader(filepath.Join(svc.BackupDir, record.Filename))
	require.NoError(t, err)
	t.Cleanup(func() { _ = archive.Close() })
	var names []string
	for _, file := range archive.File {
		names = append(names, file.Name)
	}
	require.Contains(t, names, "caddy/config-1.json")
	require.Contains(t, names, "caddy/data/dns-credentials/kept.json")
	for _, name := range names {
		require.NotContains(t, name, "caddy/dns-credentials")
	}
	require.FileExists(t, filepath.Join(caddyDir, caddy.CredentialFilesDir, "googleclouddns-1.json"))
}
