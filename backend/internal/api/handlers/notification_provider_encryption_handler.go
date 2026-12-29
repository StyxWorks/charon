package handlers

import (
	"errors"
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

type matrixSetupRequest struct {
	RecoveryKey string `json:"recovery_key"`
	StartOver   bool   `json:"start_over"`
}

type matrixResetUserRequest struct {
	UserID string `json:"user_id"`
}

// Audit details of the encryption endpoints. None of them ever holds the recovery key.
type matrixEncryptionAudit struct {
	ProviderID string `json:"provider_id"`
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode"`
}

type matrixSetupAudit struct {
	ProviderID string `json:"provider_id"`
	StartOver  bool   `json:"start_over"`
	Result     string `json:"result"`
}

type matrixResetUserAudit struct {
	ProviderID string `json:"provider_id"`
	UserID     string `json:"user_id"`
	Result     string `json:"result"`
}

const auditSuccess = "success"

// respondEncryptionFault answers an encryption error with its fixed code and text.
func respondEncryptionFault(c *gin.Context, fault services.MatrixEncryptionFault, message string) {
	category := "validation"
	if fault.Status == http.StatusConflict {
		category = "conflict"
	}
	respondSanitizedProviderError(c, fault.Status, fault.Code, category, message)
}

// respondEncryptionRequestError answers a failed encryption request and returns the code it answered with. The
// error is never echoed or logged: it can hold what a server said.
func (h *NotificationProviderHandler) respondEncryptionRequestError(c *gin.Context, err error) string {
	var validationErr *services.ProviderValidationError
	if errors.As(err, &validationErr) {
		return respondProviderValidationError(c, validationErr)
	}
	if fault, ok := services.ClassifyMatrixEncryptionError(err); ok {
		respondEncryptionFault(c, fault, fault.Message)
		return fault.Code
	}
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		respondSanitizedProviderError(c, http.StatusNotFound, "PROVIDER_NOT_FOUND", "validation", "Provider not found")
		return "PROVIDER_NOT_FOUND"
	case errors.Is(err, services.ErrProviderTypeDisabled):
		respondProviderTypeDisabled(c, err)
		return "PROVIDER_TYPE_DISABLED"
	}
	if respondPermissionError(c, h.securityService, "notification_encryption_failed", err, h.dataRoot) {
		return "PERMISSION_ERROR"
	}
	logger.Log().WithError(err).Warn("Notification encryption request failed")
	respondSanitizedProviderError(c, http.StatusInternalServerError, "E2EE_REQUEST_FAILED", "internal", "Failed to handle the encryption request")
	return "E2EE_REQUEST_FAILED"
}

// guardedEncryptionCall runs call and answers its failure. A panic is answered as a failure and its value is
// dropped, because it can hold a secret. It returns the result for the audit log, auditSuccess when call worked.
func (h *NotificationProviderHandler) guardedEncryptionCall(c *gin.Context, call func() error) (result string) {
	defer func() {
		if recover() != nil {
			fault := services.EncryptionFailedFault()
			logger.Log().Error("Recovered a panic in a notification encryption request")
			respondEncryptionFault(c, fault, fault.Message)
			result = fault.Code
		}
	}()
	if err := call(); err != nil {
		return h.respondEncryptionRequestError(c, err)
	}
	return auditSuccess
}

// respondEncryption answers with the state of the provider's encryption.
func (h *NotificationProviderHandler) respondEncryption(c *gin.Context, providerID string) {
	h.guardedEncryptionCall(c, func() error {
		status, err := h.service.MatrixEncryption(providerID)
		if err != nil {
			return err
		}
		c.JSON(http.StatusOK, status)
		return nil
	})
}

// Encryption reports the state of a Matrix provider's encryption.
// GET /api/v1/notifications/providers/:id/encryption (admin only)
func (h *NotificationProviderHandler) Encryption(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	h.respondEncryption(c, c.Param("id"))
}

// SetUpEncryption sets up, or checks, the encryption of a Matrix provider.
// POST /api/v1/notifications/providers/:id/encryption/setup (admin only)
func (h *NotificationProviderHandler) SetUpEncryption(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	var req matrixSetupRequest
	if !bindProviderJSON(c, &req, "Invalid encryption setup payload") {
		return
	}

	id := c.Param("id")
	result := h.guardedEncryptionCall(c, func() error {
		return h.service.SetUpMatrixEncryption(c.Request.Context(), id, req.RecoveryKey, req.StartOver)
	})
	logNotificationAudit(c, h.securityService, "notifications_matrix_encryption_setup",
		matrixSetupAudit{ProviderID: id, StartOver: req.StartOver, Result: result})
	if result == auditSuccess {
		h.respondEncryption(c, id)
	}
}

// ResetEncryptionUser trusts whatever identity an allowed user shows next.
// POST /api/v1/notifications/providers/:id/encryption/reset-user (admin only)
func (h *NotificationProviderHandler) ResetEncryptionUser(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	var req matrixResetUserRequest
	if !bindProviderJSON(c, &req, "Invalid reset user payload") {
		return
	}

	id := c.Param("id")
	result := h.guardedEncryptionCall(c, func() error {
		return h.service.ResetMatrixEncryptionUser(c.Request.Context(), id, req.UserID)
	})
	// A refused request changed nothing, and its user ID is free text.
	if result == auditSuccess {
		logNotificationAudit(c, h.securityService, "notifications_matrix_encryption_reset_user",
			matrixResetUserAudit{ProviderID: id, UserID: req.UserID, Result: result})
		h.respondEncryption(c, id)
	}
}

// attachEncryption adds the encryption view to the Matrix providers of an answer. A failed read only leaves the
// stored choices out: the list stays usable, and a save that already happened is not reported as failed.
func (h *NotificationProviderHandler) attachEncryption(providers ...*models.NotificationProvider) {
	if err := h.service.AttachEncryption(providers...); err != nil {
		logger.Log().WithError(err).Warn("Failed to read the encryption choices")
	}
}

// auditEncryptionChange records a save that changed who may read, or whether and how alerts are encrypted.
// before is nil for a new provider.
func (h *NotificationProviderHandler) auditEncryptionChange(c *gin.Context, before *models.EncryptionView, after models.NotificationProvider) {
	view := after.EncryptionView
	switch {
	case after.Encryption == nil || view == nil:
		return
	case before == nil && !view.Enabled:
		return
	case before != nil && reflect.DeepEqual(before, view):
		return
	}
	logNotificationAudit(c, h.securityService, "notifications_matrix_encryption",
		matrixEncryptionAudit{ProviderID: after.ID, Enabled: view.Enabled, Mode: view.OnFailure})
}
