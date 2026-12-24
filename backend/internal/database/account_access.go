package database

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// permittedHostsTable is the join table that holds each account's permitted proxy hosts.
const permittedHostsTable = "user_permitted_hosts"

// AccountSnapshot is the state of a database a restore replaces: its accounts, and the access data a restore keeps for
// them. The permitted lists are read only when MembershipKnown is set.
type AccountSnapshot struct {
	// Accounts are the accounts that have a UUID. Rows without one cannot be matched across a restore.
	Accounts []AccountState
	// HostUUIDs holds the UUID of every proxy host the database has.
	HostUUIDs map[string]bool
	// Permitted maps an account UUID to the UUIDs of the proxy hosts on that account's permitted list.
	Permitted map[string]map[string]bool
	// MembershipKnown reports whether the permitted lists could be read. A database without the tables or columns they
	// come from has no list to carry, so the restored lists stay as the backup holds them.
	MembershipKnown bool
	// Tokens are the emergency token rows the database holds, read only when TokensKnown is set.
	Tokens      []models.EmergencyToken
	TokensKnown bool
	// Agents maps an agent UUID to the state the database holds for that agent, read only when AgentsKnown is set.
	Agents      map[string]AgentState
	AgentsKnown bool
}

// SnapshotAccountStates reads the account state of a database, including its proxy hosts, permitted lists and
// credentials not tied to an account, before a restore replaces it.
func SnapshotAccountStates(db *gorm.DB) (AccountSnapshot, error) {
	db = freshStatements(db)
	accounts, err := loadAccountStates(db, true)
	if err != nil {
		return AccountSnapshot{}, err
	}
	snapshot := AccountSnapshot{
		Accounts:  accounts,
		HostUUIDs: map[string]bool{},
		Permitted: map[string]map[string]bool{},
	}
	if credErr := readCredentials(db, &snapshot); credErr != nil {
		return AccountSnapshot{}, credErr
	}
	known, err := permittedListsKnown(db)
	if err != nil {
		return AccountSnapshot{}, err
	}
	if !known {
		return snapshot, nil
	}

	var hostUUIDs []string
	if err = db.Table("proxy_hosts").Where("uuid IS NOT NULL AND uuid <> ''").Pluck("uuid", &hostUUIDs).Error; err != nil {
		return AccountSnapshot{}, fmt.Errorf("read proxy host UUIDs: %w", err)
	}
	for _, hostUUID := range hostUUIDs {
		snapshot.HostUUIDs[hostUUID] = true
	}

	var pairs []struct {
		AccountUUID string
		HostUUID    string
	}
	err = db.Raw(`SELECT u.uuid AS account_uuid, h.uuid AS host_uuid
		FROM user_permitted_hosts j
		JOIN users u ON u.id = j.user_id
		JOIN proxy_hosts h ON h.id = j.proxy_host_id
		WHERE u.uuid IS NOT NULL AND u.uuid <> '' AND h.uuid IS NOT NULL AND h.uuid <> ''`).Scan(&pairs).Error
	if err != nil {
		return AccountSnapshot{}, fmt.Errorf("read permitted hosts: %w", err)
	}
	for _, pair := range pairs {
		if snapshot.Permitted[pair.AccountUUID] == nil {
			snapshot.Permitted[pair.AccountUUID] = map[string]bool{}
		}
		snapshot.Permitted[pair.AccountUUID][pair.HostUUID] = true
	}
	snapshot.MembershipKnown = true
	return snapshot, nil
}

// permittedListsKnown reports whether the database has every column the permitted lists are matched by: the account
// UUID, the proxy host UUID, and the join table's two keys.
func permittedListsKnown(db *gorm.DB) (bool, error) {
	users, err := userColumnNames(db)
	if err != nil {
		return false, err
	}
	hosts, err := tableColumnNames(db, "proxy_hosts")
	if err != nil {
		return false, err
	}
	joins, err := tableColumnNames(db, permittedHostsTable)
	if err != nil {
		return false, err
	}
	return users["uuid"] && hosts["uuid"] && joins["user_id"] && joins["proxy_host_id"], nil
}

// restoredHost is a proxy host of the restored database, keyed by its restored ID.
type restoredHost struct {
	ID   uint
	UUID string
}

