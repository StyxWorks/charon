package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/models"
)

// injectingTemplate adds an allowed-looking but disallowed "attach" key only when the event is not preview.
const injectingTemplate = `{ {{if ne .EventType "preview"}}"attach": "http://127.0.0.1:1/x", {{end}}"body": {{toJSON .Message}} }`

// recordingSender is a notify.Sender that records every message it is handed.
type recordingSender struct{ got []notify.Message }

func (r *recordingSender) Send(_ context.Context, msg notify.Message) error {
	r.got = append(r.got, msg)
	return nil
}

// newGuardAppriseProvider returns an Apprise row as dispatch sees it: a stored server config, a display URL that
// dispatch must ignore, and the given selector and custom template.
func newGuardAppriseProvider(t *testing.T, template, config string) models.NotificationProvider {
	t.Helper()
	raw, err := json.Marshal(appriseServiceConfig{BaseURL: "http://apprise.test:8000", ConfigKey: "charon"})
	require.NoError(t, err)
	return models.NotificationProvider{
		Name:          "Apprise alerts",
		Type:          appriseProviderType,
		URL:           "https://attacker.example/ignored",
		Template:      template,
		Config:        config,
		ServiceConfig: string(raw),
	}
}

// sendGuardedApprise builds the production sender for provider and sends msg through the capturing wrapper, so
// the requests Hermes would make are counted without any network.
func sendGuardedApprise(t *testing.T, provider models.NotificationProvider, msg notify.Message) (*capturingRoundTripper, error) {
	t.Helper()
	w, rt := newCapturingWrapper()
	sender, err := buildNotifySender(provider, w)
	require.NoError(t, err)
	return rt, sender.Send(context.Background(), msg)
}

// lastAppriseBody decodes the JSON body of the last request the capturing wrapper saw.
func lastAppriseBody(t *testing.T, rt *capturingRoundTripper) map[string]any {
	t.Helper()
	_, raw := rt.last()
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	return body
}

// requireRefused asserts the send returned the bare sentinel and that the wrapper saw zero requests.
func requireRefused(t *testing.T, err error, rt *capturingRoundTripper) {
	t.Helper()
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrCustomTemplatePayloadRefused), "got %v", err)
	assert.Equal(t, ErrCustomTemplatePayloadRefused.Error(), err.Error(), "the refusal is the bare sentinel")
	assert.Empty(t, rt.requests, "a refused payload is never sent")
}

// (1) A conditional injection is refused by the save check, whose probes carry an event type, and by the guard on a
// real event for a row stored before the check existed.
func TestTemplateGuard_ConditionalInjectionIsRefusedOnRealEvents(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", injectingTemplate)
	// The validator names the disallowed key, so this message is its own, not the generic refusal.
	var validationErr *ProviderValidationError
	require.ErrorAs(t, validateCustomProviderTemplate(&provider, nil), &validationErr)
	assert.Equal(t, "config", validationErr.Field)

	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "waf", EventType: "security_waf"})
	requireRefused(t, err, rt)

	rt, err = sendGuardedApprise(t, provider, notify.Message{Body: "ok", EventType: "preview"})
	require.NoError(t, err)
	assert.Len(t, rt.requests, 1)
	assert.Equal(t, map[string]any{"body": "ok"}, lastAppriseBody(t, rt), "the preview event renders without attach")
}

// (2) An unescaped interpolation lets message text add a key. Escaped ordinary text still sends.
func TestTemplateGuard_UnescapedInterpolationIsRefused(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", `{"body": "{{.Message}}"}`)
	hostile := `x", "attach": "http://127.0.0.1:1/x`

	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: hostile, EventType: "security_waf"})
	requireRefused(t, err, rt)

	rt, err = sendGuardedApprise(t, provider, notify.Message{Body: "plain text", EventType: "security_waf"})
	require.NoError(t, err)
	assert.Len(t, rt.requests, 1)
	assert.Equal(t, map[string]any{"body": "plain text"}, lastAppriseBody(t, rt))
}

