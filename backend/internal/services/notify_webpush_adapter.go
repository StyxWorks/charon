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
	"time"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webpush"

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
	if err := s.DB.Where("provider_id = ?", provider.ID).Find(&subscriptions).Error; err != nil {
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
		logger.Log().WithField("provider", util.SanitizeForLog(provider.Name)).WithField("reason", webPushPayloadRefusedReason).
			Error("Web Push notification was not sent")
		return
	}

	// Fire-and-forget: the outcome of each device is logged and recorded by the helper.
	_, _ = s.sendWebPushToSubscriptions(ctx, provider, cfg, vapidPrivateKey, tmpl, customTemplate, msg, subscriptions)
}

// ErrWebPushNoDevice is returned when a Web Push test has no subscribed device of the tester's own to send to (E4.5).
var ErrWebPushNoDevice = errors.New("no web push device is subscribed for this user")

// errWebPushNoDeviceReached is returned when every device of the tester was skipped or ended before it answered.
var errWebPushNoDeviceReached = errors.New("no subscribed device was reached")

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
	if err := s.CheckProviderTemplate(provider); err != nil {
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
	if err := s.DB.Where("provider_id = ? AND user_id = ?", provider.ID, userID).Find(&subscriptions).Error; err != nil {
		return fmt.Errorf("load web push subscriptions: %w", err)
	}
	if len(subscriptions) == 0 {
		return ErrWebPushNoDevice
	}

	delivered, lastErr := s.sendWebPushToSubscriptions(ctx, provider, cfg, vapidPrivateKey, tmpl, customTemplate, msg, subscriptions)
	if delivered > 0 {
		return nil
	}
	if lastErr == nil {
		lastErr = errWebPushNoDeviceReached
	}
	return fmt.Errorf("web push test reached no device: %w", lastErr)
}

// sendWebPushToSubscriptions sends msg to each subscription in turn, under one total limit that covers all of them.
// Subscriptions not reached before the limit ends are skipped and do not count as failures. Every send outcome goes
// through recordWebPushSendResult. It returns how many devices accepted the message and the last send error.
func (s *NotificationService) sendWebPushToSubscriptions(ctx context.Context, provider models.NotificationProvider, cfg webpushServiceConfig, vapidPrivateKey, tmpl, customTemplate string, msg notify.Message, subscriptions []models.WebPushSubscription) (delivered int, lastErr error) {
	fanCtx, cancelFan := context.WithTimeout(ctx, webPushFanOutTimeout.Load())
	defer cancelFan()
	wrapper := s.wrapperFor("webpush")

	for i, sub := range subscriptions {
		if fanCtx.Err() != nil {
			logger.Log().WithField("provider", util.SanitizeForLog(provider.Name)).
				WithField("skipped", len(subscriptions)-i).
				Warn("Web Push sends stopped before every subscription was reached")
			break
		}
		// A subscription that cannot be opened is skipped without a failure count: a missing key
		// must not prune subscriptions.
		auth, err := s.openSubscriptionAuth(sub)
		if err != nil {
			logger.Log().WithError(err).WithField("subscription_id", sub.ID).Warn("Stored Web Push subscription could not be opened; skipped")
			continue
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

		sendCtx, cancelSend := sendContext(fanCtx)
		sendErr := client.Send(sendCtx, msg)
		cancelSend()
		s.recordWebPushSendResult(provider.Name, sub, sendErr)
		if sendErr != nil {
			lastErr = sendErr
			continue
		}
		delivered++
	}
	return delivered, lastErr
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

	newFailureCount := sub.FailureCount + 1
	if newFailureCount >= webpushMaxConsecutiveFailures {
		logger.Log().WithField("subscription_id", sub.ID).WithField("failure_count", newFailureCount).
			Warn("Pruning Web Push subscription after reaching max consecutive failures")
		if err := s.DB.Delete(&models.WebPushSubscription{}, "id = ?", sub.ID).Error; err != nil {
			logger.Log().WithError(err).WithField("subscription_id", sub.ID).Error("Failed to prune presumed-dead Web Push subscription")
		}
		return
	}

	if err := s.DB.Model(&models.WebPushSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
		"failure_count":   newFailureCount,
		"last_failure_at": now,
	}).Error; err != nil {
		logger.Log().WithError(err).WithField("subscription_id", sub.ID).Error("Failed to update Web Push subscription failure count")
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
