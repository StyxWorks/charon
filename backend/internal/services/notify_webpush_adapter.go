package services

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"
	"github.com/styxworks/hermes/transport"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/util"
)

// webpushMaxConsecutiveFailures bounds how many consecutive non-404/410
// send failures a WebPushSubscription row tolerates before being pruned as
// presumed-dead (PR #1340). A
// subscription survives up to webpushMaxConsecutiveFailures-1 consecutive
// failures; on reaching this count it is deleted, bounding the table from
// accumulating rows that fail forever for non-404/410 reasons (e.g. a push
// service outage that never resolves before it starts returning 410).
const webpushMaxConsecutiveFailures = 10

// webpushServiceConfig is the JSON shape stored in
// NotificationProvider.ServiceConfig for a Type="webpush" row (§3.2):
// the VAPID public key and subject, which are safe to expose. The VAPID private
// key is kept in NotificationProvider.Token, sealed when an encryption key is set,
// and is never serialised.
type webpushServiceConfig struct {
	VAPIDPublicKey string `json:"vapid_public_key"`
	VAPIDSubject   string `json:"vapid_subject"`
}

// providerStatusPattern extracts the numeric HTTP status code out of
// transport.Wrapper.Send's plain formatted error string
// ("provider returned status %d" or "provider returned status %d: %s") —
// see extractHTTPStatusFromNotifyError's doc comment for why this
// regex-based approach is necessary rather than a typed/sentinel error.
var providerStatusPattern = regexp.MustCompile(`provider returned status (\d+)`)

// extractHTTPStatusFromNotifyError parses the numeric HTTP status code out
// of a notify.Sender.Send error's message, if one is present.
//
// This exists because, per the design review in PR #1340,
// Hermes's transport.Wrapper.Send returns non-2xx failures as a
// plain formatted string (fmt.Errorf("provider returned status %d[: %s]",
// ...)) with no typed/sentinel error anywhere in transport/ or webpush/ —
// there is no errors.Is-compatible way to detect the standard Web Push
// "subscription is gone" 404/410 signal. Parsing the status out of the
// error text is fragile-by-construction (an upstream wording change
// silently breaks detection), which is why this is isolated to one small,
// independently-tested function: if it ever stops matching, the failure
// mode is "subscriptions never auto-prune on 404/410, FailureCount
// accumulates and the row prunes at webpushMaxConsecutiveFailures instead"
// (safe-ish degradation) rather than a crash or silent data loss.
//
// webpush.Client.Send wraps the transport error further
// ("failed to send web push: %w"), so the match is done as a substring
// search against the full error text, not an anchored prefix.
func extractHTTPStatusFromNotifyError(err error) (status int, ok bool) {
	if err == nil {
		return 0, false
	}
	match := providerStatusPattern.FindStringSubmatch(err.Error())
	if len(match) != 2 {
		return 0, false
	}
	parsed, convErr := strconv.Atoi(match[1])
	if convErr != nil {
		return 0, false
	}
	return parsed, true
}

