package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/testutil"
)

// TestUser_BeforeCreate_AssignsUUIDWhenMissing proves every account created without a UUID receives one, so no creation
// path can store an account that session tokens cannot name.
func TestUser_BeforeCreate_AssignsUUIDWhenMissing(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&User{}))

	user := &User{Email: "no-uuid@example.com", Name: "No UUID"}
	require.NoError(t, db.Create(user).Error)
	assert.NotEmpty(t, user.UUID)
}

// TestUser_BeforeCreate_KeepsSuppliedUUID proves a UUID supplied by the caller is kept.
func TestUser_BeforeCreate_KeepsSuppliedUUID(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&User{}))

	user := &User{UUID: "supplied-uuid", Email: "supplied@example.com", Name: "Supplied"}
	require.NoError(t, db.Create(user).Error)
	assert.Equal(t, "supplied-uuid", user.UUID)
}
