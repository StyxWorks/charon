package services

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
)

// previewTestMessage is the message every preview-vs-send comparison sends. Its timestamp is fixed so a template
// that renders .Time gives the same body twice.
func previewTestMessage() notify.Message {
	return notify.Message{
		Title:     "Preview Title",
		Body:      "Preview Message",
		EventType: "preview",
		Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Data: map[string]any{
			"HostName":     "preview-host",
			"HostIP":       "192.0.2.10",
			"ServiceCount": 1,
			"Services":     "preview-service",
		},
	}
}

// redirectingTransport sends every request to target instead of its own host, so a real HTTP send with a
// placeholder destination reaches a local test server. Path and body are kept.
type redirectingTransport struct {
	target *url.URL
}

func (r redirectingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.Host = r.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// TestPreviewBody_EqualsTheBodyARealSendPosts sends the same message through a real HTTP client and a local server,
// with the placeholder destination of each JSON type, and compares the posted body with the preview.
func TestPreviewBody_EqualsTheBodyARealSendPosts(t *testing.T) {
	var (
		mu     sync.Mutex
		posted = map[string]string{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		posted[r.URL.Path] = string(raw)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	require.NoError(t, err)
	client := &http.Client{Transport: redirectingTransport{target: target}}

	for _, providerType := range []string{"discord", "slack", "gotify", "ntfy", "telegram", "pushover", "webhook"} {
		t.Run(providerType, func(t *testing.T) {
			provider := previewProviderFor(models.NotificationProvider{Type: providerType})
			msg := previewTestMessage()

			w := transport.NewWrapper(
				transport.WithClientFactory(func(bool, int) *http.Client { return client }),
				transport.WithURLValidator(func(rawURL string, _ bool) (string, error) { return rawURL, nil }),
			)
			sender, err := buildNotifySender(provider, w)
			require.NoError(t, err)
			require.NoError(t, sender.Send(context.Background(), msg))

			preview, err := renderPreviewBody(provider, msg)
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, posted)
			var sent string
			for _, body := range posted {
				sent = body
			}
			assert.Equal(t, sent, preview)
			posted = map[string]string{}
		})
	}
}

// A preview makes no request to the stored destination and reads no stored credential.
func TestRenderTemplate_PreviewMakesNoRequestAndReadsNoCredential(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	s := NewNotificationService(setupNotificationTestDB(t), nil)
	provider := models.NotificationProvider{
		Type:        "gotify",
		URL:         srv.URL,
		Token:       "",
		LegacyToken: "stored-secret-value", // #nosec G101 -- test fixture, never a real credential
		TokenEnc:    "not-a-valid-ciphertext",
	}
	body, _, err := s.RenderTemplate(provider, map[string]any{"Message": "M"})
	require.NoError(t, err)
	assert.Equal(t, int32(0), hits.Load(), "the stored destination is never contacted")
	assert.NotContains(t, body, "stored-secret-value", "the stored credential is never read")
}

// Email has no JSON body, so the preview refuses it.
func TestRenderTemplate_EmailHasNoPreview(t *testing.T) {
	s := NewNotificationService(setupNotificationTestDB(t), nil)
	_, _, err := s.RenderTemplate(models.NotificationProvider{Type: "email"}, map[string]any{})
	assert.ErrorIs(t, err, ErrPreviewUnavailable)
}

// A blank type and Web Push both preview as webhook.
func TestRenderTemplate_BlankAndWebPushPreviewAsWebhook(t *testing.T) {
	s := NewNotificationService(setupNotificationTestDB(t), nil)
	data := map[string]any{"Message": "M", "Title": "T"}
	want, _, err := s.RenderTemplate(models.NotificationProvider{Type: "webhook", Template: "minimal"}, data)
	require.NoError(t, err)

	for _, providerType := range []string{"", "webpush"} {
		got, _, err := s.RenderTemplate(models.NotificationProvider{Type: providerType, Template: "minimal"}, data)
		require.NoError(t, err, providerType)
		assert.Equal(t, want, got, providerType)
	}
}

// A custom template is previewed as the body Hermes builds from it, and an invalid one is an error.
func TestRenderTemplate_CustomTemplatePreviewUsesTheSender(t *testing.T) {
	s := NewNotificationService(setupNotificationTestDB(t), nil)
	body, parsed, err := s.RenderTemplate(models.NotificationProvider{Type: "webhook", Template: "custom", Config: `{"text": {{toJSON .Message}}}`}, map[string]any{"Message": "hello"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"hello"}`, body)
	assert.Equal(t, map[string]any{"text": "hello"}, parsed)

	_, _, err = s.RenderTemplate(models.NotificationProvider{Type: "webhook", Template: "custom", Config: `{"text": {{toJSON .Message}`}, map[string]any{"Message": "hello"})
	assert.Error(t, err)
}
