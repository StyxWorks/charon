package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
)

// ntfyTestHost is the ntfy server the tests address. It is never dialled: the sender's capturing transport answers.
const ntfyTestHost = "https://ntfy.example"

// newRecordingNtfyWrapper returns a capturing wrapper and the URLs its address check was asked about, in order. No
// request leaves the process and no name is resolved.
func newRecordingNtfyWrapper() (*transport.Wrapper, *capturingRoundTripper, *[]string) {
	rt := &capturingRoundTripper{}
	var checked []string
	w := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client { return &http.Client{Transport: rt} }),
		transport.WithURLValidator(func(rawURL string, _ bool) (string, error) {
			checked = append(checked, rawURL)
			return rawURL, nil
		}),
	)
	return w, rt, &checked
}

// sendNtfyProvider sends msg through the sender Charon builds for provider.
func sendNtfyProvider(t *testing.T, provider models.NotificationProvider, msg notify.Message) (*capturingRoundTripper, []string, error) {
	t.Helper()
	w, rt, checked := newRecordingNtfyWrapper()
	sender, err := buildNotifySender(provider, w)
	require.NoError(t, err)
	err = sender.Send(context.Background(), msg)
	return rt, *checked, err
}

// ntfyJSONPayload decodes the JSON body of the last request in rt.
func ntfyJSONPayload(t *testing.T, rt *capturingRoundTripper) map[string]any {
	t.Helper()
	_, body := rt.last()
	var payload map[string]any
	require.NoError(t, json.Unmarshal(body, &payload))
	return payload
}

// E8.1: JSON goes to the server root with the topic in the body, and title and message are kept.
func TestNtfySend_PostsJSONToServerRootWithTopic(t *testing.T) {
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/my-topic", Token: "ntfy-token", Template: "minimal"}
	rt, checked, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.NoError(t, err)

	req, _ := rt.last()
	require.NotNil(t, req)
	assert.Equal(t, ntfyTestHost+"/", req.URL.String())
	assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
	assert.Equal(t, "Bearer ntfy-token", req.Header.Get("Authorization"))
	payload := ntfyJSONPayload(t, rt)
	assert.Equal(t, "my-topic", payload["topic"])
	assert.Equal(t, "Alert", payload["title"])
	assert.Equal(t, "Body text", payload["message"])
	require.NotEmpty(t, checked)
	assert.Equal(t, ntfyTestHost+"/", checked[0], "the address check sees the server URL")
}

// E8.1: a sub-path server keeps its sub-path, and the topic is the last segment only.
func TestNtfySend_SubPathServerKeepsSubPath(t *testing.T) {
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/ntfy/my-topic", Template: "minimal"}
	rt, _, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.NoError(t, err)

	req, _ := rt.last()
	require.NotNil(t, req)
	assert.Equal(t, ntfyTestHost+"/ntfy/", req.URL.String())
	assert.Equal(t, "my-topic", ntfyJSONPayload(t, rt)["topic"])
}

// E8.1: a root URL takes its topic from the template when the template sets one.
func TestNtfySend_TemplateTopicWithRootURL(t *testing.T) {
	const template = `{"topic": "alerts", "message": {{toJSON .Message}}}`
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/", Template: "custom", Config: template}
	rt, _, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.NoError(t, err)

	req, _ := rt.last()
	require.NotNil(t, req)
	assert.Equal(t, ntfyTestHost+"/", req.URL.String())
	assert.Equal(t, "alerts", ntfyJSONPayload(t, rt)["topic"])
}

// E8.1: a topic in the URL wins over one the template sets.
func TestNtfySend_URLTopicWinsOverTemplateTopic(t *testing.T) {
	const template = `{"topic": "template-topic", "message": {{toJSON .Message}}}`
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/url-topic", Template: "custom", Config: template}
	rt, _, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.NoError(t, err)

	assert.Equal(t, "url-topic", ntfyJSONPayload(t, rt)["topic"])
}