// readRestoredPermittedLists reads the restored proxy hosts and each restored account's permitted list, by restored ID.
// known is false when the restored database lacks what the lists need, such as an older backup without the join table.
func readRestoredPermittedLists(tx *gorm.DB) (hosts []restoredHost, lists map[uint]map[uint]bool, known bool, err error) {
	known, err = permittedListsKnown(tx)
	if err != nil || !known {
		return nil, nil, false, err
	}
	if err = tx.Table("proxy_hosts").Select("id, COALESCE(uuid, '') AS uuid").Scan(&hosts).Error; err != nil {
		return nil, nil, false, fmt.Errorf("read restored proxy hosts: %w", err)
	}
	var pairs []struct {
		UserID      uint
		ProxyHostID uint
	}
	if err = tx.Table(permittedHostsTable).Select("user_id, proxy_host_id").Scan(&pairs).Error; err != nil {
		return nil, nil, false, fmt.Errorf("read restored permitted hosts: %w", err)
	}
	lists = make(map[uint]map[uint]bool)
	for _, pair := range pairs {
		if lists[pair.UserID] == nil {
			lists[pair.UserID] = map[uint]bool{}
		}
		lists[pair.UserID][pair.ProxyHostID] = true
	}
	return hosts, lists, true, nil
}

// accountSettings is the enabled state, role and permission mode a restored account takes. A nil role or mode means
// nothing is carried for it, so the backup's value stays.
type accountSettings struct {
	enabled bool
	role    *string
	mode    *string
}

// resolveAccountSettings returns the settings each restored account takes. An account the current database holds takes
// its current enabled flag, role and permission mode, where the current database has them. Any other account keeps the
// backup's values.
func resolveAccountSettings(restored []AccountState, current map[string]AccountState) map[uint]accountSettings {
	settings := make(map[uint]accountSettings, len(restored))
	for _, row := range restored {
		s := accountSettings{enabled: row.Enabled, role: row.Role, mode: row.PermissionMode}
		if cur, present := current[row.UUID]; present {
			if cur.enabledKnown {
				s.enabled = cur.Enabled
			}
			if cur.Role != nil {
				s.role = cur.Role
			}
			if cur.PermissionMode != nil {
				s.mode = cur.PermissionMode
			}
		}
		settings[row.ID] = s
	}
	return settings
}

// keepBackupAdminsWhenNoneEnabled keeps the database usable: when the settings leave no enabled admin, every account that
// was an enabled admin in the backup takes that state back. A backup with no enabled admin changes nothing.
func keepBackupAdminsWhenNoneEnabled(restored []AccountState, settings map[uint]accountSettings) {
	for _, row := range restored {
		if s := settings[row.ID]; s.enabled && isAdminRole(s.role) {
			return
		}
	}
	for _, row := range restored {
		if row.Enabled && isAdminRole(row.Role) {
			s := settings[row.ID]
			s.enabled = true
			s.role = row.Role
			settings[row.ID] = s
		}
	}
}

// isAdminRole reports whether role is the admin role.
func isAdminRole(role *string) bool {
	return role != nil && *role == string(models.RoleAdmin)
}

// permittedHostIDs returns the restored proxy host IDs an account present in both databases should be permitted. A host
// both databases hold follows the current list. A host the restore brings back takes the backup's list only when the
// account's permission mode did not change; otherwise it stays off the list, so the current mode's default applies. A
// host the restored database lacks is never listed.
func permittedHostIDs(row, current AccountState, previous AccountSnapshot, hosts []restoredHost, backupLists map[uint]map[uint]bool) map[uint]bool {
	sameMode := current.PermissionMode == nil ||
		(row.PermissionMode != nil && *row.PermissionMode == *current.PermissionMode)
	currentList := previous.Permitted[current.UUID]
	listed := make(map[uint]bool)
	for _, host := range hosts {
		if previous.HostUUIDs[host.UUID] {
			if currentList[host.UUID] {
				listed[host.ID] = true
			}
			continue
		}
		if sameMode && backupLists[row.ID][host.ID] {
			listed[host.ID] = true
		}
	}
	return listed
}

// replacePermittedList sets the permitted list of the restored account userID to exactly the given host IDs.
func replacePermittedList(tx *gorm.DB, userID uint, hostIDs map[uint]bool) error {
	if err := tx.Exec("DELETE FROM user_permitted_hosts WHERE user_id = ?", userID).Error; err != nil {
		return fmt.Errorf("clear permitted hosts: %w", err)
	}
	for hostID := range hostIDs {
		if err := tx.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (?, ?)", userID, hostID).Error; err != nil {
			return fmt.Errorf("add permitted host %d: %w", hostID, err)
		}
	}
	return nil
}
