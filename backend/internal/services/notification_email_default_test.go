package services

import (
	"context"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// newEmailProviderForDefaultTests creates an enabled email provider with the given events ticked.
// NotifyUptime defaults to true in the model, so it is set explicitly when the test needs it unticked.
func newEmailProviderForDefaultTests(t *testing.T, svc *NotificationService, name string, wafTicked bool) {
	t.Helper()
	provider := models.NotificationProvider{
		Name:                    name,
		Type:                    "email",
		URL:                     "notify@example.com",
		Enabled:                 true,
		NotifyUptime:            true,
		NotifySecurityWAFBlocks: wafTicked,
	}
	require.NoError(t, svc.DB.Create(&provider).Error)
}

// skippedSwitchWarnings returns the warnings logged when an enabled provider is skipped by its type's switch.
func skippedSwitchWarnings(hook *logtest.Hook) []*logrus.Entry {
	var out []*logrus.Entry
	for _, entry := range hook.AllEntries() {
		if entry.Level == logrus.WarnLevel && entry.Data["switch"] != nil {
			out = append(out, entry)
		}
	}
	return out
}

// TestSendExternal_EmailDefaultFlag_SendsEventAlerts covers E1.1: with no stored flag row, an enabled email
// provider with the event ticked receives uptime and security_waf alerts.
func TestSendExternal_EmailDefaultFlag_SendsEventAlerts(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))

	mock := &mockMailService{isConfigured: true, renderResult: "<p>rendered</p>"}
	svc := NewNotificationService(db, mock)
	newEmailProviderForDefaultTests(t, svc, "email-default", true)

	svc.SendExternal(context.Background(), "uptime", "Uptime", "Host is down", nil)
	svc.SendExternal(context.Background(), NotificationEventSecurityWAF, "WAF", "Blocked request", nil)

	require.Eventually(t, func() bool { return mock.callCount() >= 2 }, 2*time.Second, 10*time.Millisecond)
	assert.Equal(t, 2, mock.callCount())
}

// TestSendExternal_EmailExplicitlyOff_SkipsAndWarnsOncePerWindow covers E1.2 and E1.3: a stored off value keeps
// its effect, and repeated skipped events log a single rate-limited warning for the provider type.
func TestSendExternal_EmailExplicitlyOff_SkipsAndWarnsOncePerWindow(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	require.NoError(t, db.Create(&models.Setting{Key: FlagEmailServiceEnabled, Value: "false"}).Error)

	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	mock := &mockMailService{isConfigured: true, renderResult: "<p>rendered</p>"}
	svc := NewNotificationService(db, mock)
	newEmailProviderForDefaultTests(t, svc, "email-off", true)

	for range 3 {
		svc.SendExternal(context.Background(), "uptime", "Uptime", "Host is down", nil)
	}

	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, mock.callCount())

	warnings := skippedSwitchWarnings(hook)
	require.Len(t, warnings, 1, "repeated skips inside the window must log one warning")
	assert.Equal(t, "email", warnings[0].Data["type"])
	assert.Equal(t, FlagEmailServiceEnabled, warnings[0].Data["switch"])
}

// TestSendExternal_EmailUntickedBox_LogsNothing confirms an unsubscribed provider is not reported as switched off:
// the box check happens before the switch check, so no switch warning is logged.
func TestSendExternal_EmailUntickedBox_LogsNothing(t *testing.T) {
	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	require.NoError(t, db.Create(&models.Setting{Key: FlagEmailServiceEnabled, Value: "false"}).Error)

	hook := logtest.NewLocal(logger.Log().Logger)
	defer hook.Reset()

	mock := &mockMailService{isConfigured: true, renderResult: "<p>rendered</p>"}
	svc := NewNotificationService(db, mock)
	provider := models.NotificationProvider{Name: "email-unticked", Type: "email", URL: "notify@example.com", Enabled: true}
	require.NoError(t, db.Create(&provider).Error)
	require.NoError(t, db.Model(&models.NotificationProvider{}).Where("id = ?", provider.ID).Update("notify_uptime", false).Error)

	svc.SendExternal(context.Background(), "uptime", "Uptime", "Host is down", nil)

	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, mock.callCount())
	assert.Empty(t, skippedSwitchWarnings(hook))
}
