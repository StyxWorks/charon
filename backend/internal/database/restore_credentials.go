package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/orthrus"
)

// Credentials that are not tied to an account. A restore takes them from the backup, except where the current database
// holds the newer value. Two installs are the same when they share at least one account UUID; otherwise the restored
// install is treated as a rebuild and takes the backup's agent keys, so its agents reconnect.

// emergencyTokenColumns are the columns a full read of the emergency token table needs. A database missing any of them
// is not read, so nothing is written from a partial row.
var emergencyTokenColumns = []string{
	"id", "token_hash", "created_at", "expires_at", "expiration_policy", "created_by_user_id",
	"last_used_at", "use_count", "updated_at",
}

// unusableAgentKeyHash makes the placeholder key an agent deleted since the backup receives. It is a variable so a test
// can make it fail.
var unusableAgentKeyHash = orthrus.UnusableAuthKeyHash

// agentKeyColumns are the columns the agent key carry needs.
var agentKeyColumns = []string{"uuid", "auth_key_hash"}

// agentAccessColumns are the columns that decide what an agent may reach: its write access and its external proxy
// listener. They are carried like the key, and an agent in the current database without them is not granted access.
var agentAccessColumns = []string{"write_enabled", "external_proxy_port", "external_proxy_bind"}

// agentWriteRateColumns are the columns of the per-agent write request limit. They are kept apart from
// agentAccessColumns on purpose: a database from before the limit existed must not lose write access because these are
// missing. A missing pair gives the agent the default limit instead.
var agentWriteRateColumns = []string{"write_rate_burst", "write_rate_per_minute"}

// AgentState is what the database holds for one remote agent that a restore keeps. accessKnown reports whether the
// access settings were read; without them the agent is treated as having no access. writeRateKnown reports the same for
// the write request limit, checked on its own, so a missing limit never removes access.
type AgentState struct {
	KeyHash            string
	WriteEnabled       bool
	ExternalProxyPort  int
	ExternalProxyBind  string
	WriteRateBurst     int
	WriteRatePerMinute int
	accessKnown        bool
	writeRateKnown     bool
}

// freshStatements returns db with a new GORM statement for each call made on it. A handle pinned to one connection, or a
// transaction started from it, otherwise shares one statement across calls, so a read can inherit the destination of
// an earlier raw query and fail to scan.
func freshStatements(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{NewDB: true})
}

// readCredentials records the emergency tokens and agent state of the database into snapshot. A missing table or column
// leaves its part unknown, and the restore keeps the backup's values for it.
func readCredentials(db *gorm.DB, snapshot *AccountSnapshot) error {
	tokenCols, err := tableColumnNames(db, "emergency_tokens")
	if err != nil {
		return err
	}
	if hasAllColumns(tokenCols, emergencyTokenColumns) {
		var tokens []models.EmergencyToken
		if err = db.Table("emergency_tokens").Find(&tokens).Error; err != nil {
			return fmt.Errorf("read emergency tokens: %w", err)
		}
		snapshot.Tokens = tokens
		snapshot.TokensKnown = true
	}

	agentCols, err := tableColumnNames(db, "orthrus_agents")
	if err != nil {
		return err
	}
	if !hasAllColumns(agentCols, agentKeyColumns) {
		return nil
	}
	accessKnown := hasAllColumns(agentCols, agentAccessColumns)
	writeRateKnown := hasAllColumns(agentCols, agentWriteRateColumns)
	columns := append([]string{}, agentKeyColumns...)
	if accessKnown {
		columns = append(columns, agentAccessColumns...)
	}
	if writeRateKnown {
		columns = append(columns, agentWriteRateColumns...)
	}
	var rows []struct {
		UUID               string
		AuthKeyHash        string
		WriteEnabled       bool
		ExternalProxyPort  int
		ExternalProxyBind  string
		WriteRateBurst     int
		WriteRatePerMinute int
	}
	if err = db.Table("orthrus_agents").Select(strings.Join(columns, ", ")).Scan(&rows).Error; err != nil {
		return fmt.Errorf("read agents: %w", err)
	}
	snapshot.Agents = make(map[string]AgentState, len(rows))
	for _, row := range rows {
		snapshot.Agents[row.UUID] = AgentState{
			KeyHash:            row.AuthKeyHash,
			WriteEnabled:       row.WriteEnabled,
			ExternalProxyPort:  row.ExternalProxyPort,
			ExternalProxyBind:  row.ExternalProxyBind,
			WriteRateBurst:     row.WriteRateBurst,
			WriteRatePerMinute: row.WriteRatePerMinute,
			accessKnown:        accessKnown,
			writeRateKnown:     writeRateKnown,
		}
	}
	snapshot.AgentsKnown = true
	return nil
}

// hasAllColumns reports whether every name in required is among the present columns.
func hasAllColumns(present map[string]bool, required []string) bool {
	for _, name := range required {
		if !present[name] {
			return false
		}
	}
	return true
}

// sharesAccount reports whether the restored accounts include one of the accounts in previous.
func sharesAccount(previous, restored []AccountState) bool {
	held := make(map[string]bool, len(previous))
	for _, account := range previous {
		held[account.UUID] = true
	}
	for _, account := range restored {
		if held[account.UUID] {
			return true
		}
	}
	return false
}

