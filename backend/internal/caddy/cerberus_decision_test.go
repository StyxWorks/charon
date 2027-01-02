package caddy

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestCerberusEnabledForProxy_KeyMatrix checks the extracted function against the same case list the manager
// matrix uses, passing the row the way the manager does (nil when no default row exists).
func TestCerberusEnabledForProxy_KeyMatrix(t *testing.T) {
	for _, tc := range cerberusDecisionCases() {
		name := "static=" + boolWord(tc.static) + "/row=" + tc.row + "/feature=" + tc.feature + "/legacy=" + tc.legacy
		t.Run(name, func(t *testing.T) {
			db := openCerberusDecisionDB(t, tc)
			var row *models.SecurityConfig
			if tc.row != crowdSecAbsent {
				found, err := models.FindDefaultSecurityConfig(db)
				require.NoError(t, err)
				row = &found
			}

			got, err := CerberusEnabledForProxy(db, config.SecurityConfig{CerberusEnabled: tc.static}, row)

			require.NoError(t, err)
			require.Equal(t, tc.wantOn, got)
		})
	}
}

// TestCerberusEnabledForProxy_NilDB pins the no-database path: only the static config and the row decide.
func TestCerberusEnabledForProxy_NilDB(t *testing.T) {
	for _, tc := range []struct {
		static bool
		row    *models.SecurityConfig
		want   bool
	}{
		{static: true, want: true},
		{static: false, want: false},
		{static: false, row: &models.SecurityConfig{Enabled: true}, want: true},
		{static: true, row: &models.SecurityConfig{Enabled: false}, want: false},
	} {
		got, err := CerberusEnabledForProxy(nil, config.SecurityConfig{CerberusEnabled: tc.static}, tc.row)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
}

// TestCerberusEnabledForProxy_UnreadableKeyReturnsError pins that a switch key that cannot be read is reported next to
// the decision of the row and the static config, and that a settings table that does not exist is no error.
func TestCerberusEnabledForProxy_UnreadableKeyReturnsError(t *testing.T) {
	db := openModuleResolutionDB(t)
	failSettingsQueries(db)

	on, err := CerberusEnabledForProxy(db, config.SecurityConfig{}, &models.SecurityConfig{Enabled: true})
	require.ErrorContains(t, err, models.CerberusFeatureSettingKey)
	require.True(t, on)

	on, err = CerberusEnabledForProxy(testutil.OpenMemoryDB(t), config.SecurityConfig{}, &models.SecurityConfig{Enabled: true})
	require.NoError(t, err)
	require.True(t, on)
}
