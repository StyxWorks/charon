package database

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// errInjectedRead is the failure a readFault returns.
var errInjectedRead = errors.New("injected read failure")

// readFault makes chosen statements fail, so a test reaches an error return that a healthy database never produces.
// Its fields are read by the callbacks installed by injectFaults, so a test sets them after the database is open.
type readFault struct {
	// pragmaTable fails the column read of this table. pragmaCall, when set, fails only that call, counted from 1.
	pragmaTable string
	pragmaCall  int
	// queryTable fails the row read of this table, through Table() or a raw statement that names it.
	queryTable string
	// createTable fails a CREATE TABLE statement that names this table.
	createTable string

	pragmaSeen int
}

// injectFaults installs the callbacks that apply a readFault to every statement run on db, and returns the fault.
func injectFaults(db *gorm.DB) *readFault {
	fault := &readFault{}
	// A registration error would leave the fault absent, and the assertions would then fail.
	_ = db.Callback().Query().Before("gorm:query").Register("test:fault:query", func(tx *gorm.DB) {
		if fault.queryTable != "" && tx.Statement.Table == fault.queryTable {
			_ = tx.AddError(errInjectedRead)
		}
	})
	check := func(tx *gorm.DB) {
		fault.check(tx)
	}
	// A registration error would leave the fault absent, and the assertions would then fail.
	_ = db.Callback().Row().Before("gorm:row").Register("test:fault:row", check)
	// A registration error would leave the fault absent, and the assertions would then fail.
	_ = db.Callback().Raw().Before("gorm:raw").Register("test:fault:raw", check)
	return fault
}

// check fails the statement tx carries when the fault selects it.
func (f *readFault) check(tx *gorm.DB) {
	sql := tx.Statement.SQL.String()
	if f.createTable != "" && strings.Contains(sql, "CREATE TABLE") && strings.Contains(sql, f.createTable) {
		_ = tx.AddError(errInjectedRead)
		return
	}
	if strings.Contains(sql, "pragma_table_info") {
		if f.pragmaTable != "" && len(tx.Statement.Vars) > 0 && tx.Statement.Vars[0] == f.pragmaTable {
			f.pragmaSeen++
			if f.pragmaCall == 0 || f.pragmaSeen == f.pragmaCall {
				_ = tx.AddError(errInjectedRead)
			}
		}
		return
	}
	if f.queryTable != "" && (tx.Statement.Table == f.queryTable || strings.Contains(sql, f.queryTable)) {
		_ = tx.AddError(errInjectedRead)
	}
}

// faultAccountDB opens a database holding one account, an emergency token, an agent, a proxy host and a permitted-list
// row, the state every snapshot read touches.
func faultAccountDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db := openCredentialTestDB(t, path)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}))
	insertAccount(t, db, 1, "uuid-a", "a@example.com", true, 1)
	insertEmergencyToken(t, db, "held-token", nil)
	insertAgent(t, db, "agent-a", "held-key", models.OrthrusStatusOffline)
	require.NoError(t, db.Create(&models.ProxyHost{ID: 10, UUID: "host-a", DomainNames: "a.example.test", ForwardHost: "10.0.0.1", ForwardPort: 80}).Error)
	require.NoError(t, db.Exec("INSERT INTO user_permitted_hosts (user_id, proxy_host_id) VALUES (1, 10)").Error)
	return db
}

