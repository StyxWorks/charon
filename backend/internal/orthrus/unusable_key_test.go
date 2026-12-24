package orthrus

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// TestUnusableAuthKeyHash_IsValidAndDiffersPerCall proves the placeholder is a bcrypt hash at the shared cost, and that
// each call produces a new value, so no two placeholders match.
func TestUnusableAuthKeyHash_IsValidAndDiffersPerCall(t *testing.T) {
	first, err := UnusableAuthKeyHash()
	require.NoError(t, err)
	second, err := UnusableAuthKeyHash()
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
	cost, err := bcrypt.Cost([]byte(first))
	require.NoError(t, err)
	assert.Equal(t, BcryptCost, cost)
}

// TestUnusableAuthKeyHash_RejectsOrdinaryKey proves a key in the normal agent format does not match the placeholder.
func TestUnusableAuthKeyHash_RejectsOrdinaryKey(t *testing.T) {
	hash, err := UnusableAuthKeyHash()
	require.NoError(t, err)

	assert.Error(t, bcrypt.CompareHashAndPassword([]byte(hash), BcryptInput("charon_agent_key_placeholder")))
}

// failingRandom is a random source that always fails.
type failingRandom struct{}

func (failingRandom) Read([]byte) (int, error) { return 0, errors.New("random source unavailable") }

// TestUnusableAuthKeyHash_RandomFailureIsReturned proves a failed random read stops the hash and returns the error.
func TestUnusableAuthKeyHash_RandomFailureIsReturned(t *testing.T) {
	previous := unusableKeyRandom
	unusableKeyRandom = failingRandom{}
	t.Cleanup(func() { unusableKeyRandom = previous })

	hash, err := UnusableAuthKeyHash()
	assert.ErrorContains(t, err, "generate unusable key")
	assert.Empty(t, hash)
}

// TestUnusableAuthKeyHash_HashFailureIsReturned proves a failed bcrypt hash stops the hash and returns the error. A cost
// outside bcrypt's range is the only way to make the hash fail.
func TestUnusableAuthKeyHash_HashFailureIsReturned(t *testing.T) {
	previous := unusableKeyCost
	unusableKeyCost = bcrypt.MaxCost + 1
	t.Cleanup(func() { unusableKeyCost = previous })

	hash, err := UnusableAuthKeyHash()
	assert.ErrorContains(t, err, "hash unusable key")
	assert.Empty(t, hash)
}
