package services

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/config"
)

func zipEntryNames(t *testing.T, archivePath string) []string {
	t.Helper()
	r, err := zip.OpenReader(archivePath)
	require.NoError(t, err)
	defer func() { _ = r.Close() }()

	names := make([]string, 0, len(r.File))
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}

func writeZipWithEntries(t *testing.T, archivePath string, files map[string][]byte, withManifest bool, dbName string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(archivePath), 0o700))
	out, err := os.Create(archivePath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	w := zip.NewWriter(out)

	var entries []ManifestEntry
	for name, content := range files {
		fw, err := w.Create(name)
		require.NoError(t, err)
		_, err = fw.Write(content)
		require.NoError(t, err)
		sum := sha256.Sum256(content)
		entries = append(entries, ManifestEntry{
			Path:   filepath.ToSlash(filepath.Clean(name)),
			Size:   int64(len(content)),
			SHA256: hex.EncodeToString(sum[:]),
		})
	}

	if withManifest {
		manifest := BackupManifest{
			FormatVersion: 2,
			CreatedAt:     time.Now().UTC(),
			AppVersion:    "test",
			BackupType:    "manual",
			DatabaseName:  dbName,
			Contents:      entries,
		}
		raw, err := json.Marshal(manifest)
		require.NoError(t, err)
		mw, err := w.Create("manifest.json")
		require.NoError(t, err)
		_, err = mw.Write(raw)
		require.NoError(t, err)
	}

	require.NoError(t, w.Close())
	require.NoError(t, out.Close())
}

func newPathTestService(t *testing.T, dataDir, caddyDir, crowdSecDir string) *BackupService {
	t.Helper()
	require.NoError(t, os.MkdirAll(dataDir, 0o700))
	dbPath := filepath.Join(dataDir, "charon.db")
	createCharonLikeTestDB(t, dbPath, 0)

	cfg := &config.Config{
		DatabasePath:   dbPath,
		CaddyConfigDir: caddyDir,
	}
	cfg.Security.CrowdSecConfigDir = crowdSecDir
	svc := NewBackupService(cfg, nil, nil)
	t.Cleanup(svc.Stop)
	return svc
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestBackupAndRestore_CustomCaddyDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir := filepath.Join(root, "custom-caddy")
	certPath := filepath.Join(caddyDir, "data", "certificates", "acme", "example.com", "example.com.crt")
	writeFile(t, certPath, "original-cert")

	svc := newPathTestService(t, dataDir, caddyDir, "")
	assert.Equal(t, caddyDir, svc.CaddyDir)
	assert.Empty(t, svc.CrowdSecDir)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/data/certificates/acme/example.com/example.com.crt")

	writeFile(t, certPath, "modified-cert")
	_, err = svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)

	got, err := os.ReadFile(certPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "original-cert", string(got))
	assert.NoDirExists(t, filepath.Join(dataDir, "caddy"))
}

func TestBackupAndRestore_DefaultCaddyDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	defaultCaddy := filepath.Join(dataDir, "caddy")
	cfgPath := filepath.Join(defaultCaddy, "caddy.json")
	writeFile(t, cfgPath, `{"v":1}`)

	svc := newPathTestService(t, dataDir, "", "")
	assert.Equal(t, defaultCaddy, svc.CaddyDir)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/caddy.json")

	writeFile(t, cfgPath, `{"v":2}`)
	_, err = svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)

	got, err := os.ReadFile(cfgPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, `{"v":1}`, string(got))
}

func TestBackupAndRestore_RelativeCaddyDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	dataDir := filepath.Join(root, "data")
	relCaddy := filepath.Join("rel", "caddy")
	absCaddy := filepath.Join(root, relCaddy)
	cfgPath := filepath.Join(absCaddy, "config.json")
	writeFile(t, cfgPath, "rel-original")

	svc := newPathTestService(t, dataDir, relCaddy, filepath.Join("rel", "crowdsec"))
	assert.True(t, filepath.IsAbs(svc.CaddyDir))
	assert.Equal(t, absCaddy, svc.CaddyDir)
	assert.True(t, filepath.IsAbs(svc.CrowdSecDir))
	assert.Equal(t, filepath.Join(root, "rel", "crowdsec"), svc.CrowdSecDir)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	writeFile(t, cfgPath, "rel-changed")
	_, err = svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)

	got, err := os.ReadFile(cfgPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "rel-original", string(got))
	assert.NoDirExists(t, filepath.Join(dataDir, "caddy"))
}

