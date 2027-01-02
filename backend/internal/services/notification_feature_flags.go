package services

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/styxworks/charon/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Notification feature-flag keys (models.Setting table). These gate
// per-provider dispatch via NotificationService.isDispatchEnabled /
// getFeatureFlagValue. Moved here from the now-removed internal/notifications
// package (docs/plans/notifications_extraction_spec.md §3.6 step 2) — this is
// Charon policy (which provider types are enabled), not delivery-engine
// logic, so it stays in Charon rather than moving to the extracted
// Hermes module.
const (
	FlagEmailServiceEnabled    = "feature.notifications.service.email.enabled"
	FlagGotifyServiceEnabled   = "feature.notifications.service.gotify.enabled"
	FlagWebhookServiceEnabled  = "feature.notifications.service.webhook.enabled"
	FlagTelegramServiceEnabled = "feature.notifications.service.telegram.enabled"
	FlagSlackServiceEnabled    = "feature.notifications.service.slack.enabled"
	FlagPushoverServiceEnabled = "feature.notifications.service.pushover.enabled"
	FlagNtfyServiceEnabled     = "feature.notifications.service.ntfy.enabled"
	FlagWebPushServiceEnabled  = "feature.notifications.service.webpush.enabled"
	FlagPingletServiceEnabled  = "feature.notifications.service.pinglet.enabled"
	FlagAppriseServiceEnabled  = "feature.notifications.service.apprise.enabled"
)

// NotificationFeatureFlagDefaults returns every provider type switch with the value sending uses when no
// setting is stored. It is built from the provider catalogue, the same source dispatch reads, so the
// feature-flags endpoint and sending cannot drift apart.
func NotificationFeatureFlagDefaults() map[string]bool {
	defaults := make(map[string]bool)
	for _, spec := range providerCatalog() {
		defaults[spec.FlagKey] = spec.DefaultEnabled
	}
	return defaults
}

// ErrUnsupportedProviderType marks a request about a provider type that Charon does not offer.
var ErrUnsupportedProviderType = errors.New("unsupported notification provider type")

// SetProviderTypeEnabled switches sending to, and creating, providers of one type on or off. It returns the type's
// canonical name and whether the value changed. A write that matches the current value touches nothing, so the
// caller can skip the audit entry for it.
func (s *NotificationService) SetProviderTypeEnabled(providerType string, enabled bool) (canonical string, changed bool, err error) {
	spec, ok := lookupProviderType(providerType)
	if !ok {
		return "", false, ErrUnsupportedProviderType
	}
	current, err := s.readBoolSetting(spec.FlagKey, spec.DefaultEnabled)
	if err != nil {
		return "", false, fmt.Errorf("read provider type switch: %w", err)
	}
	if current == enabled {
		return spec.Type, false, nil
	}
	if err := s.saveBoolSetting(spec.FlagKey, "feature", enabled); err != nil {
		return "", false, fmt.Errorf("save provider type switch: %w", err)
	}
	return spec.Type, true, nil
}

// readBoolSetting returns a stored boolean setting. A missing row or nil db means fallback; any other read error
// is returned with fallback.
func readBoolSetting(db *gorm.DB, key string, fallback bool) (bool, error) {
	if db == nil {
		return fallback, nil
	}
	var setting models.Setting
	err := db.Where("key = ?", key).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return parseFeatureFlag(setting.Value), nil
}

// readBoolSetting returns a stored boolean setting. A missing row means fallback; any other read error is returned
// with fallback.
func (s *NotificationService) readBoolSetting(key string, fallback bool) (bool, error) {
	return readBoolSetting(s.DB, key, fallback)
}

// saveBoolSetting creates or replaces a stored boolean setting.
func (s *NotificationService) saveBoolSetting(key, category string, value bool) error {
	row := models.Setting{
		Key:       key,
		Value:     strconv.FormatBool(value),
		Type:      "bool",
		Category:  category,
		UpdatedAt: time.Now(),
	}
	return s.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "type", "category", "updated_at"}),
	}).Create(&row).Error
}
