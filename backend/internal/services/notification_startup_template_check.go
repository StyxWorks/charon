package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

// startupTemplateCheckTimeout bounds the whole start-up template check. It runs in the background, so the timeout only
// keeps a slow stored template from holding a goroutine (and a database connection) for long.
const startupTemplateCheckTimeout = 30 * time.Second

// Start-up check messages and reasons. They are fixed text: the log never carries template text, URLs, tokens or
// raw errors, because any of them can echo user-supplied content.
const (
	startupTemplateWarningMessage     = "Notification provider template failed the start-up check"
	startupTemplateUnreadableMessage  = "Notification template could not be read for the start-up check; provider not checked"
	startupProvidersUnreadableMessage = "Notification providers could not be read for the start-up template check"
	startupCheckStoppedMessage        = "Notification template start-up check stopped before every provider was checked"

	startupReasonCustomTemplate  = "custom template cannot be sent"
	startupReasonSavedTemplate   = "saved template cannot be sent"
	startupReasonMissingTemplate = "saved template no longer exists"
	startupReasonNtfyTopic       = "ntfy server URL has no usable topic"
	startupReasonSettings        = "saved settings cannot be read"
)

// WarnUnsendableProviderTemplates logs one warning for each enabled provider whose custom or saved template fails the
// realistic check, or whose saved template no longer exists (E3.16). It only reads: nothing is stored or changed, and
// it runs no network request, because CheckProviderTemplate renders templates in memory and never resolves a host.
// Each distinct (type, template text) is checked once, however many providers use it. Read errors are logged and
// skipped. ctx and startupTemplateCheckTimeout bound the run; the check stops between providers when either ends.
// RegisterWithDeps runs it in the background, so start-up is never delayed by it.
func (s *NotificationService) WarnUnsendableProviderTemplates(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, startupTemplateCheckTimeout)
	defer cancel()

	var providers []models.NotificationProvider
	if err := s.DB.WithContext(ctx).Where("enabled = ?", true).Order("name asc").Find(&providers).Error; err != nil {
		logger.Log().Error(startupProvidersUnreadableMessage)
		return
	}
	checked := make(map[string]error)
	for _, p := range providers {
		if ctx.Err() != nil {
			logger.Log().Warn(startupCheckStoppedMessage)
			return
		}
		reason, failed := s.startupTemplateFailure(ctx, p, checked)
		if !failed {
			continue
		}
		logger.Log().
			WithField("provider", util.SanitizeForLog(p.Name)).
			WithField("reason", reason).
			Warn(startupTemplateWarningMessage)
	}
}

// startupCheckKey identifies the template text a provider sends, so providers that send the same text share one check.
// The provider must already be resolved: a saved template is then its current text, with the custom selector.
func startupCheckKey(p models.NotificationProvider) string {
	return normalizeProviderType(p.Type) + "\x00" + strings.ToLower(strings.TrimSpace(p.Template)) + "\x00" + p.Config
}

// startupTemplateFailure returns the fixed reason the provider's template cannot be sent. It reports false when the
// template is fine, and also when it could not be read, which is logged here and otherwise ignored. checked holds the
// result of each (type, text) check already run in this pass.
func (s *NotificationService) startupTemplateFailure(ctx context.Context, p models.NotificationProvider, checked map[string]error) (string, bool) {
	resolved, err := s.resolveSavedTemplate(p)
	if err != nil {
		return startupFailureReason(p, err)
	}
	key := startupCheckKey(resolved)
	checkErr, done := checked[key]
	if !done {
		checkErr = s.CheckProviderTemplateContext(ctx, resolved)
		if ctx.Err() != nil {
			// The start-up run ended during this check, so the template is not known to be broken. Nothing is cached.
			return "", false
		}
		checked[key] = checkErr
	}
	if checkErr == nil && normalizeProviderType(resolved.Type) == "ntfy" {
		// The topic depends on the provider's own URL, so it is checked per provider, not per template text.
		if resolved, checkErr = s.providerWithCredential(resolved); checkErr == nil {
			checkErr = s.checkNtfyTopic(resolved, realisticProbeMessages(resolved.Type))
		}
	}
	return startupFailureReason(p, checkErr)
}

// startupFailureReason maps a check or resolve error for provider p to its fixed reason. A nil error is no failure.
// An unreadable saved template is logged and reports no failure, as it is not known to be broken.
func startupFailureReason(p models.NotificationProvider, err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, errNtfyTopicUnusable) {
		return startupReasonNtfyTopic, true
	}
	if errors.Is(err, ErrProviderCredentialUnreadable) {
		return startupReasonSettings, true
	}
	if errors.Is(err, ErrSavedTemplateUnreadable) {
		logger.Log().WithField("provider", util.SanitizeForLog(p.Name)).Error(startupTemplateUnreadableMessage)
		return "", false
	}
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) && validationErr.Message == unknownTemplateMessage {
		return startupReasonMissingTemplate, true
	}
	// A legacy inline selector is a custom template, so it gets the custom reason.
	if isSavedTemplateSelector(p.Template) && !isLegacyInlineSelector(p) {
		return startupReasonSavedTemplate, true
	}
	return startupReasonCustomTemplate, true
}
