package orthrus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAgentSession_ExternalProxyStatus_ReportsWriteRate checks that a write-enabled session reports the limits it
// enforces, after normalization, and that a read-only session reports zero.
func TestAgentSession_ExternalProxyStatus_ReportsWriteRate(t *testing.T) {
	serverConn, done := testWSPair(t)
	defer done()

	sess, err := NewAgentSession("rate-status-uuid", "rate-status-agent", WriteAccess{Enabled: true, Burst: 50, PerMinute: 60}, nil, serverConn)
	require.NoError(t, err)
	defer func() { _ = sess.Close() }()

	status := sess.GetExternalProxyStatus()
	assert.Equal(t, 50, status.WriteRateBurst)
	assert.Equal(t, 60, status.WriteRatePerMinute)
	assert.True(t, status.WriteEnabled)
}

// TestAgentSession_ExternalProxyStatus_NormalizedWriteRate checks that the status reports the clamped values, not the
// out-of-range ones the session was given.
func TestAgentSession_ExternalProxyStatus_NormalizedWriteRate(t *testing.T) {
	serverConn, done := testWSPair(t)
	defer done()

	sess, err := NewAgentSession("rate-norm-uuid", "rate-norm-agent", WriteAccess{Enabled: true, Burst: 500, PerMinute: 0}, nil, serverConn)
	require.NoError(t, err)
	defer func() { _ = sess.Close() }()

	status := sess.GetExternalProxyStatus()
	assert.Equal(t, MaxWriteBurst, status.WriteRateBurst)
	assert.Equal(t, DefaultWritePerMinute, status.WriteRatePerMinute)
}

// TestAgentSession_ExternalProxyStatus_ReadOnlyWriteRateIsZero checks that a read-only session reports no limit.
func TestAgentSession_ExternalProxyStatus_ReadOnlyWriteRateIsZero(t *testing.T) {
	serverConn, done := testWSPair(t)
	defer done()

	sess, err := NewAgentSession("rate-ro-uuid", "rate-ro-agent", WriteAccess{Enabled: false, Burst: 50, PerMinute: 60}, nil, serverConn)
	require.NoError(t, err)
	defer func() { _ = sess.Close() }()

	status := sess.GetExternalProxyStatus()
	assert.Zero(t, status.WriteRateBurst)
	assert.Zero(t, status.WriteRatePerMinute)
	assert.False(t, status.WriteEnabled)
}
