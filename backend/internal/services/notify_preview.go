package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
)

// ErrPreviewUnavailable is returned for a provider type that has no JSON body to preview (email).
var ErrPreviewUnavailable = errors.New("provider type has no JSON body to preview")

// previewWebhookType is the type a preview renders as when the type has no body of its own: a blank type (a
// saved-template preview) and Web Push, whose real body is encrypted.
const previewWebhookType = "webhook"

// previewPlaceholders are the fixed destinations and credentials a preview sends to. They never come from a stored
// row, so a preview reads no credential and never names a real server. The ntfy destination ends in a topic, as a
// real one must.
var previewPlaceholders = map[string]struct{ URL, Key string }{
	"discord":  {URL: "https://discord.com/api/webhooks/1000000000000000000/preview", Key: ""},
	"slack":    {URL: "", Key: "https://hooks.slack.com/services/T0000000000/B0000000000/preview"},
	"gotify":   {URL: "https://gotify.example", Key: "preview-token"},
	"pushover": {URL: "preview-user-key", Key: "preview-api-token"},
	"ntfy":     {URL: "https://ntfy.example/my-topic", Key: "preview-token"},
	"telegram": {URL: "1000000", Key: "1000000:preview-token"},
	"webhook":  {URL: "https://webhook.example/preview", Key: ""},
}

// previewProviderFor returns the copy of p that a preview sends: the type it renders as, the placeholder destination
// and credential for that type, and the stored selector and custom text unchanged.
func previewProviderFor(p models.NotificationProvider) models.NotificationProvider {
	providerType := normalizeProviderType(p.Type)
	if providerType == "" || providerType == "generic" || providerType == "webpush" {
		providerType = previewWebhookType
	}
	placeholder, ok := previewPlaceholders[providerType]
	if !ok {
		placeholder = previewPlaceholders[previewWebhookType]
	}
	p.Type = providerType
	p.URL = placeholder.URL
	p.Token = placeholder.Key
	p.TokenEnc = ""
	p.LegacyToken = ""
	p.OpenedSettings = nil
	return p
}

// previewProviderForForm is previewProviderFor for the preview endpoints. An ntfy preview keeps the URL typed in the
// form when one is entered (E8.2), so its topic, and any problem with it, match a real send. The URL is never dialled:
// the preview transport captures the request. Every other type, and a blank ntfy URL, keep the placeholder.
func previewProviderForForm(p models.NotificationProvider) models.NotificationProvider {
	preview := previewProviderFor(p)
	if address := requestAddress(p); preview.Type == "ntfy" && address != "" {
		preview.URL = address
	}
	return preview
}

// previewCapture is the HTTP round tripper of a preview. It keeps the body and content type the sender posts and
// answers 200 without dialling anything, so a preview makes no network request.
type previewCapture struct {
	body        []byte
	contentType string
}

func (c *previewCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	c.contentType = req.Header.Get("Content-Type")
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read preview body: %w", err)
		}
		c.body = raw
	}
	return &http.Response{
		Status:     "200 OK",
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}, nil
}

// newPreviewCaptureWrapper returns a transport whose requests are captured instead of sent, and the capture that holds
// the body of the last request. Its URL check accepts any address, so a placeholder destination needs no lookup.
func newPreviewCaptureWrapper() (*transport.Wrapper, *previewCapture) {
	capture := &previewCapture{}
	w := transport.NewWrapper(
		transport.WithClientFactory(func(bool, int) *http.Client {
			return &http.Client{Transport: capture}
		}),
		transport.WithURLValidator(func(rawURL string, _ bool) (string, error) {
			return rawURL, nil
		}),
	)
	return w, capture
}

// renderPreviewBody sends msg through the real sender for p and returns the body that send posts. The transport is
// the capturing one, so the body is exactly what a real send builds, and nothing leaves the process.
func renderPreviewBody(p models.NotificationProvider, msg notify.Message) (string, error) {
	body, _, err := renderPreviewPost(p, msg)
	return body, err
}

// renderPreviewPost is renderPreviewBody that also returns the content type of the post, which tells a JSON body from
// a plain-text one.
func renderPreviewPost(p models.NotificationProvider, msg notify.Message) (body, contentType string, err error) {
	w, capture := newPreviewCaptureWrapper()
	sender, err := buildNotifySender(p, w)
	if err != nil {
		return "", "", err
	}
	if err := sender.Send(context.Background(), msg); err != nil {
		return "", "", err
	}
	if capture.body == nil {
		return "", "", errors.New("preview send posted no body")
	}
	return string(capture.body), capture.contentType, nil
}

// renderJSONPreview is the RenderTemplate path for every JSON provider type except Pinglet and Apprise. The result is
// the body a real send posts for p with the sample data in data. An ntfy message too long for its JSON endpoint is
// posted as plain text, so it is returned as that text with no parsed value (E8.2).
func renderJSONPreview(p models.NotificationProvider, data map[string]any) (resp string, parsed any, err error) {
	preview := previewProviderForForm(p)
	resp, contentType, err := renderPreviewPost(preview, previewMessageFor(preview.Type, data))
	if err != nil {
		return "", nil, fmt.Errorf("render %s preview: %w", preview.Type, err)
	}
	if strings.HasPrefix(contentType, "text/plain") {
		return resp, nil, nil
	}
	if err = json.Unmarshal([]byte(resp), &parsed); err != nil {
		return resp, nil, fmt.Errorf("parse rendered preview: %w", err)
	}
	return resp, parsed, nil
}

// PreviewSampleData fills in the sample event that a notification preview renders, for both preview endpoints. Services
// is a list of monitorDownInfo, the shape a real service-down send passes, so a template that ranges over the services
// and reads their names renders in the preview as it does for a real event. Values already in data are kept.
func PreviewSampleData(data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	services := []monitorDownInfo{
		{ID: "preview-1", Name: "preview-service", URL: "https://example.invalid/preview", Message: "Preview Message", PreviousUptime: "99%"},
	}
	defaults := map[string]any{
		"Title":        "Preview Title",
		"Message":      "Preview Message",
		"HostName":     "preview-host",
		"HostIP":       "192.0.2.10",
		"ServiceCount": len(services),
		"Services":     services,
	}
	for key, value := range defaults {
		if _, ok := data[key]; !ok {
			data[key] = value
		}
	}
	data["EventType"] = "preview"
	return data
}