// dispatchWebPushViaNotify fans a single logical notification out to every
// WebPushSubscription row under provider — one webpush.Client per row, all
// sharing provider's VAPID identity (PR #1340).
//
// Sends run sequentially within this already-backgrounded goroutine
// (SendExternal already calls this via `go s.dispatchWebPushViaNotify(...)`
// per provider), not one goroutine per subscription — a provider with many
// subscriptions would otherwise spawn unbounded concurrent outbound HTTP
// requests. This is a deliberate, documented trade-off (§3.5/§7 risk 3),
// not an oversight.
//
// This function never returns an error to its caller (matching the
// fire-and-forget style of every existing dispatchXxxViaNotify); it logs
// and records per-subscription outcomes only.
func (s *NotificationService) dispatchWebPushViaNotify(ctx context.Context, provider models.NotificationProvider, eventType, title, message string, data map[string]any) {
	provider, err := s.providerWithCredential(provider)
	if err != nil {
		logger.Log().WithError(err).WithField("provider_id", provider.ID).Warn("Stored notification credential could not be opened")
		return
	}
	cfg, vapidPrivateKey, err := webPushIdentity(provider)
	if err != nil {
		logger.Log().WithError(err).WithField("provider", util.SanitizeForLog(provider.Name)).Error("Web Push provider cannot send")
		return
	}

	var subscriptions []models.WebPushSubscription
	if err := activeWebPushRecipients(s.DB, provider.ID).Find(&subscriptions).Error; err != nil {
		logger.Log().WithError(err).WithField("provider", util.SanitizeForLog(provider.Name)).Error("Failed to load Web Push subscriptions")
		return
	}
	if len(subscriptions) == 0 {
		return
	}

	provider = s.providerForSend(provider)
	tmpl, customTemplate := resolveTemplateFields(provider)
	msg := notify.Message{
		Title:     title,
		Body:      message,
		EventType: eventType,
		Data:      notifyMessageDataFromLegacyFlatMap(data),
	}

	// The payload and the VAPID settings are checked once, before any subscription is reached. A failure here is about
	// the provider, not a device, so it returns without touching any subscription's failure count.
	if err := checkWebPushPayload(cfg, vapidPrivateKey, tmpl, customTemplate, msg); err != nil {
		reason := webPushPayloadRefusedReason
		if IsTemplateLimitError(err) {
			reason = templateLimitSendFailedReason
		}
		logger.Log().WithField("provider", util.SanitizeForLog(provider.Name)).WithField("reason", reason).
			Error("Web Push notification was not sent")
		return
	}

	// Fire-and-forget: the outcome of each device is logged and recorded by the helper.
	s.sendWebPushToSubscriptions(ctx, provider, cfg, vapidPrivateKey, tmpl, customTemplate, msg, subscriptions, webPushDispatchLimits())
}

// activeWebPushRecipients scopes a query to the subscriptions of one provider whose owner currently exists, is enabled
// and is not a passthrough account. This matches the management gate, which refuses only passthrough accounts. Recipients
// follow account state: a disabled or passthrough account keeps its rows, so it can be restored, but nothing is sent to
// it. A missing or empty role is still a recipient. Temporary login lockout is deliberately not checked here.
//
// subscriptions store the owner as the decimal string of the numeric user ID, so the owner set is compared as text.
func activeWebPushRecipients(db *gorm.DB, providerID string) *gorm.DB {
	activeOwners := db.Model(&models.User{}).
		Select("CAST(id AS TEXT)").
		Where("enabled = ? AND COALESCE(role, '') <> ?", true, string(models.RolePassthrough))
	return db.Where("provider_id = ? AND user_id IN (?)", providerID, activeOwners)
}

// ErrWebPushNoDevice is returned when a Web Push test has no subscribed device of the tester's own to send to (E4.5).
var ErrWebPushNoDevice = errors.New("no web push device is subscribed for this user")

// errWebPushNoDeviceReached is returned when every device of the tester was skipped or ended before it answered.
var errWebPushNoDeviceReached = errors.New("no subscribed device was reached")

// ErrWebPushTestTimedOut is returned when a Web Push test ends its limits before any of the tester's devices accepts.
var ErrWebPushTestTimedOut = errors.New("no subscribed device answered the web push test in time")

// webPushTestTotalTimeout bounds one Send Test across all of the tester's devices. The browser client gives up at 30 s,
// so the answer must come back well before that even when every device hangs.
var webPushTestTotalTimeout = newAtomicDuration(20 * time.Second)

// webPushTestDeviceTimeout bounds one device's answer during a Send Test.
var webPushTestDeviceTimeout = newAtomicDuration(5 * time.Second)