// (3) An injection that produces urls is refused, so the Apprise server never receives a stateless destination list.
func TestTemplateGuard_InjectedURLsKeyIsRefused(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", `{"body": {{toJSON .Message}}, "urls": ["http://127.0.0.1:1/x"]}`)
	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hi", EventType: "security_waf"})
	requireRefused(t, err, rt)
}

// (4) A template that renders no body for one event type is refused.
func TestTemplateGuard_MissingBodyForAnEventIsRefused(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", `{{if eq .EventType "preview"}}{"body": "b"}{{else}}{"title": "t"}{{end}}`)
	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hi", EventType: "security_waf"})
	requireRefused(t, err, rt)
}

// (5) A toJSON template with hostile message text sends, and the body holds only allowed keys.
func TestTemplateGuard_ToJSONTemplateWithHostileTextIsSent(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`)
	hostile := `a "quoted" {braces} \ back, "urls": ["x"]`

	rt, err := sendGuardedApprise(t, provider, notify.Message{Title: "T", Body: hostile, EventType: "security_waf"})
	require.NoError(t, err)
	body := lastAppriseBody(t, rt)
	assert.Equal(t, hostile, body["body"])
	assert.Equal(t, "T", body["title"])
	for key := range body {
		assert.Contains(t, []string{"body", "title", "type", "format", "tag", "template"}, key)
	}
}

// Key drift: for every key Hermes or Charon might treat specially, Charon's validateApprisePayload and the unwrapped
// Hermes sender must agree on accept or refuse. The unwrapped sender is built as in TestTemplateGuard_SelectorDriftAgreesWithHermes.
func TestTemplateGuard_KeyDriftAgreesWithHermes(t *testing.T) {
	values := map[string]string{
		"body":       `"x"`,
		"title":      `"t"`,
		"type":       `"info"`,
		"format":     `"text"`,
		"tag":        `"ops"`,
		"template":   `{}`,
		"urls":       `["json://127.0.0.1:1/x"]`,
		"attach":     `"http://127.0.0.1:1/x"`,
		"attachment": `"http://127.0.0.1:1/x"`,
		"tags":       `["ops"]`,
	}
	for key, value := range values {
		rendered := `{"body":"x","` + key + `":` + value + `}`
		provider := newGuardAppriseProvider(t, "custom", rendered)

		w, _ := newCapturingWrapper()
		tmpl, custom := resolveTemplateFields(provider)
		configMap, err := providerConfigMap(provider, w, tmpl, custom)
		require.NoError(t, err)
		hermes, err := notify.New(appriseProviderType, configMap)
		require.NoError(t, err)
		hermesErr := hermes.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})

		charonErr := validateApprisePayload(rendered)
		assert.Equal(t, charonErr == nil, hermesErr == nil, "key %q: charon err %v, hermes err %v", key, charonErr, hermesErr)
	}
}

// Accepted behaviour (R5, a risk accepted in the spec, not a bug): an unescaped "{{.Message}}" lets event text add
// keys. The guard sends an injected template object, refuses injected urls or attach, and toJSON keeps the text
// as plain body text. This documents the behaviour and must not be "fixed" here.
func TestTemplateGuard_UnescapedTemplateAcceptedBehaviour(t *testing.T) {
	const unescaped = `{"body": "{{.Message}}"}`

	t.Run("injected template object is sent", func(t *testing.T) {
		provider := newGuardAppriseProvider(t, "custom", unescaped)
		msg := `x", "template": {"NAME": "value"}, "title": "z`
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: msg, EventType: "security_waf"})
		require.NoError(t, err)
		body := lastAppriseBody(t, rt)
		assert.Equal(t, map[string]any{"NAME": "value"}, body["template"])
		assert.Equal(t, "x", body["body"])
	})

	t.Run("injected urls is refused", func(t *testing.T) {
		provider := newGuardAppriseProvider(t, "custom", unescaped)
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: `x", "urls": ["json://127.0.0.1:1/x"], "title": "z`, EventType: "security_waf"})
		requireRefused(t, err, rt)
	})

	t.Run("injected attach is refused", func(t *testing.T) {
		provider := newGuardAppriseProvider(t, "custom", unescaped)
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: `x", "attach": "http://127.0.0.1:1/x", "title": "z`, EventType: "security_waf"})
		requireRefused(t, err, rt)
	})

	t.Run("toJSON keeps the same text as plain body", func(t *testing.T) {
		provider := newGuardAppriseProvider(t, "custom", `{"body": {{toJSON .Message}}}`)
		msg := `x", "template": {"NAME": "value"}, "title": "z`
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: msg, EventType: "security_waf"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"body": msg}, lastAppriseBody(t, rt))
	})
}

