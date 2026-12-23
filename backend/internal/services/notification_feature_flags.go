package services

// Notification feature-flag keys (models.Setting table). These gate
// per-provider dispatch via NotificationService.isDispatchEnabled /
// getFeatureFlagValue. Moved here from the now-removed internal/notifications
// package (docs/plans/notifications_extraction_spec.md §3.6 step 2) — this is
// Charon policy (which provider types are enabled), not delivery-engine
// logic, so it stays in Charon rather than moving to the extracted
// Hermes module.
const (
	FlagEmailServiceEnabled    = "feature.notifications.service.email.enabled"
	FlagGotifyServiceEnabled   = "feature.notifications.service.gotify.enabled"
	FlagWebhookServiceEnabled  = "feature.notifications.service.webhook.enabled"
	FlagTelegramServiceEnabled = "feature.notifications.service.telegram.enabled"
	FlagSlackServiceEnabled    = "feature.notifications.service.slack.enabled"
	FlagPushoverServiceEnabled = "feature.notifications.service.pushover.enabled"
	FlagNtfyServiceEnabled     = "feature.notifications.service.ntfy.enabled"
	FlagWebPushServiceEnabled  = "feature.notifications.service.webpush.enabled"
	FlagPingletServiceEnabled  = "feature.notifications.service.pinglet.enabled"
	FlagAppriseServiceEnabled  = "feature.notifications.service.apprise.enabled"
)

// NotificationFeatureFlagDefaults returns every provider type switch with the value sending uses when no
// setting is stored. It is built from notificationProviderTypes, the same table dispatch reads, so the
// feature-flags endpoint and sending cannot drift apart. Types without a switch are not listed.
func NotificationFeatureFlagDefaults() map[string]bool {
	defaults := make(map[string]bool)
	for _, spec := range notificationProviderTypes {
		if spec.FlagKey != "" {
			defaults[spec.FlagKey] = spec.FlagDefault
		}
	}
	return defaults
}
