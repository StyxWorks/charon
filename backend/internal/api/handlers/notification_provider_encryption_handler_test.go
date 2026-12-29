package handlers_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/api/handlers"
	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/crypto/cryptotest"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/security/selfhop"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/testutil"
)

const (
	testRecoveryKey = "EsTc RECOVERY KEY SENTINEL 4bvP"
	testMatrixToken = "syt_matrix_access_token_sentinel" //nolint:gosec // G101: fake test token
	serverSecret    = "server-supplied-text-sentinel"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type encryptionFixture struct {
	engine   *gin.Engine
	db       *gorm.DB
	security *services.SecurityService
	role     string
	// answer is the homeserver's answer to every request.
	answer   func(r *http.Request) (int, string)
	requests []string
}

func newEncryptionFixture(t *testing.T, opts ...services.NotificationServiceOption) *encryptionFixture {
	t.Helper()
	fx := &encryptionFixture{role: "admin", answer: func(*http.Request) (int, string) {
		return http.StatusUnauthorized, `{"errcode":"M_UNKNOWN_TOKEN","error":"` + serverSecret + `"}`
	}}
	fx.db = testutil.OpenMemoryDB(t, testutil.WithModels(&models.NotificationProvider{}, &models.Notification{},
		&models.NotificationTemplate{}, &models.Setting{}, &models.MatrixE2EEState{}, &models.SecurityAudit{}))
	svc, err := crypto.NewEncryptionService(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32)))
	require.NoError(t, err)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		fx.requests = append(fx.requests, r.Method+" "+r.URL.Path)
		status, body := fx.answer(r)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	wrapper := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithURLValidator(func(raw string, _ bool) (string, error) { return raw, nil }),
	)
	service := services.NewNotificationService(fx.db, nil, append([]services.NotificationServiceOption{
		services.WithSecretCipher(cryptotest.SingleKey(svc)), services.WithNotifyTransportWrapper(wrapper),
	}, opts...)...)
	_, _, err = service.SetProviderTypeEnabled("matrix", true)
	require.NoError(t, err)
	fx.security = services.NewSecurityService(fx.db)
	t.Cleanup(fx.security.Close)

	handler := handlers.NewNotificationProviderHandlerWithDeps(service, fx.security, t.TempDir())
	gin.SetMode(gin.TestMode)
	fx.engine = gin.New()
	secret, err := selfhop.NewSecret()
	require.NoError(t, err)
	fx.engine.Use(middleware.BaseChain(secret, selfhop.InstanceID("test"), security.TrustedProxyMatcher{}, true)...)
	fx.engine.Use(func(c *gin.Context) {
		c.Set("role", fx.role)
		c.Set("userID", uint(1))
	})
	providers := fx.engine.Group("/api/v1/notifications/providers")
	providers.GET("", handler.List)
	providers.POST("", handlers.LimitSmallJSONBody(), handler.Create)
	providers.PUT("/:id", handlers.LimitSmallJSONBody(), handler.Update)
	providers.POST("/test", handlers.LimitSmallJSONBody(), handler.Test)
	providers.POST("/preview", handlers.LimitSmallJSONBody(), handler.Preview)
	providers.GET("/:id/encryption", handler.Encryption)
	providers.POST("/:id/encryption/setup", handlers.LimitSmallJSONBody(), handler.SetUpEncryption)
	providers.POST("/:id/encryption/reset-user", handlers.LimitSmallJSONBody(), handler.ResetEncryptionUser)
	return fx
}

const providersURL = "/api/v1/notifications/providers"

func (fx *encryptionFixture) do(t *testing.T, method, path string, body any) (status int, answer map[string]any) {
	t.Helper()
	raw, ok := body.(string)
	if !ok {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		raw = string(encoded)
	}
	w := httptest.NewRecorder()
	fx.engine.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(raw)))
	assert.NotContains(t, w.Body.String(), testRecoveryKey)
	assert.NotContains(t, w.Body.String(), testMatrixToken)
	assert.NotContains(t, w.Body.String(), serverSecret)
	answer = map[string]any{}
	if strings.HasPrefix(w.Body.String(), "{") {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	}
	return w.Code, answer
}

