package services

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

const (
	// BackupCompletenessComplete marks archives where every source file in the
	// Caddy and CrowdSec directories was archived without read errors.
	BackupCompletenessComplete = "complete"
	// BackupCompletenessIncomplete marks archives where at least one file or
	// directory could not be read and was omitted from the archive.
	BackupCompletenessIncomplete = "incomplete"
	// BackupCompletenessUnknown marks archives produced before completeness
	// tracking existed (or raw database uploads with no Caddy files).
	BackupCompletenessUnknown = "unknown"

	backupFilenameTimestampLayout = "2006-01-02_15-04-05"
	backupWorkingPrefix           = ".charon-backup-"
	backupWorkingSuffix           = ".partial"
	maxManifestMissingPaths       = 100
	maxLoggedMissingPaths         = 5
	stageCopyBufSize              = 32 * 1024

	staleCaddyFilesWarning           = "This older backup has unknown completeness and contains Caddy files; restoring it into a custom Caddy directory may overwrite live files with stale data from the default directory."
	incompleteArchiveWarningFmt      = "backup is incomplete: %d file(s) could not be read and are missing from this archive"
	incompleteSafetyBackupWarningFmt = "the pre-restore safety backup (%s) is incomplete: %d file(s) could not be read before the restore"
)

var (
	newBackupFilenameRe   = regexp.MustCompile(`^backup_(\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2})-([0-9a-f]+)-(manual|scheduled|pre_restore|pre_delete)-(complete|incomplete)$`)
	newUploadedFilenameRe = regexp.MustCompile(`^uploaded_(\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2})-([0-9a-f]+)-(complete|incomplete)$`)

	errSourceIgnored = errors.New("source entry ignored")
)

// ParsedBackupFile holds the metadata parsed from a backup archive filename.
type ParsedBackupFile struct {
	Type         string // manual|scheduled|pre_restore|pre_delete|uploaded, or "" when unmarked
	Completeness string // complete|incomplete|unknown
	Encrypted    bool
	Uploaded     bool
	HasMarker    bool
}

type parsedBackupFile = ParsedBackupFile

// ParseBackupFilename parses a backup archive filename strictly. Names in the
// new format expose their encoded type and completeness; older .zip/.zip.age
// names remain recognized as archives with unknown completeness and empty type.
// Working files, directories, paths with separators, and non-archive extensions
// return ok=false.
func ParseBackupFilename(name string) (ParsedBackupFile, bool) {
	return parseBackupFilename(name)
}

func parseBackupFilename(name string) (parsedBackupFile, bool) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return parsedBackupFile{}, false
	}
	if isWorkingBackupFilename(name) {
		return parsedBackupFile{}, false
	}

	var base string
	var encrypted bool
	switch {
	case strings.HasSuffix(name, ".zip.age"):
		base = strings.TrimSuffix(name, ".zip.age")
		encrypted = true
	case strings.HasSuffix(name, ".zip"):
		base = strings.TrimSuffix(name, ".zip")
	default:
		return parsedBackupFile{}, false
	}
	if base == "" {
		return parsedBackupFile{}, false
	}

	if m := newBackupFilenameRe.FindStringSubmatch(base); m != nil {
		if _, err := time.Parse(backupFilenameTimestampLayout, m[1]); err == nil {
			return parsedBackupFile{
				Type:         m[3],
				Completeness: m[4],
				Encrypted:    encrypted,
				Uploaded:     false,
				HasMarker:    true,
			}, true
		}
	}

	if m := newUploadedFilenameRe.FindStringSubmatch(base); m != nil {
		if _, err := time.Parse(backupFilenameTimestampLayout, m[1]); err == nil {
			return parsedBackupFile{
				Type:         "uploaded",
				Completeness: m[3],
				Encrypted:    encrypted,
				Uploaded:     true,
				HasMarker:    true,
			}, true
		}
	}

	return parsedBackupFile{
		Type:         "",
		Completeness: BackupCompletenessUnknown,
		Encrypted:    encrypted,
		Uploaded:     strings.HasPrefix(name, "uploaded_"),
		HasMarker:    false,
	}, true
}