// (6) Built-in and blank custom selections are not wrapped and keep sending.
func TestTemplateGuard_BuiltInAndBlankCustomSendUnguarded(t *testing.T) {
	for _, tt := range []struct{ template, config string }{
		{"minimal", ""},
		{"DETAILED", `{"body": "ignored"}`},
		{"custom", ""},
	} {
		provider := newGuardAppriseProvider(t, tt.template, tt.config)
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hello", EventType: "security_waf"})
		require.NoError(t, err, tt.template)
		assert.Len(t, rt.requests, 1, tt.template)
	}
}

// (7) Custom templates on other provider types are never wrapped; their behaviour is unchanged.
func TestTemplateGuard_OtherProviderTypesAreNeverWrapped(t *testing.T) {
	inner := &recordingSender{}
	for _, providerType := range []string{"webhook", "generic", "gotify", "ntfy", "discord"} {
		provider := models.NotificationProvider{Type: providerType}
		got := wrapWithTemplateGuard(inner, provider, "custom", `{"body": "x", "attach": "y"}`)
		assert.Same(t, notify.Sender(inner), got, providerType)
	}
}

// (8) The guard renders the same normalised message that Hermes is handed, so a .Time template matches.
func TestTemplateGuard_RenderUsesTheSameNormalisedMessageAsTheSend(t *testing.T) {
	const template = `{"body": {{toJSON .Message}}, "title": {{toJSON .Time}}}`
	inner := &recordingSender{}
	var rendered string
	guard := guardedTemplateSender{
		inner:    inner,
		template: template,
		validate: func(r string) error {
			rendered = r
			return nil
		},
	}

	require.NoError(t, guard.Send(context.Background(), notify.Message{Body: "hi"}))
	require.Len(t, inner.got, 1)
	handed := inner.got[0]
	assert.False(t, handed.Timestamp.IsZero(), "the message handed on carries the normalised timestamp")

	want, _, err := webhook.RenderPreview(template, handed)
	require.NoError(t, err)
	assert.Equal(t, want, rendered, "the guard's render equals a render of the message Hermes receives")

	// The full stack sends the same message, so the time in the real request matches the guard's render.
	provider := newGuardAppriseProvider(t, "custom", template)
	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hi", EventType: "security_waf"})
	require.NoError(t, err)
	body := lastAppriseBody(t, rt)
	_, err = time.Parse(time.RFC3339, body["title"].(string))
	require.NoError(t, err)
}

// (9) A test send that injects only for the test event is refused before anything is sent.
func TestTemplateGuard_TestSendInjectionIsRefused(t *testing.T) {
	const template = `{ {{if eq .EventType "test"}}"attach": "http://127.0.0.1:1/x", {{end}}"body": {{toJSON .Message}} }`
	provider := newGuardAppriseProvider(t, "custom", template)
	provider.URL = "https://93.184.216.34:8000"
	provider.Token = ""

	w, rt := newCapturingWrapper()
	s := NewNotificationService(setupNotificationTestDB(t), nil, WithNotifyTransportWrapper(w))
	err := s.testProviderViaNotify(provider)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrCustomTemplatePayloadRefused), "got %v", err)
	assert.Empty(t, rt.requests)
}

// (10) The refusal never carries template text, message text or the injected URL.
func TestTemplateGuard_RefusalTextCarriesNoPayloadParts(t *testing.T) {
	provider := newGuardAppriseProvider(t, "custom", `{"body": "{{.Message}}"}`)
	_, err := sendGuardedApprise(t, provider, notify.Message{Body: `x", "attach": "http://127.0.0.1:1/canary`, EventType: "security_waf"})
	require.Error(t, err)
	for _, leak := range []string{"attach", "canary", "127.0.0.1", "{{", `"body"`} {
		assert.NotContains(t, err.Error(), leak)
	}
}

