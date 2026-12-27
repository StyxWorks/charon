package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"gorm.io/gorm"
)

var (
	// ErrCredentialNotFound is returned when a credential is not found.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrMultiCredentialNotEnabled is returned when trying to use multi-credential features on a provider that doesn't have it enabled.
	ErrMultiCredentialNotEnabled = errors.New("multi-credential mode not enabled for this provider")
	// ErrInvalidCredentialIdentifier is returned by ResolveID when the given
	// value is neither a valid numeric ID nor a syntactically valid UUID.
	// Distinct from ErrCredentialNotFound (well-formed but nonexistent) so
	// callers can map the two to different HTTP status codes.
	ErrInvalidCredentialIdentifier = errors.New("invalid id: must be a numeric ID or a UUID")
)

// CreateCredentialRequest represents the request to create a new credential.
type CreateCredentialRequest struct {
	Label              string            `json:"label" binding:"required"`
	ZoneFilter         string            `json:"zone_filter"` // Comma-separated domains
	Credentials        map[string]string `json:"credentials" binding:"required"`
	PropagationTimeout int               `json:"propagation_timeout"`
	Enabled            *bool             `json:"enabled"` // missing means enabled
}

// UpdateCredentialRequest represents the request to update a credential.
type UpdateCredentialRequest struct {
	Label              *string           `json:"label"`
	ZoneFilter         *string           `json:"zone_filter"`
	Credentials        map[string]string `json:"credentials,omitempty"`
	PropagationTimeout *int              `json:"propagation_timeout"`
	Enabled            *bool             `json:"enabled"`
}

// CredentialService provides operations for managing DNS provider credentials.
type CredentialService interface {
	List(ctx context.Context, providerID uint) ([]models.DNSProviderCredential, error)
	Get(ctx context.Context, providerID, credentialID uint) (*models.DNSProviderCredential, error)
	ResolveID(ctx context.Context, providerID uint, idOrUUID string) (uint, error)
	Create(ctx context.Context, providerID uint, req CreateCredentialRequest) (*models.DNSProviderCredential, DNSChange, error)
	Update(ctx context.Context, providerID, credentialID uint, req UpdateCredentialRequest) (*models.DNSProviderCredential, DNSChange, error)
	Delete(ctx context.Context, providerID, credentialID uint) (DNSChange, error)
	Test(ctx context.Context, providerID, credentialID uint) (*TestResult, error)
	EnableMultiCredentials(ctx context.Context, providerID uint) (DNSChange, error)
	// Close stops the background audit worker this service owns. Call it once the service is no longer used.
	Close()
}

// credentialService implements the CredentialService interface.
type credentialService struct {
	db              *gorm.DB
	secrets         crypto.VersionedCipher
	securityService *SecurityService
}

// NewCredentialService creates a new credential service. secrets is nil when
// no encryption key is configured.
func NewCredentialService(db *gorm.DB, secrets crypto.VersionedCipher) CredentialService {
	return &credentialService{
		db:              db,
		secrets:         secrets,
		securityService: NewSecurityService(db),
	}
}

// Close stops the audit worker owned by this service and waits for queued audits to persist.
func (s *credentialService) Close() {
	s.securityService.Close()
}

// List retrieves all credentials for a DNS provider.
func (s *credentialService) List(ctx context.Context, providerID uint) ([]models.DNSProviderCredential, error) {
	// Verify provider exists and has multi-credential enabled
	var provider models.DNSProvider
	if err := s.db.WithContext(ctx).Where("id = ?", providerID).First(&provider).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDNSProviderNotFound
		}
		return nil, err
	}

	if !provider.UseMultiCredentials {
		return nil, ErrMultiCredentialNotEnabled
	}

	var credentials []models.DNSProviderCredential
	err := s.db.WithContext(ctx).
		Where("dns_provider_id = ?", providerID).
		Order("label ASC").
		Find(&credentials).Error

	return credentials, err
}

// Get retrieves a specific credential by ID.
func (s *credentialService) Get(ctx context.Context, providerID, credentialID uint) (*models.DNSProviderCredential, error) {
	var credential models.DNSProviderCredential
	err := s.db.WithContext(ctx).
		Where("id = ? AND dns_provider_id = ?", credentialID, providerID).
		First(&credential).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCredentialNotFound
		}
		return nil, err
	}

	return &credential, nil
}