// TestSnapshotAccountStates_ReadFailuresAreReturned proves each read the snapshot makes returns its failure, rather than
// a partial snapshot.
func TestSnapshotAccountStates_ReadFailuresAreReturned(t *testing.T) {
	cases := []struct {
		name  string
		fault readFault
	}{
		{"emergency token columns", readFault{pragmaTable: "emergency_tokens"}},
		{"emergency token rows", readFault{queryTable: "emergency_tokens"}},
		{"agent columns", readFault{pragmaTable: "orthrus_agents"}},
		{"agent rows", readFault{queryTable: "orthrus_agents"}},
		{"user columns of the permitted check", readFault{pragmaTable: "users", pragmaCall: 2}},
		{"proxy host columns", readFault{pragmaTable: "proxy_hosts"}},
		{"permitted join columns", readFault{pragmaTable: "user_permitted_hosts"}},
		{"proxy host UUIDs", readFault{queryTable: "proxy_hosts"}},
		{"permitted pairs", readFault{queryTable: "user_permitted_hosts"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := faultAccountDB(t, filepath.Join(t.TempDir(), "snapshot.db"))
			fault := injectFaults(db)
			*fault = tc.fault

			_, err := SnapshotAccountStates(db)
			assert.ErrorIs(t, err, errInjectedRead)
		})
	}
}

// TestReconcileRestoredAccounts_ReadAndWriteFailuresAreReturned proves each read and write the restore makes on the
// restored database returns its failure, and the restore stops there.
func TestReconcileRestoredAccounts_ReadAndWriteFailuresAreReturned(t *testing.T) {
	cases := []struct {
		name string
		// prepare changes the restored database before the restore runs.
		prepare func(t *testing.T, restored *gorm.DB)
		fault   readFault
	}{
		{"emergency token columns", nil, readFault{pragmaTable: "emergency_tokens"}},
		{"agent columns", nil, readFault{pragmaTable: "orthrus_agents"}},
		{"proxy host columns of the restored lists", nil, readFault{pragmaTable: "proxy_hosts"}},
		{"restored proxy hosts", nil, readFault{queryTable: "proxy_hosts"}},
		{"restored permitted pairs", nil, readFault{queryTable: "user_permitted_hosts"}},
		{"restored agents", nil, readFault{queryTable: "orthrus_agents"}},
		{"permitted join table creation", func(t *testing.T, restored *gorm.DB) {
			require.NoError(t, restored.Migrator().DropTable(permittedHostsTable))
		}, readFault{createTable: permittedHostsTable}},
		{"emergency token table creation", func(t *testing.T, restored *gorm.DB) {
			require.NoError(t, restored.Migrator().DropTable("emergency_tokens"))
		}, readFault{createTable: "emergency_tokens"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			current := faultAccountDB(t, filepath.Join(dir, "current.db"))
			previous, err := SnapshotAccountStates(current)
			require.NoError(t, err)

			restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
			insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
			require.NoError(t, restored.AutoMigrate(&models.ProxyHost{}))
			insertAgent(t, restored, "agent-a", "backup-key", models.OrthrusStatusOnline)
			if tc.prepare != nil {
				tc.prepare(t, restored)
			}
			fault := injectFaults(restored)
			*fault = tc.fault

			err = ReconcileRestoredAccounts(restored, previous, restoreTestNow)
			assert.ErrorIs(t, err, errInjectedRead)
		})
	}
}

// TestReconcileRestoredAccounts_UnusableAgentKeyFailureIsReturned proves a failure to make the placeholder key for an agent
// deleted since the backup stops the restore.
func TestReconcileRestoredAccounts_UnusableAgentKeyFailureIsReturned(t *testing.T) {
	previousHash := unusableAgentKeyHash
	unusableAgentKeyHash = func() (string, error) { return "", errInjectedRead }
	t.Cleanup(func() { unusableAgentKeyHash = previousHash })

	dir := t.TempDir()
	current := openCredentialTestDB(t, filepath.Join(dir, "current.db"))
	insertAccount(t, current, 1, "uuid-a", "a@example.com", true, 1)
	previous, err := SnapshotAccountStates(current)
	require.NoError(t, err)

	restored := openCredentialTestDB(t, filepath.Join(dir, "restored.db"))
	insertAccount(t, restored, 1, "uuid-a", "a@example.com", true, 1)
	insertAgent(t, restored, "agent-gone", "backup-key", models.OrthrusStatusOnline)

	err = ReconcileRestoredAccounts(restored, previous, restoreTestNow)
	assert.ErrorContains(t, err, "make unusable agent key")
	assert.ErrorIs(t, err, errInjectedRead)
}
