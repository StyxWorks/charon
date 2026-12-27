package orthrus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/styxworks/charon/backend/internal/models"
)

// dialWriteRateAgent connects an agent and waits for a session other than previous.
func dialWriteRateAgent(t *testing.T, srv *OrthrusServer, ts *httptest.Server, uuid, token string, previous *AgentSession) *AgentSession {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	header := http.Header{"Authorization": []string{"Bearer " + token}}
	conn, _, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{HTTPHeader: header}) //nolint:bodyclose // coder/websocket manages the handshake response body
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })

	var sess *AgentSession
	require.Eventually(t, func() bool {
		s, ok := srv.GetSession(uuid)
		if ok && s != previous {
			sess = s
		}
		return sess != nil
	}, 2*time.Second, 20*time.Millisecond)
	return sess
}

// TestOrthrusServer_HandleWebSocket_UsesStoredWriteRate covers R2: the handshake
// builds the session limiter from the agent's stored burst and per-minute values.
func TestOrthrusServer_HandleWebSocket_UsesStoredWriteRate(t *testing.T) {
	db := setupServerTestDB(t)
	srv, err := NewOrthrusServer(db, setupTestCA(t))
	require.NoError(t, err)
	srv.heartbeatTimeout = 50 * time.Millisecond

	token := "ch_orthrus_rate_stored" //nolint:gosec // G101: test credential
	hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, db.Create(&models.OrthrusAgent{
		UUID:               "rate-stored-uuid",
		Name:               "rate-stored-agent",
		AuthKeyHash:        string(hash),
		Status:             models.OrthrusStatusPending,
		WriteEnabled:       true,
		WriteRateBurst:     50,
		WriteRatePerMinute: 60,
	}).Error)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/ws", srv.HandleWebSocket)
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Stop)

	sess := dialWriteRateAgent(t, srv, ts, "rate-stored-uuid", token, nil)
	assert.Equal(t, WriteAccess{Enabled: true, Burst: 50, PerMinute: 60}, sess.write)
	require.NotNil(t, sess.writeLimiter)
	assert.Equal(t, 50, sess.writeLimiter.Burst())
}

// TestOrthrusServer_HandleWebSocket_TwoAgentsHaveIndependentWriteRates checks that
// each agent's session carries its own stored limit.
func TestOrthrusServer_HandleWebSocket_TwoAgentsHaveIndependentWriteRates(t *testing.T) {
	db := setupServerTestDB(t)
	srv, err := NewOrthrusServer(db, setupTestCA(t))
	require.NoError(t, err)
	srv.heartbeatTimeout = 50 * time.Millisecond

	tokens := map[string]string{"rate-a-uuid": "ch_orthrus_rate_a", "rate-b-uuid": "ch_orthrus_rate_b"}
	limits := map[string]int{"rate-a-uuid": 3, "rate-b-uuid": 90}
	for uuid, token := range tokens {
		hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.MinCost)
		require.NoError(t, err)
		require.NoError(t, db.Create(&models.OrthrusAgent{
			UUID:               uuid,
			Name:               uuid,
			AuthKeyHash:        string(hash),
			Status:             models.OrthrusStatusPending,
			WriteEnabled:       true,
			WriteRateBurst:     limits[uuid],
			WriteRatePerMinute: 30,
		}).Error)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/ws", srv.HandleWebSocket)
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Stop)

	a := dialWriteRateAgent(t, srv, ts, "rate-a-uuid", tokens["rate-a-uuid"], nil)
	b := dialWriteRateAgent(t, srv, ts, "rate-b-uuid", tokens["rate-b-uuid"], nil)
	assert.Equal(t, 3, a.writeLimiter.Burst())
	assert.Equal(t, 90, b.writeLimiter.Burst())
}

// TestOrthrusServer_HandleWebSocket_StoredChangeAppliesOnlyOnReconnect checks
// that editing the stored limit does not change an already-connected session.
func TestOrthrusServer_HandleWebSocket_StoredChangeAppliesOnlyOnReconnect(t *testing.T) {
	db := setupServerTestDB(t)
	srv, err := NewOrthrusServer(db, setupTestCA(t))
	require.NoError(t, err)
	srv.heartbeatTimeout = 50 * time.Millisecond

	token := "ch_orthrus_rate_reconnect" //nolint:gosec // G101: test credential
	hash, err := bcrypt.GenerateFromPassword([]byte(token), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, db.Create(&models.OrthrusAgent{
		UUID:               "rate-reconnect-uuid",
		Name:               "rate-reconnect-agent",
		AuthKeyHash:        string(hash),
		Status:             models.OrthrusStatusPending,
		WriteEnabled:       true,
		WriteRateBurst:     5,
		WriteRatePerMinute: 30,
	}).Error)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/ws", srv.HandleWebSocket)
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Stop)

	first := dialWriteRateAgent(t, srv, ts, "rate-reconnect-uuid", token, nil)
	require.Equal(t, 5, first.writeLimiter.Burst())

	require.NoError(t, db.Model(&models.OrthrusAgent{}).
		Where("uuid = ?", "rate-reconnect-uuid").
		Updates(map[string]any{"write_rate_burst": 80, "write_rate_per_minute": 100}).Error)

	current, ok := srv.GetSession("rate-reconnect-uuid")
	require.True(t, ok)
	assert.Equal(t, 5, current.writeLimiter.Burst(), "connected session must keep its handshake values")
	assert.Equal(t, 5, current.write.Burst)

	// A reconnect reads the row again and applies the stored change.
	second := dialWriteRateAgent(t, srv, ts, "rate-reconnect-uuid", token, first)
	assert.NotSame(t, first, second)
	assert.Equal(t, 80, second.writeLimiter.Burst())
	assert.Equal(t, 100, second.write.PerMinute)
}
