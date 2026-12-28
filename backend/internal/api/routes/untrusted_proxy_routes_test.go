package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

const trustedProxiesPath = "/api/v1/security/trusted-proxies"

// TestRegister_UntrustedProxyIsReportedFromTheAccessLog covers the wiring: log watcher, observer, classifier and handler.
func TestRegister_UntrustedProxyIsReportedFromTheAccessLog(t *testing.T) {
	const peer = "10.213.77.5"
	logPath := filepath.Join(t.TempDir(), "access.log")
	t.Setenv("CHARON_CADDY_ACCESS_LOG", logPath)
	app := newThrottledApp(t, withAuthBudget(50, 50))
	_, adminToken := app.createUser(models.RoleAdmin)
	_, userToken := app.createUser(models.RoleUser)

	get := func(token string) map[string]any {
		w := app.do(http.MethodGet, trustedProxiesPath, token, "", nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		return body
	}
	line := fmt.Sprintf(`{"ts":%d,"request":{"remote_ip":%q,"headers":{"X-Forwarded-For":["198.51.100.7"]}},"status":200}`+"\n",
		time.Now().Unix(), peer)

	// The watcher starts at the end of the file, so lines are added until it has seen enough of them.
	var detected []any
	require.Eventually(t, func() bool {
		file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: path from t.TempDir()
		require.NoError(t, err)
		_, err = file.WriteString(strings.Repeat(line, 20))
		require.NoError(t, err)
		require.NoError(t, file.Close())
		detected = get(adminToken)["detected_proxies"].([]any)
		return len(detected) == 1
	}, 10*time.Second, 100*time.Millisecond)
	assert.Equal(t, peer, detected[0].(map[string]any)["address"])

	body := get(userToken)
	assert.NotContains(t, body, "detected_proxies")
	assert.NotContains(t, body, "trusted_gateways")
}
