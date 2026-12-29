package services

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/database"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// errProviderRowChanged reports a row that no longer holds what was read, so nothing was written to it.
var errProviderRowChanged = errors.New("notification provider changed while its settings were being moved")

// MigrateProviderSettings moves the settings of every generated provider type out of the url and plain credential
// columns into the sealed form. It runs at every start and after a restore, after SealStoredSecrets. It also
// repairs sealed-form rows that an older version of Charon edited after a downgrade, and rows with a value that
// the current descriptions mark secret. Values are copied exactly and never validated. A row that needs nothing
// is not written, so a second run writes nothing.
//
// A row that cannot be converted never stops the others: it is left as it is, logged by ID, and tried again at
// the next start. Sending reads both forms, so it keeps working meanwhile. An error is returned only when the
// rows cannot be read or the changes cannot be committed.
func MigrateProviderSettings(ctx context.Context, db *gorm.DB, cipher crypto.VersionedCipher) error {
	moved := 0
	err := database.WithSecureDelete(db.WithContext(ctx), func(conn *gorm.DB) error {
		return database.WithWriteLock(conn, &models.NotificationProvider{}, func(locked *gorm.DB) error {
			// Each statement starts from a fresh chain, so the lock statement's Model does not reach the next query.
			tx := locked.Session(&gorm.Session{NewDB: true})
			var providers []models.NotificationProvider
			if err := tx.Find(&providers).Error; err != nil {
				return fmt.Errorf("load notification providers: %w", err)
			}
			for i := range providers {
				if spec, ok := lookupProviderType(providers[i].Type); !ok || spec.Dedicated {
					continue
				}
				written, err := migrateProviderRow(tx, cipher, &providers[i])
				if err != nil {
					// The error text is left out: it can name what the row holds.
					logger.Log().WithField("provider_id", providers[i].ID).Warn(providerRowSkippedMessage(err))
					continue
				}
				if written {
					moved++
				}
			}
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("move notification provider settings: %w", err)
	}
	if moved > 0 {
		logger.Log().WithField("count", moved).Info("Notification provider settings moved to their new storage")
	}
	return nil
}

// providerRowSkippedMessage says why a row was left as it is, without any stored content.
func providerRowSkippedMessage(err error) string {
	switch {
	case errors.Is(err, ErrProviderCredentialUnreadable):
		return "Notification provider settings not moved: its stored credential could not be opened; retrying on next start"
	case errors.Is(err, errProviderRowChanged):
		return "Notification provider settings not moved: the provider changed meanwhile; retrying on next start"
	default:
		return "Notification provider settings not moved: the provider could not be converted; retrying on next start"
	}
}

// migrateProviderRow converts one row when it needs it, and reports whether it was written.
func migrateProviderRow(tx *gorm.DB, cipher crypto.VersionedCipher, row *models.NotificationProvider) (bool, error) {
	credential, err := openValue(cipher, sealedValue{Cipher: row.TokenEnc, Version: row.TokenKeyVersion, Legacy: row.LegacyToken})
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrProviderCredentialUnreadable, err)
	}
	settings, err := readProviderSettings(*row, credential)
	if err != nil {
		return false, err
	}
	needed, err := settingsNeedMigration(row, credential)
	if err != nil || !needed {
		return false, err
	}
	converted := *row
	// An encrypted row stays encrypted.
	version := sealedSettingsVersion
	if row.SettingsVersion == encryptedSettingsVersion {
		version = encryptedSettingsVersion
	}
	if err := sealSettingsIntoColumns(cipher, &converted, settings, version); err != nil {
		return false, err
	}
	// The nested transaction is a savepoint, so a failed write undoes this row only.
	if err := tx.Transaction(func(savepoint *gorm.DB) error {
		return writeMigratedRow(savepoint, row, &converted)
	}); err != nil {
		return false, err
	}
	return true, nil
}

// settingsNeedMigration reports whether a row is not, or no longer, in the sealed form.
func settingsNeedMigration(row *models.NotificationProvider, credential string) (bool, error) {
	if row.SettingsVersion == columnSettingsVersion || row.URL != "" || row.LegacyURL != "" {
		return true, nil
	}
	sealed, isSealed := parseSealedSettings(credential)
	if credential != "" && !isSealed {
		return true, nil
	}
	stored, err := parseStoredSettings(row.ServiceConfig)
	if err != nil {
		return false, err
	}
	if len(stored.SecretKeys) != len(sealed) {
		return true, nil
	}
	for key := range sealed {
		if !slices.Contains(stored.SecretKeys, key) {
			return true, nil
		}
	}
	spec, _ := lookupProviderType(row.Type)
	for i := range spec.Settings {
		if _, plain := stored.Values[spec.Settings[i].Key]; plain && spec.Settings[i].Secret {
			return true, nil
		}
	}
	return false, nil
}

// writeMigratedRow stores the converted columns if the row still holds everything that was read. A column added
// by a later version is NULL on older rows, and GORM reads NULL as an empty value, so every column is compared
// through COALESCE. updated_at stays as it is, because the start-up check compares it with last_migrated_at.
func writeMigratedRow(tx *gorm.DB, read, converted *models.NotificationProvider) error {
	result := tx.Model(&models.NotificationProvider{}).
		Where("id = ?", read.ID).
		Where("COALESCE(type, '') = ? AND COALESCE(url, '') = ? AND COALESCE(legacy_url, '') = ?", read.Type, read.URL, read.LegacyURL).
		Where("COALESCE(token, '') = ? AND COALESCE(token_enc, '') = ? AND COALESCE(token_key_version, 0) = ?",
			read.LegacyToken, read.TokenEnc, read.TokenKeyVersion).
		Where("COALESCE(service_config, '') = ? AND COALESCE(settings_version, 0) = ?", read.ServiceConfig, read.SettingsVersion).
		UpdateColumns(map[string]any{
			"url":               converted.URL,
			"legacy_url":        converted.LegacyURL,
			"service_config":    converted.ServiceConfig,
			"token":             converted.LegacyToken,
			"token_enc":         converted.TokenEnc,
			"token_key_version": converted.TokenKeyVersion,
			"settings_version":  converted.SettingsVersion,
		})
	if result.Error != nil {
		return fmt.Errorf("write notification provider settings: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return errProviderRowChanged
	}
	return nil
}
