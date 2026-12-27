package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/styxworks/charon/backend/internal/clientaddr"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// notificationNetworkSettingsStore is the service surface the handler needs.
type notificationNetworkSettingsStore interface {
	NotificationNetworkSettings() (services.NotificationNetworkSettings, error)
	UpdateNotificationNetworkSettings(services.NotificationNetworkSettings) (bool, error)
}

// NotificationSettingsHandler serves the private-network opt-in for notification servers.
type NotificationSettingsHandler struct {
	svc         notificationNetworkSettingsStore
	securitySvc *services.SecurityService // audit log and respondPermissionError
	dataRoot    string                    // path shown by respondPermissionError
}

// NewNotificationSettingsHandler creates the handler. securitySvc is the process-wide audit service; nil disables
// auditing (the settings change is still saved and the response is unchanged).
func NewNotificationSettingsHandler(svc notificationNetworkSettingsStore, securitySvc *services.SecurityService, dataRoot string) *NotificationSettingsHandler {
	return &NotificationSettingsHandler{svc: svc, securitySvc: securitySvc, dataRoot: dataRoot}
}

// updateNotificationNetworkSettingsRequest is the PUT body. The pointer distinguishes a missing field from false.
type updateNotificationNetworkSettingsRequest struct {
	AllowPrivateDestinations *bool `json:"allow_private_destinations"`
}

// GetNetworkSettings returns the private-network opt-in.
// GET /api/v1/notifications/settings/network (management group: admin and user)
func (h *NotificationSettingsHandler) GetNetworkSettings(c *gin.Context) {
	settings, err := h.svc.NotificationNetworkSettings()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read notification network settings"})
		return
	}
	c.JSON(http.StatusOK, settings)
}

// UpdateNetworkSettings stores the private-network opt-in. Only admins may write it, and a change is audited.
// PUT /api/v1/notifications/settings/network (admin only)
func (h *NotificationSettingsHandler) UpdateNetworkSettings(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	var req updateNotificationNetworkSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.AllowPrivateDestinations == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":      "allow_private_destinations must be true or false",
			"error_code": "invalid_notification_network_setting",
		})
		return
	}

	in := services.NotificationNetworkSettings{AllowPrivateDestinations: *req.AllowPrivateDestinations}
	changed, err := h.svc.UpdateNotificationNetworkSettings(in)
	if err != nil {
		if respondPermissionError(c, h.securitySvc, "notification_network_settings_save_failed", err, h.dataRoot) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save notification network settings"})
		return
	}
	if changed {
		logNotificationAudit(c, h.securitySvc, "notifications_private_destinations", in)
	}
	c.JSON(http.StatusOK, in)
}

// logNotificationAudit writes one audit entry for a changed notification setting. A nil securitySvc writes nothing. A
// failed audit write is logged and never changes the response.
func logNotificationAudit(c *gin.Context, securitySvc *services.SecurityService, action string, value any) {
	if securitySvc == nil {
		return
	}
	details, err := json.Marshal(value)
	if err != nil {
		details = []byte("{}")
	}
	if auditErr := securitySvc.LogAudit(&models.SecurityAudit{
		Actor:         auditActor(c),
		Action:        action,
		EventCategory: "notifications",
		Details:       string(details),
		IPAddress:     clientaddr.AuditAddr(c),
		UserAgent:     c.Request.UserAgent(),
	}); auditErr != nil {
		logger.Log().WithError(auditErr).Warn("Failed to log audit event")
	}
}