func TestBackupAndRestore_CustomCaddyDir_Rollback(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir := filepath.Join(root, "custom-caddy")
	cfgPath := filepath.Join(caddyDir, "config.json")
	writeFile(t, cfgPath, "good-config")

	svc := newPathTestService(t, dataDir, caddyDir, "")

	dbBytes, err := os.ReadFile(filepath.Join(dataDir, svc.DatabaseName)) // #nosec G304 -- test fixture path
	require.NoError(t, err)

	archiveName := "rollback_traversal.zip"
	writeZipWithEntries(t, filepath.Join(svc.BackupDir, archiveName), map[string][]byte{
		"charon.db":            dbBytes,
		"caddy/config.json":    []byte("bad-config"),
		"caddy/../../evil.txt": []byte("escape"),
	}, false, svc.DatabaseName)

	_, err = svc.RestoreBackupSafe(archiveName, "")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRestoreRolledBack)
	assert.Contains(t, err.Error(), "The restore failed. Your previous files were put back")

	got, err := os.ReadFile(cfgPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "good-config", string(got))
	assert.NoDirExists(t, filepath.Join(dataDir, "caddy"))
}

func TestBackupAndRestore_CustomCrowdSecDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	crowdSecDir := filepath.Join(root, "custom-crowdsec")
	profilePath := filepath.Join(crowdSecDir, "profiles.yaml")
	writeFile(t, profilePath, "original-profile")

	svc := newPathTestService(t, dataDir, "", crowdSecDir)
	assert.Equal(t, crowdSecDir, svc.CrowdSecDir)

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "crowdsec/profiles.yaml")

	writeFile(t, profilePath, "modified-profile")
	_, err = svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)

	got, err := os.ReadFile(profilePath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "original-profile", string(got))
	assert.NoDirExists(t, filepath.Join(dataDir, "crowdsec"))
}

func TestBackupAndRestore_CrowdSecUnsetRestoresUnderDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	svc := newPathTestService(t, dataDir, "", "")

	dbBytes, err := os.ReadFile(filepath.Join(dataDir, svc.DatabaseName)) // #nosec G304 -- test fixture path
	require.NoError(t, err)

	archiveName := "crowdsec_default.zip"
	writeZipWithEntries(t, filepath.Join(svc.BackupDir, archiveName), map[string][]byte{
		"charon.db":              dbBytes,
		"crowdsec/profiles.yaml": []byte("restored"),
	}, true, svc.DatabaseName)

	_, err = svc.RestoreBackupSafe(archiveName, "")
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dataDir, "crowdsec", "profiles.yaml")) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "restored", string(got))
}

func TestBackupAndRestore_SymlinkedCaddyDirRoot(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	realCaddy := filepath.Join(root, "real-caddy")
	linkCaddy := filepath.Join(root, "link-caddy")
	writeFile(t, filepath.Join(realCaddy, "data", "cert.pem"), "cert-v1")
	writeFile(t, filepath.Join(realCaddy, caddy.CredentialFilesDir, "secret.json"), "{}")
	require.NoError(t, os.Symlink(realCaddy, linkCaddy))

	svc := newPathTestService(t, dataDir, linkCaddy, "")
	assert.Equal(t, linkCaddy, svc.CaddyDir, "CaddyDir must keep symlinks unresolved")

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/data/cert.pem")
	for _, name := range names {
		assert.NotContains(t, name, "..")
		assert.NotContains(t, name, "caddy/"+caddy.CredentialFilesDir)
	}

	writeFile(t, filepath.Join(realCaddy, "data", "cert.pem"), "cert-v2")
	_, err = svc.RestoreBackupSafe(record.Filename, "")
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(realCaddy, "data", "cert.pem")) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, "cert-v1", string(got))
	assert.NoDirExists(t, filepath.Join(dataDir, "caddy"))
}