// webPushIdentity reads the VAPID settings of a Web Push provider whose credential is already open. Both the
// dispatch and the test send need them, so a provider with missing or unreadable settings sends nothing either way.
func webPushIdentity(provider models.NotificationProvider) (webpushServiceConfig, string, error) {
	var cfg webpushServiceConfig
	if err := json.Unmarshal([]byte(provider.ServiceConfig), &cfg); err != nil {
		return cfg, "", fmt.Errorf("parse web push service config: %w", err)
	}
	vapidPrivateKey := strings.TrimSpace(provider.Token)
	if strings.TrimSpace(cfg.VAPIDPublicKey) == "" || strings.TrimSpace(cfg.VAPIDSubject) == "" || vapidPrivateKey == "" {
		return cfg, "", errors.New("web push provider is missing VAPID identity fields")
	}
	return cfg, vapidPrivateKey, nil
}

// TestWebPushProvider sends a Send Test notification to the testing user's own subscribed devices only (E4.4). It runs
// the same template check and saved-template resolution as the other types (E3.14), then the pre-send payload check, so
// a template problem never counts against a device. It returns nil when at least one device accepts the message, and
// ErrWebPushNoDevice when the user has no device to test (E4.5).
func (s *NotificationService) TestWebPushProvider(ctx context.Context, provider models.NotificationProvider, userID string) error {
	if err := s.CheckProviderTypeSwitch(provider.Type); err != nil {
		return err
	}
	if err := s.CheckProviderTemplateContext(ctx, provider); err != nil {
		return err
	}
	provider, err := s.providerWithCredential(provider)
	if err != nil {
		return err
	}
	provider, err = s.resolveSavedTemplate(provider)
	if err != nil {
		return err
	}
	cfg, vapidPrivateKey, err := webPushIdentity(provider)
	if err != nil {
		return err
	}
	tmpl, customTemplate := resolveTemplateFields(provider)
	msg := sendTestMessage(provider.Type)
	if err := checkWebPushPayload(cfg, vapidPrivateKey, tmpl, customTemplate, msg); err != nil {
		return fmt.Errorf("web push test payload refused: %w", err)
	}

	var subscriptions []models.WebPushSubscription
	if err := activeWebPushRecipients(s.DB, provider.ID).Where("user_id = ?", userID).Find(&subscriptions).Error; err != nil {
		return fmt.Errorf("load web push subscriptions: %w", err)
	}
	if len(subscriptions) == 0 {
		return ErrWebPushNoDevice
	}

	result := s.sendWebPushToSubscriptions(ctx, provider, cfg, vapidPrivateKey, tmpl, customTemplate, msg, subscriptions, webPushTestLimits())
	if result.delivered > 0 {
		return nil
	}
	// A device that was cut off by a limit is a timeout, even when another device failed for a different reason.
	if result.timedOut {
		return ErrWebPushTestTimedOut
	}
	lastErr := result.lastErr
	if lastErr == nil {
		lastErr = errWebPushNoDeviceReached
	}
	return fmt.Errorf("web push test reached no device: %w", lastErr)
}

// webPushSendLimits sets how one fan-out to a provider's devices is bounded.
type webPushSendLimits struct {
	total       time.Duration // all devices together
	perDevice   time.Duration // one device's send
	concurrency int           // devices sent to at once
	// countTimeouts says whether a send cut off by perDevice counts toward the device's failure count. Dispatch counts
	// it, as it always has. A Send Test does not: a device that is slow to a short test limit is not a failing device.
	countTimeouts bool
}

// webPushDispatchLimits are the limits of a real dispatch: one device at a time, each under the send timeout.
func webPushDispatchLimits() webPushSendLimits {
	return webPushSendLimits{total: webPushFanOutTimeout.Load(), perDevice: notificationSendTimeout.Load(), concurrency: 1, countTimeouts: true}
}

// webPushTestConcurrency bounds how many devices a Send Test reaches at once. With the device limit, every device of a
// normal account is tried within the total limit, even when some of them hang.
const webPushTestConcurrency = 4

// webPushTestLimits are the limits of a Send Test: short per device, a total well under the browser's wait.
func webPushTestLimits() webPushSendLimits {
	return webPushSendLimits{total: webPushTestTotalTimeout.Load(), perDevice: webPushTestDeviceTimeout.Load(), concurrency: webPushTestConcurrency}
}

