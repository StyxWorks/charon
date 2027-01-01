package services

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

type failingReadFile struct {
	data   []byte
	offset int
	errAt  int
	err    error
	info   os.FileInfo
	closed bool
}

func (f *failingReadFile) Read(p []byte) (int, error) {
	if f.offset >= f.errAt {
		return 0, f.err
	}
	end := f.offset + len(p)
	if end > f.errAt {
		end = f.errAt
	}
	if end > len(f.data) {
		end = len(f.data)
	}
	if f.offset >= len(f.data) {
		return 0, io.EOF
	}
	n := copy(p, f.data[f.offset:end])
	f.offset += n
	return n, nil
}

func (f *failingReadFile) Close() error {
	f.closed = true
	return nil
}

func (f *failingReadFile) Stat() (os.FileInfo, error) {
	return f.info, nil
}

type failingTempFile struct {
	name     string
	buf      bytes.Buffer
	pos      int64
	writeErr error
}

func (f *failingTempFile) Read(p []byte) (int, error) {
	if f.pos >= int64(f.buf.Len()) {
		return 0, io.EOF
	}
	n := copy(p, f.buf.Bytes()[f.pos:])
	f.pos += int64(n)
	return n, nil
}

func (f *failingTempFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.buf.Write(p)
}

func (f *failingTempFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		f.pos = offset
	case io.SeekCurrent:
		f.pos += offset
	case io.SeekEnd:
		f.pos = int64(f.buf.Len()) + offset
	}
	return f.pos, nil
}

func (f *failingTempFile) Truncate(int64) error {
	f.buf.Reset()
	f.pos = 0
	return nil
}

func (f *failingTempFile) Close() error { return nil }
func (f *failingTempFile) Name() string { return f.name }

type failingArchiveFile struct {
	writeErr error
	syncErr  error
	written  int
	closed   bool
}

func (f *failingArchiveFile) Write(p []byte) (int, error) {
	if f.writeErr != nil && f.written > 0 {
		return 0, f.writeErr
	}
	f.written += len(p)
	return len(p), nil
}

func (f *failingArchiveFile) Sync() error  { return f.syncErr }
func (f *failingArchiveFile) Close() error { f.closed = true; return nil }

type fakeFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (fi fakeFileInfo) Name() string       { return fi.name }
func (fi fakeFileInfo) Size() int64        { return fi.size }
func (fi fakeFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (fi fakeFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi fakeFileInfo) Sys() any           { return nil }

func newCompletenessTestService(t *testing.T) (svc *BackupService, caddyDir string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir = filepath.Join(dataDir, "caddy")
	require.NoError(t, os.MkdirAll(caddyDir, 0o700))
	dbPath := filepath.Join(dataDir, "charon.db")
	createCharonLikeTestDB(t, dbPath, 0)

	cfg := &config.Config{
		DatabasePath:   dbPath,
		CaddyConfigDir: caddyDir,
	}
	svc = NewBackupService(cfg, nil, nil)
	t.Cleanup(svc.Stop)
	return svc, caddyDir
}

func readManifestFromArchive(t *testing.T, archivePath string) *BackupManifest {
	t.Helper()
	manifest, legacy, err := readBackupManifest(archivePath)
	require.NoError(t, err)
	require.False(t, legacy)
	require.NotNil(t, manifest)
	return manifest
}

func TestParseBackupFilename(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantOK       bool
		wantType     string
		wantState    string
		wantEnc      bool
		wantUploaded bool
		wantMarker   bool
	}{
		{
			name: "manual complete zip", input: "backup_2027-01-05_03-00-00-a1b2c3d4-manual-complete.zip",
			wantOK: true, wantType: "manual", wantState: BackupCompletenessComplete, wantMarker: true,
		},
		{
			name: "scheduled incomplete age", input: "backup_2027-01-05_03-00-00-deadbeef-scheduled-incomplete.zip.age",
			wantOK: true, wantType: "scheduled", wantState: BackupCompletenessIncomplete, wantEnc: true, wantMarker: true,
		},
		{
			name: "pre_restore complete zip", input: "backup_2027-01-05_09-12-44-d4e5f6a7-pre_restore-complete.zip",
			wantOK: true, wantType: "pre_restore", wantState: BackupCompletenessComplete, wantMarker: true,
		},
		{
			name: "pre_delete incomplete zip", input: "backup_2027-01-05_09-12-44-d4e5f6a7-pre_delete-incomplete.zip",
			wantOK: true, wantType: "pre_delete", wantState: BackupCompletenessIncomplete, wantMarker: true,
		},
		{
			name: "uploaded complete zip", input: "uploaded_2027-01-05_03-00-00-a1b2c3d4-complete.zip",
			wantOK: true, wantType: "uploaded", wantState: BackupCompletenessComplete, wantUploaded: true, wantMarker: true,
		},
		{
			name: "uploaded incomplete age", input: "uploaded_2027-01-05_03-00-00-a1b2c3d4-incomplete.zip.age",
			wantOK: true, wantType: "uploaded", wantState: BackupCompletenessIncomplete, wantEnc: true, wantUploaded: true, wantMarker: true,
		},
		{
			name: "older backup zip", input: "backup_2026-07-16_10-02-30-a1b2c3d4.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown,
		},
		{
			name: "older backup age", input: "backup_2026-07-16_10-02-30-a1b2c3d4.zip.age",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown, wantEnc: true,
		},
		{
			name: "older uploaded zip", input: "uploaded_2026-07-10_12-00-00.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown, wantUploaded: true,
		},
		{
			name: "unknown marker rejected as unmarked", input: "backup_2027-01-05_03-00-00-a1b2c3d4-manual-unknown.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown,
		},
		{
			name: "bogus type rejected as unmarked", input: "backup_2027-01-05_03-00-00-a1b2c3d4-bogus-complete.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown,
		},
		{
			name: "uploaded type in backup name rejected", input: "backup_2027-01-05_03-00-00-a1b2c3d4-uploaded-complete.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown,
		},
		{
			name: "invalid timestamp rejected as unmarked", input: "backup_2027-99-99_03-00-00-a1b2c3d4-manual-complete.zip",
			wantOK: true, wantType: "", wantState: BackupCompletenessUnknown,
		},
		{name: "empty", input: "", wantOK: false},
		{name: "working file", input: ".charon-backup-a1b2c3d4.partial", wantOK: false},
		{name: "working stage file", input: ".charon-backup-a1b2c3d4-stage.partial", wantOK: false},
		{name: "text file", input: "notes.txt", wantOK: false},
		{name: "zip tmp file", input: "backup_2027-01-05_03-00-00.zip.tmp", wantOK: false},
		{name: "bare zip", input: ".zip", wantOK: false},
		{name: "bare zip age", input: ".zip.age", wantOK: false},
		{name: "traversal", input: "../backup_2027-01-05_03-00-00-a1b2c3d4-manual-complete.zip", wantOK: false},
		{name: "nested path", input: "sub/backup_2027-01-05_03-00-00-a1b2c3d4-manual-complete.zip", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseBackupFilename(tc.input)
			require.Equal(t, tc.wantOK, ok)
			if !tc.wantOK {
				return
			}
			assert.Equal(t, tc.wantType, got.Type)
			assert.Equal(t, tc.wantState, got.Completeness)
			assert.Equal(t, tc.wantEnc, got.Encrypted)
			assert.Equal(t, tc.wantUploaded, got.Uploaded)
			assert.Equal(t, tc.wantMarker, got.HasMarker)
			assert.Equal(t, tc.wantOK, isBackupArchiveFilename(tc.input))
		})
	}
}

