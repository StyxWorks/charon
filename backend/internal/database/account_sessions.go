package database

import (
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/styxworks/charon/backend/internal/models"
)

// AccountState is one account's state as a database holds it: the UUID that identifies the account, its sign-in
// state, and the credential rows (API key and invitation) stored on the account.
type AccountState struct {
	ID               uint
	UUID             string
	Enabled          bool
	SessionVersion   uint
	PasswordHash     string
	APIKeyHash       *string
	APIKeyPrefix     string
	APIKeyCreatedAt  *time.Time
	APIKeyLastUsedAt *time.Time
	InviteTokenHash  string
	// LegacyInviteToken is a pending invite still in the plaintext column of an older schema. It is carried over so the
	// startup step can hash it.
	LegacyInviteToken string `gorm:"column:invite_token"`
	InviteExpires     *time.Time
	InvitedAt         *time.Time
	InvitedBy         *uint
	InviteStatus      string
	// Role and PermissionMode are nil when the database lacks the column or holds no value, so nothing is carried for them.
	Role           *string `gorm:"column:role"`
	PermissionMode *string `gorm:"column:permission_mode"`
	// enabledKnown reports whether the database has an enabled column. Without one, Enabled is not a real state.
	enabledKnown bool
}

// accountStateColumns are the users columns AccountState reads. A database written by an older schema may lack some of
// them; only the present ones are read.
var accountStateColumns = []string{
	"id", "uuid", "enabled", "session_version", "password_hash",
	"api_key_hash", "api_key_prefix", "api_key_created_at", "api_key_last_used_at",
	"invite_token_hash", "invite_token", "invite_expires", "invited_at", "invited_by", "invite_status",
	"role", "permission_mode",
}

// BackfillAccountUUIDs gives every account without a UUID a new one and returns how many it changed. Accounts created
// before the UUID column was written, and accounts in an older backup, have none. The write only touches rows that
// still lack one, so a second run changes nothing.
func BackfillAccountUUIDs(db *gorm.DB) (int, error) {
	var ids []uint
	if err := db.Table("users").Where("uuid IS NULL OR uuid = ''").Pluck("id", &ids).Error; err != nil {
		return 0, fmt.Errorf("list accounts without a UUID: %w", err)
	}
	changed := 0
	for _, id := range ids {
		res := db.Table("users").
			Where("id = ? AND (uuid IS NULL OR uuid = '')", id).
			Update("uuid", uuid.NewString())
		if res.Error != nil {
			return changed, fmt.Errorf("assign UUID to account %d: %w", id, res.Error)
		}
		changed += int(res.RowsAffected)
	}
	return changed, nil
}

// ReconcileRestoredAccounts brings the accounts of a freshly copied users table into the state the current database
// holds, for the accounts both databases know. It runs inside the transaction that copied the rows, or on a pending
// database before it replaces the current one. A database without a users table has no accounts, and nothing runs.
//
// Session state. An account enabled in previous keeps that account's session version, so a session valid before the
// restore stays valid and one that was ended stays ended. Every other account, one absent or disabled in previous, gets
// a fresh version above every version either side held. Tokens also name the account UUID, so a session version shared
// by several accounts still identifies each one.
//
// Credentials. An account present in previous keeps its current API key and invitation state, so a key revoked or
// rotated after the backup stays so, and an accepted invitation stays closed. The one exception: a backup row with no
// password while the current account has one (an invitation that was pending or expired in the backup and was accepted
// since) keeps the current password and enabled state, so the account can still sign in. An account absent from
// previous keeps what the backup holds.
//
// Rows without a UUID get one first, and an older schema gets the missing columns before anything is written.
func ReconcileRestoredAccounts(tx *gorm.DB, previous AccountSnapshot, now time.Time) error {
	tx = freshStatements(tx)
	existing, err := userColumnNames(tx)
	if err != nil {
		return err
	}
	if len(existing) == 0 {
		return nil
	}
	if schemaErr := ensureRestoreSchema(tx); schemaErr != nil {
		return schemaErr
	}
	if _, backfillErr := BackfillAccountUUIDs(tx); backfillErr != nil {
		return fmt.Errorf("backfill restored account UUIDs: %w", backfillErr)
	}

	restored, err := loadAccountStates(tx, false)
	if err != nil {
		return fmt.Errorf("read restored accounts: %w", err)
	}
	// The restored proxy hosts and permitted lists are read after every table has been copied, so they match the restore.
	hosts, backupLists, listsKnown, err := readRestoredPermittedLists(tx)
	if err != nil {
		return err
	}
	listsApply := previous.MembershipKnown && listsKnown

	floor := freshSessionFloor(previous.Accounts, restored, now)
	currentByUUID := make(map[string]AccountState, len(previous.Accounts))
	for _, p := range previous.Accounts {
		currentByUUID[p.UUID] = p
	}
	settings := resolveAccountSettings(restored, currentByUUID)
	keepBackupAdminsWhenNoneEnabled(restored, settings)

	// Clear every restored API key first, then write each account's key. Writing in one pass could briefly give two rows
	// the same key hash, which the unique index on that column refuses.
	if err := tx.Table("users").Where("api_key_hash IS NOT NULL").Update("api_key_hash", nil).Error; err != nil {
		return fmt.Errorf("clear restored API key hashes: %w", err)
	}
	for _, row := range restored {
		current, present := currentByUUID[row.UUID]
		updates := accountUpdates(row, current, present, floor, settings[row.ID])
		if err := tx.Table("users").Where("id = ?", row.ID).UpdateColumns(updates).Error; err != nil {
			return fmt.Errorf("apply restored state to account %d: %w", row.ID, err)
		}
		if listsApply && present {
			listed := permittedHostIDs(row, current, previous, hosts, backupLists)
			if err := replacePermittedList(tx, row.ID, listed); err != nil {
				return fmt.Errorf("apply permitted hosts to account %d: %w", row.ID, err)
			}
		}
	}
	return reconcileCredentials(tx, previous, restored)
}

