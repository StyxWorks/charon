package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// pingletDocsServiceNamesTemplate is the custom Pinglet example from the notifications guide, verbatim. The guide
// tells Pinglet users to read the service names through ServiceNames, so this must stay accepted and sent.
const pingletDocsServiceNamesTemplate = `{"message": {{toJSON .Message}}, "data": {"services": {{toJSON (index .Data "ServiceNames")}}}}`

// pingletRangeTemplate loops over the services the way a JSON template does for other providers. Pinglet's data has
// no list, so the loop renders nothing, and the template must still pass the check and send.
const pingletRangeTemplate = `{"message": {{toJSON .Message}}{{range (index .Data "Services")}}, "x": {{toJSON .Name}}{{end}}}`

// uptimeDownData is the data a real service-down alert carries: the service list is []monitorDownInfo.
func uptimeDownData() map[string]any {
	return map[string]any{
		"HostName":     "web-1",
		"HostIP":       "10.0.0.5",
		"ServiceCount": 2,
		"Services": []monitorDownInfo{
			{ID: "1", Name: "Web", URL: "https://web.example.test", Message: "down", PreviousUptime: "99%"},
			{ID: "2", Name: "API", URL: "https://api.example.test", Message: "down", PreviousUptime: "98%"},
		},
	}
}

// pingletUptimeService returns a service whose Pinglet sends reach a capture server, and the provider to send through.
// The key is stored sealed, as a saved provider holds it, because dispatch opens the stored credential.
func pingletUptimeService(t *testing.T, template, config string) (*NotificationService, *pingletCapture, models.NotificationProvider) {
	t.Helper()
	srv, capture := newPingletCaptureServer(t)
	svc := NewNotificationService(setupNotificationTestDB(t), nil,
		WithSecretCipher(storedSecretCipher(t)), WithNotifyTransportWrapper(newPingletTestWrapper(srv.Client())))
	cfg := pingletServiceConfig{Namespace: "acme", Topic: "alerts", BaseURL: srv.URL}
	provider := newPingletDispatchProvider(t, cfg, template, config)

	sealed, err := sealValue(svc.secrets, provider.Token)
	require.NoError(t, err)
	provider.Token = ""
	provider.TokenEnc, provider.TokenKeyVersion, provider.LegacyToken = sealed.Cipher, sealed.Version, sealed.Legacy
	return svc, capture, provider
}

func TestPingletServiceNames_RangeTemplatePassesCheckAndSendsUptimeAlert(t *testing.T) {
	svc, capture, provider := pingletUptimeService(t, "custom", pingletRangeTemplate)

	require.NoError(t, svc.CheckProviderTemplate(provider), "a range over the services is accepted, as it was before the list was joined")

	svc.dispatchViaNotify(context.Background(), provider, "uptime_down", "Web is down", "Web is down", uptimeDownData())

	require.Equal(t, 1, capture.count(), "the real uptime-shaped alert is sent")
	assert.Equal(t, "Web is down", capture.parsedBody(t)["message"])
}

func TestPingletServiceNames_DetailedIncludesTheNames(t *testing.T) {
	svc, capture, provider := pingletUptimeService(t, "detailed", "")

	svc.dispatchViaNotify(context.Background(), provider, "uptime_down", "Down", "Down", uptimeDownData())

	require.Equal(t, 1, capture.count())
	data, ok := capture.parsedBody(t)["data"].(map[string]any)
	require.True(t, ok, "Detailed sends the data object")
	assert.Equal(t, "Web, API", data["ServiceNames"])
	assert.NotContains(t, data, "Services", "the list itself is not sent to Pinglet")
}

func TestPingletServiceNames_DocsExampleIsAcceptedAndSendsTheNames(t *testing.T) {
	svc, capture, provider := pingletUptimeService(t, "custom", pingletDocsServiceNamesTemplate)

	require.NoError(t, svc.CheckProviderTemplate(provider), "the guide's example passes the save check")

	svc.dispatchViaNotify(context.Background(), provider, "uptime_down", "Down", "Down", uptimeDownData())

	require.Equal(t, 1, capture.count())
	data, ok := capture.parsedBody(t)["data"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Web, API", data["services"])
}

func TestPingletServiceNames_DocsExampleRendersNullWithoutServices(t *testing.T) {
	svc, capture, provider := pingletUptimeService(t, "custom", pingletDocsServiceNamesTemplate)

	svc.dispatchViaNotify(context.Background(), provider, "test", "T", "M", nil)

	require.Equal(t, 1, capture.count(), "an event without services still sends valid JSON")
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(capture.body, &raw))
	assert.JSONEq(t, `{"services": null}`, string(raw["data"]))
}
