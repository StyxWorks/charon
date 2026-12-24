package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// routeSegment is a path segment that a provider's error response may quote back.
const routeSegment = "route-segment-0"

// responseFixture answers every request with a fixed status and body and keeps the requests it saw. No request leaves
// the process.
type responseFixture struct {
	status   int
	body     string
	mu       sync.Mutex
	requests []*http.Request
}

func (r *responseFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	r.mu.Lock()
	r.requests = append(r.requests, req)
	r.mu.Unlock()
	return &http.Response{
		StatusCode: r.status,
		Status:     http.StatusText(r.status),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(r.body)),
		Request:    req,
	}, nil
}

// last returns the most recent request the fixture answered.
func (r *responseFixture) last(t *testing.T) *http.Request {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	require.NotEmpty(t, r.requests, "no request reached the transport")
	return r.requests[len(r.requests)-1]
}

// sendAnswered sends msg through the sender Charon builds for provider, with the fixture standing in for the remote
// server. The URL validator accepts every address, as the other tests in this package do.
func sendAnswered(t *testing.T, provider models.NotificationProvider, fixture *responseFixture, msg notify.Message) error {
	t.Helper()
	w := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: fixture} }),
		transport.WithURLValidator(func(rawURL string, _ bool) (string, error) { return rawURL, nil }),
	)
	sender, err := buildNotifySender(provider, w)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return sender.Send(ctx, msg)
}

// TestNotifySend_AlreadyEscapedPathIsSentAsWritten checks that a path that is already percent-encoded reaches the
// remote server once encoded, not encoded a second time.
func TestNotifySend_AlreadyEscapedPathIsSentAsWritten(t *testing.T) {
	msg := notify.Message{Title: "Alert", Body: "Body", EventType: "test"}
	tests := []struct {
		name     string
		provider models.NotificationProvider
		wantPath string
	}{
		{
			name:     "webhook",
			provider: models.NotificationProvider{Type: "webhook", URL: "https://hooks.example/a%20b/hook", Template: "minimal"},
			wantPath: "/a%20b/hook",
		},
		{
			name:     "ntfy sub-path server",
			provider: models.NotificationProvider{Type: "ntfy", URL: "https://ntfy.example/my%20ntfy/my-topic", Template: "minimal"},
			wantPath: "/my%20ntfy/",
		},
		{
			name:     "apprise base path",
			provider: appriseDispatchProvider(t, appriseServiceConfig{BaseURL: "https://apprise.example/my%20prefix", ConfigKey: "charon"}, "", "minimal", ""),
			wantPath: "/my%20prefix/notify/charon",
		},
		{
			name:     "pinglet base path",
			provider: newPingletDispatchProvider(t, pingletServiceConfig{Namespace: "acme", Topic: "alerts", BaseURL: "https://pinglet.example/my%20prefix"}, "minimal", ""),
			wantPath: "/my%20prefix/acme/alerts",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := &responseFixture{status: http.StatusOK}
			require.NoError(t, sendAnswered(t, tt.provider, fixture, msg))
			assert.Equal(t, tt.wantPath, fixture.last(t).URL.EscapedPath())
		})
	}
}

