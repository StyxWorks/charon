package caddy

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
)

// CerberusEnabledForProxy reports whether the proxy applies the Cerberus security suite. The precedence is the
// static config, then the default SecurityConfig row (row is nil when no row exists), then the feature key
// feature.cerberus.enabled, and only when that key is absent the legacy key security.cerberus.enabled. Only the
// value "true" (case-insensitive) turns a stored switch on.
//
// When a switch key cannot be read, the error is returned together with the decision of the row and the static config.
// An apply stops on the error. A settings table that does not exist yet stores no switch and is not an error.
//
// The caller passes the row it already read, so the proxy apply reads the row once. Boot reads the same decision
// through services.ProxyCerberusCheck.
func CerberusEnabledForProxy(db *gorm.DB, static config.SecurityConfig, row *models.SecurityConfig) (bool, error) {
	cerbEnabled := static.CerberusEnabled
	if row != nil {
		cerbEnabled = row.Enabled
	}
	if db == nil {
		return cerbEnabled, nil
	}

	sw, err := models.ResolveCerberusSwitchKeys(db)
	if err != nil {
		if models.IsMissingTable(err, models.SettingsTable) {
			return cerbEnabled, nil
		}
		return cerbEnabled, fmt.Errorf("resolve the Cerberus switch: %w", err)
	}
	// A stored switch decides, whatever its value.
	if sw != models.CerberusSwitchAbsent {
		return sw == models.CerberusSwitchOn, nil
	}
	return cerbEnabled, nil
}
