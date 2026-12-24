package services

import (
	"sort"

	"github.com/styxworks/charon/backend/internal/models"
)

// Security notification event kinds. Each value is the event type string a
// notification carries (NotificationService.SendExternal) and the key the
// email template mapping uses.
const (
	NotificationEventSecurityWAF       = "security_waf"
	NotificationEventSecurityACL       = "security_acl"
	NotificationEventSecurityRateLimit = "security_rate_limit"
	NotificationEventSecurityCrowdSec  = "security_crowdsec"
)

// notificationEventBoxes is the one list of event types Charon sends. Each entry names the provider box that
// subscribes to the type. Subscriptions read it, and the custom-template check renders every entry, so a new
// event type cannot be left out of either. "test" is always subscribed.
var notificationEventBoxes = map[string]func(models.NotificationProvider) bool{
	"proxy_host":                       func(p models.NotificationProvider) bool { return p.NotifyProxyHosts },
	"remote_server":                    func(p models.NotificationProvider) bool { return p.NotifyRemoteServers },
	"domain":                           func(p models.NotificationProvider) bool { return p.NotifyDomains },
	"cert":                             func(p models.NotificationProvider) bool { return p.NotifyCerts },
	"cert_expiry":                      func(p models.NotificationProvider) bool { return p.NotifyCerts },
	"uptime":                           func(p models.NotificationProvider) bool { return p.NotifyUptime },
	NotificationEventSecurityWAF:       func(p models.NotificationProvider) bool { return p.NotifySecurityWAFBlocks },
	NotificationEventSecurityACL:       func(p models.NotificationProvider) bool { return p.NotifySecurityACLDenies },
	NotificationEventSecurityRateLimit: func(p models.NotificationProvider) bool { return p.NotifySecurityRateLimitHits },
	NotificationEventSecurityCrowdSec:  func(p models.NotificationProvider) bool { return p.NotifySecurityCrowdSecDecisions },
	"test":                             func(models.NotificationProvider) bool { return true },
}

// notificationEventTypes returns every event type Charon sends, in a stable order.
func notificationEventTypes() []string {
	types := make([]string, 0, len(notificationEventBoxes))
	for eventType := range notificationEventBoxes {
		types = append(types, eventType)
	}
	sort.Strings(types)
	return types
}
