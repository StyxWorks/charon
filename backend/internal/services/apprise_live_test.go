//go:build apprise_live

package services

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// TestAppriseLiveSmoke sends through a real Apprise API server. It is a merge gate run by hand, never in CI, and it
// needs a running server with a saved configuration under APPRISE_CONFIG_KEY. It is skipped unless
// APPRISE_BASE_URL is set. APPRISE_ALLOW_PRIVATE=true builds the wrapper with the private-network opt-in for a
// LAN address. The optional APPRISE_USER and APPRISE_PASSWORD send Basic Auth, and APPRISE_TAG sets the tag.
func TestAppriseLiveSmoke(t *testing.T) {
	baseURL := os.Getenv("APPRISE_BASE_URL")
	if baseURL == "" {
		t.Skip("APPRISE_BASE_URL is not set")
	}

	allowPrivate := os.Getenv("APPRISE_ALLOW_PRIVATE") == "true"
	policy := resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), true, allowPrivate)
	wrapper := newNotifyTransportWrapper(policy, nil, appriseTransportProfile)

	token := ""
	if user, password := os.Getenv("APPRISE_USER"), os.Getenv("APPRISE_PASSWORD"); user != "" || password != "" {
		token = user + ":" + password
	}
	provider := models.NotificationProvider{
		Name:     "Apprise live smoke",
		Type:     appriseProviderType,
		Token:    token,
		Template: "minimal",
		ServiceConfig: mustAppriseLiveServiceConfig(t, appriseServiceConfig{
			BaseURL:    baseURL,
			ConfigKey:  os.Getenv("APPRISE_CONFIG_KEY"),
			Tag:        os.Getenv("APPRISE_TAG"),
			NotifyType: "info",
			Format:     "text",
		}),
	}

	sender, err := buildNotifySender(provider, wrapper)
	require.NoError(t, err)
	require.NoError(t, sender.Send(context.Background(), notify.Message{Title: "Charon smoke", Body: "minimal send", EventType: "test"}))
}

// mustAppriseLiveServiceConfig encodes the settings the way a saved row stores them.
func mustAppriseLiveServiceConfig(t *testing.T, cfg appriseServiceConfig) string {
	t.Helper()
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	return string(raw)
}