// TestNotifySend_ErrorTextOmitsResponseEcho checks that a provider error response repeating a route segment of the
// request does not reach the text of the send error, nor the log written for a failed send.
func TestNotifySend_ErrorTextOmitsResponseEcho(t *testing.T) {
	msg := notify.Message{Title: "Alert", Body: "Body", EventType: "test"}
	tests := []struct {
		name     string
		provider models.NotificationProvider
		body     string
	}{
		{
			name:     "webhook",
			provider: models.NotificationProvider{Type: "webhook", URL: "https://hooks.example/hook/" + routeSegment, Template: "minimal"},
			body:     `{"error":"no route for /hook/` + routeSegment + `"}`,
		},
		{
			name:     "ntfy",
			provider: models.NotificationProvider{Type: "ntfy", URL: "https://ntfy.example/" + routeSegment + "/my-topic", Template: "minimal"},
			body:     `{"error":"no route for /` + routeSegment + `/"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := &responseFixture{status: http.StatusNotFound, body: tt.body}
			err := sendAnswered(t, tt.provider, fixture, msg)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), routeSegment, "send error text is generic")

			buf := &bytes.Buffer{}
			logger.Init(true, buf)
			t.Cleanup(func() { logger.Init(false, io.Discard) })
			logNotifySendFailure(tt.provider, msg, err)
			assert.NotContains(t, buf.String(), routeSegment, "failed-send log text is generic")
		})
	}
}

// overLimitTemplate renders about 1.2 MB, which is over the output limit, with fewer loop iterations than the step
// limit allows.
const overLimitTemplate = `{"m":"{{range $i := 99000}}xxxxxxxxxxxx{{end}}"}`

// TestCustomTemplate_OverOutputLimitIsRefusedClearly checks that a template whose output is over the limit is refused
// at check time, quickly, with a message that is neither the generic validation text nor the payload refusal.
func TestCustomTemplate_OverOutputLimitIsRefusedClearly(t *testing.T) {
	start := time.Now()
	err := checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: "webhook"}, overLimitTemplate, nil)
	elapsed := time.Since(start)

	require.Error(t, err, "a template over the output limit was accepted")
	assert.Less(t, elapsed, 2*time.Second, "refusing an over-limit template took too long")
	var validationErr *ProviderValidationError
	require.True(t, errors.As(err, &validationErr))
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
}

// TestCustomTemplateCheck_SpentBudgetIsRefusedWithLimitMessage checks that a check whose shared budget is already
// spent is answered with the limit message before any render, and that a cancelled request is answered with its
// context error instead.
func TestCustomTemplateCheck_SpentBudgetIsRefusedWithLimitMessage(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	err := checkCustomTemplateText(expired, models.NotificationProvider{Type: "webhook"}, webhook.MinimalTemplate, nil)
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err = checkCustomTemplateText(cancelled, models.NotificationProvider{Type: "webhook"}, webhook.MinimalTemplate, nil)
	assert.ErrorIs(t, err, context.Canceled)
}

// TestStartupCheck_EndedRunIsNotAFailure checks that a start-up check cut short by its context reports no failure for
// the provider and caches nothing.
func TestStartupCheck_EndedRunIsNotAFailure(t *testing.T) {
	s := &NotificationService{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	checked := make(map[string]error)
	provider := models.NotificationProvider{Type: "webhook", Template: "custom", Config: overLimitTemplate}

	reason, failed := s.startupTemplateFailure(ctx, provider, checked)
	assert.False(t, failed, "reason %q reported for a run that ended", reason)
	assert.Empty(t, checked, "a result from an ended run was cached")
}

// TestGuardedTemplateSender_HonoursCancelledContext checks that a cancelled send neither renders the template nor
// reaches the inner sender.
func TestGuardedTemplateSender_HonoursCancelledContext(t *testing.T) {
	inner := &countingSender{}
	guard := guardedTemplateSender{inner: inner, template: overLimitTemplate, validate: validateApprisePayload}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	err := guard.Send(ctx, notify.Message{Title: "Alert", Body: "Body", EventType: "test"})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 0, inner.calls, "a cancelled send reached the inner sender")
	assert.Less(t, time.Since(start), time.Second)
}

// countingSender counts the sends it receives and never fails.
type countingSender struct{ calls int }

func (c *countingSender) Send(context.Context, notify.Message) error {
	c.calls++
	return nil
}

// largeRealisticMessage is an event for a host with a long list of services and a long message: well above what a
// typical event carries, but still inside the render limits.
func largeRealisticMessage(providerType string) notify.Message {
	services := make([]string, 2000)
	for i := range services {
		services[i] = "service-with-a-long-name-" + strings.Repeat("x", 20) + "-" + string(rune('a'+i%26))
	}
	return notify.Message{
		Title:     "Proxy host went down: edge.example.internal",
		Body:      "Line one \"quoted\"\tand a backslash \\ followed by text. " + strings.Repeat("Detail line with punctuation, 'quotes' and <tags>. ", 100),
		EventType: "uptime",
		Data: notifyMessageDataFor(providerType, map[string]any{
			"HostName":     "edge.example.internal",
			"HostIP":       "10.0.0.12",
			"ServiceCount": len(services),
			"Services":     services,
		}),
	}
}

// starterFixture is testdata/notification_template_starters.json, shared with the frontend test that checks the
// editor starter texts against it.
type starterFixture struct {
	Generic map[string]string `json:"generic"`
	Pinglet map[string]string `json:"pinglet"`
	Apprise map[string]string `json:"apprise"`
}

func loadStarterFixture(t *testing.T) starterFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/notification_template_starters.json")
	require.NoError(t, err)
	var fixture starterFixture
	require.NoError(t, json.Unmarshal(raw, &fixture))
	return fixture
}

// TestBuiltInAndStarterTemplates_RenderLargeEvent checks that every built-in and starter template renders a large,
// realistic event inside the output limit, and that the Pinglet and Apprise starters pass their payload rules.
func TestBuiltInAndStarterTemplates_RenderLargeEvent(t *testing.T) {
	fixture := loadStarterFixture(t)
	templates := map[string]string{
		"webhook minimal":  webhook.MinimalTemplate,
		"webhook detailed": webhook.DetailedTemplate,
		"generic minimal":  fixture.Generic["minimal"],
		"generic detailed": fixture.Generic["detailed"],
	}
	for name, tmpl := range templates {
		t.Run(name, func(t *testing.T) {
			rendered, _, err := webhook.RenderPreview(tmpl, largeRealisticMessage("webhook"))
			require.NoError(t, err)
			assert.Less(t, len(rendered), 1<<20, "rendered event is at the output limit")
		})
	}

	t.Run("pinglet starters", func(t *testing.T) {
		for _, tmpl := range []string{fixture.Pinglet["minimal"], fixture.Pinglet["detailed"]} {
			require.NoError(t, checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: pingletProviderType}, tmpl, validatePingletPayload))
			_, _, err := webhook.RenderPreview(tmpl, largeRealisticMessage(pingletProviderType))
			require.NoError(t, err)
		}
	})
	t.Run("apprise starter", func(t *testing.T) {
		tmpl := fixture.Apprise["minimal"]
		require.NoError(t, checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: appriseProviderType}, tmpl, validateApprisePayload))
		_, _, err := webhook.RenderPreview(tmpl, largeRealisticMessage(appriseProviderType))
		require.NoError(t, err)
	})
}

// TestTemplateLimitKind_EachLimitHitsItsOwnPattern renders a real template over each rendering limit with the Hermes
// version in go.mod and checks which limit the error is recognised as. Each case is a template that reaches its limit
// before any other, so the name also shows the pattern that matched.
func TestTemplateLimitKind_EachLimitHitsItsOwnPattern(t *testing.T) {
	msg := notify.Message{Title: "T", Body: "B", EventType: "test"}
	tests := []struct {
		name     string
		template string
		kind     string
	}{
		{"source size", `{"m":"` + strings.Repeat("a", 11*1024) + `"}`, "source size"},
		{"output size", overLimitTemplate, "output size"},
		{"value size", `{"m":{{printf "%02000000d" 1}}}`, "value size"},
		{"total value size", `{"m":"{{range $i := 20}}{{$x := printf "%0900000d" 1}}{{end}}"}`, "total value size"},
		{"loop steps", `{"m":"{{range $i := 200000}}{{end}}"}`, "loop steps"},
		{"nesting depth", `{{define "t"}}{{template "t" .}}{{end}}{{template "t" .}}`, "nesting depth"},
		{"render time", `{"m":"{{range $i := 99000}}` + strings.Repeat("{{if eq 1 2}}{{end}}", 150) + `{{end}}"}`, "render time"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := webhook.RenderPreview(tt.template, msg)
			require.Error(t, err)
			kind, ok := templateLimitKindOf(err)
			require.True(t, ok, "not recognised as a limit: %v", err)
			assert.Equal(t, tt.kind, kind)
		})
	}
}

// TestTemplateLimitKind_OrdinaryAndRemoteErrorsAreNotLimits checks that errors which are not rendering limits, and
// text a destination sends back, are never reported as limits.
func TestTemplateLimitKind_OrdinaryAndRemoteErrorsAreNotLimits(t *testing.T) {
	msg := notify.Message{Title: "T", Body: "B", EventType: "test"}
	ordinary := map[string]string{
		"syntax":                `{{range`,
		"missing field":         `{{.Nope.Deeper}}`,
		"undefined template":    `{{template "template execution timed out"}}`,
		"undefined template 2":  `{{template "template execution timed out after 5s"}}`,
		"undefined limit alike": `{{template "rendered output exceeds maximum limit of 1 bytes"}}`,
	}
	for name, tmpl := range ordinary {
		t.Run(name, func(t *testing.T) {
			_, _, err := webhook.RenderPreview(tmpl, msg)
			require.Error(t, err)
			_, ok := templateLimitKindOf(err)
			assert.False(t, ok, "reported as a limit: %v", err)
		})
	}

	remote := []error{
		errors.New("provider returned status 400: template execution timed out"),
		errors.New("failed to send webhook: provider returned status 400: template execution timed out after 5s"),
		errors.New("failed to send webhook: provider returned status 400: failed to execute template: rendered output exceeds maximum limit of 1048576 bytes"),
		errors.New("template execution timed out"),
		errors.New("failed to execute template: template execution exceeds maximum of 100000 steps extra"),
	}
	for _, err := range remote {
		_, ok := templateLimitKindOf(err)
		assert.False(t, ok, "remote or unanchored text reported as a limit: %v", err)
	}
	assert.False(t, IsTemplateLimitError(nil))
	assert.True(t, IsTemplateLimitError(ErrCustomTemplateTooLarge))
}

// TestGuardedTemplateSender_OverLimitIsRefusedBeforeSend checks that a send-time refusal for a limit is reported
// with its own sentinel, and that nothing is handed to the inner sender.
func TestGuardedTemplateSender_OverLimitIsRefusedBeforeSend(t *testing.T) {
	inner := &countingSender{}
	guard := guardedTemplateSender{inner: inner, template: overLimitTemplate, validate: validatePingletPayload}
	err := guard.Send(context.Background(), notify.Message{Title: "Alert", Body: "Body", EventType: "test"})
	assert.ErrorIs(t, err, ErrCustomTemplateTooLarge)
	assert.NotErrorIs(t, err, ErrCustomTemplatePayloadRefused)
	assert.Equal(t, 0, inner.calls)
}

// TestLogNotifySendFailure_ReasonsForLimitsAndEndedSends checks the fixed log reasons: a limit refusal has its own
// reason, and a send that ended with its context is logged with its error and no template reason.
func TestLogNotifySendFailure_ReasonsForLimitsAndEndedSends(t *testing.T) {
	provider := models.NotificationProvider{Name: "limits", Type: "webhook", Template: "custom", Config: `{{range`}
	msg := notify.Message{Title: "T", Body: "B", EventType: "test"}

	capture := func(err error) string {
		buf := &bytes.Buffer{}
		logger.Init(true, buf)
		t.Cleanup(func() { logger.Init(false, io.Discard) })
		logNotifySendFailure(provider, msg, err)
		return buf.String()
	}

	assert.Contains(t, capture(ErrCustomTemplateTooLarge), "template is over a rendering limit")
	ended := capture(context.Canceled)
	assert.NotContains(t, ended, "reason=")
	assert.Contains(t, ended, "context canceled")
}

// TestWebPushOutcome_TemplateLimitIsNotRecorded checks that a template over a rendering limit, which can appear on a
// device even though the up-front check passed, is not recorded against the device.
func TestWebPushOutcome_TemplateLimitIsNotRecorded(t *testing.T) {
	sub := models.WebPushSubscription{ID: "sub-1", FailureCount: 3}
	live := context.Background()

	limited := webPushOutcomeFor(sub, ErrCustomTemplateTooLarge, live, live, false)
	assert.False(t, limited.record, "a template limit was recorded against a device")
	assert.ErrorIs(t, limited.err, ErrCustomTemplateTooLarge)

	ordinary := webPushOutcomeFor(sub, errors.New("push service answered 500"), live, live, false)
	assert.True(t, ordinary.record, "an ordinary device failure was not recorded")
}

// TestWebPush_OverLimitTemplateDoesNotCountAgainstDevices checks that a template over a rendering limit is refused
// before any device is reached: the test send answers on the template field, and a real dispatch counts no failure
// against the subscription.
func TestWebPush_OverLimitTemplateDoesNotCountAgainstDevices(t *testing.T) {
	db, provider, sub, rt := setupTemplateFailingWebPush(t, overLimitTemplate)
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	err := svc.TestWebPushProvider(context.Background(), provider, "u1")
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
	requireSubscriptionUntouched(t, db, sub, rt)

	svc.dispatchWebPushViaNotify(context.Background(), provider, "test", "Title", "Message", nil)
	requireSubscriptionUntouched(t, db, sub, rt)
}
