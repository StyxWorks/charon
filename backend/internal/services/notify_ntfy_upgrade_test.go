package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

// ntfy rows written by an earlier version are dispatched as they are stored: nothing is rewritten on upgrade. Each row
// that names a topic sends a titled alert to its server, and can still be renamed.
func TestUpgradedNtfyRows_KeepSendingAndSaving(t *testing.T) {
	const withActions = `{"topic": "alerts", "title": {{toJSON .Title}}, "message": {{toJSON .Message}}, "priority": 4, "actions": [{"action": "view"}], "data": {{toJSON .}}}`
	cases := []struct {
		name, url, selector, config string
		wantURL, wantTopic          string
		wantPriority                any
	}{
		{name: "blank selector", url: ntfySaveHost + "/my-topic", wantURL: ntfySaveHost + "/", wantTopic: "my-topic"},
		{name: "spaces around the URL", url: "  " + ntfySaveHost + "/my-topic ", selector: "minimal", wantURL: ntfySaveHost + "/", wantTopic: "my-topic"},
		{name: "detailed on a sub-path", url: ntfySaveHost + "/ntfy/my-topic", selector: "detailed", wantURL: ntfySaveHost + "/ntfy/", wantTopic: "my-topic"},
		{name: "publish option in the URL", url: ntfySaveHost + "/my-topic?priority=high", selector: "minimal", wantURL: ntfySaveHost + "/?priority=high", wantTopic: "my-topic"},
		{name: "message template in the URL", url: ntfySaveHost + "/my-topic?template=yes&m=%7B%7B.message%7D%7D", selector: "minimal", wantURL: ntfySaveHost + "/", wantTopic: "my-topic"},
		{name: "server root with the topic in the template", url: ntfySaveHost, selector: "custom", config: withActions, wantURL: ntfySaveHost + "/", wantTopic: "alerts", wantPriority: float64(4)},
		{name: "saved template", url: ntfySaveHost + "/my-topic", selector: savedTemplateID, wantURL: ntfySaveHost + "/", wantTopic: "my-topic", wantPriority: float64(5)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, rt := savedTemplateSendService(t, `{"title": {{toJSON .Title}}, "message": {{toJSON .Message}}, "priority": 5}`)
			row := models.NotificationProvider{ID: "p-old", Name: "old row", Type: "ntfy", URL: tc.url, Enabled: true}
			require.NoError(t, db.Create(&row).Error)
			// Written straight to the row, because the column default would replace a blank selector on create.
			require.NoError(t, db.Model(&row).Updates(map[string]any{"template": tc.selector, "config": tc.config}).Error)
			var stored models.NotificationProvider
			require.NoError(t, db.First(&stored, "id = ?", "p-old").Error)

			svc.dispatchViaNotify(context.Background(), stored, "uptime", "Title", "It's \"down\"\nnow", nil)

			req, _ := rt.last()
			require.NotNil(t, req, "the stored row still sends")
			assert.Equal(t, tc.wantURL, req.URL.String())
			payload := ntfyJSONPayload(t, rt)
			assert.Equal(t, tc.wantTopic, payload["topic"])
			assert.Equal(t, "Title", payload["title"])
			assert.Equal(t, "It's \"down\"\nnow", payload["message"])
			assert.Equal(t, tc.wantPriority, payload["priority"])
			assert.NotContains(t, payload, "actions")
			assert.NotContains(t, payload, "data")

			rename := stored
			rename.Name = "renamed"
			require.NoError(t, svc.UpdateProvider(&rename))
			require.NoError(t, db.First(&stored, "id = ?", "p-old").Error)
			assert.Equal(t, "renamed", stored.Name)
		})
	}
}