// webPushFanOutResult is what a fan-out to a provider's devices produced.
type webPushFanOutResult struct {
	delivered int   // devices that accepted the message
	lastErr   error // the last reason a device did not accept
	timedOut  bool  // a device was not reached, or did not answer, before a limit ended
}

// webPushDeviceOutcome is what one device's send produced. Outcomes are recorded after every send has ended, one at a
// time, so the database is written from one goroutine.
type webPushDeviceOutcome struct {
	sub      models.WebPushSubscription
	record   bool  // the result counts against the device (success resets it, a failure counts)
	err      error // the reason the device did not accept; nil when it accepted
	timedOut bool  // the device was cut off by a limit that does not count against it
}

// sendWebPushToSubscriptions sends msg to the subscriptions, under one total limit that covers all of them. At most
// limits.concurrency sends run at once. A subscription not started before the total ends is not reached and is
// reported as timed out. Every outcome that counts goes through recordWebPushSendResult, after all sends have ended.
func (s *NotificationService) sendWebPushToSubscriptions(ctx context.Context, provider models.NotificationProvider, cfg webpushServiceConfig, vapidPrivateKey, tmpl, customTemplate string, msg notify.Message, subscriptions []models.WebPushSubscription, limits webPushSendLimits) webPushFanOutResult {
	fanCtx, cancelFan := context.WithTimeout(ctx, limits.total)
	defer cancelFan()
	wrapper := s.wrapperFor("webpush")

	outcomes := make([]webPushDeviceOutcome, len(subscriptions))
	slots := make(chan struct{}, limits.concurrency)
	var wg sync.WaitGroup
	started := 0
	for i, sub := range subscriptions {
		select {
		case slots <- struct{}{}:
		case <-fanCtx.Done():
		}
		if fanCtx.Err() != nil {
			break
		}
		started = i + 1
		wg.Add(1)
		go func(i int, sub models.WebPushSubscription) {
			defer wg.Done()
			defer func() { <-slots }()
			outcomes[i] = s.sendToWebPushDevice(fanCtx, limits, wrapper, cfg, vapidPrivateKey, tmpl, customTemplate, msg, sub)
		}(i, sub)
	}
	wg.Wait()

	if started < len(subscriptions) {
		logger.Log().WithField("provider", util.SanitizeForLog(provider.Name)).
			WithField("skipped", len(subscriptions)-started).
			Warn("Web Push sends stopped before every subscription was reached")
	}
	for j := started; j < len(subscriptions); j++ {
		outcomes[j] = webPushDeviceOutcome{sub: subscriptions[j], timedOut: errors.Is(fanCtx.Err(), context.DeadlineExceeded)}
	}

	var result webPushFanOutResult
	for _, o := range outcomes {
		if o.record {
			s.recordWebPushSendResult(provider.Name, o.sub, o.err)
			if o.err == nil {
				result.delivered++
			}
		}
		if o.err != nil {
			result.lastErr = o.err
		}
		result.timedOut = result.timedOut || o.timedOut
	}
	return result
}

