package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/utils"
)

// proxySettingsHandler returns a settings handler whose proxy apply answers applyErr.
func proxySettingsHandler(t *testing.T, applyErr error) (*SettingsHandler, *gorm.DB, *countingCaddyManager) {
	t.Helper()
	db := OpenTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.SecurityConfig{}))
	mgr := &countingCaddyManager{applyErr: applyErr}
	return NewSettingsHandlerWithDeps(db, mgr, nil, nil, ""), db, mgr
}

func patchSettings(h *SettingsHandler, body string) (code int, respBody string) {
	c, w := proxyApplyAdminContext(http.MethodPatch, "/config", []byte(body), context.Background())
	h.PatchConfig(c)
	return w.Code, w.Body.String()
}

// storedSetting returns the stored value of key and whether the key is stored.
func storedSetting(t *testing.T, db *gorm.DB, key string) (string, bool) {
	t.Helper()
	var settings []models.Setting
	require.NoError(t, db.Where("key = ?", key).Find(&settings).Error)
	if len(settings) == 0 {
		return "", false
	}
	return settings[0].Value, true
}

func seedSetting(t *testing.T, db *gorm.DB, key, value string) {
	t.Helper()
	require.NoError(t, db.Create(&models.Setting{Key: key, Value: value, Category: "caddy", Type: "string"}).Error)
}

// proxySettingWriters are the two routes that write one setting.
var proxySettingWriters = map[string]func(h *SettingsHandler, key, value string) (int, string){
	"update setting": func(h *SettingsHandler, key, value string) (int, string) {
		body, _ := json.Marshal(map[string]string{"key": key, "value": value})
		return postSetting(h, string(body))
	},
	"patch config": func(h *SettingsHandler, key, value string) (int, string) {
		body, _ := json.Marshal(map[string]string{key: value})
		return patchSettings(h, string(body))
	},
}

func TestACMEEmailSetting(t *testing.T) {
	tests := []struct {
		name       string
		saved      string
		sent       string
		wantStatus int
		wantCode   string
		wantStored string
		wantCalls  int
	}{
		{name: "first address", sent: "certs@charon.test", wantStatus: http.StatusOK, wantStored: "certs@charon.test", wantCalls: 1},
		{name: "different address", saved: "old@charon.test", sent: "new@charon.test", wantStatus: http.StatusOK, wantStored: "new@charon.test", wantCalls: 1},
		{name: "spaces are trimmed", sent: "  certs@charon.test ", wantStatus: http.StatusOK, wantStored: "certs@charon.test", wantCalls: 1},
		{name: "same address", saved: "certs@charon.test", sent: " certs@charon.test", wantStatus: http.StatusOK, wantStored: "certs@charon.test"},
		{name: "empty with none saved", sent: "  ", wantStatus: http.StatusOK},
		{name: "empty with one saved", saved: "certs@charon.test", sent: "", wantStatus: http.StatusBadRequest, wantCode: "acme_email_required", wantStored: "certs@charon.test"},
		{name: "no address", saved: "certs@charon.test", sent: "certs", wantStatus: http.StatusBadRequest, wantCode: "invalid_acme_email", wantStored: "certs@charon.test"},
		{name: "display name", sent: "Certs <certs@charon.test>", wantStatus: http.StatusBadRequest, wantCode: "invalid_acme_email"},
		{name: "two addresses", sent: "a@charon.test, b@charon.test", wantStatus: http.StatusBadRequest, wantCode: "invalid_acme_email"},
		{name: "braces", sent: "certs{x}@charon.test", wantStatus: http.StatusBadRequest, wantCode: "invalid_acme_email"},
	}
	for route, write := range proxySettingWriters {
		for _, tt := range tests {
			t.Run(route+"/"+tt.name, func(t *testing.T) {
				h, db, mgr := proxySettingsHandler(t, nil)
				if tt.saved != "" {
					seedSetting(t, db, caddy.ACMEEmailSettingKey, tt.saved)
				}

				code, body := write(h, caddy.ACMEEmailSettingKey, tt.sent)

				require.Equal(t, tt.wantStatus, code, body)
				if tt.wantCode != "" {
					var answer map[string]any
					require.NoError(t, json.Unmarshal([]byte(body), &answer))
					assert.Equal(t, tt.wantCode, answer["error_code"])
					assert.NotEmpty(t, answer["error"])
				}
				stored, exists := storedSetting(t, db, caddy.ACMEEmailSettingKey)
				assert.Equal(t, tt.wantStored, stored)
				assert.Equal(t, tt.wantStored != "", exists)
				assert.Equal(t, tt.wantCalls, mgr.calls)
			})
		}
	}
}

