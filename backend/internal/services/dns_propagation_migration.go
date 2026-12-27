package services

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// DNSPropagationMigrationMarker is the settings row recording that the one-time raise of the stored DNS propagation
// timeouts has run. The "migration." prefix keeps it out of the settings API (see isInternalSettingKey).
const DNSPropagationMigrationMarker = "migration.dns_propagation_timeouts"

// MigrateDNSPropagationTimeouts raises the propagation timeout of every DNS provider and zone credential that is below
// the recommended value of its provider type to that value. Stored timeouts had no effect before GitHub #2490, so without
// this an upgrade could shorten a wait. Higher values are kept.
//
// The rows are marked as pending once, on the first run. A pending row is raised as soon as its type is registered, which
// can be after a later start when an external plugin was missing. Rows created or changed by the user after the first run
// are not pending, so a shorter timeout set later is kept. It returns the number of providers and zone credentials raised.
func MigrateDNSPropagationTimeouts(db *gorm.DB) (providers, credentials int64, err error) {
	err = runMigrationOnce(db, DNSPropagationMigrationMarker, "DNS propagation timeout", func(tx *gorm.DB) error {
		for _, model := range []any{&models.DNSProvider{}, &models.DNSProviderCredential{}} {
			if markErr := tx.Model(model).Where("1 = 1").UpdateColumn("timeout_raise_pending", true).Error; markErr != nil {
				return fmt.Errorf("mark propagation timeouts to raise: %w", markErr)
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return RaisePendingDNSPropagationTimeouts(db)
}

// RaisePendingDNSPropagationTimeouts raises the pending timeouts of the registered provider types, see
// MigrateDNSPropagationTimeouts. Call it after a plugin was loaded. Rows are changed with UpdateColumn, so updated_at is
// not touched. All rows change together, or none.
func RaisePendingDNSPropagationTimeouts(db *gorm.DB) (providers, credentials int64, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, providerType := range dnsprovider.Global().Types() {
			recommended := recommendedPropagationTimeout(providerType)
			raised, raiseErr := raisePendingTimeouts(tx, &models.DNSProvider{}, recommended, "provider_type = ?", providerType)
			if raiseErr != nil {
				return fmt.Errorf("raise propagation timeouts of DNS providers: %w", raiseErr)
			}
			providers += raised

			ofType := tx.Model(&models.DNSProvider{}).Select("id").Where("provider_type = ?", providerType)
			raised, raiseErr = raisePendingTimeouts(tx, &models.DNSProviderCredential{}, recommended, "dns_provider_id IN (?)", ofType)
			if raiseErr != nil {
				return fmt.Errorf("raise propagation timeouts of zone credentials: %w", raiseErr)
			}
			credentials += raised
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return providers, credentials, nil
}

// raisePendingTimeouts raises the pending rows of model that match query to at least recommended and clears their mark. It
// returns the number of rows raised.
func raisePendingTimeouts(tx *gorm.DB, model any, recommended int, query string, arg any) (int64, error) {
	pending := func() *gorm.DB { return tx.Model(model).Where("timeout_raise_pending = ?", true).Where(query, arg) }
	raised := pending().Where("COALESCE(propagation_timeout, 0) < ?", recommended).UpdateColumn("propagation_timeout", recommended)
	if raised.Error != nil {
		return 0, raised.Error
	}
	return raised.RowsAffected, pending().UpdateColumn("timeout_raise_pending", false).Error
}

// DNSPropagationRestoreFixup applies MigrateDNSPropagationTimeouts after a live restore. A backup taken before the
// migration has no marker, so all its timeouts are handled; from a later backup, only those that were still pending.
func DNSPropagationRestoreFixup(ctx context.Context, db *gorm.DB) error {
	providers, credentials, err := MigrateDNSPropagationTimeouts(db.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("restore DNS propagation timeout fix-up: %w", err)
	}
	ReportDNSPropagationMigration(providers, credentials)
	return nil
}

// ReportDNSPropagationMigration logs one Info line with the counts when the migration changed any row.
func ReportDNSPropagationMigration(providers, credentials int64) {
	if providers+credentials > 0 {
		logger.Log().Infof("Propagation timeout raised to the recommended value for %d DNS providers and %d zone credentials", providers, credentials)
	}
}
