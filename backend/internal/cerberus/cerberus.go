// Package cerberus provides lightweight security checks (WAF, ACL, CrowdSec) with notification support.
package cerberus

import (
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/clientaddr"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/metrics"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/ratelimit"
	securitypkg "github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/util"
)

// settingsMaxAge is how long the security settings are used before they are read again.
const settingsMaxAge = 60 * time.Second

// unreadableWarnInterval spaces the WARN lines about security settings that cannot be read, for each message.
const unreadableWarnInterval = time.Minute

// Messages about security settings that cannot be read.
const (
	msgLastValuesInUse = "Security settings cannot be read from the database; the last values read stay in use"
	// msgSettingsNeverRead: callers are let through to the sign-in page, which is needed to restore a backup over a
	// damaged database. Everything behind it still asks for a sign-in.
	msgSettingsNeverRead = "Security settings cannot be read from the database and were never read in full since the start; " +
		"the access lists for Charon's own pages are not applied"
)

// Cerberus provides a lightweight facade for security checks (WAF, CrowdSec, ACL).
type Cerberus struct {
	cfg       config.SecurityConfig
	db        *gorm.DB
	accessSvc *services.AccessListService
	// notifier receives the security notices for refused requests. Nil until SetSecurityEventNotifier is called.
	notifier atomic.Pointer[services.SecurityEventNotifier]

	// The stored security state. While a part cannot be read, its last value stays in use. The access lists for Charon's
	// own pages apply only once every part was read, see storedStateKnown.
	//
	// row is the default SecurityConfig row, nil when there is none, and cerberusSwitch the state of the two Cerberus
	// switch keys. Both are read for every request, so switching Cerberus off takes effect at once.
	row            *lastRead[*models.SecurityConfig]
	cerberusSwitch *lastRead[models.CerberusSwitch]
	// settings holds the security.* settings, kept for settingsMaxAge.
	settings *lastRead[map[string]string]

	// now is the clock of the API limiter and of the stored security state (injectable for tests).
	now func() time.Time
	// rateLimitWarn caps per-episode WARN lines from the API limiter.
	rateLimitWarn *ratelimit.WarnBudget
	// managementWarn caps the WARN lines about management access lists that cannot be used.
	managementWarn *ratelimit.WarnBudget
	// unreadableWarn caps the WARN lines about security settings that cannot be read. Each message has its own budget,
	// so one never hides another.
	unreadableWarn map[string]*ratelimit.WarnBudget
}

// New creates a new Cerberus instance
func New(cfg config.SecurityConfig, db *gorm.DB) *Cerberus {
	c := &Cerberus{
		cfg:       cfg,
		db:        db,
		accessSvc: services.NewAccessListService(db),
		now:       time.Now,
	}
	clock := func() time.Time { return c.now() }
	c.rateLimitWarn = ratelimit.NewWarnBudget(rateLimitWarnBurst, rateLimitWarnInterval, clock)
	c.managementWarn = ratelimit.NewWarnBudget(rateLimitWarnBurst, rateLimitWarnInterval, clock)
	c.unreadableWarn = make(map[string]*ratelimit.WarnBudget)
	for _, msg := range []string{msgLastValuesInUse, msgSettingsNeverRead} {
		c.unreadableWarn[msg] = ratelimit.NewWarnBudget(1, unreadableWarnInterval, clock)
	}

	c.row = &lastRead[*models.SecurityConfig]{read: c.readRow, now: clock, onFailure: c.warnUnreadable}
	c.cerberusSwitch = &lastRead[models.CerberusSwitch]{
		read:      func() (models.CerberusSwitch, error) { return models.ResolveCerberusSwitchKeys(c.db) },
		now:       clock,
		onFailure: c.warnUnreadable,
	}
	c.settings = &lastRead[map[string]string]{
		read: c.readSettings, maxAge: settingsMaxAge, now: clock, onFailure: c.warnUnreadable,
	}
	return c
}

// ReadStoredState reads every part of the stored security state and reports whether all of them are known now. It is
// called at the start, so a database that fails later finds the whole state in memory, whichever requests came first.
func (c *Cerberus) ReadStoredState() bool {
	if c.db == nil {
		return false
	}
	c.row.current()
	c.cerberusSwitch.current()
	c.settings.current()
	return c.storedStateKnown()
}

// storedStateKnown reports whether every part of the stored security state was read at least once since the start.
// A part that was never read would be replaced by the static configuration, which can contradict the other parts.
func (c *Cerberus) storedStateKnown() bool {
	return c.row.known() && c.cerberusSwitch.known() && c.settings.known()
}