func TestBackup_ContinuesOnUnreadableFilesAndDir(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	writeFile(t, filepath.Join(caddyDir, "a-good.txt"), "alpha")
	badFile1 := filepath.Join(caddyDir, "b-bad1.txt")
	badFile2 := filepath.Join(caddyDir, "c-bad2.txt")
	badDir := filepath.Join(caddyDir, "d-unreadable-dir")
	writeFile(t, badFile1, "secret1")
	writeFile(t, badFile2, "secret2")
	writeFile(t, filepath.Join(badDir, "hidden.txt"), "hidden")
	writeFile(t, filepath.Join(caddyDir, "z-good.txt"), "omega")

	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == badFile1 || path == badFile2 {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}
	svc.fileOps.readDir = func(path string) ([]os.DirEntry, error) {
		if path == badDir {
			return nil, os.ErrPermission
		}
		return os.ReadDir(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.Contains(t, rec.Filename, "-manual-incomplete.zip")

	archivePath := filepath.Join(svc.BackupDir, rec.Filename)
	names := zipEntryNames(t, archivePath)
	assert.Contains(t, names, "caddy/a-good.txt")
	assert.Contains(t, names, "caddy/z-good.txt")
	assert.NotContains(t, names, "caddy/b-bad1.txt")
	assert.NotContains(t, names, "caddy/c-bad2.txt")
	assert.NotContains(t, names, "caddy/d-unreadable-dir/hidden.txt")

	manifest := readManifestFromArchive(t, archivePath)
	require.NotNil(t, manifest.MissingCount)
	assert.Equal(t, 3, *manifest.MissingCount)
	assert.ElementsMatch(t, []string{
		"caddy/b-bad1.txt",
		"caddy/c-bad2.txt",
		"caddy/d-unreadable-dir",
	}, manifest.Missing)
}

func TestBackup_MissingPathsCappedAt100(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	for i := 0; i < 110; i++ {
		writeFile(t, filepath.Join(caddyDir, fmt.Sprintf("bad-%03d.txt", i)), "x")
	}
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if strings.Contains(filepath.Base(path), "bad-") {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	manifest := readManifestFromArchive(t, filepath.Join(svc.BackupDir, rec.Filename))
	require.NotNil(t, manifest.MissingCount)
	assert.Equal(t, 110, *manifest.MissingCount)
	assert.Len(t, manifest.Missing, 100)
}

func TestBackup_MidReadFailure_NoPartialEntryAndPassesValidation(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	writeFile(t, filepath.Join(caddyDir, "good.txt"), "good content")
	midFail := filepath.Join(caddyDir, "mid-fail.txt")
	payload := []byte("0123456789abcdef")
	writeFile(t, midFail, string(payload))

	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == midFail {
			info, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			return &failingReadFile{
				data:  payload,
				errAt: 6,
				err:   errors.New("simulated EIO"),
				info:  info,
			}, nil
		}
		return defaultOpenNonBlock(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.Contains(t, rec.Filename, "-manual-incomplete.zip")

	archivePath := filepath.Join(svc.BackupDir, rec.Filename)
	names := zipEntryNames(t, archivePath)
	assert.Contains(t, names, "caddy/good.txt")
	assert.NotContains(t, names, "caddy/mid-fail.txt")

	manifest := readManifestFromArchive(t, archivePath)
	require.NotNil(t, manifest.MissingCount)
	assert.Equal(t, 1, *manifest.MissingCount)
	assert.Equal(t, []string{"caddy/mid-fail.txt"}, manifest.Missing)

	validation, err := svc.ValidateBackup(rec.Filename, "")
	require.NoError(t, err)
	assert.True(t, validation.Valid)
	assert.Equal(t, BackupCompletenessIncomplete, validation.Completeness)
	require.NotNil(t, validation.MissingCount)
	assert.Equal(t, 1, *validation.MissingCount)
	assert.NotEmpty(t, validation.Warnings)
}

func TestBackup_WriteFailures_RemoveArchiveAndTemp(t *testing.T) {
	t.Run("staging temp write error", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		writeFile(t, filepath.Join(caddyDir, "good.txt"), "payload")

		svc.fileOps.openStage = func(path string) (backupTempFile, error) {
			return &failingTempFile{name: path, writeErr: errors.New("ENOSPC on stage")}, nil
		}

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.Error(t, err)
		assert.Nil(t, rec)
		assert.Contains(t, err.Error(), "ENOSPC on stage")

		entries, err := os.ReadDir(svc.BackupDir)
		require.NoError(t, err)
		assert.Empty(t, entries, "no archive or working temp file may remain")
	})

	t.Run("archive output write error", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		writeFile(t, filepath.Join(caddyDir, "good.txt"), "payload")

		svc.fileOps.openArchive = func(string) (backupArchiveFile, error) {
			return &failingArchiveFile{writeErr: errors.New("ENOSPC on zip")}, nil
		}

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.Error(t, err)
		assert.Nil(t, rec)

		entries, err := os.ReadDir(svc.BackupDir)
		require.NoError(t, err)
		assert.Empty(t, entries, "no archive or working temp file may remain")
	})
}

func TestBackup_Symlinks(t *testing.T) {
	t.Run("symlink to regular file archived under link path", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		outside := filepath.Join(t.TempDir(), "target.txt")
		writeFile(t, outside, "linked-content")
		require.NoError(t, os.Symlink(outside, filepath.Join(caddyDir, "link.txt")))

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-complete.zip")
		assert.Contains(t, zipEntryNames(t, filepath.Join(svc.BackupDir, rec.Filename)), "caddy/link.txt")
	})

	t.Run("dangling symlink ignored", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "nope.txt"), filepath.Join(caddyDir, "dangling.txt")))

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-complete.zip")
		assert.NotContains(t, zipEntryNames(t, filepath.Join(svc.BackupDir, rec.Filename)), "caddy/dangling.txt")
	})

	t.Run("symlink loop marked missing", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		a := filepath.Join(caddyDir, "loop-a")
		b := filepath.Join(caddyDir, "loop-b")
		require.NoError(t, os.Symlink(b, a))
		require.NoError(t, os.Symlink(a, b))

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-incomplete.zip")
		manifest := readManifestFromArchive(t, filepath.Join(svc.BackupDir, rec.Filename))
		require.NotNil(t, manifest.MissingCount)
		assert.Equal(t, 2, *manifest.MissingCount)
		assert.ElementsMatch(t, []string{"caddy/loop-a", "caddy/loop-b"}, manifest.Missing)
	})

	t.Run("symlink to directory marked missing and not followed", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		otherDir := filepath.Join(t.TempDir(), "other")
		writeFile(t, filepath.Join(otherDir, "nested.txt"), "do-not-follow")
		require.NoError(t, os.Symlink(otherDir, filepath.Join(caddyDir, "dir-link")))

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-incomplete.zip")
		archivePath := filepath.Join(svc.BackupDir, rec.Filename)
		names := zipEntryNames(t, archivePath)
		assert.NotContains(t, names, "caddy/dir-link/nested.txt")
		manifest := readManifestFromArchive(t, archivePath)
		require.NotNil(t, manifest.MissingCount)
		assert.Equal(t, 1, *manifest.MissingCount)
		assert.Equal(t, []string{"caddy/dir-link"}, manifest.Missing)
	})

	t.Run("symlink to protected file skipped and complete", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		require.NoError(t, os.Symlink(filepath.Join(svc.DataDir, svc.DatabaseName), filepath.Join(caddyDir, "db-link")))

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-complete.zip")
		assert.NotContains(t, zipEntryNames(t, filepath.Join(svc.BackupDir, rec.Filename)), "caddy/db-link")
	})

	t.Run("symlink resolution error marked missing", func(t *testing.T) {
		svc, caddyDir := newCompletenessTestService(t)
		outside := filepath.Join(t.TempDir(), "target.txt")
		writeFile(t, outside, "x")
		link := filepath.Join(caddyDir, "bad-resolve.txt")
		require.NoError(t, os.Symlink(outside, link))

		svc.fileOps.stat = func(path string) (os.FileInfo, error) {
			if path == link {
				return nil, os.ErrPermission
			}
			return os.Stat(path)
		}

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-incomplete.zip")
		manifest := readManifestFromArchive(t, filepath.Join(svc.BackupDir, rec.Filename))
		assert.Equal(t, []string{"caddy/bad-resolve.txt"}, manifest.Missing)
	})
}

