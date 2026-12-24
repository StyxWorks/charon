package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/styxworks/charon/backend/internal/logger"
)

// ApplyPendingRestore consumes the durable pending-restore marker written by
// services.BackupService.RestoreBackupSafe's F3 fallback (spec §3.5): when a
// restore could not be completed via the in-process live rehydrate, the
// already-validated replacement database is persisted to
// dbPath+".pending-restore" so a subsequent process start can finish the
// restore before GORM (or anything else) ever opens dbPath. This is the
// previously-missing consumer — v1 shipped a "restart_required" response
// with no code anywhere that acted on a restart, so restarting the
// container did nothing. This function is that consumer.
//
// It must be called before database.Connect(dbPath) on the default startup
// path (backend/cmd/api/main.go) — deliberately NOT from the
// migrate/reset-password CLI subcommands, which are maintenance tools
// rather than the running-server path a `docker restart` takes; wiring the
// swap there would let an unrelated CLI invocation silently mutate data.
//
// Behavior:
//   - No pending file present: no-op, nil error (the overwhelmingly common
//     case on every normal boot).
//   - Pending file present and passes a second, independent
//     PRAGMA integrity_check: stale dbPath/-wal/-shm siblings are removed,
//     the pending file is renamed over dbPath, and the marker is gone. The
//     caller proceeds to open the newly-installed database.
//   - Pending file present but fails integrity_check: it is renamed to
//     ".pending-restore.failed" (kept for forensic inspection, never
//     auto-retried) and dbPath is left completely untouched — boot proceeds
//     on the pre-restore database rather than installing a known-bad one.
func ApplyPendingRestore(dbPath string) error {
	pendingPath := dbPath + ".pending-restore"

	if _, err := os.Stat(pendingPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat pending-restore marker: %w", err)
	}

	if integrityErr := sqliteIntegrityCheck(pendingPath); integrityErr != nil {
		return quarantinePendingRestore(dbPath, pendingPath, fmt.Errorf("pending-restore file failed integrity check: %w", integrityErr))
	}

	// The restored accounts take their session state from the database they replace, read here before that database
	// is removed. An unreadable one leaves previous empty, so every restored account gets a fresh session version, and its
	// API keys and invitations follow the backup instead of the current database; both should be reviewed afterwards. A
	// failure to apply the state quarantines the restore, so the current database stays authoritative.
	previous, readErr := readCurrentAccountStates(dbPath)
	if readErr != nil {
		logger.Log().WithError(readErr).Warn("current database unreadable at restore; every restored account gets a fresh session version, and API keys and invitations follow the backup; review them")
	}
	if carryErr := carryAccountStatesIntoPending(pendingPath, previous, time.Now()); carryErr != nil {
		return quarantinePendingRestore(dbPath, pendingPath, fmt.Errorf("pending-restore file could not take the current account state: %w", carryErr))
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale database file %s: %w", dbPath+suffix, err)
		}
	}

	if err := os.Rename(pendingPath, dbPath); err != nil {
		return fmt.Errorf("swap pending-restore file into place: %w", err)
	}

	// Best-effort: mark the outcome in the newly-installed database. This
	// may be a no-op if the restored database's backup_records table
	// doesn't happen to contain the pending row (it reflects a snapshot
	// taken at backup-creation time) — that's a known, documented
	// limitation, never a reason to fail the boot.
	markPendingRestoreOutcome(dbPath, "restore_completed")

	return nil
}

// sqliteIntegrityCheck runs PRAGMA integrity_check against the sqlite file
// at path and returns an error unless the result is exactly "ok".
func sqliteIntegrityCheck(path string) error {
	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		return fmt.Errorf("open pending-restore database: %w", err)
	}
	defer func() {
		_ = db.Close()
	}()

	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return fmt.Errorf("run integrity check: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(result), "ok") {
		return fmt.Errorf("integrity check reported: %s", result)
	}
	return nil
}

// markPendingRestoreOutcome best-effort updates any backup_records row left
// in status "restore_pending" to reflect the boot-time swap outcome (spec
// §3.5). Every failure mode here (file missing table, locked, whatever) is
// intentionally swallowed: this is a UX nicety for the backup history list,
// never a reason to fail or block startup.
func markPendingRestoreOutcome(dbPath, status string) {
	db, err := sql.Open(sqlite.DriverName, dbPath)
	if err != nil {
		return
	}
	defer func() {
		_ = db.Close()
	}()

	_, _ = db.Exec("UPDATE backup_records SET status = ? WHERE status = 'restore_pending'", status)
}

// quarantinePendingRestore moves a pending-restore file that must not be installed to ".pending-restore.failed", with
// its sidecars removed, and marks the outcome on the current database, which stays authoritative. cause is returned,
// wrapped with the quarantine location.
func quarantinePendingRestore(dbPath, pendingPath string, cause error) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(pendingPath + suffix)
	}
	failedPath := pendingPath + ".failed"
	_ = os.Remove(failedPath)
	if renameErr := os.Rename(pendingPath, failedPath); renameErr != nil {
		return fmt.Errorf("%w; the file could not be quarantined: %w", cause, renameErr)
	}
	markPendingRestoreOutcome(dbPath, "restore_failed")
	return fmt.Errorf("%w; quarantined as %s", cause, failedPath)
}

// readCurrentAccountStates reads the account state of the database at dbPath. A missing or unreadable file is an error,
// and the caller then treats the database as having no accounts.
func readCurrentAccountStates(dbPath string) (AccountSnapshot, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return AccountSnapshot{}, fmt.Errorf("stat current database: %w", err)
	}
	var states AccountSnapshot
	err := withSQLiteGorm(dbPath, func(db *gorm.DB) error {
		var readErr error
		states, readErr = SnapshotAccountStates(db)
		return readErr
	})
	return states, err
}

// carryAccountStatesIntoPending applies the account state of previous to the accounts in the pending database. The write
// is one transaction. The database then leaves WAL mode, so the single file that replaces the current database holds
// every change and no sidecar is left behind. A failure at any step, including the close, is returned.
func carryAccountStatesIntoPending(pendingPath string, previous AccountSnapshot, now time.Time) error {
	return withSQLiteGorm(pendingPath, func(db *gorm.DB) error {
		if err := db.Transaction(func(tx *gorm.DB) error {
			return ReconcileRestoredAccounts(tx, previous, now)
		}); err != nil {
			return err
		}
		var mode string
		if err := db.Raw("PRAGMA journal_mode=DELETE").Scan(&mode).Error; err != nil {
			return fmt.Errorf("switch pending database out of WAL mode: %w", err)
		}
		if !strings.EqualFold(mode, "delete") {
			return fmt.Errorf("pending database is in %q journal mode after the switch", mode)
		}
		return nil
	})
}

// withSQLiteGorm opens the SQLite file at path for the restore helpers, runs fn, and closes the file. The file is not
// migrated. A connection waits up to five seconds for a busy database rather than failing at once. A failed close is
// returned unless fn already failed, in which case both are returned.
func withSQLiteGorm(path string, fn func(*gorm.DB) error) error {
	dsn, err := buildDSN(path, []string{"busy_timeout(5000)"})
	if err != nil {
		return fmt.Errorf("build database connection string: %w", err)
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		return fmt.Errorf("open database %s: %w", path, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("access database %s: %w", path, err)
	}
	fnErr := fn(db)
	if closeErr := sqlDB.Close(); closeErr != nil {
		closeErr = fmt.Errorf("close database %s: %w", path, closeErr)
		if fnErr != nil {
			return errors.Join(fnErr, closeErr)
		}
		return closeErr
	}
	return fnErr
}