// sendToWebPushDevice sends msg to one subscription under the per-device limit, nested in the fan-out's total limit.
// It returns the outcome without recording it, so the caller can record outcomes in order.
func (s *NotificationService) sendToWebPushDevice(fanCtx context.Context, limits webPushSendLimits, wrapper *transport.Wrapper, cfg webpushServiceConfig, vapidPrivateKey, tmpl, customTemplate string, msg notify.Message, sub models.WebPushSubscription) webPushDeviceOutcome {
	if fanCtx.Err() != nil {
		return webPushDeviceOutcome{sub: sub, timedOut: errors.Is(fanCtx.Err(), context.DeadlineExceeded)}
	}
	// A subscription that cannot be opened is skipped without a failure count: a missing key
	// must not prune subscriptions.
	auth, err := s.openSubscriptionAuth(sub)
	if err != nil {
		logger.Log().WithError(err).WithField("subscription_id", sub.ID).Warn("Stored Web Push subscription could not be opened; skipped")
		return webPushDeviceOutcome{sub: sub, err: fmt.Errorf("%w: %w", ErrProviderCredentialUnreadable, err)}
	}
	client := webpush.New(webpush.Config{
		VAPIDPublicKey:  cfg.VAPIDPublicKey,
		VAPIDPrivateKey: vapidPrivateKey,
		VAPIDSubject:    cfg.VAPIDSubject,
		Endpoint:        sub.Endpoint,
		P256dh:          sub.P256dh,
		Auth:            auth,
		Template:        tmpl,
		CustomTemplate:  customTemplate,
	}, wrapper)

	deviceCtx, cancelDevice := context.WithTimeout(fanCtx, limits.perDevice)
	defer cancelDevice()
	sendErr := client.Send(deviceCtx, msg)
	return webPushOutcomeFor(sub, sendErr, fanCtx, deviceCtx, limits.countTimeouts)
}

// webPushOutcomeFor decides what one device's send outcome counts for. A template over a rendering limit is about the
// provider, not the device: it is logged with a fixed reason and nothing is recorded, so the device is neither counted
// nor pruned. The up-front check can pass a template whose render on this device still runs over the limit.
func webPushOutcomeFor(sub models.WebPushSubscription, sendErr error, fanCtx, deviceCtx context.Context, countTimeouts bool) webPushDeviceOutcome {
	switch {
	case sendErr == nil:
		return webPushDeviceOutcome{sub: sub, record: true}
	case errors.Is(fanCtx.Err(), context.Canceled):
		// The request was cancelled by the client or by shutdown. The device is not at fault, so nothing is counted.
		logger.Log().WithField("subscription_id", sub.ID).Info("Web Push send stopped before it finished")
		return webPushDeviceOutcome{sub: sub, err: sendErr}
	case IsTemplateLimitError(sendErr):
		logger.Log().WithField("subscription_id", sub.ID).WithField("reason", templateLimitSendFailedReason).Error("Web Push notification was not sent")
		return webPushDeviceOutcome{sub: sub, err: sendErr}
	case !countTimeouts && errors.Is(deviceCtx.Err(), context.DeadlineExceeded):
		return webPushDeviceOutcome{sub: sub, err: sendErr, timedOut: true}
	default:
		return webPushDeviceOutcome{sub: sub, record: true, err: sendErr}
	}
}

// recordWebPushSendResult applies the partial-failure handling policy for
// one subscription's send outcome (PR #1340):
//   - success: refresh LastSeenAt, reset FailureCount.
//   - 404/410 (subscription is gone, per the standard Web Push convention):
//     delete the row immediately.
//   - any other failure: increment FailureCount/LastFailureAt; once
//     FailureCount reaches webpushMaxConsecutiveFailures, delete the row as
//     presumed-dead.
//
// Every failure is logged via the existing logger.Log().WithError(...)
// convention — never silent, matching dispatchViaNotify's existing style.
func (s *NotificationService) recordWebPushSendResult(providerName string, sub models.WebPushSubscription, sendErr error) {
	now := time.Now()

	if sendErr == nil {
		if err := s.DB.Model(&models.WebPushSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
			"last_seen_at":  now,
			"failure_count": 0,
		}).Error; err != nil {
			logger.Log().WithError(err).WithField("subscription_id", sub.ID).Error("Failed to update Web Push subscription after successful send")
		}
		return
	}

	// A send stopped by its context ending (Charon shutting down) says nothing about the subscription,
	// so it leaves the failure count alone. A deadline still counts: the push service did not answer in time.
	if errors.Is(sendErr, context.Canceled) {
		logger.Log().WithField("subscription_id", sub.ID).Info("Web Push send stopped before it finished")
		return
	}

	if status, ok := extractHTTPStatusFromNotifyError(sendErr); ok && (status == 404 || status == 410) {
		logger.Log().WithError(sendErr).WithField("subscription_id", sub.ID).WithField("status", status).
			Info("Pruning Web Push subscription reported gone by the push service (404/410)")
		if err := s.DB.Delete(&models.WebPushSubscription{}, "id = ?", sub.ID).Error; err != nil {
			logger.Log().WithError(err).WithField("subscription_id", sub.ID).Error("Failed to prune dead Web Push subscription")
		}
		return
	}

	logger.Log().WithError(sendErr).WithField("provider", util.SanitizeForLog(providerName)).WithField("subscription_id", sub.ID).Error("Failed to send Web Push notification")

	s.countWebPushFailure(sub.ID, now)
}

