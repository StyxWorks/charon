package services

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// followerDeadline bounds every wait in the follower tests; it is reached only when a test fails.
const followerDeadline = 10 * time.Second

// writeLog replaces the content of the log at path, keeping the same file.
func writeLog(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// appendLog appends content to the log at path, creating it when missing.
func appendLog(t *testing.T, path, content string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // test fixture path
	require.NoError(t, err)
	_, err = file.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, file.Close())
}

// startFollower runs f in the background and returns the lines it yields, its stop function, and a channel closed when
// Run has returned. The follower is stopped and waited for when t ends.
func startFollower(t *testing.T, f *fileFollower) (lines <-chan string, stop context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan string, 1000)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		f.Run(ctx, func(line string) { out <- line })
	}()
	t.Cleanup(func() {
		cancel()
		waitClosed(t, finished, "the follower to stop")
	})
	return out, cancel, finished
}

// waitClosed fails t when ch is not closed within the deadline.
func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(followerDeadline):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// appendUntilReceived appends numbered lines to path until one arrives, and returns the first one. The follower opens
// the file at an unknown moment and starts at its end, so earlier lines may be skipped.
func appendUntilReceived(t *testing.T, path string, lines <-chan string) string {
	t.Helper()
	deadline := time.After(followerDeadline)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; ; i++ {
		appendLog(t, path, fmt.Sprintf("probe-%d\n", i))
		select {
		case line := <-lines:
			return line
		case <-ticker.C:
		case <-deadline:
			t.Fatal("timed out waiting for an appended line")
		}
	}
}

func TestFileFollower_RunSkipsHistoryAndFollowsAppendedLines(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "access.log")
	writeLog(t, path, "history-1\nhistory-2\n")

	lines, _, _ := startFollower(t, newFileFollower(path))

	assert.Contains(t, appendUntilReceived(t, path, lines), "probe-")
}

func TestFileFollower_RunFollowsAFileThatAppearsLater(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "access.log")

	lines, _, _ := startFollower(t, newFileFollower(path))

	assert.Contains(t, appendUntilReceived(t, path, lines), "probe-")
}

func TestFileFollower_RunStopsWhileWaiting(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "access.log")
	writeLog(t, path, "")

	lines, stop, done := startFollower(t, newFileFollower(path))
	appendUntilReceived(t, path, lines)

	stop()
	waitClosed(t, done, "the follower to stop while waiting for new lines")
}
