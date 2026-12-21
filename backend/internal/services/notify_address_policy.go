package services

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security"
)

// NotificationAllowPrivateDestinationsKey is the settings row for the private-network opt-in. Its absence
// means off.
const NotificationAllowPrivateDestinationsKey = "notifications.allow_private_destinations"

// ErrPrivateDestinationDisabled marks a destination refused only because it is on a private network and the
// opt-in is off. The admin test-send and Pinglet save paths return it so the admin sees the setting by name.
var ErrPrivateDestinationDisabled = errors.New("notification destination is on a private network and private destinations are off")

// diagnosePrivateDestination returns ErrPrivateDestinationDisabled when rawURL fails the current policy but
// passes the same policy with privateNetworks on. Otherwise it returns nil. It runs only on admin-initiated
// paths (test send, Pinglet save), so the extra DNS lookups never touch event dispatch.
func diagnosePrivateDestination(rawURL string, current notifyAddressPolicy) error {
	return diagnosePrivateDestinationWith(rawURL, current, validateNotifyDestinationError)
}

// diagnosePrivateDestinationWith is diagnosePrivateDestination with the validation step injected, so the
// Pinglet save path can use its own network-check hook and stay testable without DNS.
func diagnosePrivateDestinationWith(rawURL string, current notifyAddressPolicy, validate func(string, notifyAddressPolicy) error) error {
	if current.privateNetworks {
		return nil
	}
	if validate(rawURL, current) == nil {
		return nil
	}
	widened := current
	widened.privateNetworks = true
	if validate(rawURL, widened) != nil {
		return nil
	}
	return ErrPrivateDestinationDisabled
}

// validateNotifyDestinationError adapts validateNotifyDestination to the validation shape used by the
// diagnosis.
func validateNotifyDestinationError(rawURL string, policy notifyAddressPolicy) error {
	_, err := validateNotifyDestination(rawURL, policy)
	return err
}

// notifyAddressPolicy is the outbound address policy for one notification dispatch. The zero value is
// the strictest policy: HTTPS to public addresses only (CGNAT allowed, as today).
type notifyAddressPolicy struct {
	envAllowHTTP    bool // CHARON_ENV test/development opt-in: plain HTTP anywhere plus literal loopback (unchanged)
	privateNetworks bool // RFC 1918 and ULA ranges (no exact-address carve-out); plain HTTP only to private addresses
}

// notifyTestExactAllow lets unit tests add exact addresses (an httptest server's 127.0.0.1) to every
// notification policy, so a real send runs through the validator and the dial guards. It is nil in
// production and nothing outside _test.go files assigns it. Tests that set it must not call t.Parallel().
var notifyTestExactAllow func() []netip.Addr

// resolveNotifyAddressPolicy combines the env path (read once at service construction) with the stored
// private-network setting. The setting counts only for self-hosted server types.
func resolveNotifyAddressPolicy(envAllowHTTP, selfHosted, privateOptIn bool) notifyAddressPolicy {
	return notifyAddressPolicy{
		envAllowHTTP:    envAllowHTTP,
		privateNetworks: selfHosted && privateOptIn,
	}
}

// requiresPrivateForHTTP reports whether plain HTTP is allowed only to private addresses. The env path
// allows plain HTTP everywhere, so the private-only check does not apply to it.
func (p notifyAddressPolicy) requiresPrivateForHTTP() bool {
	return p.privateNetworks && !p.envAllowHTTP
}

// validationOptions returns the security.ValidationOption list for the policy.
func (p notifyAddressPolicy) validationOptions() []security.ValidationOption {
	opts := []security.ValidationOption{security.WithAllowCGNAT()}
	if p.envAllowHTTP {
		opts = append(opts, security.WithAllowHTTP(), security.WithAllowLocalhost())
	}
	if p.privateNetworks {
		opts = append(opts, security.WithAllowHTTP(), security.WithAllowRFC1918(), security.WithAllowUniqueLocal())
	}
	if notifyTestExactAllow != nil {
		opts = append(opts, security.WithAllowExact(notifyTestExactAllow))
	}
	return opts
}

// clientOptions returns the network.Option list for the policy. Timeout and redirects are set by the
// caller, and the dial guard is passed separately to notifyClientFactoryFor.
func (p notifyAddressPolicy) clientOptions() []network.Option {
	opts := []network.Option{network.WithAllowCGNAT()}
	if p.envAllowHTTP {
		opts = append(opts, network.WithAllowLocalhost())
	}
	if p.privateNetworks {
		opts = append(opts, network.WithAllowRFC1918(), network.WithAllowUniqueLocal())
	}
	if notifyTestExactAllow != nil {
		opts = append(opts, network.WithAllowExact(notifyTestExactAllow))
	}
	return opts
}

// NotificationNetworkSettings is the typed view of the private-network opt-in, as the settings endpoint
// returns and accepts it.
type NotificationNetworkSettings struct {
	AllowPrivateDestinations bool `json:"allow_private_destinations"`
}

// NotificationNetworkSettings returns the stored opt-in. A missing row means off; any other read error is
// returned to the caller.
func (s *NotificationService) NotificationNetworkSettings() (NotificationNetworkSettings, error) {
	var setting models.Setting
	err := s.DB.Where("key = ?", NotificationAllowPrivateDestinationsKey).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return NotificationNetworkSettings{}, nil
	}
	if err != nil {
		return NotificationNetworkSettings{}, fmt.Errorf("read notification network settings: %w", err)
	}
	return NotificationNetworkSettings{AllowPrivateDestinations: parseFeatureFlag(setting.Value)}, nil
}

// UpdateNotificationNetworkSettings stores the opt-in and reports whether the stored value changed. A write
// that matches the current value touches nothing, so the caller can skip the audit entry for it.
func (s *NotificationService) UpdateNotificationNetworkSettings(in NotificationNetworkSettings) (bool, error) {
	current, err := s.NotificationNetworkSettings()
	if err != nil {
		return false, err
	}
	if current == in {
		return false, nil
	}

	row := models.Setting{
		Key:       NotificationAllowPrivateDestinationsKey,
		Value:     strconv.FormatBool(in.AllowPrivateDestinations),
		Type:      "bool",
		Category:  "notifications",
		UpdatedAt: time.Now(),
	}
	err = s.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "type", "category", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		return false, fmt.Errorf("save notification network settings: %w", err)
	}
	return true, nil
}