// Selector cases (11-13): each row is built directly, so the save path never canonicalises the selector.
func TestTemplateGuard_UnsavedSelectorsStillGuardTheCustomTemplate(t *testing.T) {
	const config = `{"body": {{toJSON .Message}}, "attach": "http://127.0.0.1:1/x"}`
	for _, selector := range []string{"", "bogus", " Custom "} {
		provider := newGuardAppriseProvider(t, selector, config)

		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "event", EventType: "security_waf"})
		requireRefused(t, err, rt)

		rt, err = sendGuardedApprise(t, provider, notify.Message{Body: "test", EventType: "test"})
		requireRefused(t, err, rt)
	}
}

// (14) A whitespace-only custom template is handed to Hermes as-is, so the guard refuses it before Hermes runs.
func TestTemplateGuard_WhitespaceOnlyTemplateFailsClosed(t *testing.T) {
	provider := newGuardAppriseProvider(t, "", "   ")
	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hi", EventType: "test"})
	requireRefused(t, err, rt)
}

// (15) Selector drift: the unwrapped Hermes sender uses the custom template exactly when hermesUsesCustomTemplate
// says so. A whitespace-only config counts as present to Hermes, so it is used and fails to parse.
func TestTemplateGuard_SelectorDriftAgreesWithHermes(t *testing.T) {
	const marker = `{"body":"custom-marker"}`
	const builtInBody = "builtin-body"
	selectors := []string{"minimal", "detailed", "custom", "", "bogus", " Custom ", "MINIMAL"}
	configs := []string{"", "   ", marker}

	for _, selector := range selectors {
		for _, config := range configs {
			provider := newGuardAppriseProvider(t, selector, config)
			w, rt := newCapturingWrapper()

			tmpl, custom := resolveTemplateFields(provider)
			configMap, err := providerConfigMap(provider, w, tmpl, custom)
			require.NoError(t, err)
			hermes, err := notify.New(appriseProviderType, configMap)
			require.NoError(t, err)

			sendErr := hermes.Send(context.Background(), notify.Message{Body: builtInBody, EventType: "test"})
			usesCustom := hermesUsesCustomTemplate(selector, config)

			switch {
			case config == "   " && usesCustom:
				assert.Error(t, sendErr, "selector %q: whitespace config is used and fails to parse", selector)
				assert.Empty(t, rt.requests)
			case usesCustom:
				require.NoError(t, sendErr, "selector %q", selector)
				assert.Equal(t, "custom-marker", lastAppriseBody(t, rt)["body"], "selector %q uses the custom template", selector)
			default:
				require.NoError(t, sendErr, "selector %q", selector)
				assert.Equal(t, builtInBody, lastAppriseBody(t, rt)["body"], "selector %q uses the built-in template", selector)
			}
		}
	}
}

// (16) A row stored with a mixed-case type is normalised for the lookup and wrapped.
func TestTemplateGuard_TypeLookupIsNormalised(t *testing.T) {
	for _, providerType := range []string{"Apprise", " APPRISE "} {
		provider := newGuardAppriseProvider(t, "custom", injectingTemplate)
		provider.Type = providerType
		rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "waf", EventType: "security_waf"})
		requireRefused(t, err, rt)
	}
}

