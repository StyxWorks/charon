package services

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/models"
)

// switchOffProviderType stores a false switch for providerType's flag, as PUT /feature-flags does.
func switchOffProviderType(t *testing.T, svc *NotificationService, flagKey string) {
	t.Helper()
	require.NoError(t, svc.DB.Create(&models.Setting{Key: flagKey, Value: "false"}).Error)
}

func TestCheckProviderTypeSwitch_OnAndUnknownPass(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)

	// A type that is on by default and an unknown type are not refused by the switch.
	assert.NoError(t, svc.CheckProviderTypeSwitch("email"))
	assert.NoError(t, svc.CheckProviderTypeSwitch("discord"))
	assert.NoError(t, svc.CheckProviderTypeSwitch("generic"))
}

func TestCheckProviderTypeSwitch_OffRefusesWithFixedMessage(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil)
	switchOffProviderType(t, svc, FlagAppriseServiceEnabled)

	err := svc.CheckProviderTypeSwitch(" Apprise ")
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProviderTypeDisabled)
	assert.Equal(t,
		"Notifications to "+mustSpec(t, "apprise").DisplayName+" are switched off. An admin can switch them on under Settings > Notifications > Provider types.",
		err.Error())
}

// switchOffCountingRoundTripper counts every request, so a switched-off type that reaches the transport is visible.
type switchOffCountingRoundTripper struct {
	requests atomic.Int64
}

func (rt *switchOffCountingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	rt.requests.Add(1)
	return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Header: make(http.Header)}, nil
}

// TestSwitchedOffProviderTypesSendNothing runs the Send Test entry point of every supported type with its switch off.
// Each refusal must come before any check or request, so the counting transport must see nothing.
func TestSwitchedOffProviderTypesSendNothing(t *testing.T) {
	for _, providerType := range SupportedNotificationProviderTypes() {
		t.Run(providerType, func(t *testing.T) {
			spec, ok := lookupProviderType(providerType)
			require.True(t, ok)

			db := setupNotificationTestDB(t)
			require.NoError(t, db.AutoMigrate(&models.Setting{}, &models.NotificationProvider{}, &models.WebPushSubscription{}))
			rt := &switchOffCountingRoundTripper{}
			svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))
			switchOffProviderType(t, svc, spec.FlagKey)

			var err error
			switch providerType {
			case "email":
				err = svc.TestEmailProvider(models.NotificationProvider{Name: "Off email", Type: "email", URL: "user@example.com"})
			case "webpush":
				provider := validWebPushProvider(t)
				require.NoError(t, db.Create(&provider).Error)
				p256dh, auth := validSubscriberKeys(t)
				require.NoError(t, db.Create(&models.WebPushSubscription{ProviderID: provider.ID, UserID: "1", Endpoint: "https://push.example.net/off", P256dh: p256dh, LegacyAuth: auth}).Error)
				err = svc.TestWebPushProvider(context.Background(), provider, "u1")
			default:
				// The URL is a literal loopback address, so no DNS lookup can happen whichever way the test goes.
				err = svc.TestProvider(models.NotificationProvider{Name: "Off " + providerType, Type: providerType, URL: "http://127.0.0.1:9/hook", Token: "token"})
			}

			assert.ErrorIs(t, err, ErrProviderTypeDisabled)
			assert.Zero(t, rt.requests.Load(), "a switched-off type sends no request")
		})
	}
}

// TestProviderReceives_FollowsTheTypeSwitch covers event sending, which asks providerReceives before every dispatch.
func TestProviderReceives_FollowsTheTypeSwitch(t *testing.T) {
	for _, providerType := range SupportedNotificationProviderTypes() {
		t.Run(providerType, func(t *testing.T) {
			svc := newProviderTypeSwitchService(t)
			spec, _ := lookupProviderType(providerType)
			provider := models.NotificationProvider{Type: providerType, Enabled: true, NotifyUptime: true}
			assert.Equal(t, spec.DefaultEnabled, svc.providerReceives(provider, "uptime"))

			for _, enabled := range []bool{false, true} {
				_, _, err := svc.SetProviderTypeEnabled(providerType, enabled)
				require.NoError(t, err)
				assert.Equal(t, enabled, svc.providerReceives(provider, "uptime"))
			}
		})
	}
}