// countWebPushFailure adds one failure to the stored count of a subscription and prunes it once the stored count has
// reached webpushMaxConsecutiveFailures. Both steps run in one transaction, and neither reads a count in Go: the count
// is incremented in SQL and the prune is decided on the stored value. A send that began before a reset therefore
// cannot prune a device on a count it read before that reset.
func (s *NotificationService) countWebPushFailure(subscriptionID string, now time.Time) {
	var pruned bool
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.WebPushSubscription{}).Where("id = ?", subscriptionID).Updates(map[string]any{
			"failure_count":   gorm.Expr("failure_count + 1"),
			"last_failure_at": now,
		}).Error; err != nil {
			return fmt.Errorf("increment web push failure count: %w", err)
		}
		res := tx.Delete(&models.WebPushSubscription{}, "id = ? AND failure_count >= ?", subscriptionID, webpushMaxConsecutiveFailures)
		if res.Error != nil {
			return fmt.Errorf("prune presumed-dead web push subscription: %w", res.Error)
		}
		pruned = res.RowsAffected > 0
		return nil
	})
	if err != nil {
		logger.Log().WithError(err).WithField("subscription_id", subscriptionID).Error("Failed to update Web Push subscription failure count")
		return
	}
	if pruned {
		logger.Log().WithField("subscription_id", subscriptionID).
			Warn("Pruning Web Push subscription after reaching max consecutive failures")
	}
}

// webPushPayloadRefusedReason is the fixed log reason for a Web Push send refused before any subscription is reached.
const webPushPayloadRefusedReason = "payload or VAPID settings are not valid"

// webPushProbeEndpoint is the placeholder push endpoint of the pre-send check. Nothing is dialled: the capturing
// transport answers it.
const webPushProbeEndpoint = "https://push.example.invalid/probe"

// checkWebPushPayload runs the real Web Push client once with a placeholder subscriber and a capturing transport. It
// renders the template, checks the JSON, enforces the payload size limit and checks the VAPID pair, all in memory.
// Only a request that reaches the transport can pass, so a payload refused here never reaches a device.
func checkWebPushPayload(cfg webpushServiceConfig, vapidPrivateKey, template, customTemplate string, msg notify.Message) error {
	p256dh, auth, err := placeholderWebPushSubscriber()
	if err != nil {
		return err
	}
	w, _ := newPreviewCaptureWrapper()
	client := webpush.New(webpush.Config{
		VAPIDPublicKey:  cfg.VAPIDPublicKey,
		VAPIDPrivateKey: vapidPrivateKey,
		VAPIDSubject:    cfg.VAPIDSubject,
		Endpoint:        webPushProbeEndpoint,
		P256dh:          p256dh,
		Auth:            auth,
		Template:        template,
		CustomTemplate:  customTemplate,
	}, w)
	return client.Send(context.Background(), msg)
}

// placeholderWebPushSubscriber returns a fresh, valid subscriber key pair and auth secret, encoded as a browser gives
// them, so the payload can be encrypted in the pre-send check.
func placeholderWebPushSubscriber() (p256dh, auth string, err error) {
	receiver, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate placeholder web push key: %w", err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		return "", "", fmt.Errorf("generate placeholder web push auth: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(authSecret), nil
}