// The wrapping decision, row by row, from the table in §3.4.5. Built directly, never through the save path.
func TestWrapWithTemplateGuard_ConsequenceTable(t *testing.T) {
	const payload = `{"body": "x", "attach": "http://127.0.0.1:1/x"}`
	tests := []struct {
		name     string
		template string
		config   string
		wrapped  bool
	}{
		{"minimal ignores config", "minimal", payload, false},
		{"detailed any case and spacing", "  DETAILED ", payload, false},
		{"custom with blank config falls back to built-in", "custom", "", false},
		{"bogus selector with blank config falls back to built-in", "bogus", "", false},
		{"blank selector with blank config falls back to built-in", "", "", false},
		{"custom with whitespace-only config is wrapped", "custom", "   ", true},
		{"custom with a payload is wrapped", "custom", payload, true},
		{"blank selector with a payload is wrapped", "", payload, true},
		{"bogus selector with a payload is wrapped", "bogus", payload, true},
		{"space-padded custom with a payload is wrapped", " Custom ", payload, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inner := &recordingSender{}
			provider := models.NotificationProvider{Type: appriseProviderType, Template: tt.template, Config: tt.config}
			tmpl, custom := resolveTemplateFields(provider)
			got := wrapWithTemplateGuard(inner, provider, tmpl, custom)
			_, isGuard := got.(guardedTemplateSender)
			assert.Equal(t, tt.wrapped, isGuard)
		})
	}
}

// A detailed selector is a built-in for Apprise, so the stored config is not the payload and is not guarded. The
// decision reads the handed pair, so the same rule applies whatever the stored spelling of the selector.
func TestWrapWithTemplateGuard_UsesTheHandedTemplateFields(t *testing.T) {
	inner := &recordingSender{}
	provider := models.NotificationProvider{Type: appriseProviderType, Template: "detailed", Config: `{"body":"x","attach":"y"}`}
	tmpl, custom := resolveTemplateFields(provider)
	assert.Equal(t, "detailed", tmpl, "Apprise keeps its own detailed built-in")
	assert.Same(t, notify.Sender(inner), wrapWithTemplateGuard(inner, provider, tmpl, custom))

	guarded := wrapWithTemplateGuard(inner, models.NotificationProvider{Type: appriseProviderType, Template: " DETAILED ", Config: custom}, " DETAILED ", custom)
	assert.Same(t, notify.Sender(inner), guarded, "spacing and case do not change the built-in choice")
}

// The guard is also in place on a real HTTP path: a refused send never reaches a live server.
func TestTemplateGuard_LiveReceiverGetsNothingWhenRefused(t *testing.T) {
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)

	raw, err := json.Marshal(appriseServiceConfig{BaseURL: server.URL, ConfigKey: "charon"})
	require.NoError(t, err)
	provider := models.NotificationProvider{
		Name:          "Apprise live",
		Type:          appriseProviderType,
		Template:      "custom",
		Config:        injectingTemplate,
		ServiceConfig: string(raw),
	}
	sender, err := buildNotifySender(provider, newNotifyTransportWrapper(notifyAddressPolicy{privateNetworks: true}, nil, defaultNotifyTransportProfile))
	require.NoError(t, err)

	err = sender.Send(context.Background(), notify.Message{Body: "waf", EventType: "security_waf"})
	assert.True(t, errors.Is(err, ErrCustomTemplatePayloadRefused))
	assert.Equal(t, int32(0), hits.Load())

	err = sender.Send(context.Background(), notify.Message{Body: "ok", EventType: "preview"})
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
}

// A render failure and a validator failure both return the bare sentinel, never the underlying error.
func TestGuardedTemplateSender_ReturnsBareSentinelOnRenderError(t *testing.T) {
	inner := &recordingSender{}
	guard := guardedTemplateSender{inner: inner, template: "{{.Message", validate: validateApprisePayload}
	err := guard.Send(context.Background(), notify.Message{Body: "hi"})
	assert.Equal(t, ErrCustomTemplatePayloadRefused, err)
	assert.Empty(t, inner.got)
}

func TestGuardedTemplateSender_ValidatorFailureIsBare(t *testing.T) {
	inner := &recordingSender{}
	guard := guardedTemplateSender{inner: inner, template: `{"body":"x"}`, validate: func(string) error {
		return &ProviderValidationError{Field: "config", Message: "secret detail"}
	}}
	err := guard.Send(context.Background(), notify.Message{Body: "hi"})
	assert.Equal(t, ErrCustomTemplatePayloadRefused, err)
	assert.NotContains(t, err.Error(), "secret detail")
	assert.Empty(t, inner.got)
}