// readRow reads the default SecurityConfig row. No row is a successful read and gives nil.
func (c *Cerberus) readRow() (*models.SecurityConfig, error) {
	row, err := models.FindDefaultSecurityConfig(c.db)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// readSettings reads all security.* settings in one query, which is faster than a query for each key.
func (c *Cerberus) readSettings() (map[string]string, error) {
	var settings []models.Setting
	if err := c.db.Where("key LIKE ?", "security.%").Find(&settings).Error; err != nil {
		return nil, fmt.Errorf("read security settings: %w", err)
	}
	values := make(map[string]string, len(settings))
	for _, s := range settings {
		values[s.Key] = s.Value
	}
	return values, nil
}

// getSetting retrieves a setting with in-memory caching.
// Returns the value and a boolean indicating if the key was found.
func (c *Cerberus) getSetting(key string) (string, bool) {
	if c.db == nil {
		return "", false
	}
	val, ok := c.settings.current()[key]
	return val, ok
}

// InvalidateCache makes the next request read the stored security state again. Values that cannot be read stay in use.
// Call this after updating security settings.
func (c *Cerberus) InvalidateCache() {
	c.row.invalidate()
	c.cerberusSwitch.invalidate()
	c.settings.invalidate()
}

// SetGeoIPService gives the management access check the GeoIP service, so country lists on Charon's own interface are
// decided with the same database as proxy hosts.
func (c *Cerberus) SetGeoIPService(geoipSvc *services.GeoIPService) {
	c.accessSvc.SetGeoIPService(geoipSvc)
}

// IsEnabled returns whether Cerberus features are enabled via config or settings.
func (c *Cerberus) IsEnabled() bool {
	// DB-backed break-glass disable must take effect even when static config defaults to enabled.
	// This keeps the API reachable and prevents accidental lockouts when Cerberus/ACL is disabled via /security/disable.
	if c.db != nil {
		if row := c.row.current(); row != nil && !row.Enabled {
			return false
		}

		// Runtime feature flag (highest priority after break-glass disable), then the legacy key for backward
		// compatibility. A stored switch decides, whatever its value.
		if sw := c.cerberusSwitch.current(); sw != models.CerberusSwitchAbsent {
			return sw == models.CerberusSwitchOn
		}
	}

	if c.cfg.CerberusEnabled {
		return true
	}

	// If any of the security modes are explicitly enabled, consider Cerberus enabled.
	// Treat empty values as disabled to avoid treating zero-values ("") as enabled.
	if c.cfg.CrowdSecMode == "local" {
		return true
	}
	if (c.cfg.WAFMode != "" && c.cfg.WAFMode != "disabled") || c.cfg.RateLimitMode == "enabled" || c.cfg.ACLMode == "enabled" {
		return true
	}

	// Back-compat: check if all config fields are their zero values (implies defaults = enabled)
	// Note: cannot use == for struct comparison when it contains slices
	if c.cfg.CrowdSecMode == "" && c.cfg.CrowdSecAPIURL == "" && c.cfg.CrowdSecAPIKey == "" &&
		c.cfg.CrowdSecConfigDir == "" && c.cfg.WAFMode == "" && c.cfg.RateLimitMode == "" &&
		c.cfg.ACLMode == "" && !c.cfg.CerberusEnabled && len(c.cfg.ManagementCIDRs) == 0 {
		return true
	}

	return false
}

// orthrusConnectRoute is the agent WebSocket route. It is exempt from the management access lists.
const orthrusConnectRoute = "/api/v1/ws/orthrus/connect"

// warnManagement logs a management access problem, within the WARN budget.
func (c *Cerberus) warnManagement(msg string, err error) {
	warnWithin(c.managementWarn, msg, err)
}

// warnWithin logs msg at warning level when budget allows it.
func warnWithin(budget *ratelimit.WarnBudget, msg string, err error) {
	if ok, suppressed := budget.Take(); ok {
		logger.Log().WithError(err).WithField("suppressed", suppressed).Warn(msg)
	}
}

// warnUnreadable logs a failed read of the stored security state, and what Charon does meanwhile.
func (c *Cerberus) warnUnreadable(err error) {
	msg := msgSettingsNeverRead
	if c.storedStateKnown() {
		msg = msgLastValuesInUse
	}
	warnWithin(c.unreadableWarn[msg], msg, err)
}

// Middleware returns a Gin middleware that enforces Cerberus checks when enabled.
func (c *Cerberus) Middleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		// Check for emergency bypass flag (set by EmergencyBypass middleware)
		if middleware.IsEmergencyBypass(ctx) {
			logger.Log().WithField("path", util.SanitizeForLog(ctx.Request.URL.Path)).Debug("Cerberus: Skipping security checks (emergency bypass)")
			ctx.Next()
			return
		}

		// Checked before the decision below, so a part that is read for the first time meanwhile does not count yet.
		stateKnown := c.storedStateKnown() || c.ReadStoredState()
		if !c.IsEnabled() {
			ctx.Next()
			return
		}

		// WAF: The actual WAF protection is handled by the Coraza plugin at the Caddy layer.
		// This middleware just tracks metrics for requests when WAF is enabled.
		// Resolved the same way as the proxy config: settings key, then the default row, then static config.
		wafSetting := c.settingValue(models.SecurityWAFEnabledSettingKey)
		wafEnabled := models.WAFEnabledFromSetting(wafSetting, c.lastRow(), models.StaticWAFEnabled(c.cfg.WAFMode))
		if wafEnabled {
			metrics.IncWAFRequest()
			// Note: Actual blocking is done by Coraza in Caddy. This middleware
			// provides defense-in-depth tracking and ACL enforcement only.
		}

		// Rate Limit: Actual rate limiting is done by Caddy middleware.

		// Access lists protecting Charon's own interface. Proxy-host lists never apply here. The Orthrus agent route is
		// exempt: agents authenticate with their own key and connect from remote hosts by design. Until the whole stored
		// state was read, no list applies, so the sign-in page stays reachable.
		if stateKnown && services.ACLEnabled(c.getSetting, c.cfg) && ctx.FullPath() != orthrusConnectRoute {
			if !c.managementAllows(ctx) {
				return
			}
		}

		// CrowdSec integration: The actual IP blocking is handled by the caddy-crowdsec-bouncer
		// plugin at the Caddy layer. This middleware provides defense-in-depth tracking.
		// When CrowdSec mode is "local", the bouncer communicates directly with the LAPI
		// to receive ban decisions and block malicious IPs before they reach the application.
		if c.cfg.CrowdSecMode == "local" {
			// Track that this request passed through CrowdSec evaluation
			// Note: Blocking decisions are made by Caddy bouncer, not here
			metrics.IncCrowdSecRequest()
			logger.Log().WithField("client_ip", util.SanitizeForLog(clientaddr.AuditAddr(ctx))).WithField("path", util.SanitizeForLog(ctx.Request.URL.Path)).Debug("Request evaluated by CrowdSec bouncer at Caddy layer")
		}

		ctx.Next()
	}
}