// accountUpdates returns the column values a restored account row takes. current is the account's state in the database
// being replaced, and present reports whether that database holds the account at all. settings is the enabled state,
// role and permission mode the row takes, as resolved by resolveAccountSettings.
func accountUpdates(row, current AccountState, present bool, floor uint, settings accountSettings) map[string]any {
	version := floor
	if present && current.Enabled && settings.enabled {
		version = current.SessionVersion
	}
	updates := map[string]any{
		"session_version":      version,
		"password_hash":        row.PasswordHash,
		"enabled":              settings.enabled,
		"api_key_hash":         row.APIKeyHash,
		"api_key_prefix":       row.APIKeyPrefix,
		"api_key_created_at":   row.APIKeyCreatedAt,
		"api_key_last_used_at": row.APIKeyLastUsedAt,
		"invite_token_hash":    row.InviteTokenHash,
		"invite_expires":       row.InviteExpires,
		"invited_at":           row.InvitedAt,
		"invited_by":           row.InvitedBy,
		"invite_status":        row.InviteStatus,
	}
	if settings.role != nil {
		updates["role"] = *settings.role
	}
	if settings.mode != nil {
		updates["permission_mode"] = *settings.mode
	}
	if !present {
		return updates
	}

	// The current credential state wins for an account the current database holds.
	updates["api_key_hash"] = current.APIKeyHash
	updates["api_key_prefix"] = current.APIKeyPrefix
	updates["api_key_created_at"] = current.APIKeyCreatedAt
	updates["api_key_last_used_at"] = current.APIKeyLastUsedAt
	updates["api_key"] = nil // the legacy plaintext column is never restored over a current state
	updates["invite_token_hash"] = current.InviteTokenHash
	updates["invite_token"] = current.LegacyInviteToken // carried so the startup step hashes a pending legacy invite
	updates["invite_expires"] = current.InviteExpires
	updates["invited_at"] = current.InvitedAt
	updates["invited_by"] = current.InvitedBy
	updates["invite_status"] = current.InviteStatus

	if row.PasswordHash == "" && current.PasswordHash != "" {
		updates["password_hash"] = current.PasswordHash
	}
	return updates
}

// userColumnNames returns the names of the users table's columns. A database without a users table returns an empty
// set, because PRAGMA table_info has no rows for a missing table. The read is checked, so a failed read is an error.
func userColumnNames(db *gorm.DB) (map[string]bool, error) {
	return tableColumnNames(db, "users")
}

// tableColumnNames returns the names of a table's columns. A missing table returns an empty set. The read is checked.
func tableColumnNames(db *gorm.DB, table string) (map[string]bool, error) {
	var infos []struct {
		Name string
	}
	if err := db.Raw("SELECT name FROM pragma_table_info(?)", table).Scan(&infos).Error; err != nil {
		return nil, fmt.Errorf("read %s table columns: %w", table, err)
	}
	names := make(map[string]bool, len(infos))
	for _, info := range infos {
		names[info.Name] = true
	}
	return names, nil
}

