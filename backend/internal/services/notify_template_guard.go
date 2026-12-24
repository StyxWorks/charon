package services

import (
	"context"
	"errors"
	"regexp"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

// ErrCustomTemplatePayloadRefused is returned, and nothing is sent, when a custom template renders a payload the
// provider type does not allow for the message being sent. The text is fixed and carries no part of the template,
// the message or the rendered payload.
var ErrCustomTemplatePayloadRefused = errors.New("custom template rendered a payload that is not allowed")

// ErrCustomTemplateTooLarge is returned, and nothing is sent, when a custom template exceeds a rendering limit: its
// text, its output, its loop steps or its render time. Like ErrCustomTemplatePayloadRefused, the text is fixed.
var ErrCustomTemplateTooLarge = errors.New("custom template exceeds a rendering limit")

// sendTimeTemplateValidators lists the provider types whose custom templates are re-validated on every send, with
// the payload check to run. Keyed by normalized type; looked up with normalizeProviderType(provider.Type).
// Each entry is the same check the save path runs on the rendered preview.
var sendTimeTemplateValidators = map[string]func(rendered string) error{
	appriseProviderType: validateApprisePayload,
	pingletProviderType: validatePingletPayload,
}

// guardedTemplateSender renders the custom template with the real message, runs validate, and only then hands the
// same message to inner. A payload that fails either step is never sent.
type guardedTemplateSender struct {
	inner    notify.Sender
	template string
	validate func(rendered string) error
}

// Send refuses with the bare sentinel on any render, decode or validation failure. The underlying error is never
// wrapped, because it can quote template or message text, which may carry attacker-influenced event data.
func (g guardedTemplateSender) Send(ctx context.Context, msg notify.Message) error {
	// Hermes renders without a context, so a send that has already ended must not start a render.
	if err := ctx.Err(); err != nil {
		return err
	}
	// Normalise once and hand the same message to inner, so this render matches the render Hermes performs.
	msg = msg.Normalized()
	rendered, _, err := webhook.RenderPreview(g.template, msg)
	if err != nil {
		if IsTemplateLimitError(err) {
			return ErrCustomTemplateTooLarge
		}
		return ErrCustomTemplatePayloadRefused
	}
	if err := g.validate(rendered); err != nil {
		return ErrCustomTemplatePayloadRefused
	}
	return g.inner.Send(ctx, msg)
}

// wrapWithTemplateGuard returns sender wrapped with the send-time payload check when Hermes would build the payload
// from a custom template. template and customTemplate are the pair handed to Hermes (resolveTemplateFields). The
// decision uses the same hermesUsesCustomTemplate rule Hermes applies, so the guard covers exactly the sends whose
// payload comes from the custom template, whatever the stored selector spelling. Other sends return sender unchanged.
func wrapWithTemplateGuard(sender notify.Sender, provider models.NotificationProvider, template, customTemplate string) notify.Sender {
	validate, ok := sendTimeTemplateValidators[normalizeProviderType(provider.Type)]
	if !ok || !hermesUsesCustomTemplate(template, customTemplate) {
		return sender
	}
	return guardedTemplateSender{inner: sender, template: customTemplate, validate: validate}
}

// customTemplateSendFailedReason is the fixed log reason for a send refused because its custom template did not give a
// payload. It replaces the Hermes error, which can quote the template text.
const customTemplateSendFailedReason = "custom template did not produce a payload that can be sent"

// templateLimitSendFailedReason is the fixed log reason for a send refused because its custom template went over a
// rendering limit. It replaces the Hermes error, which can quote the template text.
const templateLimitSendFailedReason = "template is over a rendering limit"

// logNotifySendFailure logs a failed send with the sanitized provider name. A send that ended because its context
// ended is logged with its error and is not rendered again. A custom template over a rendering limit, one that does
// not render, one that does not give valid JSON, or one the guard refuses, is logged with a fixed reason and no error
// text. Any other failure is a delivery failure, and its error is logged as before.
func logNotifySendFailure(p models.NotificationProvider, msg notify.Message, err error) {
	entry := logger.Log().WithField("provider", util.SanitizeForLog(p.Name))
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		entry.WithError(err).Error("Failed to send notification via notify module")
		return
	}
	if IsTemplateLimitError(err) {
		entry.WithField("reason", templateLimitSendFailedReason).Error("Failed to send notification via notify module")
		return
	}
	tmpl, customTemplate := resolveTemplateFields(p)
	if errors.Is(err, ErrCustomTemplatePayloadRefused) || customTemplateBroken(tmpl, customTemplate, msg) {
		entry.WithField("reason", customTemplateSendFailedReason).Error("Failed to send notification via notify module")
		return
	}
	entry.WithError(err).Error("Failed to send notification via notify module")
}

// customTemplateBroken reports whether the custom text that Hermes would render for msg fails to render or is not
// JSON. It runs only for a send whose payload comes from the custom text.
func customTemplateBroken(template, customTemplate string, msg notify.Message) bool {
	if !hermesUsesCustomTemplate(template, customTemplate) {
		return false
	}
	_, _, err := webhook.RenderPreview(customTemplate, msg.Normalized())
	return err != nil
}

// templateLimitKind is one rendering limit and the pattern for the complete error text Hermes gives when a template
// goes over it.
type templateLimitKind struct {
	name    string
	pattern *regexp.Regexp
}

// templateLimitKinds are anchored at both ends, so text that merely contains a limit message never matches. Hermes
// v0.7.2 adds "failed to execute template: " to an error raised while a template executes, and returns the source-size
// refusal as it is. Every pattern is pinned by a test that renders a template over that limit.
var templateLimitKinds = []templateLimitKind{
	{"source size", regexp.MustCompile(`^template size exceeds maximum limit of \d+ bytes$`)},
	{"output size", regexp.MustCompile(`^failed to execute template: rendered output exceeds maximum limit of \d+ bytes$`)},
	{"value size", regexp.MustCompile(`(?s)^failed to execute template: .*template value exceeds maximum limit of \d+ bytes$`)},
	{"total value size", regexp.MustCompile(`(?s)^failed to execute template: .*template values exceed maximum total of \d+ bytes$`)},
	{"loop steps", regexp.MustCompile(`(?s)^failed to execute template: .*template execution exceeds maximum of \d+ steps$`)},
	{"nesting depth", regexp.MustCompile(`(?s)^failed to execute template: .*template nesting exceeds maximum depth of \d+$`)},
	{"render time", regexp.MustCompile(`^template execution timed out after \S+$`)},
}

// templateLimitKindOf returns the name of the rendering limit err reports, if it reports one. A reply from a
// destination is never a limit, even when its text repeats a limit message.
func templateLimitKindOf(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, ErrCustomTemplateTooLarge) {
		return "guard refusal", true
	}
	text := err.Error()
	if strings.Contains(text, "provider returned status") {
		return "", false
	}
	for _, kind := range templateLimitKinds {
		if kind.pattern.MatchString(text) {
			return kind.name, true
		}
	}
	return "", false
}

// IsTemplateLimitError reports whether err means a custom template was refused for going over a rendering limit,
// rather than for its syntax or its payload.
func IsTemplateLimitError(err error) bool {
	_, ok := templateLimitKindOf(err)
	return ok
}
