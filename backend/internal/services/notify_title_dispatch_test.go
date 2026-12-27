package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/styxworks/charon/backend/internal/models"
)

// titleDispatchCase is one provider row whose text field carries the title on Discord, Slack and Telegram.
type titleDispatchCase struct {
	name      string
	provider  models.NotificationProvider
	textField string
}

func titleDispatchProviders(template, customTemplate string) []titleDispatchCase {
	base := func(p models.NotificationProvider) models.NotificationProvider {
		p.Template = template
		p.Config = customTemplate
		return p
	}
	return []titleDispatchCase{
		{
			name:      "discord",
			provider:  base(models.NotificationProvider{Type: "discord", URL: "https://discord.com/api/webhooks/123456/abcdef"}),
			textField: "content",
		},
		{
			name:      "slack",
			provider:  base(models.NotificationProvider{Type: "slack", URL: "unused-placeholder", LegacyToken: "https://hooks.slack.com/services/T000/B000/xxxxxxxxxxxxxxxxxxxxxxxx"}), //nolint:gosec // G101: test fixture placeholder token
			textField: "text",
		},
		{
			name:      "telegram",
			provider:  base(models.NotificationProvider{Type: "telegram", URL: "-100123", LegacyToken: "123456:test-bot-token"}), //nolint:gosec // G101: test fixture placeholder token
			textField: "text",
		},
	}
}

// dispatchTitleCase sends one title and message through Charon's own dispatch and returns the JSON body
// the provider put on the wire.
func dispatchTitleCase(t *testing.T, provider models.NotificationProvider, title, message string) map[string]any {
	t.Helper()
	w, rt := newCapturingWrapper()
	svc := NewNotificationService(nil, nil, WithNotifyTransportWrapper(w))

	svc.dispatchViaNotify(context.Background(), provider, "test", title, message, nil)

	req, body := rt.last()
	if req == nil {
		t.Fatalf("%s: expected a dispatched request", provider.Type)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("%s: invalid JSON payload: %v", provider.Type, err)
	}
	return payload
}

// TestDispatchShowsTitleOnceOnTitlelessServices checks that Discord, Slack and Telegram each send the title
// exactly once, on the first line, for the minimal and detailed templates. Charon must not add it as well.
func TestDispatchShowsTitleOnceOnTitlelessServices(t *testing.T) {
	const title = "Backup finished"
	const message = "Two hosts were saved."

	for _, template := range []string{"minimal", "detailed"} {
		for _, tc := range titleDispatchProviders(template, "") {
			t.Run(template+"/"+tc.name, func(t *testing.T) {
				payload := dispatchTitleCase(t, tc.provider, title, message)

				text, _ := payload[tc.textField].(string)
				if want := title + "\n" + message; text != want {
					t.Fatalf("%s = %q, want %q", tc.textField, text, want)
				}
				if n := strings.Count(text, title); n != 1 {
					t.Fatalf("title appears %d times in %s, want once", n, tc.textField)
				}
			})
		}
	}
}

// TestDispatchCustomTemplateWithOwnTextIsUnchanged checks that a custom template that writes its own text
// field is sent as written: no title is added to it.
func TestDispatchCustomTemplateWithOwnTextIsUnchanged(t *testing.T) {
	cases := map[string]string{
		"discord":  `{"content": "custom: {{.Message}}"}`,
		"slack":    `{"text": "custom: {{.Message}}"}`,
		"telegram": `{"text": "custom: {{.Message}}"}`,
	}

	for _, tc := range titleDispatchProviders("custom", "") {
		template := cases[tc.name]
		t.Run(tc.name, func(t *testing.T) {
			provider := tc.provider
			provider.Config = template

			payload := dispatchTitleCase(t, provider, "Backup finished", "Two hosts were saved.")

			text, _ := payload[tc.textField].(string)
			if want := "custom: Two hosts were saved."; text != want {
				t.Fatalf("%s = %q, want %q", tc.textField, text, want)
			}
		})
	}
}
