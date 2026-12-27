package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/database"
	"github.com/styxworks/charon/backend/internal/models"
)

// TestMigrateProviderSettings_RefusedWriteLogsNoStoredValue uses the production connection, whose query log goes to
// os.Stdout. It replaces os.Stdout, so it must not run in parallel.
func TestMigrateProviderSettings_RefusedWriteLogsNoStoredValue(t *testing.T) {
	database.SyncIntegrityCheckForTesting() // so no background check still holds the file at cleanup
	stdout := os.Stdout
	captured, err := os.Create(filepath.Join(t.TempDir(), "stdout.log"))
	require.NoError(t, err)
	os.Stdout = captured
	t.Cleanup(func() {
		os.Stdout = stdout
		_ = captured.Close()
	})

	db, err := database.Connect(filepath.Join(t.TempDir(), "providers.db"))
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.NotificationProvider{}))
	for providerType := range columnRowCases {
		createColumnRow(t, db, nil, providerType)
	}
	rejectWrites(t, db, "notification_providers", "UPDATE")

	migrateSettings(t, db, nil)

	logged, err := os.ReadFile(captured.Name())
	require.NoError(t, err)
	assert.Contains(t, string(logged), "write rejected", "the refused write is still logged")
	assert.NotContains(t, strings.ToLower(string(logged)), "fake")
	for _, sample := range columnRowCases {
		assert.NotContains(t, string(logged), sample.url)
	}
}
