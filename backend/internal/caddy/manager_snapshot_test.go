package caddy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
)

// listeningCaddyClient reports the admin address it dials, as the real client does.
type listeningCaddyClient struct {
	switchableCaddyClient
	listen string
}

func (c *listeningCaddyClient) AdminListen() string { return c.listen }

// TestManager_Rollback_KeepsAdminAddressInUse: a snapshot can name an admin address from older settings. The loaded
// configuration names the address the manager dials, and the snapshot file stays as it was.
func TestManager_Rollback_KeepsAdminAddressInUse(t *testing.T) {
	const socket = "unix//run/charon/admin.sock|0600"
	defaultListen := resolveGenerateConfigOptions(nil).adminListen
	require.NotEmpty(t, defaultListen)

	for name, tc := range map[string]struct {
		snapshot string
		listen   string
		want     string
	}{
		"other address in the snapshot": {
			snapshot: `{"admin":{"listen":"127.0.0.1:2019"},"apps":{"http":{}}}`, listen: socket, want: socket,
		},
		"no admin section in the snapshot": {snapshot: `{"apps":{"http":{}}}`, listen: socket, want: socket},
		"client without an address": {
			snapshot: `{"admin":{"listen":"127.0.0.1:2019"},"apps":{"http":{}}}`, want: defaultListen,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config-1.json")
			require.NoError(t, os.WriteFile(path, []byte(tc.snapshot), 0o600))
			client := &listeningCaddyClient{listen: tc.listen}

			require.NoError(t, NewManager(client, nil, dir, "", false, config.SecurityConfig{}).rollback(context.Background()))

			require.NotNil(t, client.last.Admin)
			assert.Equal(t, tc.want, client.last.Admin.Listen)
			assert.NotNil(t, client.last.Apps.HTTP, "the rest of the snapshot is loaded")
			assert.Equal(t, map[string]string{path: tc.snapshot}, readTree(t, dir))
		})
	}
}

// TestManager_ApplyConfig_RefusedApplyKeepsAcceptedSnapshot: a refused apply removes its own snapshot only, also when
// it follows an accepted apply at once. The next start then loads the configuration that was accepted last.
func TestManager_ApplyConfig_RefusedApplyKeepsAcceptedSnapshot(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	dir := t.TempDir()
	client := &switchableCaddyClient{}
	manager := newSecuredManager(client, db, dir)
	require.NoError(t, manager.ApplyConfig(context.Background()))
	changeStoredConfig(t, db)
	require.NoError(t, manager.ApplyConfig(context.Background()))
	accepted, err := manager.listSnapshots()
	require.NoError(t, err)
	require.Len(t, accepted, 2, "every accepted apply has its own snapshot")

	client.loadErr = errors.New("refused by the proxy")
	require.Error(t, manager.ApplyConfig(context.Background()))

	after, err := manager.listSnapshots()
	require.NoError(t, err)
	assert.Equal(t, accepted, after)

	failSettingsQueries(db)
	restartedClient := &switchableCaddyClient{}
	require.Error(t, newSecuredManager(restartedClient, db, dir).ApplyConfig(context.Background()))
	raw, err := json.Marshal(restartedClient.last)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "upstream.internal:9191", "the configuration of the second apply is loaded")
}

// fileNames lists the files directly in dir.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names
}

// TestManager_ApplyConfig_IncompleteSnapshotIsNeverListed: a snapshot gets its name only when it is complete. When the
// write stops half way or the rename fails, the apply ends, no partial file stays, and a later start loads the older
// one.
func TestManager_ApplyConfig_IncompleteSnapshotIsNeverListed(t *testing.T) {
	originalWrite, originalRename := writeFileFunc, renameFunc
	for name, inject := range map[string]func(dir string, duringWrite func()){
		"the write stops half way": func(dir string, duringWrite func()) {
			writeFileFunc = func(path string, data []byte, mode os.FileMode) error {
				if filepath.Dir(path) != dir {
					return originalWrite(path, data, mode)
				}
				if err := originalWrite(path, data[:len(data)/2], mode); err != nil {
					return err
				}
				duringWrite()
				return errors.New("no space left on device")
			}
		},
		"the rename fails": func(dir string, duringWrite func()) {
			renameFunc = func(from, to string) error {
				if filepath.Dir(to) != dir {
					return originalRename(from, to)
				}
				duringWrite()
				return errors.New("no space left on device")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { writeFileFunc, renameFunc = originalWrite, originalRename })
			db, _ := openSecuredHostDB(t)
			dir := t.TempDir()
			client := &switchableCaddyClient{}
			manager := newSecuredManager(client, db, dir)
			require.NoError(t, manager.ApplyConfig(context.Background()))
			older := fileNames(t, dir)
			require.Len(t, older, 1)

			changeStoredConfig(t, db)
			writes := 0
			inject(dir, func() {
				writes++
				listed, err := manager.listSnapshots()
				require.NoError(t, err)
				assert.Equal(t, []string{filepath.Join(dir, older[0])}, listed, "a crash now leaves the older one as the newest")
				matches, err := filepath.Glob(filepath.Join(dir, snapshotGlob))
				require.NoError(t, err)
				assert.Equal(t, listed, matches)
			})
			err := manager.ApplyConfig(context.Background())

			require.ErrorContains(t, err, "save snapshot")
			require.ErrorContains(t, err, "no space left on device")
			assert.Equal(t, 1, writes)
			assert.Equal(t, 1, client.loads, "nothing is sent to the proxy")
			assert.Equal(t, older, fileNames(t, dir), "no partial file stays")

			writeFileFunc, renameFunc = originalWrite, originalRename
			failSettingsQueries(db)
			restartedClient := &switchableCaddyClient{}
			err = newSecuredManager(restartedClient, db, dir).ApplyConfig(context.Background())
			require.ErrorIs(t, err, ErrDatabaseUnreadable)
			require.NotErrorIs(t, err, ErrRollbackFailed)
			require.Equal(t, 1, restartedClient.loads)
			raw, err := json.Marshal(restartedClient.last)
			require.NoError(t, err)
			assert.Contains(t, string(raw), securedHostClient, "the access list is in force")
			assert.NotContains(t, string(raw), "upstream.internal:9191", "the older configuration is loaded")
		})
	}
}