// reconcileCredentials applies the current emergency token and agent state to the restored database, after every table
// has been copied. restored holds the restored accounts, which the copy already wrote.
func reconcileCredentials(tx *gorm.DB, previous AccountSnapshot, restored []AccountState) error {
	sameInstall := sharesAccount(previous.Accounts, restored)
	if err := reconcileEmergencyTokens(tx, previous, restored, sameInstall); err != nil {
		return err
	}
	return reconcileAgents(tx, previous, sameInstall)
}

// reconcileEmergencyTokens replaces the restored token rows with the current ones. In the same install the table ends up
// holding exactly the current rows. In a rebuild, a current token is kept over the backup's and no current token leaves
// the backup's rows as they are. The restored table has every column by now, because ensureRestoreSchema ran first.
func reconcileEmergencyTokens(tx *gorm.DB, previous AccountSnapshot, restored []AccountState, sameInstall bool) error {
	if !previous.TokensKnown || (!sameInstall && len(previous.Tokens) == 0) {
		return nil
	}

	currentUUIDByID := make(map[uint]string, len(previous.Accounts))
	for _, account := range previous.Accounts {
		currentUUIDByID[account.ID] = account.UUID
	}
	restoredIDByUUID := make(map[string]uint, len(restored))
	for _, account := range restored {
		restoredIDByUUID[account.UUID] = account.ID
	}

	if err := tx.Exec("DELETE FROM emergency_tokens").Error; err != nil {
		return fmt.Errorf("replace emergency tokens: %w", err)
	}
	for _, token := range previous.Tokens {
		token.CreatedByUserID = remapCreator(token.CreatedByUserID, currentUUIDByID, restoredIDByUUID)
		if err := tx.Create(&token).Error; err != nil {
			return fmt.Errorf("replace emergency tokens: %w", err)
		}
	}
	return nil
}

// remapCreator returns the restored ID of the account that created a token. The current ID can differ or be reused after a
// restore, so the account is matched by UUID. An account the restored database lacks leaves no creator.
func remapCreator(creator *uint, currentUUIDByID map[uint]string, restoredIDByUUID map[string]uint) *uint {
	if creator == nil {
		return nil
	}
	accountUUID, known := currentUUIDByID[*creator]
	if !known {
		return nil
	}
	restoredID, present := restoredIDByUUID[accountUUID]
	if !present {
		return nil
	}
	return &restoredID
}

// reconcileAgents sets the state of each restored agent. Every agent comes back offline, because no connection exists
// yet; an agent that reconnects is marked online by its handshake. In the same install an agent the current database
// holds keeps its current key and access settings. An agent deleted since the backup gets the same unusable key that
// revoking an agent sets, and no write or proxy access, so the row keeps its references and an admin can rotate a new
// key to use it. In a rebuild the backup's values stay, so the agents reconnect with the keys they were given there.
// The write request limit follows the same rules, except that a current database without the limit columns, or an
// agent deleted since the backup, gets the default limit rather than nothing.
func reconcileAgents(tx *gorm.DB, previous AccountSnapshot, sameInstall bool) error {
	var agents []struct {
		ID   uint
		UUID string
	}
	if err := tx.Table("orthrus_agents").Select("id, uuid").Scan(&agents).Error; err != nil {
		return fmt.Errorf("read restored agents: %w", err)
	}
	unusableKey := ""
	for _, agent := range agents {
		updates := map[string]any{"status": models.OrthrusStatusOffline}
		state, held := previous.Agents[agent.UUID]
		switch {
		case !sameInstall || !previous.AgentsKnown:
			// A rebuilt install keeps the backup's key and settings.
		case held:
			updates["auth_key_hash"] = state.KeyHash
			if state.accessKnown {
				updates["write_enabled"] = state.WriteEnabled
				updates["external_proxy_port"] = state.ExternalProxyPort
				updates["external_proxy_bind"] = state.ExternalProxyBind
			} else {
				updates["write_enabled"] = false
				updates["external_proxy_port"] = 0
			}
			if state.writeRateKnown {
				updates["write_rate_burst"] = state.WriteRateBurst
				updates["write_rate_per_minute"] = state.WriteRatePerMinute
			} else {
				setDefaultWriteRate(updates)
			}
		default:
			if unusableKey == "" {
				var err error
				unusableKey, err = unusableAgentKeyHash()
				if err != nil {
					return fmt.Errorf("make unusable agent key: %w", err)
				}
			}
			updates["auth_key_hash"] = unusableKey
			updates["write_enabled"] = false
			updates["external_proxy_port"] = 0
			setDefaultWriteRate(updates)
		}
		if err := tx.Table("orthrus_agents").Where("id = ?", agent.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("apply state to agent %d: %w", agent.ID, err)
		}
	}
	return nil
}

// setDefaultWriteRate sets the default write request limit in updates.
func setDefaultWriteRate(updates map[string]any) {
	updates["write_rate_burst"] = orthrus.DefaultWriteBurst
	updates["write_rate_per_minute"] = orthrus.DefaultWritePerMinute
}