func matrixBody(encryption any) map[string]any {
	body := map[string]any{
		"name": "matrix", "type": "matrix", "enabled": true, "template": "minimal",
		"settings": map[string]any{"base_url": "https://93.184.215.14", "room_id": "!r:example.org", "access_token": testMatrixToken},
	}
	if encryption != nil {
		body["encryption"] = encryption
	}
	return body
}

func encryptionBody(extra map[string]any) map[string]any {
	body := map[string]any{"enabled": true, "allowed_users": []string{"@alice:example.org"}}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

func (fx *encryptionFixture) createEncrypted(t *testing.T) string {
	t.Helper()
	code, answer := fx.do(t, http.MethodPost, providersURL, matrixBody(encryptionBody(map[string]any{"on_failure": "skip"})))
	require.Equal(t, http.StatusCreated, code, answer)
	return answer["id"].(string)
}

func (fx *encryptionFixture) audits(t *testing.T, action string) []string {
	t.Helper()
	fx.security.Flush()
	var rows []models.SecurityAudit
	require.NoError(t, fx.db.Where("action = ?", action).Order("id").Find(&rows).Error)
	details := make([]string, 0, len(rows))
	for _, row := range rows {
		assert.Equal(t, "notifications", row.EventCategory)
		assert.NotContains(t, row.Details, testRecoveryKey)
		assert.NotContains(t, row.Details, testMatrixToken)
		details = append(details, row.Details)
	}
	return details
}

func TestEncryptionAPI_CreateAndUpdateAnswerTheView(t *testing.T) {
	fx := newEncryptionFixture(t)

	code, created := fx.do(t, http.MethodPost, providersURL, matrixBody(encryptionBody(nil)))
	require.Equal(t, http.StatusCreated, code, created)
	want := map[string]any{"enabled": true, "allowed_users": []any{"@alice:example.org"}, "on_failure": "notice"}
	assert.Equal(t, want, created["encryption"])
	assert.NotEmpty(t, created["settings"])
	assert.NotEmpty(t, created["stored_secrets"])
	id := created["id"].(string)
	require.Len(t, fx.audits(t, "notifications_matrix_encryption"), 1)

	code, updated := fx.do(t, http.MethodPut, providersURL+"/"+id, matrixBody(encryptionBody(map[string]any{"on_failure": "notice"})))
	require.Equal(t, http.StatusOK, code, updated)
	assert.Equal(t, want, updated["encryption"])
	assert.Equal(t, id, updated["id"])
	assert.Len(t, fx.audits(t, "notifications_matrix_encryption"), 1, "an unchanged choice is not audited")

	code, updated = fx.do(t, http.MethodPut, providersURL+"/"+id, matrixBody(map[string]any{"enabled": false}))
	require.Equal(t, http.StatusOK, code, updated)
	assert.Equal(t, map[string]any{"enabled": false, "allowed_users": []any{"@alice:example.org"}, "on_failure": "notice"}, updated["encryption"])
	audits := fx.audits(t, "notifications_matrix_encryption")
	require.Len(t, audits, 2)
	assert.JSONEq(t, `{"provider_id":"`+id+`","enabled":false,"mode":"notice"}`, audits[1])

	w := httptest.NewRecorder()
	fx.engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, providersURL, http.NoBody))
	assert.Contains(t, w.Body.String(), `"encryption":{"enabled":false`)

	fx.role = "user"
	w = httptest.NewRecorder()
	fx.engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, providersURL, http.NoBody))
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), `"encryption"`)
	assert.NotContains(t, w.Body.String(), "@alice:example.org")
}

func TestEncryptionAPI_UnencryptedOtherTypesHaveNoField(t *testing.T) {
	fx := newEncryptionFixture(t)
	code, created := fx.do(t, http.MethodPost, providersURL, map[string]any{
		"name": "d", "type": "discord", "url": "https://discord.com/api/webhooks/1/abc", "enabled": true,
	})
	require.Equal(t, http.StatusCreated, code, created)
	assert.NotContains(t, created, "encryption")
}