// ResolveID resolves either a numeric ID (back-compat) or a UUID string to a
// credential's internal numeric ID, scoped to the given providerID so a UUID
// belonging to a different provider is never resolved (and never leaked) via
// this path. Numeric values are looked up directly via Get (so a nonexistent
// numeric ID surfaces as ErrCredentialNotFound rather than silently passing
// through); string values must be syntactically valid UUIDs, and are then
// looked up by UUID within the provider's scope. Mirrors
// DNSProviderService.ResolveID's numeric-first-then-UUID logic.
func (s *credentialService) ResolveID(ctx context.Context, providerID uint, idOrUUID string) (uint, error) {
	if id, err := strconv.ParseUint(idOrUUID, 10, 32); err == nil {
		credential, getErr := s.Get(ctx, providerID, uint(id))
		if getErr != nil {
			return 0, getErr
		}
		return credential.ID, nil
	}

	if _, err := uuid.Parse(idOrUUID); err != nil {
		return 0, ErrInvalidCredentialIdentifier
	}

	var credential models.DNSProviderCredential
	err := s.db.WithContext(ctx).
		Where("uuid = ? AND dns_provider_id = ?", idOrUUID, providerID).
		First(&credential).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrCredentialNotFound
		}
		return 0, err
	}
	return credential.ID, nil
}

// Create creates a new credential for a DNS provider. See DNSChange for the returned change.
func (s *credentialService) Create(ctx context.Context, providerID uint, req CreateCredentialRequest) (*models.DNSProviderCredential, DNSChange, error) {
	// Verify provider exists and has multi-credential enabled
	var provider models.DNSProvider
	if err := s.db.WithContext(ctx).Where("id = ?", providerID).First(&provider).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, DNSChange{}, ErrDNSProviderNotFound
		}
		return nil, DNSChange{}, err
	}

	if !provider.UseMultiCredentials {
		return nil, DNSChange{}, ErrMultiCredentialNotEnabled
	}

	timeout, err := newPropagationTimeout(req.PropagationTimeout, zoneCredentialTimeout(&provider))
	if err != nil {
		return nil, DNSChange{}, err
	}

	encryptedCreds, keyVersion, err := sealDNSCredentials(s.secrets, provider.ProviderType, req.Credentials)
	if err != nil {
		return nil, DNSChange{}, err
	}

	// Create credential
	credential := &models.DNSProviderCredential{
		UUID:                 uuid.New().String(),
		DNSProviderID:        providerID,
		Label:                req.Label,
		ZoneFilter:           strings.TrimSpace(req.ZoneFilter),
		CredentialsEncrypted: encryptedCreds,
		KeyVersion:           keyVersion,
		PropagationTimeout:   timeout,
		Enabled:              req.Enabled == nil || *req.Enabled,
	}

	var change DNSChange
	written, err := CreateRowAsSnapshot[models.DNSProviderCredential](s.db.WithContext(ctx), func(tx *gorm.DB) (uint, error) {
		enabled := credential.Enabled
		txErr := tx.Create(credential).Error
		if txErr == nil && !enabled {
			// The insert replaces a false value with the column default.
			txErr = tx.Model(credential).UpdateColumn("enabled", false).Error
		}
		if txErr == nil {
			change.NeedsApply, txErr = dnsProviderServesHosts(tx, providerID)
		}
		return credential.ID, txErr
	})
	if err != nil {
		return nil, DNSChange{}, err
	}
	change.Undo = func() error {
		return WithWriteLock(s.db, &models.DNSProviderCredential{}, func(tx *gorm.DB) error {
			return removeCreatedDNSCredential(tx, &written)
		})
	}

	// Log audit event
	detailsJSON, _ := json.Marshal(map[string]interface{}{
		"label":       req.Label,
		"zone_filter": req.ZoneFilter,
		"provider_id": providerID,
	})
	if err := s.securityService.LogAudit(&models.SecurityAudit{
		Actor:         getActorFromContext(ctx),
		Action:        "credential_create",
		EventCategory: "dns_provider",
		ResourceID:    &provider.ID,
		ResourceUUID:  provider.UUID,
		Details:       string(detailsJSON),
		IPAddress:     getIPFromContext(ctx),
		UserAgent:     getUserAgentFromContext(ctx),
	}); err != nil {
		logger.Log().WithError(err).Warn("Failed to log audit event")
	}

	return &written, change, nil
}