func TestProxySettings_ApplyOnlyWhenChanged(t *testing.T) {
	values := map[string][2]string{
		"caddy.ssl_provider":       {"auto", "zerossl"},
		settingCaddyKeepaliveIdle:  {"30s", "45s"},
		settingCaddyKeepaliveCount: {"3", "5"},
	}
	for route, write := range proxySettingWriters {
		for key, value := range values {
			t.Run(route+"/"+key, func(t *testing.T) {
				h, db, mgr := proxySettingsHandler(t, nil)
				seedSetting(t, db, key, value[0])

				code, body := write(h, key, value[0])
				require.Equal(t, http.StatusOK, code, body)
				assert.Zero(t, mgr.calls, "an unchanged value applies nothing")

				code, body = write(h, key, value[1])
				require.Equal(t, http.StatusOK, code, body)
				assert.Equal(t, 1, mgr.calls)
				stored, _ := storedSetting(t, db, key)
				assert.Equal(t, value[1], stored)
			})
		}
	}
}

func TestProxySettings_KeepaliveCanBeCleared(t *testing.T) {
	for route, write := range proxySettingWriters {
		t.Run(route, func(t *testing.T) {
			h, db, mgr := proxySettingsHandler(t, nil)
			seedSetting(t, db, settingCaddyKeepaliveIdle, "30s")

			code, body := write(h, settingCaddyKeepaliveIdle, "")

			require.Equal(t, http.StatusOK, code, body)
			stored, _ := storedSetting(t, db, settingCaddyKeepaliveIdle)
			assert.Empty(t, stored)
			assert.Equal(t, 1, mgr.calls)
		})
	}
}

func TestProxySettings_RefusedApplyRestores(t *testing.T) {
	for route, write := range proxySettingWriters {
		for _, saved := range []string{"", "old@charon.test"} {
			t.Run(route+"/saved="+saved, func(t *testing.T) {
				h, db, _ := proxySettingsHandler(t, errors.New("caddy refused the config"))
				if saved != "" {
					seedSetting(t, db, caddy.ACMEEmailSettingKey, saved)
				}

				code, body := write(h, caddy.ACMEEmailSettingKey, "new@charon.test")

				require.Equal(t, http.StatusInternalServerError, code, body)
				assert.Contains(t, body, codeProxyApplyFailed)
				stored, exists := storedSetting(t, db, caddy.ACMEEmailSettingKey)
				assert.Equal(t, saved, stored)
				assert.Equal(t, saved != "", exists)
			})
		}
	}
}

func TestUpdateSetting_ProxySettingKeepsTypeAndCategory(t *testing.T) {
	h, db, _ := proxySettingsHandler(t, nil)
	seedSetting(t, db, "caddy.ssl_provider", "auto")

	code, body := postSetting(h, `{"key":"caddy.ssl_provider","value":"zerossl"}`)

	require.Equal(t, http.StatusOK, code, body)
	var stored models.Setting
	require.NoError(t, db.Where("key = ?", "caddy.ssl_provider").First(&stored).Error)
	assert.Equal(t, "caddy", stored.Category)
	assert.Equal(t, "string", stored.Type)
}

