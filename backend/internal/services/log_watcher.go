// Package services provides business logic services for the application.
package services

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/metrics"
	"github.com/styxworks/charon/backend/internal/models"
)

// LogWatcher provides real-time tailing of Caddy access logs.
// It is a singleton service that can have multiple WebSocket clients subscribe
// to receive security-relevant log entries in real-time.
type LogWatcher struct {
	mu          sync.RWMutex
	subscribers map[chan models.SecurityLogEntry]struct{}
	logPath     string
	started     bool
	cancel      context.CancelFunc // ends the read loop; nil until Start
	done        chan struct{}      // closed when the read loop has returned; nil until Start
	ingester    *StatsIngester     // optional fan-out to StatsIngester; nil when not registered
	notifier    securityLogNotifier
	observer    peerObserver // told about the peer of each parsed line; nil when not registered
}

// securityLogNotifier is told about each blocked proxied-host entry. *SecurityEventNotifier satisfies it.
type securityLogNotifier interface {
	NotifyLogEntry(entry models.SecurityLogEntry)
}

// peerObserver is told which peer sent each logged request. *ProxyObserver satisfies it.
type peerObserver interface {
	Observe(p PeerObservation)
}

// NewLogWatcher creates a new LogWatcher instance for the given log file path.
func NewLogWatcher(logPath string) *LogWatcher {
	return &LogWatcher{
		subscribers: make(map[chan models.SecurityLogEntry]struct{}),
		logPath:     logPath,
	}
}

// Start begins following the log file until ctx ends or Stop is called. This method is idempotent.
func (w *LogWatcher) Start(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started {
		return nil
	}
	w.started = true

	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	w.cancel, w.done = cancel, done
	go func() {
		defer close(done)
		newFileFollower(w.logPath).Run(loopCtx, w.handleLine)
	}()
	logger.Log().WithField("path", w.logPath).Info("LogWatcher started")
	return nil
}

// Stop ends the read loop, waits for the entry it is handling, then closes all subscriber channels. It returns at once
// when Start was never called.
func (w *LogWatcher) Stop() {
	w.mu.RLock()
	cancel, done := w.cancel, w.done
	w.mu.RUnlock()

	// Wait without the lock: the loop needs it to finish the entry it is handling.
	if cancel != nil {
		cancel()
		<-done
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	for ch := range w.subscribers {
		close(ch)
		delete(w.subscribers, ch)
	}
	w.started = false
	logger.Log().Info("LogWatcher stopped")
}

// RegisterIngester wires a StatsIngester into the fan-out path.
// Every parsed log entry will be forwarded to the ingester via Send (non-blocking).
// This must be called before Start for the ingester to receive all entries.
func (w *LogWatcher) RegisterIngester(ing *StatsIngester) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ingester = ing
	logger.Log().Debug("StatsIngester registered with LogWatcher")
}

// RegisterSecurityNotifier wires a notifier for blocked proxied-host entries.
// This must be called before Start for the notifier to receive all entries.
func (w *LogWatcher) RegisterSecurityNotifier(n securityLogNotifier) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.notifier = n
}

// RegisterPeerObserver wires an observer for the peers of logged requests.
// This must be called before Start for the observer to see all entries.
func (w *LogWatcher) RegisterPeerObserver(o peerObserver) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.observer = o
}

// Subscribe adds a new subscriber and returns a channel for receiving log entries.
// The caller is responsible for calling Unsubscribe when done.
func (w *LogWatcher) Subscribe() <-chan models.SecurityLogEntry {
	w.mu.Lock()
	defer w.mu.Unlock()

	ch := make(chan models.SecurityLogEntry, 100)
	w.subscribers[ch] = struct{}{}
	logger.Log().WithField("subscriber_count", len(w.subscribers)).Debug("New subscriber added to LogWatcher")
	return ch
}

