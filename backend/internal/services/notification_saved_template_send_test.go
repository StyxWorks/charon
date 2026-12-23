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

// webPushSavedTemplateText is a valid custom Web Push payload: a JSON object with a title and a body.
const webPushSavedTemplateText = `{"title": {{toJSON .Title}}, "body": {{toJSON .Message}}}`

// A Web Push provider that selects a saved template sends through the stored text, to every subscription.
func TestDispatchWebPushViaNotify_SavedTemplateSendsToEverySubscription(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Push", Config: webPushSavedTemplateText}).Error)

	provider := validWebPushProvider(t)
	provider.Template = savedTemplateID
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "u1", Endpoint: "https://push.example.net/saved", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "uptime_down", "Title", "Message", nil)

	assert.Equal(t, 1, rt.count(sub.Endpoint), "the saved template's text passes the payload check and is sent")
}

// A saved template whose text is not a valid Web Push payload is refused before any subscription is reached.
func TestDispatchWebPushViaNotify_SavedTemplateWithBadTextSendsNothing(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.NotificationTemplate{}))
	require.NoError(t, db.Create(&models.NotificationTemplate{ID: savedTemplateID, Name: "Bad", Config: "not a payload {{"}).Error)

	provider := validWebPushProvider(t)
	provider.Template = savedTemplateID
	require.NoError(t, db.Create(&provider).Error)

	p256dh, auth := validSubscriberKeys(t)
	sub := models.WebPushSubscription{ProviderID: provider.ID, UserID: "u1", Endpoint: "https://push.example.net/bad", P256dh: p256dh, LegacyAuth: auth}
	require.NoError(t, db.Create(&sub).Error)

	rt := newStatusByEndpointRoundTripper()
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	svc.dispatchWebPushViaNotify(context.Background(), provider, "uptime_down", "Title", "Message", nil)

	assert.Zero(t, rt.count(sub.Endpoint))
}

// The fallback warning for an unusable saved template names the provider it fell back for.
func TestSavedTemplate_FallbackWarningNamesTheProvider(t *testing.T) {
	svc, _, _ := savedTemplateSendService(t, "")
	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	provider := savedTemplateWebhook("gone")
	provider.Name = "Ops Hook"
	fallback := svc.providerForSend(provider)
	assert.Equal(t, "minimal", fallback.Template)

	var warnings []map[string]any
	for _, entry := range hook.AllEntries() {
		if entry.Level.String() == "warning" && entry.Message == "Saved notification template could not be used; sending Minimal instead" {
			warnings = append(warnings, entry.Data)
		}
	}
	require.Len(t, warnings, 1)
	assert.Equal(t, "Ops Hook", warnings[0]["provider"])
}
