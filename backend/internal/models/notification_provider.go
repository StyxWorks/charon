package models

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type NotificationProvider struct {
	ID             string     `gorm:"primaryKey" json:"id"`
	Name           string     `json:"name" gorm:"index"`
	Type           string     `json:"type" gorm:"index"`                         // provider type; see services.IsSupportedNotificationProviderType
	URL            string     `json:"url"`                                       // destination URL (or recipients for email, chat id for Telegram, user key for Pushover)
	Token          string     `gorm:"-" json:"-"`                                // In-memory credential (e.g., Gotify token); stored as LegacyToken or TokenEnc
	ClearToken     bool       `gorm:"-" json:"-"`                                // Request-only: true removes the stored credential on update (gotify, ntfy, apprise)
	LegacyToken    string     `gorm:"column:token" json:"-"`                     // Stored credential as entered when no encryption key is configured (empty on encrypted rows)
	HasToken       bool       `json:"has_token" gorm:"-"`                        // Computed: indicates whether a token is set (never exposes raw value)
	Engine         string     `json:"engine,omitempty" gorm:"index"`             // notify_v1 (notify-only runtime)
	Config         string     `json:"config"`                                    // JSON payload template for custom webhooks
	ServiceConfig  string     `json:"service_config,omitempty" gorm:"type:text"` // JSON blob for typed service config
	LegacyURL      string     `json:"legacy_url,omitempty"`                      // Audit field: preserved original URL during migration
	Template       string     `json:"template" gorm:"default:minimal"`           // minimal, detailed, custom, or a saved template ID (a UUID); email rows are always minimal
	MigrationState string     `json:"migration_state,omitempty" gorm:"index"`    // pending | migrated | deprecated
	MigrationError string     `json:"migration_error,omitempty" gorm:"type:text"`
	LastMigratedAt *time.Time `json:"last_migrated_at,omitempty"`
	Enabled        bool       `json:"enabled" gorm:"index"`

	// Pinglet is the typed view of ServiceConfig for a "pinglet" provider. It is computed by the
	// handler from the stored JSON and, on requests, carries the settings the client sent. Never stored.
	Pinglet *PingletSettings `json:"pinglet,omitempty" gorm:"-"`

	// Apprise is the typed view of ServiceConfig for an "apprise" provider. Like Pinglet, it is computed
	// by the handler and never stored as a column.
	Apprise *AppriseSettings `json:"apprise,omitempty" gorm:"-"`

	// OpenedSettings holds the settings of a generated provider type, secrets included, once the stored
	// credential has been opened. In memory only: never stored and never in a response.
	OpenedSettings map[string]any `gorm:"-" json:"-"`

	// Settings carries the settings of a generated provider type. On a request it holds what the client sent,
	// secrets included. In a response it holds the stored settings that are not secret.
	Settings map[string]any `gorm:"-" json:"settings,omitempty"`
	// StoredSecrets lists, in a response, the keys of the secret settings that have a stored value.
	StoredSecrets []string `gorm:"-" json:"stored_secrets,omitempty"`
	// ClearSettings lists, on an update request, the keys of the stored secret settings to remove.
	ClearSettings []string `gorm:"-" json:"-"`
	// Encryption is what a create or update asks for on a Matrix provider. Nil keeps the stored choice.
	// Never stored in this table.
	Encryption *EncryptionRequest `gorm:"-" json:"-"`
	// EncryptionView is what responses show of it. Set for Matrix providers only.
	EncryptionView *EncryptionView `gorm:"-" json:"encryption,omitempty"`

	// Notification Preferences
	NotifyProxyHosts    bool `json:"notify_proxy_hosts" gorm:"default:true"`
	NotifyRemoteServers bool `json:"notify_remote_servers" gorm:"default:true"`
	NotifyDomains       bool `json:"notify_domains" gorm:"default:true"`
	NotifyCerts         bool `json:"notify_certs" gorm:"default:true"`
	NotifyUptime        bool `json:"notify_uptime" gorm:"default:true"`

	// Security Event Notifications (Provider-based)
	NotifySecurityWAFBlocks         bool `json:"notify_security_waf_blocks" gorm:"default:false"`
	NotifySecurityACLDenies         bool `json:"notify_security_acl_denies" gorm:"default:false"`
	NotifySecurityRateLimitHits     bool `json:"notify_security_rate_limit_hits" gorm:"default:false"`
	NotifySecurityCrowdSecDecisions bool `json:"notify_security_crowdsec_decisions" gorm:"column:notify_security_crowdsec_decisions;default:false"`

	// Managed Legacy Provider Marker
	ManagedLegacySecurity bool `json:"managed_legacy_security" gorm:"index;default:false"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Encrypted credential: TokenEnc holds the ciphertext and TokenKeyVersion its key version.
	// Writers keep at most one of TokenEnc and LegacyToken non-empty. The columns are declared
	// last, in the order they were added, so an upgraded table has the same column order as a fresh one.
	TokenEnc        string `gorm:"column:token_enc;type:text" json:"-"`
	TokenKeyVersion int    `gorm:"column:token_key_version;not null;default:0" json:"-"`

	// SettingsVersion is 0 while settings are in url/token, and 1 when they are in service_config and the
	// sealed credential.
	SettingsVersion int `gorm:"column:settings_version;not null;default:0" json:"-"`
}

// PingletSettings is the client-facing shape of a Pinglet provider's settings. It is not persisted
// as columns: the server stores it as JSON in ServiceConfig. BaseURL empty means https://pinglet.dev.
type PingletSettings struct {
	Namespace string `json:"namespace"`
	Topic     string `json:"topic"`
	BaseURL   string `json:"base_url"`
	Priority  string `json:"priority"`
	Level     string `json:"level"`
}

// AppriseSettings is the client-facing shape of an Apprise provider's settings. It is stored as JSON in
// ServiceConfig, never as columns. Basic Auth credentials are not part of it; they travel in Token.
type AppriseSettings struct {
	BaseURL    string `json:"base_url"`
	ConfigKey  string `json:"config_key"`
	Tag        string `json:"tag"`
	NotifyType string `json:"notify_type"` // "", info, success, warning, failure
	Format     string `json:"format"`      // "", text, markdown, html
}

func (n *NotificationProvider) BeforeCreate(tx *gorm.DB) (err error) {
	if n.ID == "" {
		n.ID = uuid.New().String()
	}
	// Set defaults if not explicitly set (though gorm default tag handles DB side)
	// We can't easily distinguish between false and unset for bools here without pointers,
	// but for new creations via API, we can assume the frontend sends what it wants.
	// If we wanted to force defaults in Go:
	// n.NotifyProxyHosts = true ...
	if strings.TrimSpace(n.Template) == "" {
		if strings.TrimSpace(n.Config) != "" {
			n.Template = "custom"
		} else {
			n.Template = "minimal"
		}
	}
	return
}

// ErrSecretNotSealed is returned when a row is saved with an in-memory credential
// that no writer sealed into a stored column. Failing closed keeps the value from
// being dropped silently.
var ErrSecretNotSealed = errors.New("stored credential was not sealed before saving")

// HasStoredToken reports whether a credential is stored, in either form.
func (n *NotificationProvider) HasStoredToken() bool {
	return n.TokenEnc != "" || n.LegacyToken != ""
}

// BeforeSave rejects a row whose in-memory credential was not sealed into a stored column.
func (n *NotificationProvider) BeforeSave(_ *gorm.DB) error {
	if n.Token != "" && n.TokenEnc == "" && n.LegacyToken == "" {
		return ErrSecretNotSealed
	}
	return nil
}

// EncryptionRequest is the end-to-end encryption part of a create or update of a Matrix provider.
type EncryptionRequest struct {
	Enabled              *bool    `json:"enabled"`       // required; nil is refused, never read as off
	AllowedUsers         []string `json:"allowed_users"` // nil keeps the stored list
	OnFailure            *string  `json:"on_failure"`    // nil keeps the stored mode
	AcknowledgePlaintext bool     `json:"acknowledge_plaintext"`
}

// EncryptionView is the end-to-end encryption choice of a Matrix provider, as API responses show it.
type EncryptionView struct {
	Enabled      bool     `json:"enabled"`
	AllowedUsers []string `json:"allowed_users,omitempty"`
	OnFailure    string   `json:"on_failure,omitempty"`
}