// E8.1: a URL with no topic and a template with none is never sent.
func TestNtfySend_NoTopicIsNeverSent(t *testing.T) {
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/", Template: "minimal"}
	rt, _, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.Error(t, err)
	assert.Empty(t, rt.requests)
}

// E8.1: a topic that is not a valid ntfy topic name is never sent.
func TestNtfySend_InvalidTopicIsNeverSent(t *testing.T) {
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/bad.topic", Template: "minimal"}
	rt, _, err := sendNtfyProvider(t, provider, notify.Message{Title: "Alert", Body: "Body text", EventType: "test"})
	require.Error(t, err)
	assert.Empty(t, rt.requests)
}

// E8.1: a message over ntfy's JSON limit is posted as plain text to the topic URL, with the other fields as query
// parameters and the token header, and both URLs are checked by the address policy.
func TestNtfySend_OversizeMessageIsSentAsTextToTopicURL(t *testing.T) {
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/my-topic", Token: "ntfy-token", Template: "minimal"}
	long := strings.Repeat("a", 5000)
	rt, checked, err := sendNtfyProvider(t, provider, notify.Message{Title: "Big", Body: long, EventType: "test"})
	require.NoError(t, err)

	req, body := rt.last()
	require.NotNil(t, req)
	assert.Equal(t, "/my-topic", req.URL.Path)
	assert.Equal(t, "Big", req.URL.Query().Get("x-title"))
	assert.Equal(t, "text/plain; charset=utf-8", req.Header.Get("Content-Type"))
	assert.Equal(t, "Bearer ntfy-token", req.Header.Get("Authorization"))
	assert.Equal(t, long, string(body))
	require.NotEmpty(t, checked)
	assert.Contains(t, checked[0], ntfyTestHost+"/my-topic", "the address check sees the topic URL")
}

// E8.1 (validation): a custom template whose message is not a string is refused on save.
func TestNtfyTemplate_NonStringMessageRefusedOnSave(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	for _, config := range []string{`{"message": 5}`, `{"message": {"text": "x"}}`} {
		provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/my-topic", Template: "custom", Config: config}
		assert.Error(t, svc.CheckProviderTemplate(provider), config)
	}
}

// E8.1 (validation): the built-in and custom templates pass the save check against the placeholder destination,
// which ends in a topic, so the bump does not refuse them.
func TestNtfyTemplate_BuiltInAndCustomPassSaveCheck(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	for _, tt := range []struct{ template, config string }{
		{"minimal", ""},
		{"detailed", ""},
		{"custom", `{"title": {{toJSON .Title}}, "message": {{toJSON .Message}}}`},
	} {
		provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/my-topic", Template: tt.template, Config: tt.config}
		assert.NoError(t, svc.CheckProviderTemplate(provider), tt.template)
	}
}

// E8.2: the preview posts to the topic in the form's URL, so its topic matches a real send.
func TestNtfyPreview_UsesTheFormURLTopic(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/form-topic", Template: "minimal"}

	_, parsed, err := svc.RenderTemplate(provider, PreviewSampleData(nil))
	require.NoError(t, err)
	payload, ok := parsed.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "form-topic", payload["topic"])
}

// E8.2: a form URL with no topic gives the error a real send gives, not a preview of a topic that is not there.
func TestNtfyPreview_RefusesTheFormURLWithoutTopic(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/", Template: "minimal"}

	_, _, err := svc.RenderTemplate(provider, PreviewSampleData(nil))
	require.Error(t, err)
}

// E8.2: a message sent as plain text is previewed as that text.
func TestNtfyPreview_LongMessageIsShownAsText(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/form-topic", Template: "minimal"}
	long := strings.Repeat("m", 5000)

	rendered, _, err := svc.RenderTemplate(provider, PreviewSampleData(map[string]any{"Message": long}))
	require.NoError(t, err)
	assert.Equal(t, long, rendered)
}

