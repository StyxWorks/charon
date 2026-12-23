package services

import (
	"errors"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

// Start-up check messages and reasons. They are fixed text: the log never carries template text, URLs, tokens or
// raw errors, because any of them can echo user-supplied content.
const (
	startupTemplateWarningMessage     = "Notification provider template failed the start-up check"
	startupTemplateUnreadableMessage  = "Notification template could not be read for the start-up check; provider not checked"
	startupProvidersUnreadableMessage = "Notification providers could not be read for the start-up template check"

	startupReasonCustomTemplate  = "custom template cannot be sent"
	startupReasonSavedTemplate   = "saved template cannot be sent"
	startupReasonMissingTemplate = "saved template no longer exists"
)

// WarnUnsendableProviderTemplates logs one warning for each enabled provider whose custom or saved template fails the
// realistic check, or whose saved template no longer exists (E3.16). It only reads: nothing is stored or changed, and
// it runs no network request, because CheckProviderTemplate renders templates in memory and never resolves a host.
// Read errors are logged and skipped, so start-up is never delayed or failed by this check.
func (s *NotificationService) WarnUnsendableProviderTemplates() {
	var providers []models.NotificationProvider
	if err := s.DB.Where("enabled = ?", true).Order("name asc").Find(&providers).Error; err != nil {
		logger.Log().Error(startupProvidersUnreadableMessage)
		return
	}
	for _, p := range providers {
		reason, failed := s.startupTemplateFailure(p)
		if !failed {
			continue
		}
		logger.Log().
			WithField("provider", util.SanitizeForLog(p.Name)).
			WithField("reason", reason).
			Warn(startupTemplateWarningMessage)
	}
}

// startupTemplateFailure returns the fixed reason the provider's template cannot be sent. It reports false when the
// template is fine, and also when it could not be read, which is logged here and otherwise ignored.
func (s *NotificationService) startupTemplateFailure(p models.NotificationProvider) (string, bool) {
	err := s.CheckProviderTemplate(p)
	if err == nil {
		return "", false
	}
	if errors.Is(err, ErrSavedTemplateUnreadable) {
		logger.Log().WithField("provider", util.SanitizeForLog(p.Name)).Error(startupTemplateUnreadableMessage)
		return "", false
	}
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) && validationErr.Message == unknownTemplateMessage {
		return startupReasonMissingTemplate, true
	}
	if isSavedTemplateSelector(p.Template) {
		return startupReasonSavedTemplate, true
	}
	return startupReasonCustomTemplate, true
}
