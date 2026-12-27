package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/crypto/cryptotest"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// dnsApplyFixture serves the DNS provider and zone credential routes over a provider that an enabled host uses.
type dnsApplyFixture struct {
	router   *gin.Engine
	db       *gorm.DB
	applier  *refusingApplier
	provider models.DNSProvider
	zone     models.DNSProviderCredential
}

func newDNSApplyFixture(t *testing.T, multi bool) *dnsApplyFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := openHostRestoreDB(t)
	require.NoError(t, db.AutoMigrate(&models.DNSProvider{}, &models.DNSProviderCredential{}, &models.SecurityAudit{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1) // the audit worker must not write on a second shared-cache connection
	encryptor, err := crypto.NewEncryptionService(redactionTestEncryptionKey)
	require.NoError(t, err)
	cipher := cryptotest.SingleKey(encryptor)

	f := &dnsApplyFixture{db: db, applier: &refusingApplier{}}
	f.provider = models.DNSProvider{
		UUID: uuid.NewString(), Name: "p", ProviderType: "cloudflare", Enabled: true, UseMultiCredentials: multi,
		CredentialsEncrypted: "stored", KeyVersion: 1, PropagationTimeout: 120,
	}
	require.NoError(t, db.Create(&f.provider).Error)
	f.zone = models.DNSProviderCredential{
		UUID: uuid.NewString(), DNSProviderID: f.provider.ID, Label: "zone", CredentialsEncrypted: "stored", KeyVersion: 1, Enabled: true, PropagationTimeout: 120,
	}
	require.NoError(t, db.Create(&f.zone).Error)
	require.NoError(t, db.Create(&models.ProxyHost{
		UUID: uuid.NewString(), DomainNames: "*.example.com", ForwardHost: "10.0.0.1", ForwardPort: 80, Enabled: true, DNSProviderID: &f.provider.ID,
	}).Error)
	f.provider, f.zone = f.stored(t)

	providers := services.NewDNSProviderService(db, cipher)
	t.Cleanup(providers.Close)
	credentials := services.NewCredentialService(db, cipher)
	t.Cleanup(credentials.Close)
	h, ch := NewDNSProviderHandler(providers, f.applier), NewCredentialHandler(credentials, providers, f.applier)
	f.router = gin.New()
	f.router.Use(func(c *gin.Context) { c.Set(middleware.RoleKey, string(models.RoleAdmin)) })
	f.router.POST("/p", h.Create)
	f.router.PUT("/p/:id", h.Update)
	f.router.POST("/p/:id/c", ch.Create)
	f.router.PUT("/p/:id/c/:cred_id", ch.Update)
	f.router.DELETE("/p/:id/c/:cred_id", ch.Delete)
	f.router.POST("/p/:id/enable", ch.EnableMultiCredentials)
	return f
}

// stored returns the provider and its first zone credential. The timestamp a re-insert changes is cleared.
func (f *dnsApplyFixture) stored(t *testing.T) (provider models.DNSProvider, zone models.DNSProviderCredential) {
	t.Helper()
	require.NoError(t, f.db.Where("name = ?", "p").First(&provider).Error)
	var zones []models.DNSProviderCredential
	require.NoError(t, f.db.Order("id").Find(&zones).Error)
	require.Len(t, zones, 1)
	zones[0].UpdatedAt = zones[0].CreatedAt
	return provider, zones[0]
}

func (f *dnsApplyFixture) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

// dnsSave is one request of the apply table of GitHub #2490.
type dnsSave struct {
	name, method, path, body string
	single                   bool // the provider starts in single-credential mode
	status                   int
}

func dnsSaves(f *dnsApplyFixture) []dnsSave {
	provider := "/p/" + f.provider.UUID
	zone := provider + "/c/" + f.zone.UUID
	token := fmt.Sprintf(`"credentials":{"api_token":%q}`, testutil.CloudflareToken("new"))
	return []dnsSave{
		{name: "update provider", method: http.MethodPut, path: provider, body: `{"propagation_timeout":60,"is_default":true,` + token + `}`, status: http.StatusOK},
		{name: "create credential", method: http.MethodPost, path: provider + "/c", body: `{"label":"new",` + token + `}`, status: http.StatusCreated},
		{name: "update credential", method: http.MethodPut, path: zone, body: `{"enabled":false,` + token + `}`, status: http.StatusOK},
		{name: "delete credential", method: http.MethodDelete, path: zone, status: http.StatusNoContent},
		{name: "enable multiple credentials", method: http.MethodPost, path: provider + "/enable", single: true, status: http.StatusOK},
	}
}

func TestDNSSaves_ApplyTheProxyConfig(t *testing.T) {
	for i, save := range dnsSaves(&dnsApplyFixture{}) {
		t.Run(save.name, func(t *testing.T) {
			f := newDNSApplyFixture(t, !save.single)
			save := dnsSaves(f)[i]
			w := f.do(save.method, save.path, save.body)
			require.Equal(t, save.status, w.Code, w.Body.String())
			assert.Len(t, f.applier.seen, 1)
		})
	}
}

func TestDNSSaves_RefusedApplyRestoresTheDatabase(t *testing.T) {
	for i, save := range dnsSaves(&dnsApplyFixture{}) {
		t.Run(save.name, func(t *testing.T) {
			f := newDNSApplyFixture(t, !save.single)
			f.applier.err = errors.New("caddy said no")
			save := dnsSaves(f)[i]

			w := f.do(save.method, save.path, save.body)

			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, codeProxyApplyFailed, body["error_code"])
			provider, zone := f.stored(t)
			assert.Equal(t, f.provider, provider)
			assert.Equal(t, f.zone, zone)
		})
	}
}