func TestBackup_NamedPipeAndSwapRace_DoNotHang(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	fifo := filepath.Join(caddyDir, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	fifoLink := filepath.Join(caddyDir, "pipe-link")
	require.NoError(t, os.Symlink(fifo, fifoLink))

	swapPath := filepath.Join(caddyDir, "swapped")
	writeFile(t, swapPath, "initial")
	swapFifo := filepath.Join(t.TempDir(), "swap-fifo")
	require.NoError(t, syscall.Mkfifo(swapFifo, 0o600))

	svc.fileOps.stat = func(path string) (os.FileInfo, error) {
		if path == swapPath {
			return fakeFileInfo{name: "swapped", size: 7, mode: 0o600}, nil
		}
		return os.Stat(path)
	}
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == swapPath {
			return defaultOpenNonBlock(swapFifo)
		}
		return defaultOpenNonBlock(path)
	}

	type res struct {
		rec *models.BackupRecord
		err error
	}
	done := make(chan res, 1)
	go func() {
		r, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		done <- res{rec: r, err: err}
	}()

	select {
	case out := <-done:
		require.NoError(t, out.err)
		assert.Contains(t, out.rec.Filename, "-manual-complete.zip")
	case <-time.After(5 * time.Second):
		t.Fatal("backup hung on named pipe")
	}
}

func TestBackup_VanishedFileAndDir_Complete(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	vanished := filepath.Join(caddyDir, "vanished.txt")
	writeFile(t, vanished, "gone")
	vanishedDir := filepath.Join(caddyDir, "vanished-dir")
	require.NoError(t, os.MkdirAll(vanishedDir, 0o700))

	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == vanished {
			return nil, os.ErrNotExist
		}
		return defaultOpenNonBlock(path)
	}
	svc.fileOps.readDir = func(path string) ([]os.DirEntry, error) {
		if path == vanishedDir {
			return nil, os.ErrNotExist
		}
		return os.ReadDir(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.Contains(t, rec.Filename, "-manual-complete.zip")
}

func TestBackup_MissingRootsAndInsideBackupDir(t *testing.T) {
	t.Run("configured missing CaddyDir is incomplete", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "data")
		require.NoError(t, os.MkdirAll(dataDir, 0o700))
		dbPath := filepath.Join(dataDir, "charon.db")
		createCharonLikeTestDB(t, dbPath, 0)
		missingCaddy := filepath.Join(root, "missing-caddy")

		svc := NewBackupService(&config.Config{DatabasePath: dbPath, CaddyConfigDir: missingCaddy}, nil, nil)
		t.Cleanup(svc.Stop)

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-incomplete.zip")
		manifest := readManifestFromArchive(t, filepath.Join(svc.BackupDir, rec.Filename))
		require.NotNil(t, manifest.MissingCount)
		assert.Equal(t, 1, *manifest.MissingCount)
		assert.Equal(t, []string{"caddy"}, manifest.Missing)
	})

	t.Run("unconfigured missing CaddyDir is complete", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "data")
		require.NoError(t, os.MkdirAll(dataDir, 0o700))
		dbPath := filepath.Join(dataDir, "charon.db")
		createCharonLikeTestDB(t, dbPath, 0)

		svc := NewBackupService(&config.Config{DatabasePath: dbPath}, nil, nil)
		t.Cleanup(svc.Stop)

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-complete.zip")
	})

	t.Run("configured absent CrowdSecDir is ignored", func(t *testing.T) {
		svc, _ := newCompletenessTestService(t)
		svc.CrowdSecDir = filepath.Join(t.TempDir(), "absent-crowdsec")

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-complete.zip")
	})

	t.Run("caddy inside backup dir marks backup incomplete", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "data")
		require.NoError(t, os.MkdirAll(dataDir, 0o700))
		dbPath := filepath.Join(dataDir, "charon.db")
		createCharonLikeTestDB(t, dbPath, 0)
		nested := filepath.Join(dataDir, "backups", "nested-caddy")
		writeFile(t, filepath.Join(nested, "a.txt"), "nope")

		svc := NewBackupService(&config.Config{DatabasePath: dbPath, CaddyConfigDir: nested}, nil, nil)
		t.Cleanup(svc.Stop)

		rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
		require.NoError(t, err)
		assert.Contains(t, rec.Filename, "-manual-incomplete.zip")
		manifest := readManifestFromArchive(t, filepath.Join(svc.BackupDir, rec.Filename))
		assert.Equal(t, []string{"caddy"}, manifest.Missing)
	})
}