// TestManager_ApplyConfig_RemovesLeftoverTemporarySnapshots: a crash can leave a temporary file. The next accepted
// apply removes it, and nothing else.
func TestManager_ApplyConfig_RemovesLeftoverTemporarySnapshots(t *testing.T) {
	db, _ := openSecuredHostDB(t)
	dir := t.TempDir()
	for range 2 {
		leftover, err := os.CreateTemp(dir, snapshotTempPattern)
		require.NoError(t, err)
		require.NoError(t, leftover.Close())
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600))
	folder := filepath.Join(dir, ".snapshot-folder")
	require.NoError(t, os.Mkdir(folder, 0o700))

	require.NoError(t, newSecuredManager(&switchableCaddyClient{}, db, dir).ApplyConfig(context.Background()))

	names := fileNames(t, dir)
	require.Len(t, names, 2)
	matched, err := filepath.Match(snapshotGlob, names[0])
	require.NoError(t, err)
	assert.True(t, matched, "the new snapshot: %s", names[0])
	assert.Equal(t, "notes.txt", names[1])
	assert.DirExists(t, folder)
}

// TestManager_RotateSnapshots_ReportsLeftoverThatStays: a temporary file that cannot be removed does not stop the
// rotation of the snapshots, and the error names it.
func TestManager_RotateSnapshots_ReportsLeftoverThatStays(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(nil, nil, dir, "", false, config.SecurityConfig{})
	for range 3 {
		_, err := manager.saveSnapshot(&Config{})
		require.NoError(t, err)
	}
	leftover := filepath.Join(dir, ".snapshot-1")
	require.NoError(t, os.WriteFile(leftover, nil, 0o600))
	original := removeFileFunc
	t.Cleanup(func() { removeFileFunc = original })
	removeFileFunc = func(path string) error {
		if path == leftover {
			return errors.New("denied")
		}
		return original(path)
	}

	require.ErrorContains(t, manager.rotateSnapshots(2), ".snapshot-1: denied")

	snapshots, err := manager.listSnapshots()
	require.NoError(t, err)
	assert.Len(t, snapshots, 2)
}

// TestManager_SaveSnapshot_NamesAreUnique: snapshots written one right after the other never replace each other, and
// every name matches the pattern the permission fix-up looks for.
func TestManager_SaveSnapshot_NamesAreUnique(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(nil, nil, dir, "", false, config.SecurityConfig{})
	const count = 20
	written := make([]string, 0, count)
	for range count {
		path, err := manager.saveSnapshot(&Config{})
		require.NoError(t, err)
		written = append(written, path)
	}

	matches, err := filepath.Glob(filepath.Join(dir, snapshotGlob))
	require.NoError(t, err)
	assert.Len(t, matches, count)
	listed, err := manager.listSnapshots()
	require.NoError(t, err)
	assert.Equal(t, written, listed, "the list is in the order of writing")
}

// TestManager_ListSnapshots_EqualTimesUseTheName: file times can be equal, for example after a restore. The time in the
// name then decides. Older versions wrote seconds there, so those names are shorter and older.
func TestManager_ListSnapshots_EqualTimesUseTheName(t *testing.T) {
	names := make([]string, 0, 24)
	for i := range 12 {
		names = append(names, fmt.Sprintf("config-%d.json", 1760000000+i))
	}
	for i := range 12 {
		names = append(names, fmt.Sprintf("config-%d.json", 1750000000000000000+i))
	}
	dir := t.TempDir()
	stamp := time.Now()
	want := make([]string, 0, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
		require.NoError(t, os.Chtimes(path, stamp, stamp))
		want = append(want, path)
	}

	got, err := NewManager(nil, nil, dir, "", false, config.SecurityConfig{}).listSnapshots()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// TestNewSnapshotPath_SkipsTakenNames: a clock that gives the same time twice still gives two names.
func TestNewSnapshotPath_SkipsTakenNames(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1760000000, 5)
	for i := range 3 {
		path := newSnapshotPath(dir, now)
		assert.Equal(t, filepath.Join(dir, fmt.Sprintf("config-%d.json", now.UnixNano()+int64(i))), path)
		require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	}
}