func TestProxySettings_StorageFailureAnswers500(t *testing.T) {
	for route, write := range proxySettingWriters {
		t.Run(route, func(t *testing.T) {
			h, db, mgr := proxySettingsHandler(t, nil)
			require.NoError(t, db.Exec(`CREATE TRIGGER refuse_settings BEFORE INSERT ON settings BEGIN SELECT RAISE(ABORT, 'refused'); END`).Error)

			code, body := write(h, "caddy.ssl_provider", "zerossl")

			require.Equal(t, http.StatusInternalServerError, code, body)
			assert.Contains(t, body, "Failed to save setting")
			assert.Zero(t, mgr.calls)
		})
	}
}

func TestWriteProxySetting_ReadFailure(t *testing.T) {
	_, err := writeProxySetting(OpenTestDB(t), &models.Setting{Key: "caddy.ssl_provider", Value: "auto"})
	require.ErrorContains(t, err, "read setting caddy.ssl_provider")
}

// storedOriginRefresher records the public URL that is stored when the origin check is refreshed.
type storedOriginRefresher struct {
	t    *testing.T
	db   *gorm.DB
	seen []string
}

func (r *storedOriginRefresher) Refresh() error {
	value, _ := storedSetting(r.t, r.db, utils.PublicURLSettingKey)
	r.seen = append(r.seen, value)
	return nil
}

const mixedSettingsBatch = `{"caddy":{"acme_email":"certs@charon.test","ssl_provider":"zerossl","keepalive_count":5},` +
	`"app":{"public_url":"https://new.charon.test"},"security":{"note":"x"}}`

func TestPatchConfig_MixedBatchAppliesOnce(t *testing.T) {
	h, db, mgr := proxySettingsHandler(t, nil)
	refresher := &storedOriginRefresher{t: t, db: db}
	h.WithBrowserOriginRefresher(refresher)

	code, body := patchSettings(h, mixedSettingsBatch)

	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, 1, mgr.calls)
	assert.Equal(t, []string{"https://new.charon.test"}, refresher.seen)
}

func TestPatchConfig_RefusedMixedBatchIsRestoredTogether(t *testing.T) {
	h, db, mgr := proxySettingsHandler(t, errors.New("caddy refused the config"))
	refresher := &storedOriginRefresher{t: t, db: db}
	h.WithBrowserOriginRefresher(refresher)
	seedSetting(t, db, utils.PublicURLSettingKey, "https://old.charon.test")
	seedSetting(t, db, "caddy.ssl_provider", "auto")

	code, body := patchSettings(h, mixedSettingsBatch)

	require.Equal(t, http.StatusInternalServerError, code, body)
	assert.Contains(t, body, codeProxyApplyFailed)
	assert.Equal(t, 1, mgr.calls)
	for key, want := range map[string]string{
		utils.PublicURLSettingKey: "https://old.charon.test",
		"caddy.ssl_provider":      "auto",
	} {
		stored, _ := storedSetting(t, db, key)
		assert.Equal(t, want, stored, key)
	}
	for _, key := range []string{caddy.ACMEEmailSettingKey, settingCaddyKeepaliveCount, "security.note"} {
		_, exists := storedSetting(t, db, key)
		assert.False(t, exists, key)
	}
	assert.NotContains(t, refresher.seen, "https://new.charon.test", "the origin check never uses a value that was put back")
}

func TestPatchConfig_RefusedEmailSavesNothing(t *testing.T) {
	h, db, mgr := proxySettingsHandler(t, nil)
	seedSetting(t, db, caddy.ACMEEmailSettingKey, "certs@charon.test")

	for _, email := range []string{"", "not-an-address"} {
		code, body := patchSettings(h, `{"caddy":{"acme_email":"`+email+`","ssl_provider":"zerossl"}}`)

		require.Equal(t, http.StatusBadRequest, code, body)
		_, exists := storedSetting(t, db, "caddy.ssl_provider")
		assert.False(t, exists)
	}
	assert.Zero(t, mgr.calls)
}
