package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/models"
)

const (
	settingCaddySSLProvider = "caddy.ssl_provider"

	codeACMEEmailRequired = "acme_email_required"
	msgACMEEmailRequired  = "The ACME email can be changed but not removed."
	codeInvalidACMEEmail  = "invalid_acme_email"
	msgInvalidACMEEmail   = "Enter one valid email address for the ACME email, without a display name or braces."
)

var (
	errACMEEmailRequired = errors.New("the saved ACME email cannot be removed")
	errInvalidACMEEmail  = errors.New("invalid ACME email")
)

// proxySettingKeys are the settings the generated proxy configuration is built from. A changed value is stored and
// applied as one unit: when the proxy refuses it, the old value is put back.
var proxySettingKeys = []string{
	caddy.ACMEEmailSettingKey,
	settingCaddySSLProvider,
	settingCaddyKeepaliveIdle,
	settingCaddyKeepaliveCount,
}

func isProxySettingKey(key string) bool {
	return slices.Contains(proxySettingKeys, key)
}

// normalizeProxySetting returns the value to store for key. The ACME email is trimmed and must be empty or one address
// Caddy can use. Whether an empty email is allowed depends on the saved one, so writeProxySetting decides that.
func normalizeProxySetting(key, value string) (string, error) {
	if key != caddy.ACMEEmailSettingKey {
		return value, nil
	}
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	email, usable := caddy.UsableACMEEmail(value)
	if !usable {
		return "", errInvalidACMEEmail
	}
	return email, nil
}

// writeProxySetting stores a proxy setting inside tx and reports whether its value changed. A blank category or type
// keeps the stored one. On return setting is the stored record. An empty ACME email is refused when one is saved,
// because the certificate storage would keep using the old account, and it stores nothing when none is saved.
func writeProxySetting(tx *gorm.DB, setting *models.Setting) (bool, error) {
	var stored models.Setting
	if err := tx.Where("key = ?", setting.Key).Limit(1).Find(&stored).Error; err != nil {
		return false, fmt.Errorf("read setting %s: %w", setting.Key, err)
	}
	if setting.Key == caddy.ACMEEmailSettingKey && setting.Value == "" {
		if strings.TrimSpace(stored.Value) != "" {
			return false, errACMEEmailRequired
		}
		return false, nil
	}

	changed := stored.Value != setting.Value
	stored.Key = setting.Key
	stored.Value = setting.Value
	if setting.Category != "" {
		stored.Category = setting.Category
	}
	if setting.Type != "" {
		stored.Type = setting.Type
	}
	// Save writes every column, so an empty value replaces a stored one.
	if err := tx.Save(&stored).Error; err != nil {
		return false, fmt.Errorf("save setting %s: %w", setting.Key, err)
	}
	*setting = stored
	return changed, nil
}

// respondACMEEmailError answers a refused ACME email with 400. It reports whether err was one.
func respondACMEEmailError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, errACMEEmailRequired):
		respondCoded(c, http.StatusBadRequest, codeACMEEmailRequired, msgACMEEmailRequired, nil)
	case errors.Is(err, errInvalidACMEEmail):
		respondCoded(c, http.StatusBadRequest, codeInvalidACMEEmail, msgInvalidACMEEmail, nil)
	default:
		return false
	}
	return true
}

// saveProxySetting stores one proxy setting and, when its value changed, applies the proxy configuration. A refused
// apply restores the old value. It reports whether the caller may answer success.
func (h *SettingsHandler) saveProxySetting(c *gin.Context, setting *models.Setting) bool {
	value, err := normalizeProxySetting(setting.Key, setting.Value)
	if err != nil {
		respondACMEEmailError(c, err)
		return false
	}
	setting.Value = value

	changed := false
	snapshot, err := writeModuleState(h.DB, []string{setting.Key}, func(tx *gorm.DB, _ *models.SecurityConfig) error {
		var writeErr error
		changed, writeErr = writeProxySetting(tx, setting)
		return writeErr
	})
	if err != nil {
		if !respondACMEEmailError(c, err) {
			h.respondSettingSaveError(c, err)
		}
		return false
	}
	if !changed {
		return true
	}
	if err := applyOrRestoreModuleState(c.Request.Context(), h.CaddyManager, h.DB, h.Cerberus, snapshot); err != nil {
		respondProxyApplyFailed(c, err, nil)
		return false
	}
	return true
}
