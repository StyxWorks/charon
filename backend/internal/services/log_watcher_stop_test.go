package services

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// stopInBackground calls Stop and returns a channel closed when it has returned.
func stopInBackground(w *LogWatcher) <-chan struct{} {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.Stop()
	}()
	return stopped
}

func TestLogWatcher_StopWithoutStartReturns(t *testing.T) {
	t.Parallel()
	watcher := NewLogWatcher(filepath.Join(t.TempDir(), "access.log"))
	entries := watcher.Subscribe()

	waitClosed(t, stopInBackground(watcher), "Stop without Start")

	_, open := <-entries
	assert.False(t, open, "Stop closes the subscriber channels")
}

// The read loop ends with the context given to Start, without a call to Stop (#2138).
func TestLogWatcher_ReadLoopEndsWithTheStartContext(t *testing.T) {
	t.Parallel()
	watcher := NewLogWatcher(filepath.Join(t.TempDir(), "access.log"))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, watcher.Start(ctx))

	cancel()
	waitClosed(t, watcher.done, "the read loop to end with its context")

	waitClosed(t, stopInBackground(watcher), "Stop after the context ended")
	waitClosed(t, stopInBackground(watcher), "a second Stop")
}

// blockingLogNotifier holds the read loop inside a notification until it is released.
type blockingLogNotifier struct {
	entered, release chan struct{}
}

func (n *blockingLogNotifier) NotifyLogEntry(models.SecurityLogEntry) {
	select {
	case n.entered <- struct{}{}:
	default:
	}
	<-n.release
}

// Stop waits for the entry being handled, and does not hold the watcher's lock meanwhile: the loop needs it to finish.
func TestLogWatcher_StopWaitsForTheReadLoop(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "access.log")
	writeLog(t, logPath, "")
	watcher := NewLogWatcher(logPath)
	notifier := &blockingLogNotifier{entered: make(chan struct{}, 1), release: make(chan struct{})}
	watcher.RegisterSecurityNotifier(notifier)
	require.NoError(t, watcher.Start(context.Background()))

	require.Eventually(t, func() bool {
		appendLog(t, logPath, stageAccessLogLine(t, 403, "waf")+"\n")
		return len(notifier.entered) > 0
	}, followerDeadline, 5*time.Millisecond)

	stopped := make(chan struct{})
	loopEnded := false
	go func() {
		defer close(stopped)
		watcher.Stop()
		select {
		case <-watcher.done:
			loopEnded = true
		default:
		}
	}()
	locked := make(chan struct{})
	go func() {
		defer close(locked)
		watcher.Unsubscribe(watcher.Subscribe())
	}()
	waitClosed(t, locked, "the lock to be free while Stop waits")

	close(notifier.release)
	waitClosed(t, stopped, "Stop to return once the entry is handled")
	assert.True(t, loopEnded, "Stop returned before the read loop had ended")
}