func isWorkingBackupFilename(name string) bool {
	return strings.HasPrefix(name, backupWorkingPrefix) && strings.HasSuffix(name, backupWorkingSuffix)
}

func workingBackupPath(backupDir, id, label string) string {
	return filepath.Join(backupDir, backupWorkingPrefix+id+label+backupWorkingSuffix)
}

func formatBackupFilename(timestamp, id, backupType, completeness string, encrypted bool) string {
	ext := ".zip"
	if encrypted {
		ext = ".zip.age"
	}
	return fmt.Sprintf("backup_%s-%s-%s-%s%s", timestamp, id, backupType, completeness, ext)
}

// FormatUploadedBackupFilename formats the canonical filename for an uploaded
// archive whose completeness is known (complete or incomplete).
func FormatUploadedBackupFilename(timestamp, id, completeness string, encrypted bool) string {
	ext := ".zip"
	if encrypted {
		ext = ".zip.age"
	}
	return fmt.Sprintf("uploaded_%s-%s-%s%s", timestamp, id, completeness, ext)
}

// RandomBackupSuffix returns a short random hex identifier for backup filenames.
func RandomBackupSuffix() (string, error) {
	return randomFilenameSuffix()
}

// SyncDir fsyncs dir so renamed archive entries are durable on disk.
func SyncDir(dir string) error {
	return syncDir(dir)
}

// cleanupWorkingFiles removes leftover .charon-backup-*.partial working files
// from backupDir (best-effort, never fatal).
func cleanupWorkingFiles(backupDir string) {
	if strings.TrimSpace(backupDir) == "" {
		return
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Log().WithError(err).Warn("Failed to scan backup directory for leftover working files")
		}
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !isWorkingBackupFilename(entry.Name()) {
			continue
		}
		path := filepath.Join(backupDir, entry.Name())
		if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
			logger.Log().WithError(rmErr).WithField("filename", util.SanitizeForLog(entry.Name())).
				Warn("Failed to remove leftover backup working file")
		}
	}
}

// CreateBackupJobResult is persisted in BackupJob.ResultJSON for completed
// async create jobs and returned by GET /api/v1/backups/jobs/:job_id.
type CreateBackupJobResult struct {
	Filename     string   `json:"filename"`
	UUID         string   `json:"uuid"`
	Completeness string   `json:"completeness"`
	MissingCount int      `json:"missing_count"`
	Missing      []string `json:"missing,omitempty"`
}

type createBackupResult struct {
	record       *models.BackupRecord
	completeness string
	missingCount int
	missing      []string
}

type missingTracker struct {
	count int
	paths []string
}

func (m *missingTracker) record(archivePath string) {
	m.count++
	if len(m.paths) < maxManifestMissingPaths {
		m.paths = append(m.paths, filepath.ToSlash(archivePath))
	}
}

func (m *missingTracker) completeness() string {
	if m.count > 0 {
		return BackupCompletenessIncomplete
	}
	return BackupCompletenessComplete
}

func (m *missingTracker) applyToManifest(manifest *BackupManifest) {
	count := m.count
	manifest.MissingCount = &count
	if len(m.paths) > 0 {
		manifest.Missing = append([]string(nil), m.paths...)
	} else {
		manifest.Missing = nil
	}
}

func logIncompleteBackup(backupType string, missing *missingTracker) {
	sampleCount := len(missing.paths)
	if sampleCount > maxLoggedMissingPaths {
		sampleCount = maxLoggedMissingPaths
	}
	sample := make([]string, 0, sampleCount)
	for _, p := range missing.paths[:sampleCount] {
		sample = append(sample, util.SanitizeForLog(p))
	}
	logger.Log().
		WithField("backup_type", util.SanitizeForLog(backupType)).
		WithField("missing_count", missing.count).
		WithField("missing_sample", strings.Join(sample, ", ")).
		Error("Backup has missing unreadable files")
}

