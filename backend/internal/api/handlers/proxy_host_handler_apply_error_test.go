package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// applyRefusedFixture is an obviously fake credential carried by the advanced configuration of the host below.
const applyRefusedFixture = "FAKE-apply-0021"

// newRefusingAdmin answers /load with a refusal that quotes the header value when the posted config carries it.
func newRefusingAdmin(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(applyRefusedFixture)) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"loading new config: refused header value 'Bearer ` + applyRefusedFixture + `'"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestProxyHostCreate_ApplyRefusalDoesNotShowCredential posts a host whose advanced configuration carries a
// credential. The admin answer quotes it; the administrator response must show the refusal without the value.
func TestProxyHostCreate_ApplyRefusalDoesNotShowCredential(t *testing.T) {
	caddyServer := newRefusingAdmin(t)
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}, &models.Location{}, &models.Setting{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.DNSProvider{}, &models.RedirectionHost{}))

	port := caddyServer.Listener.Addr().(*net.TCPAddr).Port
	manager := caddy.NewManager(caddy.NewClientWithExpectedPort(caddyServer.URL, port), db, t.TempDir(), "", false, config.SecurityConfig{})
	h := NewProxyHostHandler(db, manager, services.NewNotificationService(db, nil), nil)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.RoleKey, "admin")
		c.Next()
	})
	h.RegisterRoutes(r.Group("/api/v1"))

	payload := map[string]any{
		"domain_names":    "apply-error.example.com",
		"forward_scheme":  "http",
		"forward_host":    "10.0.0.5",
		"forward_port":    8080,
		"enabled":         true,
		"advanced_config": `{"handler":"headers","request":{"set":{"Authorization":["Bearer ` + applyRefusedFixture + `"]}}}`,
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/proxy-hosts", strings.NewReader(string(raw))))

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "proxy_apply_failed")
	assert.Contains(t, w.Body.String(), "refused header value") // Caddy's own refusal text stays readable
	assert.NotContains(t, w.Body.String(), applyRefusedFixture)
	assert.Contains(t, w.Body.String(), "[redacted]")
}

// TestProxyHostSave_UnreadableSecuritySettingKeepsHosts saves through the handler and a real proxy manager while one
// security setting cannot be read. The save is answered with proxy_apply_failed and names the setting, the stored hosts
// are as before, and the proxy is sent nothing.
func TestProxyHostSave_UnreadableSecuritySettingKeepsHosts(t *testing.T) {
	var loads atomic.Int32
	caddyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/load" {
			loads.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(caddyServer.Close)
	db := openHostRestoreDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.SecurityConfig{}, &models.CaddyConfig{}, &models.SSLCertificate{}, &models.DNSProvider{}))
	host := seedHost(t, db, "unreadable-setting")
	before := storedHost(t, db, host.ID)

	port := caddyServer.Listener.Addr().(*net.TCPAddr).Port
	manager := caddy.NewManager(caddy.NewClientWithExpectedPort(caddyServer.URL, port), db, t.TempDir(), "", false, config.SecurityConfig{})
	require.NoError(t, manager.ApplyConfig(context.Background()))
	require.Equal(t, int32(1), loads.Load())
	gormfault.Inject(t, db, gormfault.Query, "settings", gormfault.VarIs(models.SecurityWAFEnabledSettingKey))

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.RoleKey, "admin")
		c.Next()
	})
	NewProxyHostHandler(db, manager, nil, nil).RegisterRoutes(r.Group("/api/v1"))

	for _, req := range []struct{ name, method, path, body string }{
		{"update", http.MethodPut, "/api/v1/proxy-hosts/" + host.UUID, `{"forward_host":"10.9.9.9","forward_port":9999}`},
		{"create", http.MethodPost, "/api/v1/proxy-hosts", `{"name":"new","domain_names":"new.example.com","forward_scheme":"http","forward_host":"10.0.0.6","forward_port":8081}`},
	} {
		t.Run(req.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(req.method, req.path, strings.NewReader(req.body)))

			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "proxy_apply_failed")
			assert.Contains(t, w.Body.String(), "previous settings kept")
			assert.Contains(t, w.Body.String(), models.SecurityWAFEnabledSettingKey, "an administrator sees what could not be read")

			after := storedHost(t, db, host.ID)
			assert.Equal(t, before.ForwardHost, after.ForwardHost)
			assert.Equal(t, before.ForwardPort, after.ForwardPort)
			var hosts int64
			require.NoError(t, db.Model(&models.ProxyHost{}).Count(&hosts).Error)
			assert.Equal(t, int64(1), hosts)
			assert.Equal(t, int32(1), loads.Load(), "the proxy keeps its configuration")
		})
	}
}