// Unsubscribe removes a subscriber channel.
func (w *LogWatcher) Unsubscribe(ch <-chan models.SecurityLogEntry) {
	w.mu.Lock()
	defer w.mu.Unlock()

	// Type assert to get the writable channel for map lookup
	// The channel passed in is receive-only, but we stored the bidirectional channel
	for subCh := range w.subscribers {
		// Compare the underlying channel - convert bidirectional to receive-only for comparison
		recvOnlyCh := (<-chan models.SecurityLogEntry)(subCh) //nolint:gocritic // Type conversion required for channel comparison
		if recvOnlyCh == ch {
			close(subCh)
			delete(w.subscribers, subCh)
			logger.Log().WithField("subscriber_count", len(w.subscribers)).Debug("Subscriber removed from LogWatcher")
			return
		}
	}
}

// broadcast counts a blocked entry, notifies the security notifier about a blocked proxied-host entry, then sends
// the entry to all subscribers and, if registered, to the StatsIngester.
// Non-blocking: if a subscriber's channel is full, the entry is dropped for that subscriber.
func (w *LogWatcher) broadcast(entry models.SecurityLogEntry) {
	// Counted once per entry, before the fan-out, so a full subscriber channel does not drop the count.
	if entry.Blocked {
		metrics.RecordBlockedEntry(entry.Source)
	}

	w.mu.RLock()
	notifier := w.notifier
	w.mu.RUnlock()

	// Called outside the lock: a notification may read the database.
	if notifier != nil && entry.Blocked && entry.Stage != "" {
		notifier.NotifyLogEntry(entry)
	}

	w.mu.RLock()
	defer w.mu.RUnlock()

	for ch := range w.subscribers {
		select {
		case ch <- entry:
			// Successfully sent
		default:
			// Channel is full, skip (prevents blocking other subscribers)
		}
	}

	// Fan-out to StatsIngester (non-blocking via Send).
	if w.ingester != nil {
		w.ingester.Send(entry)
	}
}

// handleLine parses one access log line, tells the peer observer about it and broadcasts the entry. Blank and
// unparsable lines are skipped.
func (w *LogWatcher) handleLine(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	caddyLog, ok := decodeAccessLog(line)
	if !ok {
		return
	}
	w.observePeer(caddyLog)
	w.broadcast(*w.buildLogEntry(caddyLog))
}

// observePeer passes the peer of a logged request to the observer, if one is registered.
func (w *LogWatcher) observePeer(caddyLog *models.CaddyAccessLog) {
	w.mu.RLock()
	observer := w.observer
	w.mu.RUnlock()
	if observer == nil {
		return
	}
	observer.Observe(PeerObservation{
		RemoteIP: caddyLog.Request.RemoteIP,
		Forwarded: slices.ContainsFunc(caddyLog.Request.Headers["X-Forwarded-For"], func(v string) bool {
			return strings.TrimSpace(v) != ""
		}),
		Time: accessLogTime(caddyLog),
	})
}

// ParseLogEntry converts a Caddy JSON log line into a SecurityLogEntry.
// Returns nil if the line cannot be parsed.
func (w *LogWatcher) ParseLogEntry(line string) *models.SecurityLogEntry {
	caddyLog, ok := decodeAccessLog(line)
	if !ok {
		return nil
	}
	return w.buildLogEntry(caddyLog)
}

// decodeAccessLog decodes one Caddy JSON log line. It returns false if the line is not valid.
func decodeAccessLog(line string) (*models.CaddyAccessLog, bool) {
	var caddyLog models.CaddyAccessLog
	if err := json.Unmarshal([]byte(line), &caddyLog); err != nil {
		logger.Log().WithError(err).WithField("line", line[:minInt(100, len(line))]).Debug("Failed to parse log line as JSON")
		return nil, false
	}
	return &caddyLog, true
}

// accessLogTime converts the timestamp of a log line (Unix seconds with a fraction).
func accessLogTime(caddyLog *models.CaddyAccessLog) time.Time {
	seconds := int64(caddyLog.Ts)
	return time.Unix(seconds, int64((caddyLog.Ts-float64(seconds))*1e9))
}