func TestDNSSaves_WithoutAnEffectDoNotApply(t *testing.T) {
	f := newDNSApplyFixture(t, true)
	provider := "/p/" + f.provider.UUID
	require.Equal(t, http.StatusOK, f.do(http.MethodPut, provider, `{"name":"p","is_default":true}`).Code)
	require.Equal(t, http.StatusOK, f.do(http.MethodPost, provider+"/enable", "").Code)
	assert.Empty(t, f.applier.seen)

	require.NoError(t, f.db.Model(&models.ProxyHost{}).Where("1 = 1").UpdateColumn("enabled", false).Error)
	require.Equal(t, http.StatusOK, f.do(http.MethodPut, provider, `{"propagation_timeout":60}`).Code)
	assert.Empty(t, f.applier.seen, "no enabled host uses the provider")
}

func TestDNSProviderUpdate_AnswersWithTheReasonOfTheApply(t *testing.T) {
	f := newDNSApplyFixture(t, false)
	f.applier.onApply = func() {
		require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("config_issue", "left out").Error)
	}

	w := f.do(http.MethodPut, "/p/"+f.provider.UUID, `{"propagation_timeout":60}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response services.DNSProviderResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "left out", response.ConfigIssue)
	assert.Equal(t, 60, response.PropagationTimeout)
}

func TestDNSProviderUpdate_FailedReadAfterTheApplyStillAnswersSaved(t *testing.T) {
	f := newDNSApplyFixture(t, false)
	f.applier.onApply = func() { gormfault.Inject(t, f.db, gormfault.Query, "dns_providers", nil) }

	w := f.do(http.MethodPut, "/p/"+f.provider.UUID, `{"propagation_timeout":60}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"propagation_timeout":60`)
}

func TestDNSSaves_TimeoutAndPollingFields(t *testing.T) {
	f := newDNSApplyFixture(t, true)
	provider := "/p/" + f.provider.UUID
	token := fmt.Sprintf(`"credentials":{"api_token":%q}`, testutil.CloudflareToken("new"))

	for _, save := range []struct{ method, path, body string }{
		{http.MethodPost, "/p", `{"name":"new","provider_type":"cloudflare",` + token},
		{http.MethodPut, provider, `{"name":"p"`},
		{http.MethodPost, provider + "/c", `{"label":"new",` + token},
		{http.MethodPut, provider + "/c/" + f.zone.UUID, `{"label":"zone"`},
	} {
		w := f.do(save.method, save.path, save.body+`,"propagation_timeout":601}`)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%s %s", save.method, save.path)
		assert.JSONEq(t, `{"error":"the propagation timeout must be between 30 and 600 seconds"}`, w.Body.String())

		w = f.do(save.method, save.path, save.body+`,"polling_interval":10}`)
		assert.Less(t, w.Code, 300, "an old client that still sends polling_interval is accepted: %s", w.Body.String())
		assert.NotContains(t, w.Body.String(), "polling_interval")
	}
}

func TestCredentialCreate_EnabledFalseStaysDisabled(t *testing.T) {
	f := newDNSApplyFixture(t, true)
	for _, tc := range []struct {
		field string
		want  bool
	}{{`"enabled":false`, false}, {`"enabled":true`, true}, {`"zone_filter":""`, true}} {
		w := f.do(http.MethodPost, "/p/"+f.provider.UUID+"/c",
			fmt.Sprintf(`{"label":"new","credentials":{"api_token":%q},%s}`, testutil.CloudflareToken("new"), tc.field))
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var created models.DNSProviderCredential
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
		assert.Equal(t, tc.want, created.Enabled, tc.field)
		assert.NotContains(t, w.Body.String(), "pending", "the upgrade marker is internal")
	}
}

// Loading plugins at runtime raises the timeouts that waited for the plugin, without a restart (GitHub #2490).
func TestPluginHandler_LoadRaisesPendingPropagationTimeouts(t *testing.T) {
	for _, path := range []string{"/reload", "/enable/1"} {
		t.Run(path, func(t *testing.T) {
			f := newDNSApplyFixture(t, false)
			require.NoError(t, f.db.AutoMigrate(&models.Plugin{}, &models.Setting{}))
			require.NoError(t, f.db.Create(&models.Plugin{ID: 1, UUID: "x", Name: "x", Type: "x", FilePath: "/missing/x.so"}).Error)
			require.NoError(t, f.db.Model(&models.Plugin{}).Where("id = 1").UpdateColumn("enabled", false).Error)
			require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).
				UpdateColumns(map[string]any{"propagation_timeout": 60, "timeout_raise_pending": true}).Error)
			h := NewPluginHandler(f.db, services.NewPluginLoaderService(f.db, "", "", nil))
			f.router.POST("/reload", h.ReloadPlugins)
			f.router.POST("/enable/:id", h.EnablePlugin)

			require.Equal(t, http.StatusOK, f.do(http.MethodPost, path, "").Code)
			provider, _ := f.stored(t)
			assert.Equal(t, 120, provider.PropagationTimeout)

			// A failure is only logged: the plugin is loaded, and the next load or start tries again.
			gormfault.Inject(t, f.db, gormfault.Update, "dns_providers", nil)
			require.Equal(t, http.StatusOK, f.do(http.MethodPost, "/reload", "").Code)
		})
	}
}