func manifestCompleteness(manifest *BackupManifest) string {
	if manifest == nil || manifest.MissingCount == nil || *manifest.MissingCount < 0 {
		return BackupCompletenessUnknown
	}
	if *manifest.MissingCount > 0 {
		return BackupCompletenessIncomplete
	}
	return BackupCompletenessComplete
}

func isArchiveFormatError(err error) bool {
	if errors.Is(err, zip.ErrFormat) {
		return true
	}
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &syntaxErr) || errors.As(err, &typeErr)
}

// ReadArchiveManifestType reads manifest.backup_type from an unencrypted backup
// archive. readable is false when the archive cannot be read (OS/I/O or other
// non-format errors); invalid zip archives, malformed manifests, or archives
// without a manifest return ("", true).
func ReadArchiveManifestType(archivePath string) (backupType string, readable bool) {
	manifest, legacy, err := readBackupManifest(archivePath)
	if err != nil {
		return "", isArchiveFormatError(err)
	}
	if legacy || manifest == nil {
		return "", true
	}
	return manifest.BackupType, true
}

func archiveContainsCaddyEntries(archivePath string) bool {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return false
	}
	defer func() {
		_ = r.Close()
	}()

	for _, f := range r.File {
		slashed := filepath.ToSlash(filepath.Clean(f.Name))
		if slashed == "caddy" || strings.HasPrefix(slashed, "caddy/") {
			return true
		}
	}
	return false
}

// sourceReadError marks an error originating from a source file or directory
// being backed up (recorded as missing; backup continues).
type sourceReadError struct{ err error }

func (e sourceReadError) Error() string { return e.err.Error() }
func (e sourceReadError) Unwrap() error { return e.err }

// sinkWriteError marks an error writing the staging temp file or the backup
// archive itself (fails the backup and removes working files).
type sinkWriteError struct{ err error }

func (e sinkWriteError) Error() string { return e.err.Error() }
func (e sinkWriteError) Unwrap() error { return e.err }

type backupReadableFile interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

type backupTempFile interface {
	io.ReadWriteSeeker
	io.Closer
	Truncate(size int64) error
	Name() string
}

type backupArchiveFile interface {
	io.WriteCloser
	Sync() error
}

// backupFileOps abstracts filesystem access during backup archiving so unit
// tests can simulate read errors, mid-read failures, staging/archive write
// failures, and symlink/FIFO race conditions deterministically (even as root).
type backupFileOps struct {
	stat         func(path string) (os.FileInfo, error)
	lstat        func(path string) (os.FileInfo, error)
	evalSymlinks func(path string) (string, error)
	openNonBlock func(path string) (backupReadableFile, error)
	readDir      func(path string) ([]os.DirEntry, error)
	openStage    func(path string) (backupTempFile, error)
	openArchive  func(path string) (backupArchiveFile, error)
}

func defaultOpenNonBlock(path string) (backupReadableFile, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // #nosec G304 -- server-controlled walk path
}

func defaultOpenStage(path string) (backupTempFile, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- server-controlled working file inside BackupDir
}

func defaultOpenArchive(path string) (backupArchiveFile, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- server-controlled working archive path inside BackupDir
}

func (s *BackupService) effectiveFileOps() backupFileOps {
	ops := s.fileOps
	if ops.stat == nil {
		ops.stat = os.Stat
	}
	if ops.lstat == nil {
		ops.lstat = os.Lstat
	}
	if ops.evalSymlinks == nil {
		ops.evalSymlinks = filepath.EvalSymlinks
	}
	if ops.openNonBlock == nil {
		ops.openNonBlock = defaultOpenNonBlock
	}
	if ops.readDir == nil {
		ops.readDir = os.ReadDir
	}
	if ops.openStage == nil {
		ops.openStage = defaultOpenStage
	}
	if ops.openArchive == nil {
		ops.openArchive = defaultOpenArchive
	}
	return ops
}

