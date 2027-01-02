package models_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// TestIsMissingTable pins that only the driver's error for exactly the named table counts.
func TestIsMissingTable(t *testing.T) {
	missing := testutil.OpenMemoryDB(t).First(&models.Setting{}).Error
	require.ErrorContains(t, missing, "no such table")

	assert.False(t, models.IsMissingTable(missing, "security_configs"), "another table")

	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "no error"},
		{name: "driver error", err: missing, want: true},
		{name: "wrapped driver error", err: fmt.Errorf("read settings: %w", missing), want: true},
		{name: "longer table name", err: errors.New("SQL logic error: no such table: settings_old (1)")},
		{name: "damaged database", err: errors.New("database disk image is malformed (11)")},
		{name: "missing row", err: gorm.ErrRecordNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, models.IsMissingTable(tc.err, models.SettingsTable))
		})
	}
}

// TestModuleSettings_UnreadableDatabaseReturnsError pins that a module setting reports its failed read even when the
// database cannot answer which tables exist either, so the failure is never taken for an absent key.
func TestModuleSettings_UnreadableDatabaseReturnsError(t *testing.T) {
	db := newModuleTestDB(t)
	setModuleSetting(t, db, models.SecurityACLEnabledSettingKey, "true")
	setModuleSetting(t, db, models.CrowdSecEnabledSettingKey, "true")
	testutil.CloseDB(t, db)
	require.False(t, db.Migrator().HasTable(&models.Setting{}), "the table check hides its own read error")

	_, err := models.ACLEnabled(db, false)
	require.ErrorContains(t, err, models.SecurityACLEnabledSettingKey)
	_, err = models.CrowdSecEnabled(db, models.SecurityConfig{})
	require.ErrorContains(t, err, models.CrowdSecEnabledSettingKey)
}

// TestRetireCrowdSecModeSetting_UnreadableSettingsReturnsError: a failed read is not a missing table. The step reports
// it also when the database cannot answer which tables exist, and a later start retires the key.
func TestRetireCrowdSecModeSetting_UnreadableSettingsReturnsError(t *testing.T) {
	db := newModuleTestDB(t)
	setModuleSetting(t, db, models.CrowdSecRetiredModeSettingKey, "local")
	gormfault.FailTableLookups(t, db)
	gormfault.Inject(t, db, gormfault.Query, models.SettingsTable, nil)

	retired, err := models.RetireCrowdSecModeSetting(db)

	require.ErrorContains(t, err, models.CrowdSecRetiredModeSettingKey)
	assert.True(t, gormfault.IsInjected(err))
	assert.False(t, retired)
}
