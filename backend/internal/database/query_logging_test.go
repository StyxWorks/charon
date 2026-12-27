package database

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConnect_QueryLogHoldsNoValues must not run in parallel: Connect logs to os.Stdout, which the test replaces.
func TestConnect_QueryLogHoldsNoValues(t *testing.T) {
	const value = "fake-private-value"
	stdout := os.Stdout
	captured, err := os.Create(filepath.Join(t.TempDir(), "stdout.log"))
	require.NoError(t, err)
	os.Stdout = captured
	t.Cleanup(func() {
		os.Stdout = stdout
		_ = captured.Close()
	})

	db, err := Connect(filepath.Join(t.TempDir(), "values.db"))
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec("CREATE TABLE items (id TEXT, content TEXT)").Error)
	require.NoError(t, db.Exec("INSERT INTO items VALUES ('a', 'before')").Error)
	require.NoError(t, db.Exec("CREATE TRIGGER reject_items BEFORE UPDATE ON items BEGIN SELECT RAISE(ABORT, 'write rejected'); END").Error)

	require.Error(t, db.Table("items").Where("id = ?", "a").Update("content", value).Error)
	require.Error(t, db.Exec("UPDATE items SET content = ? WHERE id = ?", value, "a").Error)

	logged, err := os.ReadFile(captured.Name())
	require.NoError(t, err)
	assert.Contains(t, string(logged), "write rejected", "the failure itself is still logged")
	assert.Contains(t, string(logged), "UPDATE")
	assert.NotContains(t, string(logged), value)
}
