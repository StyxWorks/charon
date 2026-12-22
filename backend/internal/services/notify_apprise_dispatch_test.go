package services

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// appriseDispatchProvider returns an Apprise row as dispatch sees it after its credential is opened.
func appriseDispatchProvider(t *testing.T, cfg appriseServiceConfig, token, template, config string) models.NotificationProvider {
	t.Helper()
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	return models.NotificationProvider{
		Name:          "Apprise alerts",
		Type:          appriseProviderType,
		URL:           "https://attacker.example/ignored",
		Token:         token,
		Template:      template,
		Config:        config,
		ServiceConfig: string(raw),
	}
}

func TestProviderConfigMap_AppriseMapsSettingsAndCredentials(t *testing.T) {
	provider := appriseDispatchProvider(t, appriseServiceConfig{
		BaseURL: "http://apprise.internal:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "markdown",
	}, "user:p:w", "minimal", "")

	config, err := providerConfigMap(provider, nil, "minimal", "")
	require.NoError(t, err)

	assert.Equal(t, "http://apprise.internal:8000", config["base_url"])
	assert.Equal(t, "charon", config["config_key"])
	assert.Equal(t, "ops", config["tag"])
	assert.Equal(t, "warning", config["notify_type"])
	assert.Equal(t, "markdown", config["format"])
	assert.Equal(t, "user", config["basic_auth_user"], "the username is split on the first colon")
	assert.Equal(t, "p:w", config["basic_auth_password"], "the password keeps its colon")
	assert.NotContains(t, config, "urls", "Charon never selects stateless mode")
}

func TestProviderConfigMap_AppriseWithoutCredentialSetsNoAuthKeys(t *testing.T) {
	provider := appriseDispatchProvider(t, appriseServiceConfig{BaseURL: "http://apprise.internal:8000", ConfigKey: "charon"}, "", "minimal", "")
	config, err := providerConfigMap(provider, nil, "minimal", "")
	require.NoError(t, err)
	assert.NotContains(t, config, "basic_auth_user")
	assert.NotContains(t, config, "basic_auth_password")
	assert.NotContains(t, config, "urls")
}

func TestProviderConfigMap_AppriseFailsClosedOnBadSettingsOrCredential(t *testing.T) {
	badSettings := models.NotificationProvider{Type: appriseProviderType, ServiceConfig: "{not json"}
	_, err := providerConfigMap(badSettings, nil, "minimal", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "apprise provider settings")

	valid := appriseDispatchProvider(t, appriseServiceConfig{BaseURL: "http://apprise.internal:8000", ConfigKey: "charon"}, "no-colon", "minimal", "")
	_, err = providerConfigMap(valid, nil, "minimal", "")
	require.Error(t, err, "a stored credential that cannot be split is an error, so nothing is sent")
	assert.Contains(t, err.Error(), "apprise provider credential")
}

func TestRegistryTypeForProvider_AppriseHasNoAlias(t *testing.T) {
	assert.Equal(t, "apprise", registryTypeForProvider("apprise"))
	assert.Equal(t, "apprise", registryTypeForProvider(" Apprise "))
}

func TestResolveTemplateFields_AppriseDetailedPassesThrough(t *testing.T) {
	provider := models.NotificationProvider{Type: appriseProviderType, Template: "detailed", Config: ""}
	tmpl, custom := resolveTemplateFields(provider)
	assert.Equal(t, "detailed", tmpl, "Apprise has its own detailed built-in, so no legacy translation")
	assert.Equal(t, "", custom)
}

func TestProviderDestinationURL_AppriseReturnsStoredBaseURL(t *testing.T) {
	provider := appriseDispatchProvider(t, appriseServiceConfig{BaseURL: "http://apprise.internal:8000", ConfigKey: "charon"}, "", "minimal", "")
	provider.URL = "http://display.example/notify/ignored"

	destination, ok := providerDestinationURL(provider)
	assert.True(t, ok)
	assert.Equal(t, "http://apprise.internal:8000", destination)
}