func TestBackup_Overlap_CaddyEqualsDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	svc := newPathTestService(t, dataDir, dataDir, "")

	for _, protected := range []string{
		"charon.db-wal",
		"charon.db-shm",
		"charon.db.pending-restore",
		"charon.db.pending-restore-wal",
		"charon.db.pending-restore-shm",
	} {
		writeFile(t, filepath.Join(dataDir, protected), "protected")
	}
	writeFile(t, filepath.Join(svc.BackupDir, "existing.zip"), "old-backup")
	writeFile(t, filepath.Join(dataDir, "caddy.json"), "{}")

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/caddy.json")
	for _, name := range names {
		if !strings.HasPrefix(name, "caddy/") {
			continue
		}
		assert.NotContains(t, name, "charon.db")
		assert.NotContains(t, name, "pending-restore")
		assert.NotContains(t, name, "backups/")
	}
}

func TestBackup_Overlap_CaddyViaSymlinkedParentReachesDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "real", "data")
	symParent := filepath.Join(root, "sym-parent")
	require.NoError(t, os.MkdirAll(dataDir, 0o700))
	require.NoError(t, os.Symlink(filepath.Join(root, "real"), symParent))

	caddyViaSym := filepath.Join(symParent, "data")
	svc := newPathTestService(t, dataDir, caddyViaSym, "")

	writeFile(t, filepath.Join(dataDir, "charon.db.pending-restore"), "pending")
	writeFile(t, filepath.Join(svc.BackupDir, "existing.zip"), "old-backup")
	writeFile(t, filepath.Join(dataDir, "keep.json"), "{}")

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/keep.json")
	for _, name := range names {
		if !strings.HasPrefix(name, "caddy/") {
			continue
		}
		assert.NotContains(t, name, "charon.db")
		assert.NotContains(t, name, "pending-restore")
		assert.NotContains(t, name, "backups/")
	}
}

func TestBackup_Overlap_CrowdSecContainsDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir := filepath.Join(dataDir, "caddy")
	writeFile(t, filepath.Join(caddyDir, "caddy.json"), "{}")
	writeFile(t, filepath.Join(root, "profiles.yaml"), "cs-profile")

	svc := newPathTestService(t, dataDir, caddyDir, root)
	writeFile(t, filepath.Join(dataDir, "charon.db.pending-restore"), "pending")
	writeFile(t, filepath.Join(svc.BackupDir, "existing.zip"), "old-backup")

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "crowdsec/profiles.yaml")
	assert.Contains(t, names, "caddy/caddy.json")
	for _, name := range names {
		if !strings.HasPrefix(name, "crowdsec/") {
			continue
		}
		assert.NotContains(t, name, "charon.db")
		assert.NotContains(t, name, "pending-restore")
		assert.NotContains(t, name, "backups/")
		assert.NotContains(t, name, "caddy/")
	}
}

func TestBackup_Overlap_SymlinkedFileToDBAndBackup(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir := filepath.Join(root, "caddy")
	svc := newPathTestService(t, dataDir, caddyDir, "")

	existingBackup := filepath.Join(svc.BackupDir, "existing.zip")
	writeFile(t, existingBackup, "backup-data")
	writeFile(t, filepath.Join(caddyDir, "keep.json"), "{}")
	require.NoError(t, os.Symlink(filepath.Join(dataDir, svc.DatabaseName), filepath.Join(caddyDir, "db-link")))
	require.NoError(t, os.Symlink(existingBackup, filepath.Join(caddyDir, "backup-link")))

	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/keep.json")
	assert.NotContains(t, names, "caddy/db-link")
	assert.NotContains(t, names, "caddy/backup-link")
}

func TestBackup_Overlap_SameCaddyAndCrowdSecDir(t *testing.T) {
	for _, tc := range []struct {
		name   string
		useSym bool
	}{
		{name: "identical path", useSym: false},
		{name: "symlink alias", useSym: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "data")
			sharedDir := filepath.Join(root, "shared")
			writeFile(t, filepath.Join(sharedDir, "config.yaml"), "shared")
			crowdSecDir := sharedDir
			if tc.useSym {
				crowdSecDir = filepath.Join(root, "shared-link")
				require.NoError(t, os.Symlink(sharedDir, crowdSecDir))
			}

			svc := newPathTestService(t, dataDir, sharedDir, crowdSecDir)
			record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
			require.NoError(t, err)

			names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
			assert.Contains(t, names, "caddy/config.yaml")
			for _, name := range names {
				assert.False(t, strings.HasPrefix(name, "crowdsec/"), "expected no crowdsec entries, got %s", name)
			}
		})
	}
}

