package services

import (
	"context"
	"testing"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// Rows written by an earlier version hold any selector: blank, mixed case, an unknown word, or the ID of a saved
// template that may be gone. Each one still sends, with the text its selector means now, and still saves when it is
// renamed with its stored template values sent back as they are.
func TestUpgradedProviderRows_KeepSendingAndSaving(t *testing.T) {
	const inlineText = `{"text": {{toJSON .Message}}, "origin": "inline-marker"}`
	const missingID = "0d9f6c1b-8a57-4f0e-8b1c-6f7a2d3e4b5c"

	cases := []struct {
		name       string
		selector   string
		text       string
		wantOrigin string // the "origin" value of the sent body; blank when a built-in layout is sent
		wantField  string // a field only the expected built-in layout has
	}{
		{"blank without text", "", "", "", "message"},
		{"blank with text", "", inlineText, "inline-marker", ""},
		{"minimal keeps ignoring stored text", "minimal", inlineText, "", "message"},
		{"mixed-case detailed", " Detailed ", "", "", "service_count"},
		{"mixed-case custom", "CUSTOM", inlineText, "inline-marker", ""},
		{"custom without text", "custom", "", "", "message"},
		{"unknown word without text", "bogus", "", "", "message"},
		{"unknown word with text", "bogus", inlineText, "inline-marker", ""},
		{"saved template with old stored text", savedTemplateID, inlineText, "saved-marker", ""},
		{"deleted saved template with old stored text", missingID, inlineText, "", "message"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, rt := savedTemplateSendService(t, `{"text": {{toJSON .Message}}, "origin": "saved-marker"}`)
			hook := logtest.NewLocal(logger.Log().Logger)
			defer hook.Reset()
			row := models.NotificationProvider{ID: "p-old", Name: "old row", Type: "webhook", URL: probeSafeURL, Enabled: true}
			require.NoError(t, db.Create(&row).Error)
			// Written straight to the row, because the column default would replace a blank selector on create.
			require.NoError(t, db.Model(&row).Updates(map[string]any{"template": tc.selector, "config": tc.text}).Error)
			var stored models.NotificationProvider
			require.NoError(t, db.First(&stored, "id = ?", "p-old").Error)
			require.Equal(t, tc.selector, stored.Template)

			svc.dispatchViaNotify(context.Background(), stored, "uptime", "Title", "It's \"down\"\nnow", nil)

			body := lastAppriseBody(t, rt)
			if tc.wantOrigin != "" {
				assert.Equal(t, tc.wantOrigin, body["origin"])
				assert.Equal(t, "It's \"down\"\nnow", body["text"])
			} else {
				assert.NotContains(t, body, "origin")
				assert.Contains(t, body, tc.wantField)
			}
			for _, entry := range hook.AllEntries() {
				line, err := entry.String()
				require.NoError(t, err)
				assert.NotContains(t, line, "marker", "no template text reaches the log")
			}

			rename := stored
			rename.Name = "renamed"
			require.NoError(t, svc.UpdateProvider(&rename))
			require.NoError(t, db.First(&stored, "id = ?", "p-old").Error)
			assert.Equal(t, "renamed", stored.Name)
			assert.Equal(t, tc.text, stored.Config, "a rename keeps the stored text")
		})
	}
}