// Update updates an existing credential. See DNSChange for the returned change.
func (s *credentialService) Update(ctx context.Context, providerID, credentialID uint, req UpdateCredentialRequest) (*models.DNSProviderCredential, DNSChange, error) {
	// Fetch the credential first, so a missing one is reported as such
	if _, err := s.Get(ctx, providerID, credentialID); err != nil {
		return nil, DNSChange{}, err
	}

	// Fetch provider for validation and audit logging
	var provider models.DNSProvider
	if findErr := s.db.WithContext(ctx).Where("id = ?", providerID).First(&provider).Error; findErr != nil {
		return nil, DNSChange{}, findErr
	}

	var encryptedCreds string
	var keyVersion int
	reencrypted := len(req.Credentials) > 0
	if reencrypted {
		var err error
		encryptedCreds, keyVersion, err = sealDNSCredentials(s.secrets, provider.ProviderType, req.Credentials)
		if err != nil {
			return nil, DNSChange{}, err
		}
	}

	// Track changed fields for audit log
	changedFields := make(map[string]interface{})
	oldValues := make(map[string]interface{})
	newValues := make(map[string]interface{})

	// before and written are the stored row around the write, read under one write lock with it.
	var before, written models.DNSProviderCredential
	var change DNSChange
	err := WithWriteLock(s.db.WithContext(ctx), &models.DNSProviderCredential{}, func(tx *gorm.DB) error {
		var txErr error
		if before, txErr = readRow[models.DNSProviderCredential](tx, credentialID); txErr != nil {
			return txErr
		}
		credential := before

		if req.Label != nil && *req.Label != credential.Label {
			oldValues["label"] = credential.Label
			newValues["label"] = *req.Label
			changedFields["label"] = true
			credential.Label = *req.Label
		}

		if req.ZoneFilter != nil && strings.TrimSpace(*req.ZoneFilter) != credential.ZoneFilter {
			oldValues["zone_filter"] = credential.ZoneFilter
			credential.ZoneFilter = strings.TrimSpace(*req.ZoneFilter)
			newValues["zone_filter"] = credential.ZoneFilter
			changedFields["zone_filter"] = true
		}

		timeout, txErr := changedPropagationTimeout(req.PropagationTimeout, credential.PropagationTimeout, zoneCredentialTimeout(&provider))
		if txErr != nil {
			return txErr
		}
		if timeout != credential.PropagationTimeout {
			oldValues["propagation_timeout"] = credential.PropagationTimeout
			newValues["propagation_timeout"] = timeout
			changedFields["propagation_timeout"] = true
			credential.PropagationTimeout = timeout
			// A blank value takes the provider's timeout, and with it a raise that is still due.
			credential.TimeoutRaisePending = *req.PropagationTimeout == 0 && provider.TimeoutRaisePending
		}

		if req.Enabled != nil && *req.Enabled != credential.Enabled {
			oldValues["enabled"] = credential.Enabled
			newValues["enabled"] = *req.Enabled
			changedFields["enabled"] = true
			credential.Enabled = *req.Enabled
		}

		if reencrypted {
			changedFields["credentials"] = true
			credential.CredentialsEncrypted = encryptedCreds
			credential.KeyVersion = keyVersion
		}

		if saveErr := saveFields(tx, &credential, writeColumns(dnsCredentialStore, reencrypted, "Label", "ZoneFilter", "PropagationTimeout", "TimeoutRaisePending", "Enabled")...); saveErr != nil {
			return saveErr
		}
		if written, txErr = readRow[models.DNSProviderCredential](tx, credentialID); txErr != nil {
			return txErr
		}
		if reencrypted || written.ZoneFilter != before.ZoneFilter || written.PropagationTimeout != before.PropagationTimeout || written.Enabled != before.Enabled {
			change.NeedsApply, txErr = dnsProviderServesHosts(tx, providerID)
		}
		return txErr
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, DNSChange{}, ErrCredentialNotFound
	}
	if err != nil {
		return nil, DNSChange{}, err
	}
	change.Undo = func() error {
		return WithWriteLock(s.db, &models.DNSProviderCredential{}, func(tx *gorm.DB) error {
			if err := readWritten(tx, credentialID, &written, sameDNSCredentialSettings); err != nil {
				return err
			}
			return tx.Select(dnsCredentialUndoColumns).UpdateColumns(&before).Error
		})
	}

	// Log audit event if any changes were made
	if len(changedFields) > 0 {
		detailsJSON, _ := json.Marshal(map[string]interface{}{
			"credential_id":  credentialID,
			"changed_fields": changedFields,
			"old_values":     oldValues,
			"new_values":     newValues,
		})
		if err := s.securityService.LogAudit(&models.SecurityAudit{
			Actor:         getActorFromContext(ctx),
			Action:        "credential_update",
			EventCategory: "dns_provider",
			ResourceID:    &provider.ID,
			ResourceUUID:  provider.UUID,
			Details:       string(detailsJSON),
			IPAddress:     getIPFromContext(ctx),
			UserAgent:     getUserAgentFromContext(ctx),
		}); err != nil {
			logger.Log().WithError(err).Warn("Failed to log audit event")
		}
	}

	return &written, change, nil
}

// Delete deletes a credential. See DNSChange for the returned change.
func (s *credentialService) Delete(ctx context.Context, providerID, credentialID uint) (DNSChange, error) {
	// Fetch credential and provider for audit log
	if _, err := s.Get(ctx, providerID, credentialID); err != nil {
		return DNSChange{}, err
	}

	var provider models.DNSProvider
	if err := s.db.WithContext(ctx).Where("id = ?", providerID).First(&provider).Error; err != nil {
		return DNSChange{}, err
	}

	const maxDeleteAttempts = 5
	var change DNSChange
	var credential models.DNSProviderCredential
	for attempt := 1; attempt <= maxDeleteAttempts; attempt++ {
		var err error
		credential, err = DeleteRowAsSnapshot(s.db.WithContext(ctx), "id = ?", credentialID, func(tx *gorm.DB, _ models.DNSProviderCredential) error {
			var countErr error
			change.NeedsApply, countErr = dnsProviderServesHosts(tx, providerID)
			return countErr
		})
		if err == nil {
			break
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return DNSChange{}, ErrCredentialNotFound
		}

		errMsg := strings.ToLower(err.Error())
		isTransientLock := strings.Contains(errMsg, "database is locked") || strings.Contains(errMsg, "database table is locked") || strings.Contains(errMsg, "busy")
		if !isTransientLock || attempt == maxDeleteAttempts {
			return DNSChange{}, err
		}

		time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
	}
	change.Undo = func() error {
		return ReinsertRow(s.db, fmt.Sprintf("zone credential %d", credentialID), credential, checkDNSCredentialReinsert)
	}

	// Log audit event
	detailsJSON, _ := json.Marshal(map[string]interface{}{
		"credential_id": credentialID,
		"label":         credential.Label,
		"zone_filter":   credential.ZoneFilter,
	})
	if err := s.securityService.LogAudit(&models.SecurityAudit{
		Actor:         getActorFromContext(ctx),
		Action:        "credential_delete",
		EventCategory: "dns_provider",
		ResourceID:    &provider.ID,
		ResourceUUID:  provider.UUID,
		Details:       string(detailsJSON),
		IPAddress:     getIPFromContext(ctx),
		UserAgent:     getUserAgentFromContext(ctx),
	}); err != nil {
		logger.Log().WithError(err).Warn("Failed to log audit event")
	}

	return change, nil
}

// Test tests a credential's connectivity.
func (s *credentialService) Test(ctx context.Context, providerID, credentialID uint) (*TestResult, error) {
	credential, err := s.Get(ctx, providerID, credentialID)
	if err != nil {
		return nil, err
	}

	var provider models.DNSProvider
	if findErr := s.db.WithContext(ctx).Where("id = ?", providerID).First(&provider).Error; findErr != nil {
		return nil, findErr
	}

	// Decrypt credentials
	var decryptedData []byte
	decryptedData, err = decryptSecret(s.secrets, credential.CredentialsEncrypted, credential.KeyVersion)
	if err != nil {
		return &TestResult{
			Success: false,
			Error:   "Failed to decrypt credentials",
			Code:    "DECRYPTION_ERROR",
		}, nil
	}

	var credentials map[string]string
	if err := json.Unmarshal(decryptedData, &credentials); err != nil {
		return &TestResult{
			Success: false,
			Error:   "Invalid credential format",
			Code:    "INVALID_FORMAT",
		}, nil
	}

	// Perform test using the shared test function
	result := testDNSProviderCredentials(provider.ProviderType, credentials)

	// Update credential statistics
	if result.Success {
		credential.SuccessCount++
		credential.LastError = ""
	} else {
		credential.FailureCount++
		credential.LastError = result.Error
	}
	_ = saveFields(s.db.WithContext(ctx), credential, "SuccessCount", "FailureCount", "LastError")

	// Log audit event
	detailsJSON, _ := json.Marshal(map[string]interface{}{
		"credential_id": credentialID,
		"label":         credential.Label,
		"test_result":   result.Success,
		"error":         result.Error,
	})
	if err := s.securityService.LogAudit(&models.SecurityAudit{
		Actor:         getActorFromContext(ctx),
		Action:        "credential_test",
		EventCategory: "dns_provider",
		ResourceID:    &provider.ID,
		ResourceUUID:  provider.UUID,
		Details:       string(detailsJSON),
		IPAddress:     getIPFromContext(ctx),
		UserAgent:     getUserAgentFromContext(ctx),
	}); err != nil {
		logger.Log().WithError(err).Warn("Failed to log audit event")
	}

	return result, nil
}

// EnableMultiCredentials migrates a provider from single to multi-credential mode. See DNSChange for the returned change;
// it is empty when the mode was already on.
func (s *credentialService) EnableMultiCredentials(ctx context.Context, providerID uint) (DNSChange, error) {
	var provider, enabled models.DNSProvider
	var credential models.DNSProviderCredential
	var change DNSChange
	err := WithWriteLock(s.db.WithContext(ctx), &models.DNSProvider{}, func(tx *gorm.DB) error {
		var txErr error
		if provider, txErr = readRow[models.DNSProvider](tx, providerID); txErr != nil {
			return txErr
		}
		if provider.UseMultiCredentials {
			return nil
		}
		if provider.CredentialsEncrypted == "" {
			return errors.New("provider has no credentials to migrate")
		}

		// Create a default credential with existing credentials
		created := models.DNSProviderCredential{
			UUID:                 uuid.New().String(),
			DNSProviderID:        provider.ID,
			Label:                "Default (migrated)",
			ZoneFilter:           "", // Empty = catch-all
			CredentialsEncrypted: provider.CredentialsEncrypted,
			KeyVersion:           provider.KeyVersion,
			PropagationTimeout:   zoneCredentialTimeout(&provider),
			TimeoutRaisePending:  provider.TimeoutRaisePending,
			Enabled:              true,
		}
		if txErr = tx.Create(&created).Error; txErr != nil {
			return fmt.Errorf("failed to create default credential: %w", txErr)
		}
		if txErr = tx.Model(&models.DNSProvider{}).Where("id = ?", providerID).Update("use_multi_credentials", true).Error; txErr != nil {
			return fmt.Errorf("failed to enable multi-credential mode: %w", txErr)
		}

		if credential, txErr = readRow[models.DNSProviderCredential](tx, created.ID); txErr != nil {
			return txErr
		}
		if enabled, txErr = readRow[models.DNSProvider](tx, providerID); txErr != nil {
			return txErr
		}
		change.NeedsApply, txErr = dnsProviderServesHosts(tx, providerID)
		return txErr
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DNSChange{}, ErrDNSProviderNotFound
	}
	if err != nil {
		return DNSChange{}, err
	}
	if provider.UseMultiCredentials {
		return DNSChange{}, nil
	}
	change.Undo = func() error {
		return WithWriteLock(s.db, &models.DNSProvider{}, func(tx *gorm.DB) error {
			if err := restoreDNSProvider(tx, &provider, &enabled); err != nil {
				return err
			}
			return removeCreatedDNSCredential(tx, &credential)
		})
	}

	// Log audit event
	detailsJSON, _ := json.Marshal(map[string]interface{}{
		"provider_id":               providerID,
		"provider_name":             provider.Name,
		"migrated_credential_label": credential.Label,
	})
	if err := s.securityService.LogAudit(&models.SecurityAudit{
		Actor:         getActorFromContext(ctx),
		Action:        "multi_credential_enabled",
		EventCategory: "dns_provider",
		ResourceID:    &provider.ID,
		ResourceUUID:  provider.UUID,
		Details:       string(detailsJSON),
		IPAddress:     getIPFromContext(ctx),
		UserAgent:     getUserAgentFromContext(ctx),
	}); err != nil {
		logger.Log().WithError(err).Warn("Failed to log audit event")
	}

	return change, nil
}