// ensureRestoreSchema brings the tables the restore reconciles up to the current models, so a restored database written by
// an older schema gets the same tables and columns as one written by this version. Missing tables are created empty and
// missing columns are added before any row is written. The result is the same whether the restore runs live or at boot.
func ensureRestoreSchema(db *gorm.DB) error {
	if err := ensureModelSchema(db, &models.User{}); err != nil {
		return err
	}
	if err := ensureModelSchema(db, &models.EmergencyToken{}); err != nil {
		return err
	}
	if err := ensureModelSchema(db, &models.OrthrusAgent{}); err != nil {
		return err
	}
	// The permitted-host join table is created by GORM with the users table it belongs to.
	if !db.Migrator().HasTable(permittedHostsTable) {
		if err := db.Migrator().AutoMigrate(&models.User{}); err != nil {
			return fmt.Errorf("create %s table: %w", permittedHostsTable, err)
		}
	}
	return nil
}

// ensureModelSchema creates the table of model when it is missing, and otherwise adds every column the model declares
// that the table lacks.
func ensureModelSchema(db *gorm.DB, model any) error {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		return fmt.Errorf("parse schema: %w", err)
	}
	table := stmt.Schema.Table
	if !db.Migrator().HasTable(model) {
		if err := db.Migrator().CreateTable(model); err != nil {
			return fmt.Errorf("create %s table: %w", table, err)
		}
		return nil
	}
	existing, err := tableColumnNames(db, table)
	if err != nil {
		return err
	}
	for _, field := range stmt.Schema.Fields {
		if field.DBName == "" || existing[field.DBName] {
			continue
		}
		if err := addModelColumn(db, model, table, field); err != nil {
			return fmt.Errorf("add %s column %s: %w", table, field.DBName, err)
		}
	}
	return nil
}

// addModelColumn adds one column to an existing table. SQLite refuses a NOT NULL column without a default on a table that
// has rows, so such a column is added with a zero value for the rows already there. The restore then writes the rows it
// decides, so the zero value is only what an older backup holds for a column it did not have.
func addModelColumn(db *gorm.DB, model any, table string, field *schema.Field) error {
	if !field.NotNull || field.HasDefaultValue {
		return db.Migrator().AddColumn(model, field.Name)
	}
	zeroDefault := clause.Expr{SQL: "DEFAULT 0"}
	if field.FieldType.Kind() == reflect.String {
		zeroDefault = clause.Expr{SQL: "DEFAULT ''"}
	}
	columnType := db.Migrator().FullDataTypeOf(field)
	return db.Exec("ALTER TABLE ? ADD COLUMN ? ? ?",
		clause.Table{Name: table}, clause.Column{Name: field.DBName}, columnType, zeroDefault).Error
}

// loadAccountStates reads AccountState for every account, or only for accounts with a UUID. It returns nothing when the
// database has no users table or no UUID column, because then there are no accounts to match.
func loadAccountStates(db *gorm.DB, withUUIDOnly bool) ([]AccountState, error) {
	existing, err := userColumnNames(db)
	if err != nil {
		return nil, err
	}
	if !existing["uuid"] {
		return nil, nil
	}
	selected := make([]string, 0, len(accountStateColumns))
	for _, column := range accountStateColumns {
		if existing[column] {
			selected = append(selected, column)
		}
	}
	query := db.Table("users").Select(selected)
	if withUUIDOnly {
		query = query.Where("uuid IS NOT NULL AND uuid <> ''")
	}
	var rows []AccountState
	if err := query.Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("read account state: %w", err)
	}
	for i := range rows {
		rows[i].enabledKnown = existing["enabled"]
	}
	return rows, nil
}

// freshSessionFloor returns a session version above every version in previous and in the restored rows, and at least
// the current time in unix seconds. Session versions count changes, so the clock is far above any real count.
func freshSessionFloor(previous, restored []AccountState, now time.Time) uint {
	highest := uint(0)
	for _, p := range previous {
		if p.SessionVersion > highest {
			highest = p.SessionVersion
		}
	}
	for _, r := range restored {
		if r.SessionVersion > highest {
			highest = r.SessionVersion
		}
	}
	floor := highest + 1
	if clock := now.Unix(); clock > 0 && uint64(clock) > uint64(floor) {
		floor = uint(clock)
	}
	return floor
}