func TestBackup_TypesPolicyWhenIncomplete(t *testing.T) {
	for _, tc := range []struct {
		backupType string
		wantErr    error
	}{
		{backupType: "manual"},
		{backupType: "scheduled"},
		{backupType: "pre_restore"},
		{backupType: "pre_delete", wantErr: ErrBackupIncomplete},
	} {
		t.Run(tc.backupType, func(t *testing.T) {
			svc, caddyDir := newCompletenessTestService(t)
			bad := filepath.Join(caddyDir, "bad.txt")
			writeFile(t, bad, "secret")
			svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
				if path == bad {
					return nil, os.ErrPermission
				}
				return defaultOpenNonBlock(path)
			}

			rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: tc.backupType})
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Nil(t, rec)
				assert.Equal(t, "backup_incomplete", backupErrorCode(err))
				entries, readErr := os.ReadDir(svc.BackupDir)
				require.NoError(t, readErr)
				assert.Empty(t, entries, "failed pre_delete backup must leave no archive or temp file")
				return
			}
			require.NoError(t, err)
			assert.Contains(t, rec.Filename, "-"+tc.backupType+"-incomplete.zip")
		})
	}
}

func TestRestore_WithUnreadableFileInSafetyBackup_FinishesAndWarns(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	goodRec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)

	bad := filepath.Join(caddyDir, "unreadable.txt")
	writeFile(t, bad, "secret")
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == bad {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	res, err := svc.RestoreBackupSafe(goodRec.Filename, "")
	require.NoError(t, err)
	assert.Contains(t, res.PreRestoreBackup, "-pre_restore-incomplete.zip")
	require.NotEmpty(t, res.Warnings)
	assert.Contains(t, strings.Join(res.Warnings, " "), "incomplete")
}

func TestBackup_WorkingFilesNotListedAndCleaned(t *testing.T) {
	svc, _ := newCompletenessTestService(t)
	plainPartial := filepath.Join(svc.BackupDir, ".charon-backup-deadbeef.partial")
	encPartial := filepath.Join(svc.BackupDir, ".charon-backup-cafebabe-enc.partial")
	writeFile(t, plainPartial, "partial-zip")
	writeFile(t, encPartial, "partial-age")

	listed, err := svc.ListBackups()
	require.NoError(t, err)
	assert.Empty(t, listed)

	// Next backup cleans leftovers while holding the lock.
	_, err = svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.NoFileExists(t, plainPartial)
	assert.NoFileExists(t, encPartial)

	// Startup cleanup removes leftovers too.
	writeFile(t, plainPartial, "partial-zip-2")
	writeFile(t, encPartial, "partial-age-2")
	restarted := NewBackupService(&config.Config{
		DatabasePath:   filepath.Join(svc.DataDir, svc.DatabaseName),
		CaddyConfigDir: svc.CaddyDir,
	}, nil, nil)
	t.Cleanup(restarted.Stop)
	assert.NoFileExists(t, plainPartial)
	assert.NoFileExists(t, encPartial)
}