func (s *BackupService) openStageFile(path string) (backupTempFile, error) {
	return s.effectiveFileOps().openStage(path)
}

func (s *BackupService) isCaddyDirConfigured() bool {
	if s.caddyDirConfigured {
		return true
	}
	trimmed := strings.TrimSpace(s.CaddyDir)
	if trimmed == "" {
		return false
	}
	return absUnresolved(trimmed) != absUnresolved(filepath.Join(s.DataDir, "caddy"))
}

func (s *BackupService) isCustomCaddyDir() bool {
	if strings.TrimSpace(s.CaddyDir) == "" {
		return false
	}
	return !isSameLocation(s.effectiveCaddyDir(), filepath.Join(s.DataDir, "caddy"))
}

// archiveDirTolerant walks srcDir and stages each readable regular file (or
// symlink to a regular file) into stageFile before creating its zip entry.
// Source errors are recorded in missing and skipped; only sinkWriteError is
// returned to abort the backup.
func (s *BackupService) archiveDirTolerant(
	w *zip.Writer,
	srcDir, zipBase string,
	skipDirs []string,
	stageFile backupTempFile,
	entries *[]ManifestEntry,
	missing *missingTracker,
) error {
	ops := s.effectiveFileOps()
	if strings.TrimSpace(s.BackupDir) != "" && isSameOrInside(srcDir, s.BackupDir) {
		logger.Log().WithError(errDirInsideBackupDir).WithField("dir", util.SanitizeForLog(zipBase)).
			Error("Configured directory is inside backup directory; nothing archived from it")
		missing.record(zipBase)
		return nil
	}

	resolvedRoot, err := ops.evalSymlinks(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if zipBase == "caddy" && s.isCaddyDirConfigured() {
				logger.Log().WithError(err).Warn("Configured caddy directory does not exist; backup marked incomplete")
				missing.record(zipBase)
			}
			return nil
		}
		logger.Log().WithError(err).WithField("dir", util.SanitizeForLog(zipBase)).
			Error("Failed to resolve backup source directory; marking folder missing")
		missing.record(zipBase)
		return nil
	}
	resolvedRoot = filepath.Clean(resolvedRoot)
	buf := make([]byte, stageCopyBufSize)

	var walkDir func(dir string) error
	walkDir = func(dir string) error {
		dirEntries, readErr := ops.readDir(dir)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return nil
			}
			rel, relErr := filepath.Rel(resolvedRoot, dir)
			if relErr != nil || rel == "." {
				missing.record(zipBase)
			} else {
				missing.record(filepath.ToSlash(filepath.Join(zipBase, rel)))
			}
			return nil
		}

		for _, entry := range dirEntries {
			path := filepath.Join(dir, entry.Name())

			// Skip Caddy's decrypted DNS credential files before any lstat,
			// symlink, or readability check so they never count as missing
			// (GitHub #2488).
			if zipBase == "caddy" && path == filepath.Join(resolvedRoot, caddy.CredentialFilesDir) {
				continue
			}

			rel, relErr := filepath.Rel(resolvedRoot, path)
			if relErr != nil {
				missing.record(filepath.ToSlash(filepath.Join(zipBase, entry.Name())))
				continue
			}
			archivePath := filepath.ToSlash(filepath.Join(zipBase, rel))

			linfo, lerr := ops.lstat(path)
			if lerr != nil {
				if errors.Is(lerr, os.ErrNotExist) {
					continue
				}
				missing.record(archivePath)
				continue
			}

			if s.isProtectedPath(path) {
				continue
			}
			skip := false
			for _, skipDir := range skipDirs {
				if isSameOrInside(path, skipDir) {
					skip = true
					break
				}
			}
			if skip {
				continue
			}

			mode := linfo.Mode()
			switch {
			case mode.IsDir():
				if err := walkDir(path); err != nil {
					return err
				}
			case mode&os.ModeSymlink != 0:
				targetInfo, statErr := ops.stat(path)
				if statErr != nil {
					if errors.Is(statErr, os.ErrNotExist) {
						continue
					}
					missing.record(archivePath)
					continue
				}
				if targetInfo.IsDir() {
					missing.record(archivePath)
					continue
				}
				if !targetInfo.Mode().IsRegular() {
					continue
				}
				if err := stageAndAddFile(ops, path, archivePath, w, stageFile, buf, entries); err != nil {
					if errors.Is(err, errSourceIgnored) {
						continue
					}
					var sinkErr sinkWriteError
					if errors.As(err, &sinkErr) {
						return sinkErr
					}
					missing.record(archivePath)
				}
			case mode.IsRegular():
				if err := stageAndAddFile(ops, path, archivePath, w, stageFile, buf, entries); err != nil {
					if errors.Is(err, errSourceIgnored) {
						continue
					}
					var sinkErr sinkWriteError
					if errors.As(err, &sinkErr) {
						return sinkErr
					}
					missing.record(archivePath)
				}
			default:
				// Sockets, named pipes, and devices are ignored.
				continue
			}
		}
		return nil
	}

	return walkDir(resolvedRoot)
}

