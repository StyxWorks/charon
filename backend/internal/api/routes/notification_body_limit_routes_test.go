package routes

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
)

// oversizedNotificationBodyBytes is one byte over the small JSON body limit applied to the notification write routes.
const oversizedNotificationBodyBytes = 64<<10 + 1

// oversizedNotificationBody returns a JSON object of exactly size bytes whose only content is padding.
func oversizedNotificationBody(size int) string {
	const head, tail = `{"name":"big","pad":"`, `"}`
	return head + strings.Repeat("a", size-len(head)-len(tail)) + tail
}

// TestNotificationWriteRoutes_OversizedBodyIsRefused413 sends a body over the limit to every notification write route
// that reads JSON, through the real router. Each must answer 413 request_too_large.
func TestNotificationWriteRoutes_OversizedBodyIsRefused413(t *testing.T) {
	app := newThrottledApp(t, config.Config{})
	_, token := app.createUser(models.RoleAdmin)
	body := oversizedNotificationBody(oversizedNotificationBodyBytes)

	routes := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/notifications/provider-types/gotify"},
		{http.MethodPost, "/api/v1/notifications/providers"},
		{http.MethodPut, "/api/v1/notifications/providers/1"},
		{http.MethodPost, "/api/v1/notifications/providers/1/encryption/setup"},
		{http.MethodPost, "/api/v1/notifications/providers/1/encryption/reset-user"},
		{http.MethodPost, "/api/v1/notifications/providers/test"},
		{http.MethodPost, "/api/v1/notifications/providers/preview"},
		{http.MethodPost, "/api/v1/notifications/providers/webpush/provision"},
		{http.MethodPost, "/api/v1/notifications/providers/webpush/subscriptions"},
		{http.MethodPost, "/api/v1/notifications/external-templates"},
		{http.MethodPut, "/api/v1/notifications/external-templates/1"},
		{http.MethodPost, "/api/v1/notifications/external-templates/preview"},
	}
	for _, tc := range routes {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := app.do(tc.method, tc.path, token, body, nil)
			assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "request_too_large")
		})
	}
}

// TestNotificationProviderCreate_SmallBodyIsNotRefusedAsTooLarge checks the limit does not catch an ordinary body:
// a small create body reaches the handler and gets its own answer, not 413.
func TestNotificationProviderCreate_SmallBodyIsNotRefusedAsTooLarge(t *testing.T) {
	app := newThrottledApp(t, config.Config{})
	_, token := app.createUser(models.RoleAdmin)

	w := app.do(http.MethodPost, "/api/v1/notifications/providers", token, `{"name":"small"}`, nil)
	assert.NotEqual(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
}