// E8.2: a blank URL in the form keeps the placeholder destination, as before.
func TestNtfyPreview_BlankFormURLUsesPlaceholderTopic(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{Type: "ntfy", Template: "minimal"}

	_, parsed, err := svc.RenderTemplate(provider, PreviewSampleData(nil))
	require.NoError(t, err)
	payload, ok := parsed.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "my-topic", payload["topic"])
}

// sendNtfyTemplate sends msg through a real ntfy sender built with the given template selector and returns what the
// request carried: the URL, the query, the headers that matter and the body.
func sendNtfyTemplate(t *testing.T, selector string, msg notify.Message) (url, query, contentType, auth string, body []byte) {
	t.Helper()
	provider := models.NotificationProvider{Type: "ntfy", URL: ntfyTestHost + "/my-topic", Token: "ntfy-token", Template: selector}
	rt, _, err := sendNtfyProvider(t, provider, msg)
	require.NoError(t, err)
	req, body := rt.last()
	require.NotNil(t, req)
	return req.URL.String(), req.URL.RawQuery, req.Header.Get("Content-Type"), req.Header.Get("Authorization"), body
}

// requireSameNtfyRequest asserts detailed and minimal put the same request on the wire for msg.
func requireSameNtfyRequest(t *testing.T, msg notify.Message) {
	t.Helper()
	minURL, minQuery, minType, minAuth, minBody := sendNtfyTemplate(t, "minimal", msg)
	detURL, detQuery, detType, detAuth, detBody := sendNtfyTemplate(t, "detailed", msg)
	assert.Equal(t, minURL, detURL, "URL")
	assert.Equal(t, minQuery, detQuery, "query")
	assert.Equal(t, minType, detType, "Content-Type")
	assert.Equal(t, minAuth, detAuth, "Authorization")
	assert.Equal(t, string(minBody), string(detBody), "body")
}

// A whole-host uptime alert with many long monitor names and URLs, and the full event data, is sent identically for
// minimal and detailed. The message is over ntfy's JSON limit, so this also covers the plain-text route.
func TestNtfySend_DetailedSendsTheSameRequestAsMinimalForLargeAlert(t *testing.T) {
	var lines []string
	services := make([]map[string]any, 0, 60)
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("monitor-%02d-%s", i, strings.Repeat("long-name-", 8))
		u := fmt.Sprintf("https://svc%02d.example.invalid/%s", i, strings.Repeat("path/", 20))
		lines = append(lines, fmt.Sprintf("%s (%s) is down", name, u))
		services = append(services, map[string]any{"ID": fmt.Sprint(i), "Name": name, "URL": u, "Message": "down", "PreviousUptime": "99%"})
	}
	data := notifyMessageDataFor("ntfy", map[string]any{
		"HostName":     "web-host.example.invalid",
		"HostIP":       "192.0.2.10",
		"ServiceCount": len(services),
		"Services":     services,
	})
	_, _, contentType, _, _ := sendNtfyTemplate(t, "minimal", notify.Message{Title: "Uptime alert", Body: strings.Join(lines, "\n"), EventType: "uptime_down", Data: data})
	assert.Equal(t, "text/plain; charset=utf-8", contentType, "the large alert takes the plain-text route")
	requireSameNtfyRequest(t, notify.Message{Title: "Uptime alert", Body: strings.Join(lines, "\n"), EventType: "uptime_down", Data: data})
}

// An ordinary single-service alert is sent identically for minimal and detailed.
func TestNtfySend_DetailedSendsTheSameRequestAsMinimalForSingleService(t *testing.T) {
	data := notifyMessageDataFor("ntfy", map[string]any{
		"HostName":     "web-host",
		"HostIP":       "192.0.2.10",
		"ServiceCount": 1,
		"Services":     []map[string]any{{"ID": "1", "Name": "blog", "URL": "https://blog.example.invalid", "Message": "down", "PreviousUptime": "99%"}},
	})
	requireSameNtfyRequest(t, notify.Message{Title: "Service down", Body: "blog is down", EventType: "uptime_down", Data: data})
}
