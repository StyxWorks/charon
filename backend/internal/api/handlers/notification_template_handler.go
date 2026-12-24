package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// templatePreviewFailedMessage answers a template that cannot be previewed. It never carries the parser or render error.
const templatePreviewFailedMessage = "Template preview failed"

type NotificationTemplateHandler struct {
	service         *services.NotificationService
	securityService *services.SecurityService
	dataRoot        string
}

func NewNotificationTemplateHandler(s *services.NotificationService) *NotificationTemplateHandler {
	return NewNotificationTemplateHandlerWithDeps(s, nil, "")
}

func NewNotificationTemplateHandlerWithDeps(s *services.NotificationService, securityService *services.SecurityService, dataRoot string) *NotificationTemplateHandler {
	return &NotificationTemplateHandler{service: s, securityService: securityService, dataRoot: dataRoot}
}

// notificationTemplateHiddenFields are the saved template fields withheld from non-administrator callers. The template
// list follows the same field visibility as the provider list.
var notificationTemplateHiddenFields = []string{"config"}

func (h *NotificationTemplateHandler) List(c *gin.Context) {
	list, err := h.service.ListTemplates()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list templates"})
		return
	}
	jsonListForRole(c, http.StatusOK, list, notificationTemplateHiddenFields, nil)
}

func (h *NotificationTemplateHandler) Create(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	var t models.NotificationTemplate
	if !bindJSON(c, &t) {
		return
	}
	if err := h.service.CreateTemplateContext(c.Request.Context(), &t); err != nil {
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondTemplateCheckFailure(c, "TEMPLATE_CHECK_FAILED", validationErr)
			return
		}
		if respondPermissionError(c, h.securityService, "notification_template_save_failed", err, h.dataRoot) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create template"})
		return
	}
	c.JSON(http.StatusCreated, t)
}

func (h *NotificationTemplateHandler) Update(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id := c.Param("id")
	var t models.NotificationTemplate
	if !bindJSON(c, &t) {
		return
	}
	t.ID = id
	if err := h.service.UpdateTemplateContext(c.Request.Context(), &t); err != nil {
		if errors.Is(err, services.ErrTemplateNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "template not found"})
			return
		}
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondTemplateCheckFailure(c, "TEMPLATE_CHECK_FAILED", validationErr)
			return
		}
		if respondPermissionError(c, h.securityService, "notification_template_save_failed", err, h.dataRoot) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update template"})
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *NotificationTemplateHandler) Delete(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id := c.Param("id")
	if err := h.service.DeleteTemplate(id); err != nil {
		if errors.Is(err, services.ErrTemplateNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "template not found"})
			return
		}
		var inUse *services.TemplateInUseError
		if errors.As(err, &inUse) {
			response := providerErrorBody(c, "TEMPLATE_IN_USE", "validation", inUse.Error())
			response["providers"] = inUse.Providers
			c.JSON(http.StatusConflict, response)
			return
		}
		if respondPermissionError(c, h.securityService, "notification_template_delete_failed", err, h.dataRoot) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete template"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// Preview allows rendering an arbitrary template (provided in request) or a stored template by id.
func (h *NotificationTemplateHandler) Preview(c *gin.Context) {
	var raw map[string]any
	if !bindJSON(c, &raw) {
		return
	}

	var tmplStr string
	if id, ok := raw["template_id"].(string); ok && id != "" {
		t, err := h.service.GetTemplate(id)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "template not found"})
			return
		}
		tmplStr = t.Config
	} else if s, ok := raw["template"].(string); ok {
		tmplStr = s
	}

	var data map[string]any
	if d, ok := raw["data"].(map[string]any); ok {
		data = d
	}
	data = services.PreviewSampleData(data)

	// Build a fake provider to leverage existing RenderTemplate logic
	provider := models.NotificationProvider{Template: "custom", Config: tmplStr}
	// The same realistic check Save runs (E3.14), so a template that Save would refuse is not previewed. Only the fixed
	// message of a refusal is returned: the underlying error can quote the template.
	if err := h.service.CheckProviderTemplateContext(c.Request.Context(), provider); err != nil {
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			c.JSON(http.StatusBadRequest, gin.H{"error": validationErr.Message, "field": validationErr.Field})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": templatePreviewFailedMessage})
		return
	}
	rendered, parsed, err := h.service.RenderTemplate(provider, data)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": templatePreviewFailedMessage})
		return
	}
	c.JSON(http.StatusOK, gin.H{"rendered": rendered, "parsed": parsed})
}
