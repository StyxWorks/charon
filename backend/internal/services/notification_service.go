package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/email"
	"github.com/styxworks/hermes/providers/webhook"
	"github.com/styxworks/hermes/transport"

	"github.com/google/uuid"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/logger"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/ratelimit"
	"github.com/styxworks/charon/backend/internal/util"
	"gorm.io/gorm"
)

// notificationSendTimeout bounds one send: one provider, or one Web Push subscription.
// It is held in an atomic so tests can shorten it while sends from earlier tests may still be reading it.
var notificationSendTimeout = newAtomicDuration(60 * time.Second)

// webPushFanOutTimeout bounds one Web Push provider's sends to all of its subscriptions.
// It is held in an atomic so tests can shorten it while sends from earlier tests may still be reading it.
var webPushFanOutTimeout = newAtomicDuration(3 * time.Minute)

// atomicDuration is a time.Duration readable and writable from concurrent goroutines.
type atomicDuration struct {
	v atomic.Int64
}

func newAtomicDuration(d time.Duration) *atomicDuration {
	ad := &atomicDuration{}
	ad.Store(d)
	return ad
}

// Load returns the current duration.
func (ad *atomicDuration) Load() time.Duration {
	return time.Duration(ad.v.Load())
}

// Store replaces the current duration.
func (ad *atomicDuration) Store(d time.Duration) {
	ad.v.Store(int64(d))
}

type NotificationService struct {
	DB *gorm.DB
	// notifyWrapper overrides the per-dispatch wrapper (wrapperFor). It is nil in production and set
	// only by WithNotifyTransportWrapper in tests.
	notifyWrapper    *transport.Wrapper
	mailService      MailServiceInterface
	validateSlackURL func(string) error
	// envAllowHTTP is the CHARON_ENV / CHARON_NOTIFY_ALLOW_HTTP resolution, read once at construction.
	envAllowHTTP bool
	// reservedGuard refuses destinations that are this machine on a port Charon keeps for itself.
	reservedGuard *ReservedListenerGuard
	// secrets seals and opens stored credentials. Nil when no encryption key is configured.
	secrets crypto.VersionedCipher
	// lifetime is the application context. When it ends, every send in flight stops. Nil means
	// sends stop only at their own time limit.
	lifetime context.Context
	// dispatchSwitchWarnings holds one WarnBudget per provider type, keyed by normalized type. It rate-limits
	// the warning logged when an enabled provider is skipped because its type's switch is off.
	dispatchSwitchWarnings sync.Map
}

// NotificationServiceOption configures a NotificationService at construction time.
type NotificationServiceOption func(*NotificationService)

// WithLifetime sets the context whose end stops every send in flight (Charon shutting down).
// Sends started by SendExternal do not stop when the request that started them ends.
func WithLifetime(ctx context.Context) NotificationServiceOption {
	return func(s *NotificationService) {
		s.lifetime = ctx
	}
}

// WithSecretCipher sets the cipher used for stored notification credentials. Without it
// credentials are kept as entered.
func WithSecretCipher(c crypto.VersionedCipher) NotificationServiceOption {
	return func(s *NotificationService) {
		s.secrets = c
	}
}

// WithSlackURLValidator overrides the Slack webhook URL validator. Intended for use
// in tests that need to bypass real URL validation without mutating shared state.
func WithSlackURLValidator(fn func(string) error) NotificationServiceOption {
	return func(s *NotificationService) {
		s.validateSlackURL = fn
	}
}

// WithNotifyTransportWrapper overrides the *transport.Wrapper used to
// dispatch notifications through the extracted notify module's provider
// packages (buildNotifySender, notify_provider_adapter.go). Intended for
// tests that need to intercept outbound requests (e.g. a fake
// http.RoundTripper) without hitting a real network destination —
// production code builds a wrapper per dispatch in wrapperFor.
func WithNotifyTransportWrapper(w *transport.Wrapper) NotificationServiceOption {
	return func(s *NotificationService) {
		s.notifyWrapper = w
	}
}