func TestBackup_StagingTempUsesBackupDir_IgnoresUnusableTMPDIR(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	writeFile(t, filepath.Join(caddyDir, "config.json"), `{"ok":true}`)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))

	workZip := filepath.Join(svc.BackupDir, ".charon-backup-test1234.partial")
	workStage := filepath.Join(svc.BackupDir, ".charon-backup-test1234-stage.partial")
	outFile, err := os.OpenFile(workZip, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: path is a t.TempDir() fixture
	require.NoError(t, err)
	zw := zip.NewWriter(outFile)
	var entries []ManifestEntry
	missing := &missingTracker{}
	stageFile, err := svc.openStageFile(workStage)
	require.NoError(t, err)
	defer func() {
		_ = stageFile.Close()
		_ = os.Remove(workStage)
	}()
	require.NoError(t, svc.archiveDirTolerant(zw, caddyDir, "caddy", nil, stageFile, &entries, missing))
	require.NoError(t, zw.Close())
	require.NoError(t, outFile.Close())
	assert.Equal(t, 0, missing.count)
	assert.Contains(t, zipEntryNames(t, workZip), "caddy/config.json")
}

func TestBackup_EncryptedCompletenessReadableFromFilename(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	bad := filepath.Join(caddyDir, "bad.txt")
	writeFile(t, bad, "secret")
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == bad {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "scheduled", Encrypt: true, Passphrase: "secret-passphrase"})
	require.NoError(t, err)
	parsed, ok := parseBackupFilename(rec.Filename)
	require.True(t, ok)
	assert.Equal(t, "scheduled", parsed.Type)
	assert.Equal(t, BackupCompletenessIncomplete, parsed.Completeness)
	assert.True(t, parsed.Encrypted)
}

