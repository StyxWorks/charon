package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationProviderHandler_UpdateChangedServerOriginNeedsTokenAgain(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy"} {
		t.Run(providerType, func(t *testing.T) {
			r, _ := setupPingletProviderRouter(t)
			id := createClearTokenProvider(t, r, tokenOptionalBody(providerType))

			moved := tokenOptionalBody(providerType)
			moved["url"] = movedTokenOptionalURL(providerType)
			moved["token"] = ""
			w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, moved)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			body := decodeBody(t, w)
			assert.Equal(t, "PROVIDER_VALIDATION_FAILED", body["code"])
			assert.Equal(t, "token", body["field"])
			assert.NotContains(t, w.Body.String(), clearTokenTestCredential)

			moved["token"] = "replacement-token"
			w = performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, moved)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, true, decodeBody(t, w)["has_token"])
		})
	}
}