// buildLogEntry converts a decoded log line into a SecurityLogEntry.
func (w *LogWatcher) buildLogEntry(caddyLog *models.CaddyAccessLog) *models.SecurityLogEntry {
	// Extract User-Agent from headers
	userAgent := ""
	if ua, ok := caddyLog.Request.Headers["User-Agent"]; ok && len(ua) > 0 {
		userAgent = ua[0]
	}

	entry := &models.SecurityLogEntry{
		Timestamp: accessLogTime(caddyLog).Format(time.RFC3339),
		Level:     caddyLog.Level,
		Logger:    caddyLog.Logger,
		ClientIP:  visitorAddress(caddyLog.Request.ClientIP, caddyLog.Request.RemoteIP),
		RemoteIP:  caddyLog.Request.RemoteIP,
		Method:    caddyLog.Request.Method,
		URI:       stripQueryToken(caddyLog.Request.URI),
		Status:    caddyLog.Status,
		Duration:  caddyLog.Duration,
		Size:      int64(caddyLog.Size),
		UserAgent: userAgent,
		Host:      caddyLog.Request.Host,
		Source:    "normal",
		Blocked:   false,
		Details:   make(map[string]any),
	}

	// Detect security events based on status codes and response headers
	w.detectSecurityEvent(entry, caddyLog)

	return entry
}

// blockKindForStage maps a charon_stage mark written by a blocking handler of the generated config to the block
// source and reason recorded on the entry. Any other value, including an empty one, is not a block.
func blockKindForStage(stage string) (source, reason string, ok bool) {
	switch stage {
	case "address_block", "access_list":
		return "acl", "Access list denied", true
	case "crowdsec":
		return "crowdsec", "CrowdSec decision", true
	case "waf":
		return "waf", "WAF rule triggered", true
	case "rate_limit":
		return "ratelimit", "Rate limit exceeded", true
	case "request_filter":
		return filterSourceName, "Request matched a blocked pattern", true
	default:
		return "", "", false
	}
}

// detectSecurityEvent classifies the entry by the charon_stage mark, then marks Monitor matches on the requests that
// were not refused. A request is blocked when a blocking handler of Charon's own config answered it with 403 or 429;
// the status code alone never makes it a block, so an upstream's own refusal is ordinary traffic.
func (w *LogWatcher) detectSecurityEvent(entry *models.SecurityLogEntry, caddyLog *models.CaddyAccessLog) {
	entry.Stage = caddyLog.CharonStage
	classifySecurityEvent(entry, caddyLog)
	markWouldBlock(entry, caddyLog)
}

// classifySecurityEvent sets the block, source and level of an entry from its stage and status.
func classifySecurityEvent(entry *models.SecurityLogEntry, caddyLog *models.CaddyAccessLog) {
	if source, reason, ok := blockKindForStage(caddyLog.CharonStage); ok && (caddyLog.Status == 403 || caddyLog.Status == 429) {
		entry.Blocked = true
		entry.Source = source
		entry.Level = "warn"
		entry.BlockReason = reason
		if caddyLog.CharonStage == "request_filter" {
			blockFilterDetails(entry, caddyLog)
		}
		return
	}

	// Check for authentication failures
	if caddyLog.Status == 401 {
		entry.Level = "warn"
		entry.Source = "auth"
		entry.Details["auth_failure"] = true
		return
	}

	// Check for server errors
	if caddyLog.Status >= 500 {
		entry.Level = "error"
		return
	}

	// Normal traffic - set appropriate level based on status
	entry.Source = "normal"
	entry.Blocked = false
	if caddyLog.Status >= 400 {
		entry.Level = "warn"
	} else {
		entry.Level = "info"
	}
}

// minInt returns the minimum of two integers.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// stripQueryToken removes the "token" query parameter from a request URI so that credentials passed in the query
// are never broadcast to log stream subscribers. A query that cannot be parsed is dropped entirely.
func stripQueryToken(uri string) string {
	path, rawQuery, hasQuery := strings.Cut(uri, "?")
	if !hasQuery {
		return uri
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return path
	}
	if !query.Has("token") {
		return uri
	}
	query.Del("token")
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

// visitorAddress returns the client address Caddy decided on (client_ip). Older or partial log lines carry only the
// connection address (remote_ip), which is then the best available value.
func visitorAddress(clientIP, remoteIP string) string {
	if clientIP != "" {
		return clientIP
	}
	return remoteIP
}