func TestEncryptionAPI_SaveRefusals(t *testing.T) {
	fx := newEncryptionFixture(t)
	for name, tc := range map[string]struct {
		body  any
		field string
	}{
		"no switch":          {matrixBody(map[string]any{}), "encryption.enabled"},
		"no users":           {matrixBody(map[string]any{"enabled": true, "allowed_users": []string{}}), "encryption.allowed_users"},
		"no acknowledgement": {matrixBody(encryptionBody(map[string]any{"on_failure": "plain"})), "encryption.acknowledge_plaintext"},
		"another type":       {map[string]any{"name": "d", "type": "discord", "url": "https://discord.com/api/webhooks/1/abc", "encryption": map[string]any{"enabled": true}}, "encryption"},
	} {
		code, answer := fx.do(t, http.MethodPost, providersURL, tc.body)
		assert.Equal(t, http.StatusBadRequest, code, name)
		assert.Equal(t, tc.field, answer["field"], name)
		assert.NotEmpty(t, answer["error"], name)
		assert.NotEmpty(t, answer["code"], name)
	}
}

func TestEncryptionAPI_NoEncryptionKeyIsAConflict(t *testing.T) {
	fx := newEncryptionFixture(t, services.WithSecretCipher(nil))
	code, answer := fx.do(t, http.MethodPost, providersURL, matrixBody(encryptionBody(nil)))
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "E2EE_NO_ENCRYPTION_KEY", answer["code"])
}

func TestEncryptionAPI_AdminOnly(t *testing.T) {
	fx := newEncryptionFixture(t)
	id := fx.createEncrypted(t)
	for _, role := range []string{"user", "passthrough", ""} {
		fx.role = role
		for method, path := range map[string]string{
			http.MethodGet: "/encryption", http.MethodPost: "/encryption/setup",
		} {
			code, _ := fx.do(t, method, providersURL+"/"+id+path, "{}")
			assert.Equal(t, http.StatusForbidden, code, "%s %s", role, path)
		}
		code, _ := fx.do(t, http.MethodPost, providersURL+"/"+id+"/encryption/reset-user", "{}")
		assert.Equal(t, http.StatusForbidden, code, role)
	}
	assert.Empty(t, fx.requests)
}

func TestEncryptionAPI_ViewSetupAndResetUser(t *testing.T) {
	fx := newEncryptionFixture(t)
	id := fx.createEncrypted(t)
	base := providersURL + "/" + id + "/encryption"

	code, view := fx.do(t, http.MethodGet, base, "")
	require.Equal(t, http.StatusOK, code, view)
	assert.Equal(t, map[string]any{
		"enabled": true, "status": "not_set_up", "setup_at": nil, "last_error": nil, "skipped": []any{}, "skipped_total": float64(0),
	}, view)

	code, answer := fx.do(t, http.MethodPost, base+"/setup", map[string]any{"recovery_key": testRecoveryKey, "start_over": false})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_TOKEN_REJECTED", answer["code"])
	assert.Equal(t, "The server rejected the access token.", answer["error"])
	audits := fx.audits(t, "notifications_matrix_encryption_setup")
	require.Len(t, audits, 1)
	assert.JSONEq(t, `{"provider_id":"`+id+`","start_over":false,"result":"E2EE_TOKEN_REJECTED"}`, audits[0])

	code, view = fx.do(t, http.MethodPost, base+"/reset-user", map[string]any{"user_id": "@alice:example.org"})
	require.Equal(t, http.StatusOK, code, view)
	assert.Equal(t, "not_set_up", view["status"])
	audits = fx.audits(t, "notifications_matrix_encryption_reset_user")
	require.Len(t, audits, 1)
	assert.JSONEq(t, `{"provider_id":"`+id+`","user_id":"@alice:example.org","result":"success"}`, audits[0])

	code, answer = fx.do(t, http.MethodPost, base+"/reset-user", map[string]any{"user_id": "@bob:example.org"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "user_id", answer["field"])

	code, answer = fx.do(t, http.MethodPost, base+"/setup", map[string]any{"start_over": true})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "recovery_key", answer["field"])

	for _, path := range []string{"/setup", "/reset-user"} {
		code, answer = fx.do(t, http.MethodPost, base+path, `{"recovery_key":`)
		assert.Equal(t, http.StatusBadRequest, code, path)
		assert.Equal(t, "INVALID_REQUEST", answer["code"], path)
		code, _ = fx.do(t, http.MethodPost, base+path, `{"recovery_key":"`+strings.Repeat("a", 2<<20)+`"}`)
		assert.Equal(t, http.StatusRequestEntityTooLarge, code, path)
	}

	code, answer = fx.do(t, http.MethodGet, providersURL+"/missing/encryption", "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, "PROVIDER_NOT_FOUND", answer["code"])

	_, _, err := services.NewNotificationService(fx.db, nil).SetProviderTypeEnabled("matrix", false)
	require.NoError(t, err)
	code, answer = fx.do(t, http.MethodPost, base+"/setup", map[string]any{})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "PROVIDER_TYPE_DISABLED", answer["code"])

	require.NoError(t, fx.db.Migrator().DropTable(&models.NotificationProvider{}))
	code, answer = fx.do(t, http.MethodGet, base, "")
	assert.Equal(t, http.StatusInternalServerError, code)
	assert.Equal(t, "E2EE_REQUEST_FAILED", answer["code"])
}

