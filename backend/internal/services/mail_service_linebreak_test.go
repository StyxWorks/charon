package services

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// emailMessageTemplates are the branded templates that render a notification's message.
var emailMessageTemplates = []string{
	"email_security_alert.html",
	"email_ssl_event.html",
	"email_system_event.html",
	"email_uptime_event.html",
}

// TestRenderNotificationEmail_MessageLineBreaksBecomeBR checks that every message template turns the line
// breaks of a multi-line message into <br>, because the SMTP path strips raw newlines from the finished HTML.
func TestRenderNotificationEmail_MessageLineBreaksBecomeBR(t *testing.T) {
	ms := NewMailService(nil)
	for _, name := range emailMessageTemplates {
		t.Run(name, func(t *testing.T) {
			result, err := ms.RenderNotificationEmail(name, EmailTemplateData{Message: "first line\nsecond line"})
			require.NoError(t, err)
			assert.Contains(t, result, "first line<br>second line")
		})
	}
}

// TestRenderNotificationEmail_MessageMarkupStaysEscaped checks that markup in a multi-line message is shown as
// text, with the line breaks still turned into <br>.
func TestRenderNotificationEmail_MessageMarkupStaysEscaped(t *testing.T) {
	ms := NewMailService(nil)
	message := "<b>bold</b>\n<img src=x onerror=alert(1)>\r\n<script>bad()</script>"
	for _, name := range emailMessageTemplates {
		t.Run(name, func(t *testing.T) {
			result, err := ms.RenderNotificationEmail(name, EmailTemplateData{Message: message})
			require.NoError(t, err)
			assert.Contains(t, result, "&lt;b&gt;bold&lt;/b&gt;<br>&lt;img src=x onerror=alert(1)&gt;<br>&lt;script&gt;bad()&lt;/script&gt;")
			assert.NotContains(t, result, "<b>bold")
			assert.NotContains(t, result, "<img src")
			assert.NotContains(t, result, "<script>bad")
		})
	}
}

// TestRenderNotificationEmail_DotOnlyLineIsKept checks that a line holding only "." is rendered as that dot,
// with no dot added and no line break lost around it.
func TestRenderNotificationEmail_DotOnlyLineIsKept(t *testing.T) {
	ms := NewMailService(nil)
	result, err := ms.RenderNotificationEmail("email_system_event.html", EmailTemplateData{Message: "a\n.\nb"})
	require.NoError(t, err)
	assert.Contains(t, result, "a<br>.<br>b")
	assert.False(t, strings.Contains(result, "a<br>..<br>b"))
}