// A stored ntfy row with no usable topic sends nothing. The start-up check names it and leaves it switched on, and
// neither log line carries its address, token or alert text.
func TestUpgradedNtfyRow_WithoutTopicWarnsAndStaysEnabled(t *testing.T) {
	svc, db, rt := savedTemplateSendService(t, "")
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()
	row := models.NotificationProvider{ID: "p-old", Name: "old row", Type: "ntfy", URL: ntfySaveHost + "/", Template: "minimal", Enabled: true}
	require.NoError(t, db.Create(&row).Error)

	svc.WarnUnsendableProviderTemplates(context.Background())
	row.Token = "ntfy-token-marker"
	svc.dispatchViaNotify(context.Background(), row, "uptime", "title-marker", "message-marker", nil)

	assert.Empty(t, rt.requests)
	var log strings.Builder
	for _, entry := range hook.AllEntries() {
		line, err := entry.String()
		require.NoError(t, err)
		log.WriteString(line)
	}
	assert.Contains(t, log.String(), startupReasonNtfyTopic)
	assert.NotContains(t, log.String(), "203.0.113.10")
	assert.NotContains(t, log.String(), "marker")

	var stored models.NotificationProvider
	require.NoError(t, db.First(&stored, "id = ?", "p-old").Error)
	assert.True(t, stored.Enabled)
}

// ntfyRoutes are the two requests an ntfy alert can become: JSON to the server, or plain text to the topic.
var ntfyRoutes = []struct{ name, message, wantPath, wantType string }{
	{"JSON to the server", "short", "/ntfy/", "application/json"},
	{"plain text to the topic", strings.Repeat("a", 5000), "/ntfy/my-topic", "text/plain; charset=utf-8"},
}

// sendNtfyThrough sends message to the topic my-topic under server through the production transport for policy and guard.
func sendNtfyThrough(t *testing.T, policy notifyAddressPolicy, guard network.DialGuard, server, message string) error {
	t.Helper()
	provider := models.NotificationProvider{Type: "ntfy", URL: server + "/ntfy/my-topic", Token: "ntfy-token", Template: "minimal"}
	sender, err := buildNotifySender(provider, newNotifyTransportWrapper(policy, guard, defaultNotifyTransportProfile))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return sender.Send(ctx, notify.Message{Title: "Alert", Body: message, EventType: "test"})
}

// Both ntfy routes pass the real validator, scheme router and dial guards: each is delivered to a private server only
// when the policy allows it.
func TestNtfyAddressPolicy_AppliesToBothRoutes(t *testing.T) {
	useTestExactLoopback(t)
	for _, route := range ntfyRoutes {
		t.Run(route.name, func(t *testing.T) {
			var mu sync.Mutex
			var got []*http.Request
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, r)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)
			requests := func() []*http.Request {
				mu.Lock()
				defer mu.Unlock()
				return got
			}

			require.Error(t, sendNtfyThrough(t, notifyAddressPolicy{}, nil, server.URL, route.message), "strict policy")
			port := netip.MustParseAddrPort(server.Listener.Addr().String()).Port()
			reserved := func(addr netip.AddrPort) error {
				if addr.Port() == port {
					return network.ErrBlockedAddress
				}
				return nil
			}
			require.Error(t, sendNtfyThrough(t, notifyAddressPolicy{privateNetworks: true}, reserved, server.URL, route.message), "reserved port")
			require.Empty(t, requests(), "a refused send reaches no server")

			require.NoError(t, sendNtfyThrough(t, notifyAddressPolicy{privateNetworks: true}, nil, server.URL, route.message))
			require.Len(t, requests(), 1)
			assert.Equal(t, route.wantPath, requests()[0].URL.Path)
			assert.Equal(t, route.wantType, requests()[0].Header.Get("Content-Type"))
			assert.Equal(t, "Bearer ntfy-token", requests()[0].Header.Get("Authorization"))
		})
	}
}

// Addresses that stay refused with the private-network setting on are refused on both ntfy routes, before any connect.
func TestNtfyAddressPolicy_AlwaysRefusedAddressesOnBothRoutes(t *testing.T) {
	dialled := func(netip.AddrPort) error {
		t.Error("a refused address must not reach the dial guard")
		return network.ErrBlockedAddress
	}
	for _, server := range []string{"https://169.254.169.254", "http://169.254.169.254", "https://127.0.0.1", "https://[::1]", "http://93.184.216.34"} {
		for _, route := range ntfyRoutes {
			t.Run(server+" "+route.name, func(t *testing.T) {
				err := sendNtfyThrough(t, notifyAddressPolicy{privateNetworks: true}, dialled, server, route.message)
				require.ErrorContains(t, err, "destination URL validation failed")
				assert.NotContains(t, err.Error(), "my-topic")
			})
		}
	}
}
