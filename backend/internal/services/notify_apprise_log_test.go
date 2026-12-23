package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

const (
	appriseLogUser      = "apprise-user-55"
	appriseLogPassword  = "s3cret pass"
	appriseLogConfigKey = "ops-key-7431"
)

// appriseLogProviderInput is a saved Apprise row whose credential and config key are unlikely to appear in any
// other log text, so a leak is easy to see.
func appriseLogProviderInput(baseURL string) models.NotificationProvider {
	provider := appriseProviderInput()
	provider.Token = appriseLogUser + ":" + appriseLogPassword
	provider.Apprise.BaseURL = baseURL
	provider.Apprise.ConfigKey = appriseLogConfigKey
	return provider
}

// requireNoAppriseSecretIn asserts that text holds none of the stored credential, the Basic header value, the
// config key, or the template fragments passed in as extra.
func requireNoAppriseSecretIn(t *testing.T, text string, extra ...string) {
	t.Helper()
	basic := base64.StdEncoding.EncodeToString([]byte(appriseLogUser + ":" + appriseLogPassword))
	for _, leak := range append([]string{appriseLogUser, appriseLogPassword, basic, "Basic ", appriseLogConfigKey}, extra...) {
		assert.NotContains(t, text, leak)
	}
}

// A 401 from a real Apprise answer, and a guard refusal, log the provider name and the fixed error only. Neither
// log line carries the username, the password, the Basic header, the config key, the template text or an injected URL.
func TestAppriseDispatch_FailureLogsNeverContainSecrets(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	t.Setenv("CHARON_ENV", "test")

	var logs bytes.Buffer
	logger.Init(true, &logs)
	t.Cleanup(func() { logger.Init(false, io.Discard) })

	t.Run("rejected credentials", func(t *testing.T) {
		logs.Reset()
		srv, _ := newAppriseReceiver(t, 401)
		db := setupNotificationTestDB(t)
		svc := NewNotificationService(db, nil,
			WithSecretCipher(storedSecretCipher(t)),
			WithNotifyTransportWrapper(newPingletTestWrapper(srv.Client())),
		)

		provider := appriseLogProviderInput(srv.URL)
		require.NoError(t, svc.CreateProvider(&provider))
		var saved models.NotificationProvider
		require.NoError(t, db.First(&saved, "id = ?", provider.ID).Error)

		testErr := svc.TestProvider(saved)
		require.Error(t, testErr)
		requireNoAppriseSecretIn(t, testErr.Error())

		svc.dispatchViaNotify(context.Background(), saved, "proxy_host", "Title", "Message", nil)
		output := logs.String()
		assert.Contains(t, output, "Failed to send notification via notify module", "the failed dispatch must be logged")
		requireNoAppriseSecretIn(t, output)
	})

	t.Run("guard refusal", func(t *testing.T) {
		logs.Reset()
		const injected = "http://canary.example/x"
		const template = `{ {{if ne .EventType "preview"}}"attach": "` + injected + `", {{end}}"body": {{toJSON .Message}} }`

		srv, rec := newAppriseReceiver(t, 200)
		db := setupNotificationTestDB(t)
		svc := NewNotificationService(db, nil,
			WithSecretCipher(storedSecretCipher(t)),
			WithNotifyTransportWrapper(newPingletTestWrapper(srv.Client())),
		)

		provider := appriseLogProviderInput(srv.URL)
		provider.Template = "custom"
		provider.Config = `{"body": {{toJSON .Message}}}`
		require.NoError(t, svc.CreateProvider(&provider))
		// The save check refuses the injecting template, so the row is stored as it would be before the check existed.
		storeConfigBypassingCheck(t, db, provider.ID, template)
		var saved models.NotificationProvider
		require.NoError(t, db.First(&saved, "id = ?", provider.ID).Error)

		svc.dispatchViaNotify(context.Background(), saved, "security_waf", "WAF", "blocked", nil)
		assert.Zero(t, rec.count(), "a refused payload never reaches the server")

		output := logs.String()
		assert.Contains(t, output, "Failed to send notification via notify module", "the refusal must be logged")
		assert.Contains(t, output, customTemplateSendFailedReason, "the refusal is logged with the fixed reason")
		requireNoAppriseSecretIn(t, output, injected, "canary.example", `"attach"`, "{{")
	})
}