// lastRow returns the default SecurityConfig row as last read, or the zero value when there is none. IsEnabled reads
// the row for every request.
func (c *Cerberus) lastRow() models.SecurityConfig {
	if row := c.row.last(); row != nil {
		return *row
	}
	return models.SecurityConfig{}
}

// isAuthenticatedAdmin reports whether the caller is an authenticated administrator with an ID.
func (c *Cerberus) isAuthenticatedAdmin(ctx *gin.Context) bool {
	if middleware.CallerRole(ctx) != string(models.RoleAdmin) {
		return false
	}
	id, ok := middleware.CallerID(ctx)
	return ok && id > 0
}

// managementAllows judges the caller against the access lists chosen to protect Charon's own interface. It answers
// 403 and returns false when a listed, enabled list refuses the caller, or when the stored choice or a chosen list
// cannot be used. While the settings cannot be read, the last values read stay in use.
func (c *Cerberus) managementAllows(ctx *gin.Context) bool {
	uuids, err := services.ParseManagementListUUIDs(c.settingValue(securitypkg.ManagementListsSettingKey))
	if err != nil {
		c.warnManagement("Management access list choice cannot be read; refusing the request", err)
		ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Blocked by access control list"})
		return false
	}
	if len(uuids) == 0 {
		return true
	}

	clientIP := util.CanonicalizeIPForSecurity(ctx.ClientIP())
	adminRanges := network.SplitAddressList(c.lastRow().AdminWhitelist)
	verdict, err := c.accessSvc.EvaluateManagement(uuids, clientIP, adminRanges, nil)
	if err != nil {
		c.warnManagement("Management access list cannot be used; refusing the request", err)
		ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Blocked by access control list"})
		return false
	}
	for _, name := range verdict.Skipped {
		c.warnManagement("Management access list not applied", errors.New(name))
	}
	if verdict.Allowed {
		return true
	}

	c.notifier.Load().Notify(ctx.Request.Context(), services.SecurityNotice{
		Kind:     services.NotificationEventSecurityACL,
		Origin:   services.SecurityNoticeCharon,
		ClientIP: clientIP,
		ListName: verdict.Refused.Name,
	})
	ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Blocked by access control list"})
	return false
}

// settingValue returns the cached value of a security setting, or "" when it is absent.
func (c *Cerberus) settingValue(key string) string {
	val, _ := c.getSetting(key)
	return val
}

// SetSecurityEventNotifier sets the notifier that receives the security notices for refused requests.
func (c *Cerberus) SetSecurityEventNotifier(n *services.SecurityEventNotifier) {
	c.notifier.Store(n)
}
