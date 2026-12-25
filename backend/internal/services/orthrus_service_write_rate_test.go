package services_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/orthrus"
	"github.com/styxworks/charon/backend/internal/services"
)

// TestOrthrusService_Provision_WriteRateMatchesOrthrusDefaults keeps the GORM column defaults in the model equal to the
// orthrus constants. The model cannot import orthrus, so this is the one place that compares them.
func TestOrthrusService_Provision_WriteRateMatchesOrthrusDefaults(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))

	agent, _, err := svc.Provision("rate-defaults")
	require.NoError(t, err)
	assert.Equal(t, orthrus.DefaultWriteBurst, agent.WriteRateBurst)
	assert.Equal(t, orthrus.DefaultWritePerMinute, agent.WriteRatePerMinute)

	stored, err := svc.Get(agent.UUID)
	require.NoError(t, err)
	assert.Equal(t, orthrus.DefaultWriteBurst, stored.WriteRateBurst)
	assert.Equal(t, orthrus.DefaultWritePerMinute, stored.WriteRatePerMinute)
}

func TestOrthrusService_Patch_WriteRateBurstOnly(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))
	agent, _, err := svc.Provision("rate-burst-only")
	require.NoError(t, err)

	burst := 50
	got, err := svc.Patch(agent.UUID, services.AgentPatch{WriteRateBurst: &burst})
	require.NoError(t, err)
	assert.Equal(t, 50, got.WriteRateBurst)
	assert.Equal(t, orthrus.DefaultWritePerMinute, got.WriteRatePerMinute, "an omitted field is unchanged")
}

func TestOrthrusService_Patch_WriteRatePerMinuteOnly(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))
	agent, _, err := svc.Provision("rate-minute-only")
	require.NoError(t, err)

	perMinute := 60
	got, err := svc.Patch(agent.UUID, services.AgentPatch{WriteRatePerMinute: &perMinute})
	require.NoError(t, err)
	assert.Equal(t, orthrus.DefaultWriteBurst, got.WriteRateBurst, "an omitted field is unchanged")
	assert.Equal(t, 60, got.WriteRatePerMinute)
}

func TestOrthrusService_Patch_WriteRateBothFields(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))
	agent, _, err := svc.Provision("rate-both")
	require.NoError(t, err)

	burst, perMinute := 100, 120
	got, err := svc.Patch(agent.UUID, services.AgentPatch{WriteRateBurst: &burst, WriteRatePerMinute: &perMinute})
	require.NoError(t, err)
	assert.Equal(t, 100, got.WriteRateBurst)
	assert.Equal(t, 120, got.WriteRatePerMinute)

	stored, err := svc.Get(agent.UUID)
	require.NoError(t, err)
	assert.Equal(t, 100, stored.WriteRateBurst)
	assert.Equal(t, 120, stored.WriteRatePerMinute)
}

// TestOrthrusService_Patch_WriteRateBoundaries accepts the minimum and maximum of each field.
func TestOrthrusService_Patch_WriteRateBoundaries(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))
	agent, _, err := svc.Provision("rate-bounds")
	require.NoError(t, err)

	for _, tc := range []struct{ burst, perMinute int }{{1, 1}, {100, 120}} {
		burst, perMinute := tc.burst, tc.perMinute
		got, err := svc.Patch(agent.UUID, services.AgentPatch{WriteRateBurst: &burst, WriteRatePerMinute: &perMinute})
		require.NoError(t, err, "burst %d, per minute %d", burst, perMinute)
		assert.Equal(t, burst, got.WriteRateBurst)
		assert.Equal(t, perMinute, got.WriteRatePerMinute)
	}
}

// TestOrthrusService_Patch_WriteRateOutOfBounds rejects each out-of-range value with ErrInvalidWriteRate and saves nothing,
// including the other valid fields in the same request.
func TestOrthrusService_Patch_WriteRateOutOfBounds(t *testing.T) {
	zero, negative, tooBig, tooBigRate := 0, -1, 101, 121
	cases := map[string]services.AgentPatch{
		"burst zero":           {WriteRateBurst: &zero},
		"burst negative":       {WriteRateBurst: &negative},
		"burst too large":      {WriteRateBurst: &tooBig},
		"per minute zero":      {WriteRatePerMinute: &zero},
		"per minute too large": {WriteRatePerMinute: &tooBigRate},
	}
	for name, patch := range cases {
		t.Run(name, func(t *testing.T) {
			db := setupOrthrusTestDB(t)
			svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))
			agent, _, err := svc.Provision("rate-reject")
			require.NoError(t, err)

			newName := "renamed-in-same-request"
			patch.Name = &newName
			enabled := true
			patch.WriteEnabled = &enabled
			_, err = svc.Patch(agent.UUID, patch)
			require.ErrorIs(t, err, services.ErrInvalidWriteRate)

			stored, err := svc.Get(agent.UUID)
			require.NoError(t, err)
			assert.Equal(t, "rate-reject", stored.Name, "no other field in the request is saved")
			assert.False(t, stored.WriteEnabled, "no other field in the request is saved")
			assert.Equal(t, orthrus.DefaultWriteBurst, stored.WriteRateBurst)
			assert.Equal(t, orthrus.DefaultWritePerMinute, stored.WriteRatePerMinute)
		})
	}
}

// TestOrthrusService_Patch_WriteRateUnknownAgentIsNotFound checks that an unknown agent is reported as not found even
// when its rate values are also out of range.
func TestOrthrusService_Patch_WriteRateUnknownAgentIsNotFound(t *testing.T) {
	db := setupOrthrusTestDB(t)
	svc := services.NewOrthrusService(db, setupOrthrusServer(t, db))

	tooBig := 500
	_, err := svc.Patch("00000000-0000-0000-0000-000000000000", services.AgentPatch{WriteRateBurst: &tooBig})
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.NotErrorIs(t, err, services.ErrInvalidWriteRate)
}