func TestBackup_Overlap_CaddyInsideCrowdSecDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	crowdSecDir := filepath.Join(root, "crowdsec")
	caddyDir := filepath.Join(crowdSecDir, "caddy")
	writeFile(t, filepath.Join(caddyDir, "caddy.json"), "{}")
	writeFile(t, filepath.Join(crowdSecDir, "profiles.yaml"), "cs")

	svc := newPathTestService(t, dataDir, caddyDir, crowdSecDir)
	record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
	assert.Contains(t, names, "caddy/caddy.json")
	assert.Contains(t, names, "crowdsec/profiles.yaml")
	assert.NotContains(t, names, "crowdsec/caddy/caddy.json")
}

func TestBackup_Overlap_CaddyInsideBackupDir(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sub   string
		crowd bool
	}{
		{name: "caddy equals backup dir", sub: ""},
		{name: "caddy inside backup dir", sub: "nested-caddy"},
		{name: "crowdsec inside backup dir", sub: "nested-crowdsec", crowd: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "data")
			backupDir := filepath.Join(dataDir, "backups")
			target := backupDir
			if tc.sub != "" {
				target = filepath.Join(backupDir, tc.sub)
			}
			writeFile(t, filepath.Join(target, "should-not-archive.txt"), "nope")

			var svc *BackupService
			if tc.crowd {
				svc = newPathTestService(t, dataDir, filepath.Join(dataDir, "caddy"), target)
			} else {
				svc = newPathTestService(t, dataDir, target, "")
			}

			record, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
			require.NoError(t, err)

			names := zipEntryNames(t, filepath.Join(svc.BackupDir, record.Filename))
			for _, name := range names {
				assert.False(t, strings.HasPrefix(name, "caddy/"), "unexpected caddy entry: %s", name)
				assert.False(t, strings.HasPrefix(name, "crowdsec/"), "unexpected crowdsec entry: %s", name)
			}
		})
	}
}

func TestValidateBackup_RefusesProtectedTargets(t *testing.T) {
	cases := []struct {
		name         string
		caddyEqData  bool
		crowdEqRoot  bool
		entryName    string
		withManifest bool
	}{
		{name: "legacy caddy/charon.db", caddyEqData: true, entryName: "caddy/charon.db"},
		{name: "v2 caddy/charon.db", caddyEqData: true, entryName: "caddy/charon.db", withManifest: true},
		{name: "caddy/charon.db-wal", caddyEqData: true, entryName: "caddy/charon.db-wal"},
		{name: "caddy/charon.db-shm", caddyEqData: true, entryName: "caddy/charon.db-shm"},
		{name: "caddy/charon.db.pending-restore", caddyEqData: true, entryName: "caddy/charon.db.pending-restore"},
		{name: "root pending-restore", entryName: "charon.db.pending-restore"},
		{name: "root pending-restore-wal", entryName: "charon.db.pending-restore-wal"},
		{name: "root pending-restore-shm", entryName: "charon.db.pending-restore-shm"},
		{name: "backups entry", entryName: "backups/existing.zip"},
		{name: "crowdsec overlaps data dir", crowdEqRoot: true, entryName: "crowdsec/data/charon.db"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dataDir := filepath.Join(root, "data")
			caddyDir := filepath.Join(dataDir, "caddy")
			crowdSecDir := ""
			if tc.caddyEqData {
				caddyDir = dataDir
			}
			if tc.crowdEqRoot {
				crowdSecDir = root
			}
			svc := newPathTestService(t, dataDir, caddyDir, crowdSecDir)

			existingBackup := filepath.Join(svc.BackupDir, "existing.zip")
			writeFile(t, existingBackup, "original-backup")
			dbPath := filepath.Join(dataDir, svc.DatabaseName)
			dbBytes, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture path
			require.NoError(t, err)

			archiveName := "crafted.zip"
			writeZipWithEntries(t, filepath.Join(svc.BackupDir, archiveName), map[string][]byte{
				"charon.db":  dbBytes,
				tc.entryName: []byte("overwrite"),
			}, tc.withManifest, svc.DatabaseName)

			beforeBackups, err := svc.ListBackups()
			require.NoError(t, err)

			_, err = svc.ValidateBackup(archiveName, "")
			require.ErrorIs(t, err, ErrBackupValidationFailed)
			assert.Contains(t, err.Error(), tc.entryName)

			_, err = svc.RestoreBackupSafe(archiveName, "")
			require.ErrorIs(t, err, ErrBackupValidationFailed)
			assert.Contains(t, err.Error(), tc.entryName)

			afterBackups, err := svc.ListBackups()
			require.NoError(t, err)
			assert.Len(t, afterBackups, len(beforeBackups), "no safety backup may be created on validation refusal")

			gotDB, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture path
			require.NoError(t, err)
			assert.Equal(t, dbBytes, gotDB)

			gotBackup, err := os.ReadFile(existingBackup) // #nosec G304 -- test fixture path
			require.NoError(t, err)
			assert.Equal(t, "original-backup", string(gotBackup))
		})
	}
}