func stageAndAddFile(
	ops backupFileOps,
	srcPath, archivePath string,
	w *zip.Writer,
	stageFile backupTempFile,
	buf []byte,
	entries *[]ManifestEntry,
) error {
	info, err := ops.stat(srcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errSourceIgnored
		}
		return sourceReadError{err}
	}
	if !info.Mode().IsRegular() {
		return errSourceIgnored
	}

	srcFile, err := ops.openNonBlock(srcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errSourceIgnored
		}
		return sourceReadError{err}
	}
	defer func() {
		_ = srcFile.Close()
	}()

	finfo, err := srcFile.Stat()
	if err != nil {
		return sourceReadError{err}
	}
	if !finfo.Mode().IsRegular() {
		return errSourceIgnored
	}

	size := finfo.Size()
	if size < 0 {
		size = 0
	}

	if copyErr := copyLimitedSourceToStage(srcFile, size, stageFile, buf); copyErr != nil {
		return copyErr
	}

	if _, seekErr := stageFile.Seek(0, io.SeekStart); seekErr != nil {
		return sinkWriteError{fmt.Errorf("rewind staging file for archive write: %w", seekErr)}
	}

	entryWriter, err := w.Create(archivePath)
	if err != nil {
		return sinkWriteError{fmt.Errorf("create zip entry %q: %w", archivePath, err)}
	}

	cw := newChecksumWriter(entryWriter)
	if _, err := io.CopyBuffer(cw, stageFile, buf); err != nil {
		return sinkWriteError{fmt.Errorf("write zip entry %q: %w", archivePath, err)}
	}
	if entries != nil {
		*entries = append(*entries, cw.Entry(archivePath))
	}
	return nil
}

func copyLimitedSourceToStage(src io.Reader, size int64, stage backupTempFile, buf []byte) error {
	if err := stage.Truncate(0); err != nil {
		return sinkWriteError{fmt.Errorf("truncate staging file: %w", err)}
	}
	if _, err := stage.Seek(0, io.SeekStart); err != nil {
		return sinkWriteError{fmt.Errorf("rewind staging file: %w", err)}
	}

	limited := io.LimitReader(src, size)
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			written, writeErr := stage.Write(buf[:n])
			if writeErr != nil {
				return sinkWriteError{fmt.Errorf("write staging file: %w", writeErr)}
			}
			if written != n {
				return sinkWriteError{fmt.Errorf("write staging file: %w", io.ErrShortWrite)}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return sourceReadError{fmt.Errorf("read source file: %w", readErr)}
		}
	}
}