func TestBackup_RecordInsertFailure_FilenameKeepsTypeAndState(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	caddyDir := filepath.Join(dataDir, "caddy")
	require.NoError(t, os.MkdirAll(caddyDir, 0o700))
	dbPath := filepath.Join(dataDir, "charon.db")
	createCharonLikeTestDB(t, dbPath, 0)

	// Un-migrated gorm DB forces backup_records insert to fail.
	gormDB := testutil.OpenMemoryDB(t)
	svc := NewBackupService(&config.Config{DatabasePath: dbPath, CaddyConfigDir: caddyDir}, gormDB, nil)
	t.Cleanup(svc.Stop)

	bad := filepath.Join(caddyDir, "bad.txt")
	writeFile(t, bad, "secret")
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == bad {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	parsed, ok := parseBackupFilename(rec.Filename)
	require.True(t, ok)
	assert.Equal(t, "manual", parsed.Type)
	assert.Equal(t, BackupCompletenessIncomplete, parsed.Completeness)
}

func TestBackup_UnreadableCredentialFilesDirStillSkippedComplete(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	credDir := filepath.Join(caddyDir, caddy.CredentialFilesDir)
	writeFile(t, filepath.Join(credDir, "key.json"), "{}")
	writeFile(t, filepath.Join(caddyDir, "ok.txt"), "ok")

	svc.fileOps.readDir = func(path string) ([]os.DirEntry, error) {
		if path == credDir {
			return nil, os.ErrPermission
		}
		return os.ReadDir(path)
	}

	rec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.Contains(t, rec.Filename, "-manual-complete.zip")
	names := zipEntryNames(t, filepath.Join(svc.BackupDir, rec.Filename))
	assert.Contains(t, names, "caddy/ok.txt")
	for _, n := range names {
		assert.NotContains(t, n, caddy.CredentialFilesDir)
	}
}

func TestValidateAndRestore_UnknownArchiveWithCaddyOnCustomDir_WarnsStaleFiles(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	customCaddy := filepath.Join(root, "custom-caddy")
	require.NoError(t, os.MkdirAll(customCaddy, 0o700))
	svc := newPathTestService(t, dataDir, customCaddy, "")

	dbBytes, err := os.ReadFile(filepath.Join(dataDir, "charon.db")) //nolint:gosec // G304: path is a t.TempDir() fixture
	require.NoError(t, err)
	archiveName := "backup_2026-01-01_00-00-00.zip"
	writeZipWithEntries(t, filepath.Join(svc.BackupDir, archiveName), map[string][]byte{
		"charon.db":        dbBytes,
		"caddy/caddy.json": []byte(`{"old":true}`),
	}, true, "charon.db")

	val, err := svc.ValidateBackup(archiveName, "")
	require.NoError(t, err)
	assert.Equal(t, BackupCompletenessUnknown, val.Completeness)
	assert.Nil(t, val.MissingCount)
	assert.Contains(t, strings.Join(val.Warnings, " "), "custom Caddy")

	res, err := svc.RestoreBackupSafe(archiveName, "")
	require.NoError(t, err)
	assert.Contains(t, strings.Join(res.Warnings, " "), "custom Caddy")
}

func TestStartCreateBackupJob_StoresCompletenessInResultJSON(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	db := newAsyncJobsTestDB(t)
	svc.db = db

	bad := filepath.Join(caddyDir, "bad.txt")
	writeFile(t, bad, "secret")
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == bad {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	job, err := svc.StartCreateBackupJob(BackupOptions{Type: "manual"}, RequestAuditInfo{})
	require.NoError(t, err)
	svc.WaitForJobs()

	finished, err := svc.GetBackupJob(job.UUID)
	require.NoError(t, err)
	assert.Equal(t, "completed", finished.Status)
	require.NotEmpty(t, finished.ResultJSON)

	var result CreateBackupJobResult
	require.NoError(t, json.Unmarshal([]byte(finished.ResultJSON), &result))
	assert.Equal(t, BackupCompletenessIncomplete, result.Completeness)
	assert.Equal(t, 1, result.MissingCount)
	assert.Equal(t, []string{"caddy/bad.txt"}, result.Missing)
	assert.Equal(t, finished.Filename, result.Filename)
	assert.Equal(t, finished.ResultUUID, result.UUID)
}

func TestReadArchiveManifestType(t *testing.T) {
	dir := t.TempDir()

	// Unreadable / missing path -> readable=false.
	backupType, readable := ReadArchiveManifestType(filepath.Join(dir, "missing.zip"))
	assert.False(t, readable)
	assert.Empty(t, backupType)

	// Directory path -> readable=false (os.Open would succeed, zip.OpenReader fails with EISDIR).
	dirPath := filepath.Join(dir, "subdir.zip")
	require.NoError(t, os.Mkdir(dirPath, 0o700))
	backupType, readable = ReadArchiveManifestType(dirPath)
	assert.False(t, readable)
	assert.Empty(t, backupType)

	// Invalid zip -> readable=true, empty type (treated as regular).
	corrupt := filepath.Join(dir, "corrupt.zip")
	writeFile(t, corrupt, "not-a-zip")
	backupType, readable = ReadArchiveManifestType(corrupt)
	assert.True(t, readable)
	assert.Empty(t, backupType)

	// Valid zip with malformed JSON manifest -> readable=true, empty type.
	malformedJSON := filepath.Join(dir, "malformed-json.zip")
	writeZipWithEntries(t, malformedJSON, map[string][]byte{
		"manifest.json": []byte("{not valid json"),
	}, false, "charon.db")
	backupType, readable = ReadArchiveManifestType(malformedJSON)
	assert.True(t, readable)
	assert.Empty(t, backupType)

	// Valid zip with wrong JSON field type in manifest -> readable=true, empty type.
	wrongTypeJSON := filepath.Join(dir, "wrong-type-json.zip")
	writeZipWithEntries(t, wrongTypeJSON, map[string][]byte{
		"manifest.json": []byte(`{"backup_type": 123}`),
	}, false, "charon.db")
	backupType, readable = ReadArchiveManifestType(wrongTypeJSON)
	assert.True(t, readable)
	assert.Empty(t, backupType)

	// Valid zip with manifest exceeding maxManifestSize (non-format error) -> readable=false.
	oversizedManifest := filepath.Join(dir, "oversized-manifest.zip")
	writeZipWithEntries(t, oversizedManifest, map[string][]byte{
		"manifest.json": []byte(`{"format_version":2,"backup_type":"pre_restore","database_name":"charon.db"}`),
	}, false, "charon.db")
	prevMax := maxManifestSize
	maxManifestSize = 16
	backupType, readable = ReadArchiveManifestType(oversizedManifest)
	maxManifestSize = prevMax
	assert.False(t, readable)
	assert.Empty(t, backupType)

	// Legacy v1 zip (no manifest) -> readable=true, empty type.
	legacyZip := filepath.Join(dir, "legacy.zip")
	writeZipWithEntries(t, legacyZip, map[string][]byte{"charon.db": []byte("db")}, false, "charon.db")
	backupType, readable = ReadArchiveManifestType(legacyZip)
	assert.True(t, readable)
	assert.Empty(t, backupType)

	// v2 zip with backup_type -> returns manifest backup_type.
	v2Zip := filepath.Join(dir, "v2.zip")
	f, err := os.Create(v2Zip) // #nosec G304 -- test fixture
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	raw, err := json.Marshal(BackupManifest{FormatVersion: 2, BackupType: "pre_restore", DatabaseName: "charon.db"})
	require.NoError(t, err)
	mw, err := zw.Create("manifest.json")
	require.NoError(t, err)
	_, err = mw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	backupType, readable = ReadArchiveManifestType(v2Zip)
	assert.True(t, readable)
	assert.Equal(t, "pre_restore", backupType)
}

func TestRestore_IncompleteRestoredArchive_EmitsWarning(t *testing.T) {
	svc, caddyDir := newCompletenessTestService(t)
	bad := filepath.Join(caddyDir, "missing.txt")
	writeFile(t, bad, "secret")
	svc.fileOps.openNonBlock = func(path string) (backupReadableFile, error) {
		if path == bad {
			return nil, os.ErrPermission
		}
		return defaultOpenNonBlock(path)
	}

	incRec, err := svc.CreateBackupWithOptions(BackupOptions{Type: "manual"})
	require.NoError(t, err)
	assert.Contains(t, incRec.Filename, "-manual-incomplete.zip")

	// Clear error hook so the safety backup itself is complete; warning must
	// still come from the incomplete restored archive.
	svc.fileOps.openNonBlock = nil
	res, err := svc.RestoreBackupSafe(incRec.Filename, "")
	require.NoError(t, err)
	assert.Contains(t, res.PreRestoreBackup, "-pre_restore-complete.zip")
	assert.Contains(t, strings.Join(res.Warnings, " "), "backup is incomplete: 1 file(s)")
}

func TestValidateAndRestore_LegacyV1ArchiveWithCaddyOnCustomDir_WarnsStaleFiles(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	customCaddy := filepath.Join(root, "custom-caddy")
	require.NoError(t, os.MkdirAll(customCaddy, 0o700))
	svc := newPathTestService(t, dataDir, customCaddy, "")

	dbBytes, err := os.ReadFile(filepath.Join(dataDir, "charon.db")) // #nosec G304 -- test fixture
	require.NoError(t, err)
	archiveName := "backup_2025-01-01_00-00-00.zip"
	writeZipWithEntries(t, filepath.Join(svc.BackupDir, archiveName), map[string][]byte{
		"charon.db":        dbBytes,
		"caddy/caddy.json": []byte(`{"old":true}`),
	}, false, "charon.db")

	val, err := svc.ValidateBackup(archiveName, "")
	require.NoError(t, err)
	assert.Equal(t, BackupCompletenessUnknown, val.Completeness)
	assert.Contains(t, strings.Join(val.Warnings, " "), "custom Caddy")

	res, err := svc.RestoreBackupSafe(archiveName, "")
	require.NoError(t, err)
	assert.Contains(t, strings.Join(res.Warnings, " "), "custom Caddy")
}

func TestManifestCompleteness_NegativeMissingCount(t *testing.T) {
	neg := -1
	zero := 0
	pos := 2

	assert.Equal(t, BackupCompletenessUnknown, manifestCompleteness(nil))
	assert.Equal(t, BackupCompletenessUnknown, manifestCompleteness(&BackupManifest{}))
	assert.Equal(t, BackupCompletenessUnknown, manifestCompleteness(&BackupManifest{MissingCount: &neg}))
	assert.Equal(t, BackupCompletenessComplete, manifestCompleteness(&BackupManifest{MissingCount: &zero}))
	assert.Equal(t, BackupCompletenessIncomplete, manifestCompleteness(&BackupManifest{MissingCount: &pos}))
}

func writeZipEntryWithDigest(t *testing.T, zw *zip.Writer, name string, data []byte) ManifestEntry {
	t.Helper()
	w, err := zw.Create(name)
	require.NoError(t, err)
	cw := newChecksumWriter(w)
	_, err = cw.Write(data)
	require.NoError(t, err)
	return cw.Entry(name)
}

func TestValidateBackup_NegativeMissingCountTreatedAsUnknown(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	customCaddy := filepath.Join(root, "custom-caddy")
	require.NoError(t, os.MkdirAll(customCaddy, 0o700))
	svc := newPathTestService(t, dataDir, customCaddy, "")

	dbBytes, err := os.ReadFile(filepath.Join(dataDir, "charon.db")) // #nosec G304 -- test fixture
	require.NoError(t, err)
	caddyBytes := []byte(`{"old":true}`)
	neg := -3

	archiveName := "backup_2026-02-01_00-00-00.zip"
	archivePath := filepath.Join(svc.BackupDir, archiveName)
	f, err := os.Create(archivePath) // #nosec G304 -- test fixture
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	entries := []ManifestEntry{
		writeZipEntryWithDigest(t, zw, "charon.db", dbBytes),
		writeZipEntryWithDigest(t, zw, "caddy/caddy.json", caddyBytes),
	}
	manifest := BackupManifest{
		FormatVersion: 2,
		CreatedAt:     time.Now().UTC(),
		AppVersion:    "test",
		BackupType:    "manual",
		DatabaseName:  "charon.db",
		Contents:      entries,
		MissingCount:  &neg,
	}
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	mw, err := zw.Create("manifest.json")
	require.NoError(t, err)
	_, err = mw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	val, err := svc.ValidateBackup(archiveName, "")
	require.NoError(t, err)
	assert.Equal(t, BackupCompletenessUnknown, val.Completeness)
	assert.Nil(t, val.MissingCount)
	warnings := strings.Join(val.Warnings, " ")
	assert.NotContains(t, warnings, "backup is incomplete")
	assert.Contains(t, warnings, "custom Caddy")

	res, err := svc.RestoreBackupSafe(archiveName, "")
	require.NoError(t, err)
	restoreWarnings := strings.Join(res.Warnings, " ")
	assert.NotContains(t, restoreWarnings, "backup is incomplete")
	assert.Contains(t, restoreWarnings, "custom Caddy")
}
