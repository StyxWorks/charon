package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// destinationRefusalBody decodes an error response and returns its message and field.
func destinationRefusalBody(t *testing.T, body []byte) (message, field string) {
	t.Helper()
	var decoded struct {
		Error string `json:"error"`
		Field string `json:"field"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	return decoded.Error, decoded.Field
}

// The save-time address check answers 400 with field "url" for the three address-based types. These cases are
// refused before any DNS lookup, so they need no network.
func TestNotificationProviderHandler_CreateRefusesBadDestinationURL(t *testing.T) {
	tests := []struct {
		name         string
		providerType string
		url          string
		messageHas   string
	}{
		{name: "webhook blank", providerType: "webhook", url: "   ", messageHas: "Enter the server URL"},
		{name: "gotify blank", providerType: "gotify", url: "", messageHas: "Enter the server URL"},
		{name: "ntfy blank", providerType: "ntfy", url: "", messageHas: "Enter the server URL"},
		{name: "webhook token query", providerType: "webhook", url: "https://203.0.113.10/hook?token=abc", messageHas: "query"},
		{name: "gotify auth query", providerType: "gotify", url: "https://203.0.113.10/msg?auth=abc", messageHas: "query"},
		{name: "ntfy apikey query", providerType: "ntfy", url: "https://203.0.113.10/topic?apikey=abc", messageHas: "query"},
		{name: "webhook api_key query", providerType: "webhook", url: "https://203.0.113.10/hook?api_key=abc", messageHas: "query"},
		{name: "webhook fragment", providerType: "webhook", url: "https://203.0.113.10/hook#section", messageHas: "fragment"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newProviderValidationRouter(t)
			w := sendProviderJSON(t, r, http.MethodPost, "/api/v1/notifications/providers", map[string]any{
				"name": "dest", "type": tt.providerType, "url": tt.url,
			})

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			message, field := destinationRefusalBody(t, w.Body.Bytes())
			assert.Equal(t, "url", field)
			assert.Contains(t, message, tt.messageHas)
		})
	}
}

// An unresolvable hostname is refused on create. The .invalid TLD never resolves, so no lookup succeeds.
func TestNotificationProviderHandler_CreateRefusesUnresolvableDestination(t *testing.T) {
	r := newProviderValidationRouter(t)
	w := sendProviderJSON(t, r, http.MethodPost, "/api/v1/notifications/providers", map[string]any{
		"name": "dest", "type": "webhook", "url": "https://charon-destination.invalid/hook",
	})

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	message, field := destinationRefusalBody(t, w.Body.Bytes())
	assert.Equal(t, "url", field)
	assert.Equal(t, "Server URL could not be resolved or is not allowed", message)
}