// Starting over while the setup is confirmed is a conflict: it keeps the remembered identities and asks no server.
func TestEncryptionAPI_StartOverOfAConfirmedSetupIsAConflict(t *testing.T) {
	fx := newEncryptionFixture(t)
	id := fx.createEncrypted(t)
	state := func() (row models.MatrixE2EEState) {
		require.NoError(t, fx.db.Where("id = ?", id).Take(&row).Error)
		return row
	}
	require.NoError(t, fx.db.Model(&models.MatrixE2EEState{}).Where("id = ?", id).UpdateColumn("setup_at", time.Now()).Error)
	before := state()

	code, answer := fx.do(t, http.MethodPost, providersURL+"/"+id+"/encryption/setup",
		map[string]any{"recovery_key": testRecoveryKey, "start_over": true})

	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "E2EE_DEVICE_MISMATCH", answer["code"])
	assert.Equal(t, "conflict", answer["category"])
	assert.Empty(t, fx.requests)
	assert.Equal(t, before, state())
	audits := fx.audits(t, "notifications_matrix_encryption_setup")
	require.Len(t, audits, 1)
	assert.JSONEq(t, `{"provider_id":"`+id+`","start_over":true,"result":"E2EE_DEVICE_MISMATCH"}`, audits[0])
}

func TestEncryptionAPI_Test(t *testing.T) {
	fx := newEncryptionFixture(t)

	// An unsaved encrypted provider is refused, and nothing is sent.
	unsaved := matrixBody(encryptionBody(nil))
	delete(unsaved, "settings")
	code, answer := fx.do(t, http.MethodPost, providersURL+"/test", unsaved)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_NOT_SET_UP", answer["code"])
	assert.Empty(t, fx.requests)

	// A saved one uses what is stored, whatever the request says.
	id := fx.createEncrypted(t)
	code, answer = fx.do(t, http.MethodPost, providersURL+"/test", map[string]any{"id": id, "type": "matrix", "encryption": "ignored"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_NOT_SET_UP", answer["code"])
	for _, request := range fx.requests {
		assert.NotContains(t, request, "/send/", "nothing is posted")
	}
}

func TestEncryptionAPI_TestReportsTheFallback(t *testing.T) {
	fx := newEncryptionFixture(t)
	fx.answer = func(r *http.Request) (int, string) {
		if strings.Contains(r.URL.Path, "/send/") {
			return http.StatusOK, `{"event_id":"$1"}`
		}
		return http.StatusNotFound, `{"errcode":"M_NOT_FOUND","error":"` + serverSecret + `"}`
	}
	code, created := fx.do(t, http.MethodPost, providersURL, matrixBody(encryptionBody(nil)))
	require.Equal(t, http.StatusCreated, code, created)

	code, answer := fx.do(t, http.MethodPost, providersURL+"/test", map[string]any{"id": created["id"], "type": "matrix"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_NOT_SET_UP", answer["code"])
	assert.True(t, strings.HasSuffix(answer["error"].(string), " A short notice was sent instead."), answer["error"])
}

func TestEncryptionAPI_PreviewIgnoresEncryption(t *testing.T) {
	fx := newEncryptionFixture(t)
	body := matrixBody(encryptionBody(nil))
	delete(body, "settings")
	code, answer := fx.do(t, http.MethodPost, providersURL+"/preview", body)
	assert.NotContains(t, fmt.Sprint(answer["code"]), "E2EE")
	assert.NotEqual(t, http.StatusInternalServerError, code)
	assert.Empty(t, fx.requests)
}

// TestEncryptionAPI_RecoveryKeyIsNotLogged runs a setup with request logging and debug logging on, then one that
// panics with the key in the panic value: inside the module, and outside it.
func TestEncryptionAPI_RecoveryKeyIsNotLogged(t *testing.T) {
	var logs bytes.Buffer
	logger.Init(true, &logs)
	t.Cleanup(func() { logger.Init(false, os.Stdout) })

	fx := newEncryptionFixture(t)
	id := fx.createEncrypted(t)
	setup := providersURL + "/" + id + "/encryption/setup"
	body := map[string]any{"recovery_key": testRecoveryKey}

	fx.do(t, http.MethodPost, setup, body)

	fx.answer = func(*http.Request) (int, string) { panic("in the module " + testRecoveryKey) }
	code, answer := fx.do(t, http.MethodPost, setup, body)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_FAILED", answer["code"])

	require.NoError(t, fx.db.Callback().Query().Before("gorm:query").Register("test:panic", func(tx *gorm.DB) {
		if tx.Statement.Table == "matrix_e2ee_states" {
			panic("outside the module " + testRecoveryKey)
		}
	}))
	code, answer = fx.do(t, http.MethodPost, setup, body)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_FAILED", answer["code"])
	code, answer = fx.do(t, http.MethodPost, providersURL+"/"+id+"/encryption/reset-user", map[string]any{"user_id": "@alice:example.org"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_FAILED", answer["code"])

	assert.Contains(t, logs.String(), "handled request", "request logging was on")
	assert.NotContains(t, logs.String(), testRecoveryKey)
	assert.NotContains(t, logs.String(), testMatrixToken)
	fx.audits(t, "notifications_matrix_encryption_setup")
}

func TestEncryptionAPI_TestWithAnUnsavedChoice(t *testing.T) {
	fx := newEncryptionFixture(t)
	code, created := fx.do(t, http.MethodPost, providersURL, matrixBody(nil))
	require.Equal(t, http.StatusCreated, code, created)

	// Ticked but not saved: the stored provider would post in plain text, so nothing is sent.
	code, answer := fx.do(t, http.MethodPost, providersURL+"/test", map[string]any{
		"id": created["id"], "type": "matrix", "encryption": encryptionBody(nil),
	})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "E2EE_NOT_SET_UP", answer["code"])
	assert.Equal(t, "Save the provider and set up encryption before you test it.", answer["error"])
	assert.Empty(t, fx.requests)

	// Unticked but not saved: the stored provider is encrypted and is tested that way.
	id := fx.createEncrypted(t)
	code, answer = fx.do(t, http.MethodPost, providersURL+"/test", map[string]any{
		"id": id, "type": "matrix", "encryption": map[string]any{"enabled": false},
	})
	assert.Equal(t, http.StatusBadRequest, code)
	// The refusal of the encryption module, which knows of no setup, and not the one for an unsaved choice.
	assert.Equal(t, "E2EE_NOT_SET_UP", answer["code"])
	assert.Contains(t, answer["error"], "Run setup with the recovery key.")
	for _, request := range fx.requests {
		assert.NotContains(t, request, "/send/", "nothing is posted")
	}
}