func TestProviderDestinationURL_AppriseUnreadableConfigIsNotAddressable(t *testing.T) {
	provider := models.NotificationProvider{Type: appriseProviderType, URL: "http://display.example", ServiceConfig: "{"}
	destination, ok := providerDestinationURL(provider)
	assert.False(t, ok)
	assert.Empty(t, destination)
}

// Dispatch reaches the Apprise server through the real Hermes sender, using the stored settings and never the
// display URL. The request has the configured path, the Basic Auth header only when credentials are stored,
// and the defaults or template overrides for type, format and tag.
func TestAppriseDispatch_EndToEndRequestShape(t *testing.T) {
	cfg := appriseServiceConfig{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", Tag: "ops", NotifyType: "warning", Format: "markdown"}
	msg := notify.Message{Title: "Title", Body: "Body text", EventType: "test"}

	t.Run("minimal with credentials", func(t *testing.T) {
		provider := appriseDispatchProvider(t, cfg, "user:pass", "minimal", "")
		rt, err := sendGuardedApprise(t, provider, msg)
		require.NoError(t, err)

		req, _ := rt.last()
		assert.Equal(t, "/notify/charon", req.URL.Path)
		assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("user:pass")), req.Header.Get("Authorization"))
		assert.Equal(t, map[string]any{"body": "Body text", "title": "Title", "type": "warning", "format": "markdown", "tag": "ops"}, lastAppriseBody(t, rt))
	})

	t.Run("no credentials sends no Authorization header", func(t *testing.T) {
		provider := appriseDispatchProvider(t, cfg, "", "minimal", "")
		rt, err := sendGuardedApprise(t, provider, msg)
		require.NoError(t, err)
		req, _ := rt.last()
		assert.Empty(t, req.Header.Get("Authorization"))
	})

	t.Run("detailed is identical to minimal", func(t *testing.T) {
		minimal := appriseDispatchProvider(t, cfg, "", "minimal", "")
		detailed := appriseDispatchProvider(t, cfg, "", "detailed", "")
		rtMin, errMin := sendGuardedApprise(t, minimal, msg)
		rtDet, errDet := sendGuardedApprise(t, detailed, msg)
		require.NoError(t, errMin)
		require.NoError(t, errDet)
		assert.Equal(t, lastAppriseBody(t, rtMin)["body"], lastAppriseBody(t, rtDet)["body"])
		assert.Equal(t, lastAppriseBody(t, rtMin)["title"], lastAppriseBody(t, rtDet)["title"])
	})

	t.Run("custom template type wins over the configured default", func(t *testing.T) {
		provider := appriseDispatchProvider(t, cfg, "", "custom", `{"body": {{toJSON .Message}}, "type": "failure"}`)
		rt, err := sendGuardedApprise(t, provider, msg)
		require.NoError(t, err)
		body := lastAppriseBody(t, rt)
		assert.Equal(t, "failure", body["type"])
		assert.Equal(t, "markdown", body["format"], "the default format still applies")
		assert.Equal(t, "ops", body["tag"])
	})
}

// Hermes rejects an unsupported configured default before it sends anything.
func TestAppriseDispatch_InvalidConfiguredDefaultSendsNothing(t *testing.T) {
	cfg := appriseServiceConfig{BaseURL: "http://apprise.test:8000", ConfigKey: "charon", NotifyType: "loud"}
	provider := appriseDispatchProvider(t, cfg, "", "minimal", "")
	rt, err := sendGuardedApprise(t, provider, notify.Message{Body: "hi", EventType: "test"})
	require.Error(t, err)
	assert.Empty(t, rt.requests)
}

// The Apprise sender is handed the stored, validated config as a map. Dispatch never reads the URL column.
func TestAppriseDispatch_BuildsSenderAndIgnoresURLColumn(t *testing.T) {
	provider := appriseDispatchProvider(t, appriseServiceConfig{BaseURL: "http://apprise.test:8000", ConfigKey: "charon"}, "", "minimal", "")
	w, rt := newCapturingWrapper()
	sender, err := buildNotifySender(provider, w)
	require.NoError(t, err)
	require.NoError(t, sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"}))

	req, _ := rt.last()
	assert.Equal(t, "http://apprise.test:8000/notify/charon", req.URL.String())
}