func TestExtractZip_RefusesProtectedTargetDirectly(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	svc := newPathTestService(t, dataDir, dataDir, "")

	dbPath := filepath.Join(dataDir, svc.DatabaseName)
	originalDB, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)

	archivePath := filepath.Join(root, "direct.zip")
	writeZipWithEntries(t, archivePath, map[string][]byte{
		"caddy/charon.db": []byte("corrupted"),
	}, false, svc.DatabaseName)

	err = svc.extractZip(archivePath, dataDir, nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "caddy/charon.db")

	gotDB, err := os.ReadFile(dbPath) // #nosec G304 -- test fixture path
	require.NoError(t, err)
	assert.Equal(t, originalDB, gotDB)
}

func TestRestore_RejectsParentDirTraversalIntoDataDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	svc := newPathTestService(t, dataDir, filepath.Join(root, "caddy"), "")

	archivePath := filepath.Join(root, "parent-dotdot.zip")
	writeZipWithEntries(t, archivePath, map[string][]byte{
		"caddy/../charon.db.pending-restore": []byte("evil"),
	}, false, svc.DatabaseName)

	err := svc.extractZip(archivePath, dataDir, nil, nil)
	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(dataDir, "charon.db.pending-restore"))
}

func TestIsSameOrInside_EdgeCases(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	siblingDir := filepath.Join(root, "data2")
	require.NoError(t, os.MkdirAll(dataDir, 0o700))
	require.NoError(t, os.MkdirAll(siblingDir, 0o700))

	symDir := filepath.Join(root, "sym-data")
	require.NoError(t, os.Symlink(dataDir, symDir))

	pending := filepath.Join(dataDir, "charon.db.pending-restore")
	pendingViaSym := filepath.Join(symDir, "charon.db.pending-restore")
	brokenLink := filepath.Join(root, "broken-to-pending")
	require.NoError(t, os.Symlink(pending, brokenLink))

	assert.True(t, isSameOrInside(dataDir, dataDir))
	assert.True(t, isSameOrInside(filepath.Join(dataDir, "sub", "file"), dataDir))
	assert.False(t, isSameOrInside(siblingDir, dataDir))
	assert.True(t, isSameOrInside(symDir, dataDir))
	assert.True(t, isSameOrInside(pendingViaSym, pending))
	assert.True(t, isSameOrInside(brokenLink, pending))
	assert.False(t, isSameOrInside("", dataDir))
	assert.False(t, isSameOrInside(dataDir, ""))
}

func TestBackupService_DirectStructFallback(t *testing.T) {
	root := t.TempDir()
	svc := &BackupService{
		DataDir:      root,
		DatabaseName: "charon.db",
	}
	assert.Equal(t, filepath.Join(root, "caddy"), svc.effectiveCaddyDir())
	assert.Equal(t, "", svc.effectiveCrowdSecDir())
}
