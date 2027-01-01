package services

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// errDirInsideBackupDir reports that a configured Caddy or CrowdSec directory
// is BackupDir or resides inside it, which is unsupported.
var errDirInsideBackupDir = errors.New("configured directory is inside backup directory")

// maxSymlinkResolveDepth bounds manual symlink chasing in
// resolveSymlinksAllowMissing to match common OS limits (ELOOP).
const maxSymlinkResolveDepth = 40

// absUnresolved returns the cleaned absolute form of dir without resolving
// symlinks. It falls back to filepath.Clean if filepath.Abs fails.
func absUnresolved(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// resolveForCompare makes p absolute and resolves symlinks. When p (or a
// symlink's target) does not exist yet, it resolves the closest existing
// parent and rejoins the missing suffix.
func resolveForCompare(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path %q: %w", p, err)
	}
	return resolveSymlinksAllowMissing(filepath.Clean(abs), 0)
}

func resolveSymlinksAllowMissing(p string, depth int) (string, error) {
	if depth > maxSymlinkResolveDepth {
		return "", fmt.Errorf("too many symbolic links resolving %q", p)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err == nil {
		return filepath.Clean(resolved), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolve symlinks for %q: %w", p, err)
	}

	var suffix []string
	cur := p
	for {
		fi, lerr := os.Lstat(cur)
		if lerr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				target, rerr := os.Readlink(cur)
				if rerr != nil {
					return "", fmt.Errorf("read symlink %q: %w", cur, rerr)
				}
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(cur), target)
				}
				return resolveSymlinksAllowMissing(joinSuffix(target, suffix), depth+1)
			}
			base, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return "", fmt.Errorf("resolve symlinks for %q: %w", cur, evalErr)
			}
			return joinSuffix(base, suffix), nil
		}
		if !errors.Is(lerr, os.ErrNotExist) {
			return "", fmt.Errorf("stat %q: %w", cur, lerr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p), nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func joinSuffix(base string, reversedSuffix []string) string {
	out := filepath.Clean(base)
	for i := len(reversedSuffix) - 1; i >= 0; i-- {
		out = filepath.Join(out, reversedSuffix[i])
	}
	return out
}

func isPathSameOrUnder(path, base string) bool {
	p := filepath.Clean(path)
	b := filepath.Clean(base)
	if p == b {
		return true
	}
	if b == string(filepath.Separator) {
		return strings.HasPrefix(p, b)
	}
	return strings.HasPrefix(p, b+string(filepath.Separator))
}

// isSameOrInside reports whether path is the same location as protected or
// resides inside it. It resolves symlinks on both sides (resolving the closest
// existing parent when a path does not exist yet) and compares existing files
// and ancestor directories with os.SameFile to catch directories mounted at
// multiple paths.
func isSameOrInside(path, protected string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(protected) == "" {
		return false
	}

	resolvedPath, errPath := resolveForCompare(path)
	resolvedProtected, errProt := resolveForCompare(protected)
	if errPath == nil && errProt == nil && isPathSameOrUnder(resolvedPath, resolvedProtected) {
		return true
	}

	protTarget := protected
	if errProt == nil {
		protTarget = resolvedProtected
	}
	protInfo, err := os.Stat(protTarget)
	if err != nil {
		return false
	}

	cur := path
	if errPath == nil {
		cur = resolvedPath
	} else if abs, absErr := filepath.Abs(path); absErr == nil {
		cur = filepath.Clean(abs)
	}
	for {
		if info, statErr := os.Stat(cur); statErr == nil && os.SameFile(info, protInfo) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func isSameLocation(a, b string) bool {
	return isSameOrInside(a, b) && isSameOrInside(b, a)
}

func hasParentDirSegment(rawPath string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(rawPath), "/"), "..")
}

// effectiveCaddyDir returns the configured Caddy directory (with symlinks
// unresolved), falling back to <DataDir>/caddy when CaddyDir is unset (for
// example in unit tests that construct BackupService directly).
func (s *BackupService) effectiveCaddyDir() string {
	if strings.TrimSpace(s.CaddyDir) != "" {
		return absUnresolved(s.CaddyDir)
	}
	return filepath.Join(s.DataDir, "caddy")
}

// effectiveCrowdSecDir returns the configured CrowdSec directory (with symlinks
// unresolved), or "" when unset.
func (s *BackupService) effectiveCrowdSecDir() string {
	if strings.TrimSpace(s.CrowdSecDir) != "" {
		return absUnresolved(s.CrowdSecDir)
	}
	return ""
}

// protectedPaths lists Charon's own files and directories that backups must
// never archive and restores must never overwrite.
func (s *BackupService) protectedPaths() []string {
	var paths []string
	if strings.TrimSpace(s.DataDir) != "" && strings.TrimSpace(s.DatabaseName) != "" {
		dbBase := filepath.Join(s.DataDir, s.DatabaseName)
		pendingBase := dbBase + ".pending-restore"
		paths = append(paths,
			dbBase, dbBase+"-wal", dbBase+"-shm",
			pendingBase, pendingBase+"-wal", pendingBase+"-shm",
		)
	}
	if strings.TrimSpace(s.BackupDir) != "" {
		paths = append(paths, s.BackupDir)
	}
	return paths
}

func (s *BackupService) isProtectedPath(path string) bool {
	for _, protected := range s.protectedPaths() {
		if isSameOrInside(path, protected) {
			return true
		}
	}
	return false
}

func (s *BackupService) databaseSkipEntries() map[string]struct{} {
	return map[string]struct{}{
		s.DatabaseName:          {},
		s.DatabaseName + "-wal": {},
		s.DatabaseName + "-shm": {},
	}
}

// resolveRestoreTarget validates rawName against traversal escapes and maps it
// to its destination path according to its first path component:
//   - caddy/**    -> CaddyDir (or <defaultDest>/caddy when CaddyDir is unset)
//   - crowdsec/** -> CrowdSecDir (or defaultDest when CrowdSecDir is unset)
//   - anything else -> defaultDest
func (s *BackupService) resolveRestoreTarget(defaultDest, rawName string) (string, error) {
	if hasParentDirSegment(rawName) {
		return "", fmt.Errorf("parent directory traversal not allowed: %s", rawName)
	}
	if _, err := SafeJoinPath(defaultDest, rawName); err != nil {
		return "", err
	}

	cleanName := filepath.Clean(rawName)
	first, rest, _ := strings.Cut(filepath.ToSlash(cleanName), "/")

	targetRoot := defaultDest
	relPath := cleanName
	switch first {
	case "caddy":
		if strings.TrimSpace(s.CaddyDir) != "" {
			targetRoot = s.effectiveCaddyDir()
		} else {
			targetRoot = filepath.Join(defaultDest, "caddy")
		}
		if rest == "" {
			relPath = "."
		} else {
			relPath = filepath.FromSlash(rest)
		}
	case "crowdsec":
		if crowdSecDir := s.effectiveCrowdSecDir(); crowdSecDir != "" {
			targetRoot = crowdSecDir
			if rest == "" {
				relPath = "."
			} else {
				relPath = filepath.FromSlash(rest)
			}
		}
	}

	return SafeJoinPath(targetRoot, relPath)
}

// validateArchiveTargets checks every non-database entry in the archive's own
// file list (covering v2, legacy v1, and upload/validate callers) and rejects
// any entry whose resolved destination overlaps Charon's protected paths.
func (s *BackupService) validateArchiveTargets(archivePath string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() {
		_ = r.Close()
	}()

	if err := checkArchiveEntryCount(len(r.File)); err != nil {
		return err
	}

	skipEntries := s.databaseSkipEntries()
	for _, f := range r.File {
		cleanName := filepath.Clean(f.Name)
		if _, skip := skipEntries[cleanName]; skip {
			continue
		}
		targetPath, err := s.resolveRestoreTarget(s.DataDir, f.Name)
		if err != nil {
			// Traversal and malformed paths are rejected during extraction (A1)
			// so a restore still creates its pre_restore safety backup and
			// rolls back cleanly on apply failure.
			continue
		}
		if s.isProtectedPath(targetPath) {
			return fmt.Errorf("archive entry %q targets a protected path", f.Name)
		}
	}
	return nil
}