func NewNotificationService(db *gorm.DB, mailService MailServiceInterface, opts ...NotificationServiceOption) *NotificationService {
	s := &NotificationService{
		DB:               db,
		mailService:      mailService,
		envAllowHTTP:     resolveNotifyAllowHTTP(),
		reservedGuard:    NewReservedListenerGuard(db),
		validateSlackURL: validateSlackWebhookURL,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// privateDestinationsAllowed reads the private-network opt-in. A missing row, a read error or no database
// means off, so the strict policy is the fallback.
func (s *NotificationService) privateDestinationsAllowed() bool {
	if s.DB == nil {
		return false
	}
	return s.getFeatureFlagValue(NotificationAllowPrivateDestinationsKey, false)
}

// providerChecksDestinationOnSave reports whether a provider type's address is checked when the provider is saved.
// These are the address-based types that have no other save-time check.
func providerChecksDestinationOnSave(providerType string) bool {
	switch normalizeProviderType(providerType) {
	case "webhook", "gotify", "ntfy":
		return true
	}
	return false
}

// checkProviderDestination runs the save-time address check. previous is the stored provider on update and nil on
// create. An update that leaves the address unchanged is not re-checked, so a provider whose address has since become
// unreachable can still be renamed or switched off.
func (s *NotificationService) checkProviderDestination(provider, previous *models.NotificationProvider) error {
	if !providerChecksDestinationOnSave(provider.Type) {
		return nil
	}
	if previous != nil && strings.TrimSpace(previous.URL) == strings.TrimSpace(provider.URL) {
		return nil
	}
	return validateProviderDestination(provider.URL, s.addressPolicyFor(provider.Type))
}

// addressPolicyFor resolves the outbound address policy for one provider type. The opt-in is read only for
// self-hosted server types, so public-service dispatch makes no settings query.
func (s *NotificationService) addressPolicyFor(providerType string) notifyAddressPolicy {
	selfHosted := providerUsesSelfHostedServer(providerType)
	privateOptIn := selfHosted && s.privateDestinationsAllowed()
	return resolveNotifyAddressPolicy(s.envAllowHTTP, selfHosted, privateOptIn)
}

// diagnosePrivateTestDestination returns ErrPrivateDestinationDisabled for a self-hosted provider whose
// server is private while the opt-in is off. Public-service types are never diagnosed.
func (s *NotificationService) diagnosePrivateTestDestination(provider models.NotificationProvider) error {
	destination, ok := providerDestinationURL(provider)
	if !ok {
		return nil
	}
	return diagnosePrivateDestination(destination, s.addressPolicyFor(provider.Type))
}

// wrapperFor returns the transport wrapper for one dispatch to providerType. The test override wins when
// set. Otherwise a wrapper is built for addressPolicyFor(providerType), so the policy follows the
// destination class of each provider.
func (s *NotificationService) wrapperFor(providerType string) *transport.Wrapper {
	if s.notifyWrapper != nil {
		return s.notifyWrapper
	}
	return newNotifyTransportWrapper(s.addressPolicyFor(providerType), s.reservedGuard.Check, notifyTransportProfileFor(providerType))
}

var allowedDiscordWebhookHosts = map[string]struct{}{
	"discord.com":        {},
	"canary.discord.com": {},
}

var slackWebhookRegex = regexp.MustCompile(`^https://hooks\.slack\.com/services/T[A-Za-z0-9_-]+/B[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)

func validateSlackWebhookURL(rawURL string) error {
	if !slackWebhookRegex.MatchString(rawURL) {
		return fmt.Errorf("invalid Slack webhook URL: must match https://hooks.slack.com/services/T.../B.../xxx")
	}
	return nil
}

func validateDiscordWebhookURL(rawURL string) error {
	parsedURL, err := neturl.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid Discord webhook URL: failed to parse URL; use the HTTPS webhook URL provided by Discord")
	}

	if strings.EqualFold(parsedURL.Scheme, "discord") {
		return nil
	}

	if !strings.EqualFold(parsedURL.Scheme, "https") {
		return fmt.Errorf("invalid Discord webhook URL: URL must use HTTPS and the hostname URL provided by Discord")
	}

	hostname := strings.ToLower(parsedURL.Hostname())
	if hostname == "" {
		return fmt.Errorf("invalid Discord webhook URL: missing hostname; use the HTTPS webhook URL provided by Discord")
	}

	if net.ParseIP(hostname) != nil {
		return fmt.Errorf("invalid Discord webhook URL: IP address hosts are not allowed; use the hostname URL provided by Discord (discord.com or canary.discord.com)")
	}

	if _, ok := allowedDiscordWebhookHosts[hostname]; !ok {
		return fmt.Errorf("invalid Discord webhook URL: host must be discord.com or canary.discord.com; use the hostname URL provided by Discord")
	}

	return nil
}

func validateDiscordProviderURL(providerType, rawURL string) error {
	if !strings.EqualFold(providerType, "discord") {
		return nil
	}

	return validateDiscordWebhookURL(rawURL)
}

// supportsJSONTemplates returns true if the provider type can use JSON templates.
// The legacy "generic" alias is accepted here only (see legacyJSONTemplateAliases).
func supportsJSONTemplates(providerType string) bool {
	spec, _ := lookupProviderType(providerType)
	return spec.JSONTemplates || legacyJSONTemplateAliases[normalizeProviderType(providerType)]
}

func isSupportedNotificationProviderType(providerType string) bool {
	_, ok := lookupProviderType(providerType)
	return ok
}

// IsSupportedNotificationProviderType reports whether Charon can send to the
// provider type. It is the single allowlist shared by the provider endpoints.
func IsSupportedNotificationProviderType(providerType string) bool {
	return isSupportedNotificationProviderType(providerType)
}

func (s *NotificationService) isDispatchEnabled(providerType string) bool {
	spec, ok := lookupProviderType(providerType)
	if !ok {
		return false
	}
	if spec.FlagKey == "" {
		return true
	}
	return s.getFeatureFlagValue(spec.FlagKey, spec.FlagDefault)
}

// ErrProviderTypeDisabled marks a test send refused because sending to the provider's type is switched off.
var ErrProviderTypeDisabled = errors.New("notification provider type is switched off")

// providerTypeDisabledError carries the fixed answer for a switched-off type. It names the type and the feature
// flag API call that switches it on, because there is no UI toggle.
type providerTypeDisabledError struct {
	message string
}

func (e *providerTypeDisabledError) Error() string { return e.message }

func (e *providerTypeDisabledError) Unwrap() error { return ErrProviderTypeDisabled }

// CheckProviderTypeSwitch refuses a test send when sending to providerType is switched off. It reads the same
// switch dispatch reads. Unknown types and types without a switch pass, so the type checks still answer them.
func (s *NotificationService) CheckProviderTypeSwitch(providerType string) error {
	normalized := normalizeProviderType(providerType)
	spec, ok := lookupProviderType(normalized)
	if !ok || spec.FlagKey == "" || s.isDispatchEnabled(normalized) {
		return nil
	}
	return &providerTypeDisabledError{message: fmt.Sprintf(
		`Test not sent: notifications to %s are switched off. Switch them on with the feature flag API: PUT /api/v1/feature-flags with {"%s": true}.`,
		normalized, spec.FlagKey)}
}

// providerBoxTicked reports whether the provider's notification box for eventType is ticked. Unknown event
// types are never ticked.
func providerBoxTicked(p models.NotificationProvider, eventType string) bool {
	box, ok := notificationEventBoxes[eventType]
	return ok && box(p)
}

// providerReceives reports whether a provider is sent a notification of eventType: its type is supported and
// sending to that type is switched on, and its box for eventType is ticked. Callers select enabled providers.
// SendExternal and SecurityEventSubscriptions both decide with this helper, so they cannot disagree.
func (s *NotificationService) providerReceives(p models.NotificationProvider, eventType string) bool {
	spec, ok := lookupProviderType(p.Type)
	if !ok || !providerBoxTicked(p, eventType) {
		return false
	}
	if s.isDispatchEnabled(p.Type) {
		return true
	}
	s.warnDispatchSwitchOff(p.Type, spec)
	return false
}

// dispatchSwitchWarnInterval is how often a provider type's switch-off warning may be logged.
const dispatchSwitchWarnInterval = time.Hour

// warnDispatchSwitchOff logs that an enabled, subscribed provider was skipped because its type's switch is off.
// The warning is budgeted to one per provider type per dispatchSwitchWarnInterval, so a burst of events
// produces a single line and the suppressed count is carried by the next line that is allowed.
func (s *NotificationService) warnDispatchSwitchOff(providerType string, spec providerTypeSpec) {
	normalized := normalizeProviderType(providerType)
	budget, _ := s.dispatchSwitchWarnings.LoadOrStore(normalized, ratelimit.NewWarnBudget(1, dispatchSwitchWarnInterval, nil))
	allowed, suppressed := budget.(*ratelimit.WarnBudget).Take()
	if !allowed {
		return
	}
	logger.Log().
		WithField("type", normalized).
		WithField("switch", spec.FlagKey).
		WithField("suppressed", suppressed).
		Warn("Notification provider skipped: its provider type is switched off")
}

func (s *NotificationService) getFeatureFlagValue(key string, fallback bool) bool {
	var setting models.Setting
	err := s.DB.Where("key = ?", key).First(&setting).Error
	if err != nil {
		return fallback
	}

	return parseFeatureFlag(setting.Value)
}

// parseFeatureFlag reads a stored boolean setting: "1", "true" or "yes" (any case, surrounding space ignored) are on.
func parseFeatureFlag(value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	return v == "1" || v == "true" || v == "yes"
}

// Internal Notifications (DB)

func (s *NotificationService) Create(nType models.NotificationType, title, message string) (*models.Notification, error) {
	notification := &models.Notification{
		Type:    nType,
		Title:   title,
		Message: message,
		Read:    false,
	}
	result := s.DB.Create(notification)
	return notification, result.Error
}

func (s *NotificationService) List(unreadOnly bool) ([]models.Notification, error) {
	var notifList []models.Notification
	query := s.DB.Order("created_at desc")
	if unreadOnly {
		query = query.Where("read = ?", false)
	}
	result := query.Find(&notifList)
	return notifList, result.Error
}

func (s *NotificationService) MarkAsRead(id string) error {
	return s.DB.Model(&models.Notification{}).Where("id = ?", id).Update("read", true).Error
}

func (s *NotificationService) MarkAllAsRead() error {
	return s.DB.Model(&models.Notification{}).Where("read = ?", false).Update("read", true).Error
}

// External Notifications (Custom Webhooks)

// detachedSendBase returns the base context for the sends one SendExternal call starts. It keeps the
// values of ctx but not its cancellation, and it ends when the service lifetime ends. release must be
// called once those sends have finished; it drops the lifetime registration and cancels the base.
func (s *NotificationService) detachedSendBase(ctx context.Context) (base context.Context, release func()) {
	base, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var stop func() bool
	if s.lifetime != nil {
		stop = context.AfterFunc(s.lifetime, cancel)
	}
	return base, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}

// sendContext returns the context for one send. It keeps the values and cancellation of base and ends
// after notificationSendTimeout.
func sendContext(base context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(base, notificationSendTimeout.Load())
}

// SendExternal sends a notification to every enabled provider that subscribes to eventType. Sends run in
// the background. Each one finishes, reaches its time limit, or stops when Charon shuts down; ending ctx
// does not stop them.
func (s *NotificationService) SendExternal(ctx context.Context, eventType, title, message string, data map[string]any) {
	var providers []models.NotificationProvider
	if err := s.DB.Where("enabled = ?", true).Find(&providers).Error; err != nil {
		logger.Log().WithError(err).Error("Failed to fetch notification providers")
		return
	}

	// Prepare data for templates
	if data == nil {
		data = make(map[string]any)
	}
	data["Title"] = title
	data["Message"] = message
	data["Time"] = time.Now().Format(time.RFC3339)
	data["EventType"] = eventType

	base, release := s.detachedSendBase(ctx)
	var sends sync.WaitGroup
	// Release the base once every send started below has finished. Runs even when no send was started.
	defer func() {
		go func() {
			sends.Wait()
			release()
		}()
	}()
	goSend := func(send func()) {
		sends.Add(1)
		go func() {
			defer sends.Done()
			send()
		}()
	}

	for _, provider := range providers {
		if !s.providerReceives(provider, eventType) {
			continue
		}
		if strings.ToLower(strings.TrimSpace(provider.Type)) == "email" {
			goSend(func() { s.dispatchEmailViaNotify(base, provider, eventType, title, message) })
			continue
		}
		if strings.ToLower(strings.TrimSpace(provider.Type)) == "webpush" {
			goSend(func() { s.dispatchWebPushViaNotify(base, provider, eventType, title, message, data) })
			continue
		}
		goSend(func() {
			if !supportsJSONTemplates(provider.Type) {
				logger.Log().WithField("provider", util.SanitizeForLog(provider.Name)).WithField("type", provider.Type).Warn("Provider type is not supported by notify-only runtime")
				return
			}
			s.dispatchViaNotify(base, provider, eventType, title, message, data)
		})
	}
}

// notifyMessageDataFromLegacyFlatMap extracts the host/service extras that
// legacyDetailedTemplate (notify_provider_adapter.go) reads via
// {{index .Data "HostName"}}/{{index .Data "HostIP"}}/
// {{index .Data "ServiceCount"}}/{{index .Data "Services"}} from the flat
// data map SendExternal callers (e.g. uptime_service.go's
// sendHostDownNotification) pass in, so a provider configured with the old
// "detailed" template keeps rendering the same host/IP/service-count/
// services values after cutover to the extracted notify module. Reading a
// missing key from a nil or incomplete map yields nil (renders as JSON
// null), matching the old flat-map template's behavior for callers that
// don't supply these optional fields (e.g. proxy_host/domain/cert/
// remote_server events).
func notifyMessageDataFromLegacyFlatMap(data map[string]any) map[string]any {
	return map[string]any{
		"HostName":     data["HostName"],
		"HostIP":       data["HostIP"],
		"ServiceCount": data["ServiceCount"],
		"Services":     data["Services"],
	}
}

// notifyMessageDataFor returns the notify.Message Data for a provider type. Pinglet's data takes flat
// scalars only, so it gets pingletMessageData. Every other type keeps the legacy four-key shape.
func notifyMessageDataFor(providerType string, data map[string]any) map[string]any {
	legacy := notifyMessageDataFromLegacyFlatMap(data)
	if normalizeProviderType(providerType) == pingletProviderType {
		return pingletMessageData(legacy)
	}
	return legacy
}

// dispatchViaNotify sends a notification through the extracted notify
// module (buildNotifySender, notify_provider_adapter.go). It builds
// a notify.Message from the caller-supplied source data
// (title/message/eventType plus the HostName/HostIP/ServiceCount/Services
// extras a caller may have supplied), then dispatches it through the
// provider-specific Sender, which routes through the shared
// *transport.Wrapper (wrapperFor) — gaining that wrapper's
// retry/backoff behavior for every dispatch that goes through this path.
func (s *NotificationService) dispatchViaNotify(ctx context.Context, p models.NotificationProvider, eventType, title, message string, data map[string]any) {
	p, err := s.providerWithCredential(p)
	if err != nil {
		logger.Log().WithError(err).WithField("provider_id", p.ID).Warn("Stored notification credential could not be opened")
		return
	}
	p = s.providerForSend(p)
	sender, err := buildNotifySender(p, s.wrapperFor(p.Type))
	if err != nil {
		logger.Log().WithError(err).WithField("provider", util.SanitizeForLog(p.Name)).Error("Failed to build notify sender")
		return
	}

	msg := notify.Message{
		Title:     title,
		Body:      message,
		EventType: eventType,
		Data:      notifyMessageDataFor(p.Type, data),
	}

	sendCtx, cancel := sendContext(ctx)
	defer cancel()
	if err := sender.Send(sendCtx, msg); err != nil {
		logNotifySendFailure(p, msg, err)
	}
}

// dispatchEmailViaNotify sends an email notification through the extracted
// notify module's email package (NewNotifyEmailConfig, notify_email_adapter.go).
// It runs in a goroutine; all errors are logged rather than returned.
//
// Behavior note: a template-rendering failure still
// results in the notification being sent, using a manually built plain
// HTML body — see mailServiceTemplateRendererAdapter.Render's doc comment
// (notify_email_adapter.go) for where that fallback now lives. Only a real
// Mailer/SMTP transport failure (mailServiceMailerAdapter.Send) causes this
// function's error branch to fire.
func (s *NotificationService) dispatchEmailViaNotify(ctx context.Context, p models.NotificationProvider, eventType, title, message string) {
	if s.mailService == nil || !s.mailService.IsConfigured() {
		logger.Log().WithField("provider", util.SanitizeForLog(p.Name)).Warn("Email provider is not configured, skipping dispatch")
		return
	}

	recipients := parseEmailRecipients(p.URL)
	if len(recipients) == 0 {
		logger.Log().WithField("provider", util.SanitizeForLog(p.Name)).Warn("Email provider has no recipients configured")
		return
	}

	client := email.New(NewNotifyEmailConfig(s.mailService, recipients))

	msg := notify.Message{
		Title:     title,
		Body:      message,
		EventType: eventType,
	}

	sendCtx, cancel := sendContext(ctx)
	defer cancel()

	if err := client.Send(sendCtx, msg); err != nil {
		logger.Log().WithError(err).WithField("provider", util.SanitizeForLog(p.Name)).Error("Failed to send email notification")
	}
}

// parseEmailRecipients splits a NotificationProvider's comma-separated URL
// field into a trimmed, non-empty recipient list. Shared by
// dispatchEmailViaNotify and TestEmailProvider's notify-path counterpart.
func parseEmailRecipients(rawURL string) []string {
	rawRecipients := strings.Split(rawURL, ",")
	recipients := make([]string, 0, len(rawRecipients))
	for _, r := range rawRecipients {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			recipients = append(recipients, trimmed)
		}
	}
	return recipients
}

func emailTemplateForEventType(eventType string) string {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case NotificationEventSecurityWAF, NotificationEventSecurityACL, NotificationEventSecurityRateLimit, NotificationEventSecurityCrowdSec:
		return "email_security_alert.html"
	case "cert", "cert_expiry":
		return "email_ssl_event.html"
	case "uptime":
		return "email_uptime_event.html"
	default:
		return "email_system_event.html"
	}
}

// validateDiscordProviderURLFunc is a test hook for Discord webhook URL validation.
// In tests, you can override this to bypass strict hostname checks for localhost testing.
var validateDiscordProviderURLFunc = validateDiscordProviderURL

func (s *NotificationService) TestProvider(provider models.NotificationProvider) error {
	return s.TestProviderContext(context.Background(), provider)
}

// TestProviderContext is TestProvider for a caller with a request context; the template check stops when ctx ends.
func (s *NotificationService) TestProviderContext(ctx context.Context, provider models.NotificationProvider) error {
	providerType := strings.ToLower(strings.TrimSpace(provider.Type))
	if !isSupportedNotificationProviderType(providerType) {
		return fmt.Errorf("unsupported provider type: %s", providerType)
	}
	if err := s.CheckProviderTypeSwitch(providerType); err != nil {
		return err
	}

	if err := validateDiscordProviderURLFunc(providerType, provider.URL); err != nil {
		return err
	}

	if !supportsJSONTemplates(providerType) {
		return fmt.Errorf("provider type %q does not support JSON templates", providerType)
	}

	// Refused before any destination is checked or request is made, so a broken stored template sends nothing.
	if err := s.CheckProviderTemplateContext(ctx, provider); err != nil {
		return err
	}
	provider, err := s.providerWithCredential(provider)
	if err != nil {
		return err
	}
	if normalizeProviderType(provider.Type) == "ntfy" {
		// Send Test keeps the test event only (E8.4): the test is the send the user asked for.
		if err := s.checkNtfyTopic(provider, []notify.Message{sendTestMessage(provider.Type)}); err != nil {
			return err
		}
	}

	return s.testProviderViaNotify(provider)
}

// testProviderViaNotify sends a test notification for an opened provider through the
// extracted notify module (buildNotifySender, notify_provider_adapter.go).
func (s *NotificationService) testProviderViaNotify(provider models.NotificationProvider) error {
	provider, err := s.resolveSavedTemplate(provider)
	if err != nil {
		return err
	}
	if diagErr := s.diagnosePrivateTestDestination(provider); diagErr != nil {
		return diagErr
	}
	sender, err := buildNotifySender(provider, s.wrapperFor(provider.Type))
	if err != nil {
		return fmt.Errorf("build notify sender: %w", err)
	}

	return sender.Send(context.Background(), sendTestMessage(provider.Type))
}

// TestEmailProvider sends a test email to the recipients configured in
// provider.URL, dispatched through the extracted notify module's email
// package (providers/email) the same way TestEmailProvider's real-dispatch
// counterpart (dispatchEmailViaNotify) is. It bypasses the JSON-template
// path used by TestProvider.
//
// This uses its own inline email.Config, rather than NewNotifyEmailConfig
// (notify_email_adapter.go), because the test-send subject prefix
// ("[Charon Test] ") and forced "email_system_event.html" template differ
// from NewNotifyEmailConfig's production values ("[Charon Alert] " and
// emailTemplateForEventType's event-type-based mapping) — matching the old
// TestEmailProvider's hardcoded subject/template exactly.
//
// Behavior note: see dispatchEmailViaNotify's comment — like that path,
// this still falls back to a manually built plain HTML body (via
// mailServiceTemplateRendererAdapter.Render) when template rendering fails,
// and still sends/succeeds. Only a real Mailer/SMTP transport failure
// causes this function to return an error.
func (s *NotificationService) TestEmailProvider(provider models.NotificationProvider) error {
	if err := s.CheckProviderTypeSwitch("email"); err != nil {
		return err
	}
	if s.mailService == nil || !s.mailService.IsConfigured() {
		return fmt.Errorf("email service is not configured; configure SMTP settings before testing email providers")
	}

	recipients := parseEmailRecipients(provider.URL)
	if len(recipients) == 0 {
		return fmt.Errorf("no recipients configured; add at least one recipient email address")
	}

	cfg := email.Config{
		Recipients:    recipients,
		SubjectPrefix: "[Charon Test] ",
		TemplateName: func(notify.Message) string {
			return "email_system_event.html"
		},
		Renderer: &mailServiceTemplateRendererAdapter{mailService: s.mailService},
		Mailer:   &mailServiceMailerAdapter{mailService: s.mailService},
	}
	client := email.New(cfg)

	msg := notify.Message{
		Title:     "Test Notification",
		Body:      "This is a test notification from Charon. If you received this email, your email notification provider is configured correctly.",
		EventType: "test",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return client.Send(ctx, msg)
}

// ListTemplates returns all external notification templates stored in the database.
func (s *NotificationService) ListTemplates() ([]models.NotificationTemplate, error) {
	var list []models.NotificationTemplate
	if err := s.DB.Order("created_at desc").Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// GetTemplate returns a single notification template by its ID.
func (s *NotificationService) GetTemplate(id string) (*models.NotificationTemplate, error) {
	var t models.NotificationTemplate
	if err := s.DB.Where("id = ?", id).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// ErrTemplateNotFound is returned when an update names a saved template that does not exist.
var ErrTemplateNotFound = errors.New("notification template not found")

// ErrSavedTemplateUnreadable is returned when a provider's saved template cannot be read from the database. Send falls
// back to Minimal; Send Test and Preview answer with a server error.
var ErrSavedTemplateUnreadable = errors.New("saved notification template could not be read")

// unknownTemplateMessage answers a template selection that is neither built in nor a saved template that exists.
const unknownTemplateMessage = "Choose minimal, detailed, custom or a saved template that still exists"

// CreateTemplate checks the text of a new saved template (E3.7) and stores it. A new template has no linked
// providers, so only the JSON-only check can apply to it. The ID is always generated here: a client-sent ID is
// replaced, because clients never choose record IDs.
func (s *NotificationService) CreateTemplate(t *models.NotificationTemplate) error {
	return s.CreateTemplateContext(context.Background(), t)
}

// CreateTemplateContext is CreateTemplate for a caller with a request context. The whole check shares one budget,
// and a context that ends before the check finishes saves nothing.
func (s *NotificationService) CreateTemplateContext(ctx context.Context, t *models.NotificationTemplate) error {
	t.ID = uuid.New().String()
	if err := s.checkSavedTemplateText(ctx, "", t.Config); err != nil {
		return err
	}
	return s.DB.Create(t).Error
}

// UpdateTemplate saves updates to an existing notification template. The text is checked only when it changes,
// so a rename or a new description always saves (E3.7). An unknown ID is ErrTemplateNotFound, never a new row.
func (s *NotificationService) UpdateTemplate(t *models.NotificationTemplate) error {
	return s.UpdateTemplateContext(context.Background(), t)
}

// UpdateTemplateContext is UpdateTemplate for a caller with a request context. See CreateTemplateContext.
func (s *NotificationService) UpdateTemplateContext(ctx context.Context, t *models.NotificationTemplate) error {
	existing, err := s.GetTemplate(t.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrTemplateNotFound
	}
	if err != nil {
		return fmt.Errorf("load notification template: %w", err)
	}
	if t.Config != existing.Config {
		if err := s.checkSavedTemplateText(ctx, t.ID, t.Config); err != nil {
			return err
		}
	}
	t.CreatedAt = existing.CreatedAt
	return s.DB.Save(t).Error
}

// checkSavedTemplateText checks the text of a saved template before it is stored. Each provider that uses the
// template (its selector is the template ID) gets the realistic check for its own type, with the template text as
// its custom text. A template that no provider uses gets the JSON-only check for every real event type. Failures
// name the template field, so the client can tell them from a provider's config error.
func (s *NotificationService) checkSavedTemplateText(ctx context.Context, templateID, text string) error {
	// One budget covers the whole save. Every per-type check below derives from it, so the budget is never restarted.
	ctx, cancel := context.WithTimeout(ctx, templateCheckBudget)
	defer cancel()
	if err := templateCheckStopped(ctx); err != nil {
		return asSavedTemplateError(err)
	}
	var linked []models.NotificationProvider
	if templateID != "" {
		all, err := linkedProviders(s.DB, templateID)
		if err != nil {
			return err
		}
		// A row of a type with no JSON body never sends the template, so it cannot block an edit.
		linked, _ = splitJSONProviders(all)
	}
	if len(linked) == 0 {
		return asSavedTemplateError(checkCustomTemplateText(ctx, models.NotificationProvider{}, text, validateTemplatePayloadJSON))
	}

	// One check per provider type (E3.10). A refusal names every linked provider of the refused type. The names
	// are provider names only: the template text never appears in the message.
	var order []string
	byType := make(map[string][]models.NotificationProvider)
	for _, p := range linked {
		typ := normalizeProviderType(p.Type)
		if _, seen := byType[typ]; !seen {
			order = append(order, typ)
		}
		byType[typ] = append(byType[typ], p)
	}

	var refused []string
	var first *ProviderValidationError
	refusedTypes := make(map[string]bool)
	for _, typ := range order {
		probe := byType[typ][0]
		probe.Template = "custom"
		probe.Config = text
		err := s.validateCustomProviderTemplate(ctx, &probe, nil)
		if stopped := templateCheckStopped(ctx); stopped != nil {
			// The shared budget or the request ended during this check. The run is over: no later type is checked and
			// nothing is saved, so the template is never stored unchecked.
			return asSavedTemplateError(stopped)
		}
		if err == nil {
			continue
		}
		var validationErr *ProviderValidationError
		if !errors.As(err, &validationErr) {
			return err
		}
		refusedTypes[typ] = true
		if first == nil {
			first = validationErr
		}
		for _, p := range byType[typ] {
			refused = append(refused, p.Name)
		}
	}
	// The topic comes from each ntfy provider's own URL, so it is checked per provider (E8.3). A type already refused
	// above is not counted again. A provider that already has no usable topic under its stored template was broken
	// before this edit, so the edit did not cause it and it does not block the edit. Neither does a provider whose
	// credential cannot be opened: it cannot send at all.
	for _, row := range linked {
		if normalizeProviderType(row.Type) != "ntfy" || refusedTypes["ntfy"] {
			continue
		}
		p, err := s.providerWithCredential(row)
		if err != nil {
			logger.Log().WithError(err).WithField("provider_id", p.ID).Warn("Notification provider skipped in the template check: its stored credential could not be opened")
			continue
		}
		messages := realisticProbeMessages(p.Type)
		if errors.Is(s.checkNtfyTopic(p, messages), errNtfyTopicUnusable) {
			continue
		}
		probe := p
		probe.Template = "custom"
		probe.Config = text
		err = s.checkNtfyTopic(probe, messages)
		if err == nil {
			continue
		}
		if !errors.Is(err, errNtfyTopicUnusable) {
			return err
		}
		if first == nil {
			first = &ProviderValidationError{Field: "template", Message: ntfyTemplateTopicMessage, Err: errNtfyTopicUnusable}
		}
		refused = append(refused, p.Name)
	}
	if stopped := templateCheckStopped(ctx); stopped != nil {
		return asSavedTemplateError(stopped)
	}
	if first == nil {
		return nil
	}
	return &ProviderValidationError{
		Field:   "template",
		Message: fmt.Sprintf("%s (providers that would not send it: %s)", first.Message, strings.Join(refused, ", ")),
		Err:     first.Err,
	}
}

// linkedProviders returns the providers whose selector is the given saved template ID, ordered by name. It reads
// through db, so a caller inside a transaction checks and acts on the same rows.
func linkedProviders(db *gorm.DB, templateID string) ([]models.NotificationProvider, error) {
	var linked []models.NotificationProvider
	if err := db.Where("template = ?", templateID).Order("name asc").Find(&linked).Error; err != nil {
		return nil, fmt.Errorf("list providers using notification template: %w", err)
	}
	return linked, nil
}

// hasNoJSONBody reports whether providerType is a known type whose sends carry no JSON body built from a template.
func hasNoJSONBody(providerType string) bool {
	_, known := lookupProviderType(providerType)
	return known && !supportsJSONTemplates(providerType)
}

// splitJSONProviders splits linked providers into those whose type sends a JSON body built from the template, and
// the rest. The rest never render the template, so they neither block an edit nor a delete.
func splitJSONProviders(linked []models.NotificationProvider) (jsonProviders, others []models.NotificationProvider) {
	for _, p := range linked {
		if supportsJSONTemplates(p.Type) {
			jsonProviders = append(jsonProviders, p)
		} else {
			others = append(others, p)
		}
	}
	return jsonProviders, others
}

// validateTemplatePayloadJSON is the only payload rule for a saved template that no provider uses: the rendered
// text must be valid JSON.
func validateTemplatePayloadJSON(rendered string) error {
	if !json.Valid([]byte(rendered)) {
		return errors.New("rendered template is not valid JSON")
	}
	return nil
}

// asSavedTemplateError names the template field on a check failure. Other errors pass through unchanged.
func asSavedTemplateError(err error) error {
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) {
		return &ProviderValidationError{Field: "template", Message: validationErr.Message, Err: validationErr.Err}
	}
	return err
}

// TemplateInUseError is returned when a saved template is still used by providers (E3.6). Providers lists their
// names, ordered by name, so the client can show which ones to change first.
type TemplateInUseError struct {
	Providers []string
}

func (e *TemplateInUseError) Error() string {
	return "notification template is used by providers: " + strings.Join(e.Providers, ", ")
}

// DeleteTemplate removes a saved template by its ID. The check for linked providers, the reset of the rows that never
// send it, and the delete run in one transaction. A provider that is saved after the delete may still name the removed
// template: its sends then fall back to Minimal with a warning (E3.4), so the write does not re-check it. An unknown ID
// is ErrTemplateNotFound.
//
// A linked provider whose type sends a JSON body blocks the delete (E3.6). A linked provider of another type (email)
// is set back to Minimal, so the delete works for a template only such rows use.
func (s *NotificationService) DeleteTemplate(id string) error {
	return s.DB.Transaction(func(tx *gorm.DB) error {
		var existing models.NotificationTemplate
		if err := tx.Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTemplateNotFound
			}
			return fmt.Errorf("load notification template: %w", err)
		}

		linked, err := linkedProviders(tx, id)
		if err != nil {
			return err
		}
		blocking, others := splitJSONProviders(linked)
		if len(blocking) > 0 {
			names := make([]string, 0, len(blocking))
			for _, p := range blocking {
				names = append(names, p.Name)
			}
			return &TemplateInUseError{Providers: names}
		}
		if len(others) > 0 {
			if err := tx.Model(&models.NotificationProvider{}).Where("template = ?", id).Update("template", "minimal").Error; err != nil {
				return fmt.Errorf("reset providers that do not send templates: %w", err)
			}
		}

		if err := tx.Delete(&models.NotificationTemplate{}, "id = ?", id).Error; err != nil {
			return fmt.Errorf("delete notification template: %w", err)
		}
		return nil
	})
}

// RenderTemplate renders a provider template with provided data and returns
// the rendered JSON string and the parsed object for previewing/validation.
func (s *NotificationService) RenderTemplate(p models.NotificationProvider, data map[string]any) (resp string, parsed any, err error) {
	p, err = s.resolveSavedTemplate(p)
	if err != nil {
		return "", nil, err
	}
	if normalizeProviderType(p.Type) == pingletProviderType {
		return renderPingletPreview(p, data)
	}
	if normalizeProviderType(p.Type) == appriseProviderType {
		return renderApprisePreview(p, data)
	}
	if normalizeProviderType(p.Type) == "email" {
		return "", nil, ErrPreviewUnavailable
	}
	return renderJSONPreview(p, data)
}

// Provider Management

func (s *NotificationService) ListProviders() ([]models.NotificationProvider, error) {
	var providers []models.NotificationProvider
	result := s.DB.Find(&providers)
	return providers, result.Error
}

// CreateProvider validates and stores a new provider. sentColumns are the defaulted columns the client sent (see
// SentDefaultColumns), so an event box sent as false is stored as false instead of its column default (see
// CreateKeepingSent). Callers that send no columns get the plain create. ClearToken is ignored: there is no
// stored credential to remove yet.
func (s *NotificationService) CreateProvider(provider *models.NotificationProvider, sentColumns ...string) error {
	return s.CreateProviderContext(context.Background(), provider, sentColumns...)
}

// CreateProviderContext is CreateProvider for a caller with a request context. The template check shares one budget
// and stops when ctx ends, so a cancelled save stores nothing.
func (s *NotificationService) CreateProviderContext(ctx context.Context, provider *models.NotificationProvider, sentColumns ...string) error {
	provider.Type = strings.ToLower(strings.TrimSpace(provider.Type))
	if !isSupportedNotificationProviderType(provider.Type) {
		return fmt.Errorf("unsupported provider type")
	}

	if err := validateDiscordProviderURLFunc(provider.Type, provider.URL); err != nil {
		return legacyProviderValidationError(err)
	}

	// A required credential is checked before any type-specific validation, so a blank one is always a form
	// error on the token field and never reaches code that assumes it is present.
	if providerTokenRequired(provider.Type) && strings.TrimSpace(provider.Token) == "" {
		return &ProviderValidationError{Field: "token", Message: missingTokenMessage(provider.Type)}
	}

	if err := s.checkProviderDestination(provider, nil); err != nil {
		return err
	}

	if provider.Type == "slack" {
		if err := s.validateSlackURL(strings.TrimSpace(provider.Token)); err != nil {
			return legacyProviderValidationError(err)
		}
	}

	if !ProviderTypeHasToken(provider.Type) {
		provider.Token = ""
	}

	if provider.Type == pingletProviderType {
		cfg, err := normalizePingletSettings(provider.Pinglet, s.addressPolicyFor(pingletProviderType))
		if err != nil {
			return err
		}
		if err := validatePingletAPIKey(provider.Token); err != nil {
			return err
		}
		if err := storePingletSettings(provider, cfg); err != nil {
			return err
		}
	}

	if provider.Type == appriseProviderType {
		cfg, err := normalizeAppriseSettings(provider.Apprise, s.addressPolicyFor(appriseProviderType))
		if err != nil {
			return err
		}
		if _, _, err := parseAppriseBasicAuth(provider.Token); err != nil {
			return err
		}
		if err := storeAppriseSettings(provider, cfg); err != nil {
			return err
		}
	}

	if err := s.validateCustomProviderTemplate(ctx, provider, nil); err != nil {
		return err
	}
	if err := s.checkNtfyTopicOnSave(provider, nil); err != nil {
		return err
	}
	if err := s.sealProviderToken(provider); err != nil {
		return err
	}
	return s.DB.Transaction(func(tx *gorm.DB) error {
		return CreateKeepingSent(tx, provider, sentColumns)
	})
}

func (s *NotificationService) UpdateProvider(provider *models.NotificationProvider) error {
	return s.UpdateProviderContext(context.Background(), provider)
}

// UpdateProviderContext is UpdateProvider for a caller with a request context. See CreateProviderContext.
func (s *NotificationService) UpdateProviderContext(ctx context.Context, provider *models.NotificationProvider) error {
	// Fetch existing provider to check type
	var existing models.NotificationProvider
	if err := s.DB.Where("id = ?", provider.ID).First(&existing).Error; err != nil {
		return err
	}

	// Block type mutation for existing providers to avoid cross-provider token/schema confusion
	if strings.TrimSpace(provider.Type) != "" && provider.Type != existing.Type {
		return fmt.Errorf("cannot change provider type for existing providers")
	}
	provider.Type = existing.Type

	if !isSupportedNotificationProviderType(provider.Type) {
		return fmt.Errorf("unsupported provider type")
	}

	if err := validateDiscordProviderURLFunc(provider.Type, provider.URL); err != nil {
		return legacyProviderValidationError(err)
	}

	if err := s.checkProviderDestination(provider, &existing); err != nil {
		return err
	}

	// The stored credential is kept when the request sends none, unless clear_token removes it. A type
	// without a credential keeps nothing. Only a new credential is sealed and written.
	credential := provider.Token
	sentToken := strings.TrimSpace(credential) != ""
	clearCredential, err := tokenClearRequested(provider.Type, provider.ClearToken, sentToken)
	if err != nil {
		return err
	}
	replaceCredential := true
	switch {
	case !ProviderTypeHasToken(provider.Type):
		credential = ""
	case !sentToken:
		replaceCredential = false
	}

	// A stored credential follows the server URL only while the origin stays the same. Any other change needs
	// a credential in this request, or clear_token to remove it.
	if providerBindsTokenToOrigin(provider.Type) && existing.HasStoredToken() && !replaceCredential && !clearCredential &&
		originChanged(existing.URL, provider.URL) {
		return &ProviderValidationError{Field: "token", Message: "Enter the token again, or remove it, when changing the server URL"}
	}

	if provider.Type == "slack" && replaceCredential {
		// An unreadable stored credential never equals the new one, so the new one is validated.
		existingToken, openErr := s.openProviderToken(existing)
		if openErr != nil {
			existingToken = ""
		}
		if strings.TrimSpace(credential) != existingToken {
			if err := s.validateSlackURL(strings.TrimSpace(credential)); err != nil {
				return legacyProviderValidationError(err)
			}
		}
	}

	if provider.Type == pingletProviderType {
		if err := preparePingletUpdate(provider, existing, replaceCredential, credential, s.addressPolicyFor(pingletProviderType)); err != nil {
			return err
		}
	}

	if provider.Type == appriseProviderType {
		if err := prepareAppriseUpdate(provider, existing, clearCredential, replaceCredential, credential, s.addressPolicyFor(appriseProviderType)); err != nil {
			return err
		}
	}

	if err := s.validateCustomProviderTemplate(ctx, provider, &existing); err != nil {
		return err
	}
	if err := s.checkNtfyTopicOnSave(provider, &existing); err != nil {
		return err
	}

	// The answer reflects the stored credential, whether or not this request replaced it.
	provider.TokenEnc, provider.TokenKeyVersion, provider.LegacyToken = existing.TokenEnc, existing.TokenKeyVersion, existing.LegacyToken
	if clearCredential {
		provider.TokenEnc, provider.TokenKeyVersion, provider.LegacyToken = "", 0, ""
	}
	updates := map[string]any{
		"name":                               provider.Name,
		"type":                               provider.Type,
		"url":                                provider.URL,
		"config":                             provider.Config,
		"template":                           provider.Template,
		"enabled":                            provider.Enabled,
		"notify_proxy_hosts":                 provider.NotifyProxyHosts,
		"notify_remote_servers":              provider.NotifyRemoteServers,
		"notify_domains":                     provider.NotifyDomains,
		"notify_certs":                       provider.NotifyCerts,
		"notify_uptime":                      provider.NotifyUptime,
		"notify_security_waf_blocks":         provider.NotifySecurityWAFBlocks,
		"notify_security_acl_denies":         provider.NotifySecurityACLDenies,
		"notify_security_rate_limit_hits":    provider.NotifySecurityRateLimitHits,
		"notify_security_crowdsec_decisions": provider.NotifySecurityCrowdSecDecisions,
	}
	if providerHasTypedSettings(provider.Type) {
		// A typed-settings type owns service_config; every other type's stored value is left as it is.
		updates["service_config"] = provider.ServiceConfig
	}
	if replaceCredential {
		provider.Token = credential
		if err := s.sealProviderToken(provider); err != nil {
			return err
		}
		updates["token"] = provider.LegacyToken
		updates["token_enc"] = provider.TokenEnc
		updates["token_key_version"] = provider.TokenKeyVersion
	}
	if clearCredential {
		updates["token"] = ""
		updates["token_enc"] = ""
		updates["token_key_version"] = 0
	}

	return s.writeProviderUpdate(provider.ID, existing, updates)
}

// ErrProviderChanged is returned when a provider row changed between the read and the write of an update. The
// handler answers it with a conflict so the admin reloads and submits again.
var ErrProviderChanged = errors.New("notification provider changed while it was being saved")

// writeProviderUpdate applies updates only while the columns that validation read are unchanged: the server
// address, the stored credential columns and the typed service config. A row changed by another request
// makes the write match nothing, which is reported as ErrProviderChanged.
func (s *NotificationService) writeProviderUpdate(id string, existing models.NotificationProvider, updates map[string]any) error {
	result := s.DB.Model(&models.NotificationProvider{}).
		Where("id = ?", id).
		Where("COALESCE(url, '') = ? AND COALESCE(token, '') = ? AND COALESCE(token_enc, '') = ?",
			existing.URL, existing.LegacyToken, existing.TokenEnc).
		Where("COALESCE(token_key_version, 0) = ? AND COALESCE(service_config, '') = ?",
			existing.TokenKeyVersion, existing.ServiceConfig).
		Updates(updates)
	if result.Error != nil {
		return fmt.Errorf("update notification provider: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrProviderChanged
	}
	return nil
}

// tokenClearRequested validates a clear_token update and reports whether the stored credential is removed. A
// request that also sends a token is refused, and so is one for a type whose credential is required. A type
// with no credential has nothing to remove, so the flag changes nothing there.
func tokenClearRequested(providerType string, clearToken, sentToken bool) (bool, error) {
	if !clearToken {
		return false, nil
	}
	if sentToken {
		return false, &ProviderValidationError{Field: "token", Message: "Clear the saved token or enter a new one, not both"}
	}
	if ProviderTypeHasToken(providerType) && !providerTokenRemovable(providerType) {
		return false, &ProviderValidationError{Field: "token", Message: "This provider needs its token, so the token cannot be removed"}
	}
	return true, nil
}

// CustomTemplateRefusalMessage answers a custom template that renders a payload which is not valid for every
// message, or which the provider type does not accept. It names the fix. It never quotes the template, the probe
// text or the rendered payload. The wording matches the send-time refusal in the handlers.
const CustomTemplateRefusalMessage = "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value"

// CustomTemplateLimitMessage answers a custom template that goes over a rendering limit: its text, its output, its loop
// steps or its render time. It states the limits so the user knows what to shorten. It never quotes the template or
// the output. The numbers follow the Hermes render limits pinned in go.mod.
const CustomTemplateLimitMessage = "The custom template is over a rendering limit. Templates may be up to 10 KB, render to at most 1 MB, run at most 100,000 loop steps, nest at most 100 levels and build at most 8 MB of text from function results. One render may take at most 5 seconds, and checking a template takes at most 10 seconds in total. Shorten the template or its loops, then try again"

// realisticProbeText holds an apostrophe, quotes, a backslash, a tab and line breaks: the characters that break a
// template which inserts a value without toJSON (N12, E3.13).
const realisticProbeText = "It's \"quoted\" with a \\ backslash,\na tab\there and a line break"

// realisticProbeServices are the service entries the probes carry. They are monitorDownInfo, the shape a real
// service-down send passes, and their names and text carry the awkward characters.
func realisticProbeServices() []monitorDownInfo {
	return []monitorDownInfo{
		{ID: "probe-1", Name: "It's \"svc\"", URL: "https://example.invalid/a\\b", Message: realisticProbeText, PreviousUptime: "99%"},
		{ID: "probe-2", Name: "plain service", URL: "https://example.invalid/c", Message: "down", PreviousUptime: "100%"},
	}
}

// realisticProbeMessages are the messages every custom template is rendered with before it is accepted, for one
// provider type. Each real event type (notificationEventTypes, which includes "test") is rendered with three event
// shapes: full host data (proxy host, uptime), a batched service-down alert with no host IP, and no event data. Each
// shape is flat data built as a real send builds it, then passed through notifyMessageDataFor, so a probe never
// carries a key a real send does not have.
func realisticProbeMessages(providerType string) []notify.Message {
	services := realisticProbeServices()
	host := map[string]any{"HostName": "web's \"host\"\nline", "ServiceCount": len(services), "Services": services}
	full := map[string]any{"HostIP": "192.0.2.10"}
	for key, value := range host {
		full[key] = value
	}
	shapes := []map[string]any{full, host, nil}

	var probes []notify.Message
	for _, eventType := range notificationEventTypes() {
		for _, flat := range shapes {
			probes = append(probes, notify.Message{
				Title:     "Charon's \"probe\"",
				Body:      realisticProbeText,
				EventType: eventType,
				Data:      notifyMessageDataFor(providerType, flat),
			})
		}
	}
	return probes
}

// sendTestMessage is the message Send Test sends. Its event data has the shape a real send has for the type, so a
// template that reads event data behaves in the test as it does for a real event.
func sendTestMessage(providerType string) notify.Message {
	return notify.Message{
		Title:     "Test Notification",
		Body:      "This is a test notification from Charon",
		EventType: "test",
		Data:      notifyMessageDataFor(providerType, nil),
	}
}

// checkCustomTemplateText refuses a custom template that does not produce a valid payload for every realistic
// message. A template that does not render for a plain sentence is refused with the legacy message, as before.
// Any other failure is refused with CustomTemplateRefusalMessage. For Pinglet and Apprise, validate checks each
// rendered payload. For every other JSON type, the real sender of that type builds the body with a capturing
// transport, so the provider's own payload rules (for example discord content or embeds) run on each probe. Nothing
// here quotes the template, the probe text or the rendered payload.
func checkCustomTemplateText(ctx context.Context, p models.NotificationProvider, template string, validate func(rendered string) error) error {
	ctx, cancel := context.WithTimeout(ctx, templateCheckBudget)
	defer cancel()
	if err := templateCheckStopped(ctx); err != nil {
		return err
	}
	plain := notify.Message{Title: "Preview", Body: "Preview", EventType: "preview"}
	if rendered, _, err := webhook.RenderPreview(template, plain); err != nil {
		// RenderPreview returns the rendered text only when the text is not JSON. That is a refusal, not a syntax error.
		if rendered == "" {
			if IsTemplateLimitError(err) {
				return templateLimitError()
			}
			return templateSyntaxError(fmt.Errorf("invalid custom template: %w", err))
		}
		return templateInvalidJSONError()
	}
	for _, msg := range realisticProbeMessages(p.Type) {
		if err := templateCheckStopped(ctx); err != nil {
			return err
		}
		if err := checkCustomTemplateProbe(p, template, msg, validate); err != nil {
			return err
		}
	}
	return nil
}

// templateCheckBudget bounds the whole check of one save or one preview: the plain render and every probe, across
// every provider type it covers, share it. A render that starts just inside the budget can run a little past it, because
// Hermes renders take no context and are bounded by their own limits. It is a variable so tests can shrink it.
var templateCheckBudget = 10 * time.Second

// templateCheckStopped reports why a template check must stop before its next render. A spent budget is refused with
// the limit message. A request that ended is reported as its context error.
func templateCheckStopped(ctx context.Context) error {
	switch err := ctx.Err(); {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return templateLimitError()
	default:
		return err
	}
}

// checkCustomTemplateProbe renders template with one probe message and checks the payload it gives.
func checkCustomTemplateProbe(p models.NotificationProvider, template string, msg notify.Message, validate func(string) error) error {
	if validate != nil {
		rendered, _, err := webhook.RenderPreview(template, msg)
		if err != nil {
			return templateProbeRenderError(err)
		}
		if err := validate(rendered); err != nil {
			var validationErr *ProviderValidationError
			if errors.As(err, &validationErr) {
				return validationErr
			}
			return templateRefusedError()
		}
		return nil
	}

	// The real sender of this type, with the template as the custom text and the preview's placeholder destination.
	// Its error can quote the payload, so it is never wrapped or returned.
	withTemplate := p
	withTemplate.Config = template
	body, err := renderPreviewBody(previewProviderFor(withTemplate), msg)
	if err != nil {
		return templateProbeRenderError(err)
	}
	if !json.Valid([]byte(body)) {
		return templateRefusedError()
	}
	return nil
}

// templateProbeRenderError is the failure for a probe whose template does not render: a template over a rendering
// limit gets the limit message, and any other render failure is refused as a payload the provider does not allow.
func templateProbeRenderError(err error) error {
	if IsTemplateLimitError(err) {
		return templateLimitError()
	}
	return templateRefusedError()
}

// templateLimitError is the failure for a custom template that goes over a rendering limit.
func templateLimitError() error {
	return &ProviderValidationError{Field: "config", Message: CustomTemplateLimitMessage}
}

// templateSyntaxError is the failure for a custom template that does not render at all. It answers the legacy
// message and names the config field.
func templateSyntaxError(err error) error {
	return &ProviderValidationError{Field: "config", Message: legacyProviderValidationMessage, Err: err}
}

// templateRefusedError is the failure for a custom template that renders, but not with realistic text.
func templateRefusedError() error {
	return &ProviderValidationError{Field: "config", Message: CustomTemplateRefusalMessage}
}

// invalidTemplateJSONMessage answers a custom template whose plain text is not valid JSON, for example a trailing
// comma or a missing brace. Quoting toJSON does not fix that, so it gets its own message.
const invalidTemplateJSONMessage = "The template does not produce valid JSON. Check the commas, braces and quotes, and wrap each inserted value in toJSON"

// templateInvalidJSONError is the failure for a custom template whose plain render is not JSON.
func templateInvalidJSONError() error {
	return &ProviderValidationError{Field: "config", Message: invalidTemplateJSONMessage}
}

// templateSelectionUnchanged reports whether an update keeps the template selection and the custom text of the
// stored provider. A create has nothing stored, so it is never unchanged (E3.15).
func templateSelectionUnchanged(provider, existing *models.NotificationProvider) bool {
	if existing == nil {
		return false
	}
	// Built-in selectors compare canonically, so a blank selector equals the minimal or custom one it stands for. A saved
	// template ID keeps its case, because the lookup is case-sensitive.
	selection := func(p *models.NotificationProvider) string {
		canonical, known := canonicalizeTemplateSelector(p.Template, p.Config)
		if !known {
			return strings.TrimSpace(p.Template)
		}
		return canonical
	}
	return selection(provider) == selection(existing) && provider.Config == existing.Config
}

// validateCustomProviderTemplate checks the template selection and custom text of a provider on save and returns the
// first refusal. existing is the stored provider on update and nil on create. The selector is canonicalised for every
// type (E3.9). A selector that is not a built-in name must be the ID of a saved template, which is resolved to its text
// for the realistic check (E3.3, E3.10). The required custom text of Pinglet and Apprise is always checked. An unknown
// ID is refused only when the selection changed, and the realistic payload check runs only then too, so a stored value
// sent back unchanged never locks a provider out (E3.9, E3.15).
func (s *NotificationService) validateCustomProviderTemplate(ctx context.Context, provider, existing *models.NotificationProvider) error {
	// A known type with no JSON body (email) has no payload to template, so it keeps no custom text: its selector is
	// normalised to minimal and its config is cleared. Nothing is checked for it. A blank or unknown type is not one of
	// them: the template manager previews a blank type as a webhook, and that check must still run.
	if hasNoJSONBody(provider.Type) {
		provider.Template = "minimal"
		provider.Config = ""
		return nil
	}

	// Checked before canonicalisation rewrites the selector in place.
	probe := !templateSelectionUnchanged(provider, existing)
	canonicalizeProviderTemplate(provider)

	if requiresCustomTemplateText(provider.Type) && provider.Template == "custom" && strings.TrimSpace(provider.Config) == "" {
		return &ProviderValidationError{Field: "config", Message: "Custom template is required when the template is custom"}
	}
	if !probe {
		return nil
	}

	resolved, err := s.resolveSavedTemplate(*provider)
	if err != nil {
		return err
	}
	// Only the sends whose payload comes from the custom text are checked, the same rule Hermes applies. Pinglet and
	// Apprise have their own payload rule; every other JSON type is checked by its real sender (nil validate).
	if !hermesUsesCustomTemplate(resolved.Template, resolved.Config) {
		return nil
	}
	err = checkCustomTemplateText(ctx, resolved, resolved.Config, sendTimeTemplateValidators[normalizeProviderType(provider.Type)])
	if isSavedTemplateSelector(provider.Template) {
		// A refused saved template is answered on the template field, as its own save is (E3.14).
		return asSavedTemplateError(err)
	}
	return err
}

// isSavedTemplateSelector reports whether selector names a saved template: anything that is not a built-in name.
// A blank selector is not one, because it canonicalises to a built-in name.
func isSavedTemplateSelector(selector string) bool {
	_, known := canonicalizeTemplateSelector(strings.TrimSpace(selector), "")
	return !known
}

// requiresCustomTemplateText reports whether a custom selector without text is refused for the type. Pinglet and
// Apprise need a message from the template, so an empty custom template is never saved for them.
func requiresCustomTemplateText(providerType string) bool {
	switch normalizeProviderType(providerType) {
	case pingletProviderType, appriseProviderType:
		return true
	}
	return false
}

// canonicalizeProviderTemplate rewrites the selector in place for every type. A built-in name is lower-cased, and a
// blank selector becomes custom or minimal (canonicalizeTemplateSelector). Any other value is kept as a trimmed saved
// template ID, because its case matters for the lookup.
func canonicalizeProviderTemplate(provider *models.NotificationProvider) {
	selector, known := canonicalizeTemplateSelector(provider.Template, provider.Config)
	if known {
		provider.Template = selector
		return
	}
	provider.Template = strings.TrimSpace(provider.Template)
}

// CheckProviderTemplate runs the realistic custom-template check on provider as it stands, with a saved template
// resolved to its current text (E3.14). Send Test and Preview call it before they send or render anything, so a
// refused template is never posted. Email has no JSON body, so it is not checked.
func (s *NotificationService) CheckProviderTemplate(provider models.NotificationProvider) error {
	return s.CheckProviderTemplateContext(context.Background(), provider)
}

// CheckProviderTemplateContext is CheckProviderTemplate for a caller with a request or start-up context. The check
// stops between renders when ctx ends, and its shared budget is never longer than templateCheckBudget.
func (s *NotificationService) CheckProviderTemplateContext(ctx context.Context, provider models.NotificationProvider) error {
	if normalizeProviderType(provider.Type) == "email" {
		return nil
	}
	return s.validateCustomProviderTemplate(ctx, &provider, nil)
}

// resolveSavedTemplate returns a copy of p whose selector names a saved template replaced by that template's current
// text, as custom text (E3.3). A built-in selector, or a blank one, is returned unchanged. It is called before
// resolveTemplateFields on every path that builds a sender. A missing template is a validation error on the template
// field; a failed read wraps ErrSavedTemplateUnreadable.
func (s *NotificationService) resolveSavedTemplate(p models.NotificationProvider) (models.NotificationProvider, error) {
	if !isSavedTemplateSelector(p.Template) {
		return p, nil
	}
	t, err := s.GetTemplate(strings.TrimSpace(p.Template))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if isLegacyInlineSelector(p) {
			p.Template = "custom"
			return p, nil
		}
		return p, &ProviderValidationError{Field: "template", Message: unknownTemplateMessage}
	}
	if err != nil {
		return p, fmt.Errorf("%w: %w", ErrSavedTemplateUnreadable, err)
	}
	p.Template = "custom"
	p.Config = t.Config
	return p, nil
}

// isLegacyInlineSelector reports whether an unknown, non-UUID selector with inline text is a legacy custom
// template. Before saved templates, a selector that was not a built-in name sent its own config text, and Hermes still
// does that. New templates always get a server-generated UUID (CreateTemplate), but rows saved earlier may keep
// other IDs, so this is a best guess: a missing non-UUID selector with inline text counts as legacy text. A UUID
// whose template is gone is never treated as inline text.
func isLegacyInlineSelector(p models.NotificationProvider) bool {
	if strings.TrimSpace(p.Config) == "" {
		return false
	}
	_, err := uuid.Parse(strings.TrimSpace(p.Template))
	return err != nil
}

// providerForSend returns the provider a send uses. A saved template that cannot be used, because it is missing or
// cannot be read, falls back to the built-in Minimal, with a warning that names the provider, so the alert still
// arrives (E3.4). A linked template that is read but fails for a real message is not replaced here; the send-time
// guard refuses it and the caller logs the failure (E3.11).
func (s *NotificationService) providerForSend(p models.NotificationProvider) models.NotificationProvider {
	resolved, err := s.resolveSavedTemplate(p)
	if err == nil {
		return resolved
	}
	logger.Log().WithError(err).WithField("provider", util.SanitizeForLog(p.Name)).
		Warn("Saved notification template could not be used; sending Minimal instead")
	p.Template = "minimal"
	p.Config = ""
	return p
}

func (s *NotificationService) DeleteProvider(id string) error {
	return s.DB.Delete(&models.NotificationProvider{}, "id = ?", id).Error
}

// EnsureNotifyOnlyProviderMigration runs the provider state reconciliation at start-up.
// See ReconcileNotificationProviderStates.
func (s *NotificationService) EnsureNotifyOnlyProviderMigration(ctx context.Context) error {
	return ReconcileNotificationProviderStates(ctx, s.DB)
}

// ErrProviderCredentialUnreadable is returned when a stored provider credential cannot be
// opened with the configured encryption keys. The handler answers it with a named code.
var ErrProviderCredentialUnreadable = errors.New("stored provider credential could not be opened")

// ProviderTypeHasToken reports whether a provider type carries a credential (token, bot
// token, API token, VAPID private key or webhook URL that is stored as a credential).
func ProviderTypeHasToken(providerType string) bool {
	spec, _ := lookupProviderType(providerType)
	return spec.HasToken
}

// legacyProviderValidationMessage is the response text every provider validation failure returned
// before ProviderValidationError existed. Clients rely on it, so it must not change.
const legacyProviderValidationMessage = "Notification provider validation failed"

// ProviderValidationError is a user-correctable provider configuration error. Message is a fixed,
// value-free string returned to the client verbatim. Field names the API field, or is empty for legacy
// errors. Err carries the underlying detail for logs and is never sent to the client.
type ProviderValidationError struct {
	Field   string
	Message string
	Err     error
}

func (e *ProviderValidationError) Error() string {
	if e.Err == nil {
		return e.Message
	}
	return e.Message + ": " + e.Err.Error()
}

func (e *ProviderValidationError) Unwrap() error {
	return e.Err
}

// legacyProviderValidationError wraps a validation failure that the API has always reported as
// PROVIDER_VALIDATION_FAILED with the fixed legacy message and no field.
func legacyProviderValidationError(err error) error {
	return &ProviderValidationError{Message: legacyProviderValidationMessage, Err: err}
}

// sealProviderToken moves p.Token into the stored columns: the ciphertext when a key is
// configured, the value as entered otherwise.
func (s *NotificationService) sealProviderToken(p *models.NotificationProvider) error {
	v, err := sealValue(s.secrets, p.Token)
	if err != nil {
		return fmt.Errorf("seal notification token: %w", err)
	}
	p.TokenEnc, p.TokenKeyVersion, p.LegacyToken = v.Cipher, v.Version, v.Legacy
	return nil
}

// openProviderToken returns the stored credential of p.
func (s *NotificationService) openProviderToken(p models.NotificationProvider) (string, error) {
	token, err := openValue(s.secrets, sealedValue{Cipher: p.TokenEnc, Version: p.TokenKeyVersion, Legacy: p.LegacyToken})
	if err != nil {
		return "", fmt.Errorf("open notification token: %w", err)
	}
	return token, nil
}

// providerWithCredential returns a copy of p with its stored credential opened into Token,
// and, for a generated type, its settings into OpenedSettings. A credential that cannot be opened is
// reported as ErrProviderCredentialUnreadable.
func (s *NotificationService) providerWithCredential(p models.NotificationProvider) (models.NotificationProvider, error) {
	token, err := s.openProviderToken(p)
	if err != nil {
		return p, fmt.Errorf("%w: %w", ErrProviderCredentialUnreadable, err)
	}
	p.Token = token
	if _, ok := lookupGeneratedEntry(p.Type); !ok {
		return p, nil
	}
	settings, err := readProviderSettings(p, token)
	if err != nil {
		return p, err
	}
	p.OpenedSettings = settings
	return p, nil
}

// sealSubscriptionAuth moves the subscriber auth secret into the stored columns of sub.
func (s *NotificationService) sealSubscriptionAuth(sub *models.WebPushSubscription, auth string) error {
	v, err := sealValue(s.secrets, auth)
	if err != nil {
		return fmt.Errorf("seal web push auth: %w", err)
	}
	sub.Auth = auth
	sub.AuthEnc, sub.SubscriptionKeyVersion, sub.LegacyAuth = v.Cipher, v.Version, v.Legacy
	return nil
}

// openSubscriptionAuth returns the stored subscriber auth secret of sub.
func (s *NotificationService) openSubscriptionAuth(sub models.WebPushSubscription) (string, error) {
	auth, err := openValue(s.secrets, sealedValue{Cipher: sub.AuthEnc, Version: sub.SubscriptionKeyVersion, Legacy: sub.LegacyAuth})
	if err != nil {
		return "", fmt.Errorf("open web push auth: %w", err)
	}
	return auth, nil
}
