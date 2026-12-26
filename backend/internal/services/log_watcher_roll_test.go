package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// TestLogWatcher_EveryConsumerGetsEntriesAfterALogRoll covers the frozen statistics and live logs of #2455: once Caddy
// has rolled the access log, a subscriber, the statistics ingester and the notifier still receive entries.
func TestLogWatcher_EveryConsumerGetsEntriesAfterALogRoll(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "access.log")
	writeLog(t, logPath, "")

	watcher := NewLogWatcher(logPath)
	notifier := &recordingLogNotifier{}
	watcher.RegisterSecurityNotifier(notifier)
	ingester := NewStatsIngester(nil)
	watcher.RegisterIngester(ingester)
	entries := watcher.Subscribe()
	require.NoError(t, watcher.Start(context.Background()))
	t.Cleanup(watcher.Stop)

	receive := func(ch <-chan models.SecurityLogEntry) models.SecurityLogEntry {
		t.Helper()
		select {
		case entry := <-ch:
			return entry
		case <-time.After(followerDeadline):
			t.Fatal("timed out waiting for an entry")
			return models.SecurityLogEntry{}
		}
	}

	// The watcher opens the log at an unknown moment and starts at its end, so write until an entry arrives.
	before := stageAccessLogLine(t, 200, "upstream") + "\n"
	require.Eventually(t, func() bool {
		appendLog(t, logPath, before)
		return len(entries) > 0
	}, followerDeadline, 5*time.Millisecond)

	require.NoError(t, os.Rename(logPath, logPath+".1"))
	appendLog(t, logPath, stageAccessLogLine(t, 403, "waf")+"\n")

	for _, ch := range []<-chan models.SecurityLogEntry{entries, ingester.ingestCh} {
		entry := receive(ch)
		for !entry.Blocked {
			entry = receive(ch)
		}
		assert.Equal(t, "waf", entry.Stage)
	}
	assert.Equal(t, 1, notifier.count())
}
