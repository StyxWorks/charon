package services

import (
	"context"
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/models"
)

// ErrCustomTemplatePayloadRefused is returned, and nothing is sent, when a custom template renders a payload the
// provider type does not allow for the message being sent. The text is fixed and carries no part of the template,
// the message or the rendered payload.
var ErrCustomTemplatePayloadRefused = errors.New("custom template rendered a payload that is not allowed")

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
	// Normalise once and hand the same message to inner, so this render matches the render Hermes performs.
	msg = msg.Normalized()
	rendered, _, err := webhook.RenderPreview(g.template, msg)
	if err != nil {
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
