package services

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/logger"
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

// polledFollower drives a follower one poll at a time, so its tests need no waiting.
type polledFollower struct {
	*fileFollower
	path  string
	lines []string
}

func newPolledFollower(t *testing.T) *polledFollower {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access.log")
	p := &polledFollower{fileFollower: newFileFollower(path), path: path}
	t.Cleanup(p.closeFile)
	return p
}

// next polls once and returns the lines that poll yielded.
func (p *polledFollower) next() []string {
	p.lines = nil
	p.poll(context.Background(), func(line string) { p.lines = append(p.lines, line) })
	return p.lines
}

// roll renames the log away, as Caddy does before it creates a new one, and returns the rolled file's path.
func (p *polledFollower) roll(t *testing.T, n int) string {
	t.Helper()
	rolled := fmt.Sprintf("%s.%d", p.path, n)
	require.NoError(t, os.Rename(p.path, rolled))
	return rolled
}

func TestFileFollower_StartPosition(t *testing.T) {
	t.Parallel()

	t.Run("an existing file is read from its end", func(t *testing.T) {
		t.Parallel()
		p := newPolledFollower(t)
		writeLog(t, p.path, "history\n")
		assert.Empty(t, p.next())
		appendLog(t, p.path, "new\n")
		assert.Equal(t, []string{"new"}, p.next())
	})

	t.Run("a file that appears later is read from its beginning", func(t *testing.T) {
		t.Parallel()
		p := newPolledFollower(t)
		assert.Empty(t, p.next())
		writeLog(t, p.path, "first\nsecond\n")
		assert.Equal(t, []string{"first", "second"}, p.next())
	})
}

func TestFileFollower_FollowsAReplacedFile(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())

	appendLog(t, p.path, "1\n")
	assert.Equal(t, []string{"1"}, p.next())

	rolled := p.roll(t, 1)
	appendLog(t, rolled, "2 just before the switch\n")
	appendLog(t, p.path, "3 just after the switch\n")
	assert.Equal(t, []string{"2 just before the switch", "3 just after the switch"}, p.next())

	appendLog(t, p.path, "4\n")
	assert.Equal(t, []string{"4"}, p.next())
	assert.Empty(t, p.next(), "no line is yielded twice")
}

// The old file can receive lines between the read that hit its end and the check that notices the replacement.
func TestFileFollower_ReadsTheOldFileToItsEndBeforeSwitching(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())

	rolled := p.roll(t, 1)
	appendLog(t, rolled, "late\n")
	appendLog(t, p.path, "new\n")

	var lines []string
	onLine := func(line string) { lines = append(lines, line) }
	require.True(t, p.advance(context.Background(), onLine))
	assert.Equal(t, []string{"late"}, lines, "the switch reads the rest of the old file")
	assert.Equal(t, []string{"new"}, p.next())
}

func TestFileFollower_FollowsSeveralRollsInARow(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())

	for i := 1; i <= 5; i++ {
		p.roll(t, i)
		line := fmt.Sprintf("after roll %d", i)
		appendLog(t, p.path, line+"\n")
		assert.Equal(t, []string{line}, p.next())
	}
}

func TestFileFollower_KeepsTheOpenFileWhileThePathIsMissing(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())

	rolled := p.roll(t, 1)
	assert.Empty(t, p.next())
	appendLog(t, rolled, "still written to the old file\n")
	assert.Equal(t, []string{"still written to the old file"}, p.next())

	appendLog(t, p.path, "new file\n")
	assert.Equal(t, []string{"new file"}, p.next())
}

// loggedFailures counts the warnings and errors about path among the entries received so far.
func loggedFailures(entries <-chan *logrus.Entry, path string) int {
	count := 0
	for {
		select {
		case entry := <-entries:
			if entry.Level <= logrus.WarnLevel && entry.Data["path"] == path {
				count++
			}
		default:
			return count
		}
	}
}

// Not parallel: it listens to the shared logger.
func TestFileFollower_KeepsTheOldFileWhenTheNewOneCannotBeOpened(t *testing.T) {
	entries := logger.GetBroadcastHook().Subscribe(t.Name())
	t.Cleanup(func() { logger.GetBroadcastHook().Unsubscribe(t.Name()) })

	p := newPolledFollower(t)
	openFile := p.open
	deny := func(string) (*os.File, error) { return nil, os.ErrPermission }
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())

	p.open = deny
	rolled := p.roll(t, 1)
	appendLog(t, p.path, "waiting in the new file\n")
	for range 3 {
		assert.Empty(t, p.next())
	}
	appendLog(t, rolled, "old file\n")
	assert.Equal(t, []string{"old file"}, p.next())
	assert.Equal(t, 1, loggedFailures(entries, p.path), "the failure is logged once")

	p.open = openFile
	assert.Equal(t, []string{"waiting in the new file"}, p.next())

	p.open = deny
	p.roll(t, 2)
	appendLog(t, p.path, "again\n")
	assert.Empty(t, p.next())
	assert.Equal(t, 1, loggedFailures(entries, p.path), "a new failure is logged again")
}

// Not parallel: it listens to the shared logger.
func TestFileFollower_RetriesWhenTheFirstOpenFails(t *testing.T) {
	entries := logger.GetBroadcastHook().Subscribe(t.Name())
	t.Cleanup(func() { logger.GetBroadcastHook().Unsubscribe(t.Name()) })

	p := newPolledFollower(t)
	openFile := p.open
	p.open = func(string) (*os.File, error) { return nil, os.ErrPermission }
	writeLog(t, p.path, "history\n")
	for range 3 {
		assert.Empty(t, p.next())
	}
	assert.Equal(t, 1, loggedFailures(entries, p.path))

	p.open = openFile
	assert.Empty(t, p.next(), "the file existed at the start, so its history is not replayed")
	appendLog(t, p.path, "new\n")
	assert.Equal(t, []string{"new"}, p.next())
}

// Not parallel: it listens to the shared logger. A write-only handle makes every read fail.
func TestFileFollower_ReportsAFailingReadOnceAndRecoversOnReplacement(t *testing.T) {
	entries := logger.GetBroadcastHook().Subscribe(t.Name())
	t.Cleanup(func() { logger.GetBroadcastHook().Unsubscribe(t.Name()) })

	p := newPolledFollower(t)
	writeOnly := func(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) } //nolint:gosec // test fixture path
	openFile := p.open
	p.open = writeOnly
	writeLog(t, p.path, "")
	for range 3 {
		appendLog(t, p.path, "unreadable\n")
		assert.Empty(t, p.next())
	}
	assert.Equal(t, 1, loggedFailures(entries, p.path), "the read failure is logged once")

	p.open = openFile
	p.roll(t, 1)
	appendLog(t, p.path, "readable\n")
	assert.Equal(t, []string{"readable"}, p.next())
}

func TestFileFollower_ContinuesAfterTruncation(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())
	appendLog(t, p.path, "1\n2\npartial")
	assert.Equal(t, []string{"1", "2"}, p.next())

	require.NoError(t, os.Truncate(p.path, 0))
	appendLog(t, p.path, "3\n")
	assert.Equal(t, []string{"3"}, p.next(), "the partial line from before the truncation is dropped")
	appendLog(t, p.path, "4\n")
	assert.Equal(t, []string{"4"}, p.next())
}

func TestFileFollower_JoinsALineWrittenInParts(t *testing.T) {
	t.Parallel()
	for name, parts := range map[string][]string{
		"two parts":           {"first ", "second\n"},
		"three parts":         {"first ", "sec", "ond\n"},
		"newline on its own":  {"first second", "\n"},
		"longer than a chunk": {"first " + strings.Repeat("x", 10_000), strings.Repeat("y", 10_000) + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPolledFollower(t)
			writeLog(t, p.path, "")
			assert.Empty(t, p.next())
			for _, part := range parts[:len(parts)-1] {
				appendLog(t, p.path, part)
				assert.Empty(t, p.next())
			}
			appendLog(t, p.path, parts[len(parts)-1]+"next\n")
			want := strings.TrimSuffix(strings.Join(parts, ""), "\n")
			assert.Equal(t, []string{want, "next"}, p.next())
		})
	}
}

func TestFileFollower_DropsThePartialLineOfAReplacedFile(t *testing.T) {
	t.Parallel()
	p := newPolledFollower(t)
	writeLog(t, p.path, "")
	assert.Empty(t, p.next())
	appendLog(t, p.path, "never finished")
	assert.Empty(t, p.next())

	p.roll(t, 1)
	appendLog(t, p.path, "new\n")
	assert.Equal(t, []string{"new"}, p.next())
}

func TestFileFollower_SkipsOversizedLines(t *testing.T) {
	t.Parallel()
	const limit = 10_000
	atLimit, tooLong := strings.Repeat("a", limit), strings.Repeat("b", limit+1)

	setup := func(t *testing.T) *polledFollower {
		p := newPolledFollower(t)
		p.maxLineSize = limit
		writeLog(t, p.path, "")
		assert.Empty(t, p.next())
		return p
	}

	t.Run("a line at the limit is kept and a longer one is skipped", func(t *testing.T) {
		t.Parallel()
		p := setup(t)
		appendLog(t, p.path, atLimit+"\n"+tooLong+"\nnext\n")
		assert.Equal(t, []string{atLimit, "next"}, p.next())
	})

	t.Run("skipping continues after the end of the file", func(t *testing.T) {
		t.Parallel()
		p := setup(t)
		appendLog(t, p.path, tooLong)
		assert.Empty(t, p.next())
		assert.Empty(t, p.partial, "a skipped line is not kept in memory")
		appendLog(t, p.path, strings.Repeat("b", 3*limit))
		assert.Empty(t, p.next())
		assert.Empty(t, p.partial)
		appendLog(t, p.path, "tail of the long line\nnext\n")
		assert.Equal(t, []string{"next"}, p.next())
	})

	t.Run("skipping ends when the file is replaced", func(t *testing.T) {
		t.Parallel()
		p := setup(t)
		appendLog(t, p.path, tooLong)
		assert.Empty(t, p.next())
		p.roll(t, 1)
		appendLog(t, p.path, "new\n")
		assert.Equal(t, []string{"new"}, p.next())
	})

	t.Run("skipping ends when the file is truncated", func(t *testing.T) {
		t.Parallel()
		p := setup(t)
		appendLog(t, p.path, tooLong)
		assert.Empty(t, p.next())
		writeLog(t, p.path, "new\n")
		assert.Equal(t, []string{"new"}, p.next())
	})
}

func TestFileFollower_StopsDuringABacklog(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "access.log")
	f := newFileFollower(path)
	t.Cleanup(f.closeFile)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	f.poll(ctx, func(string) {})
	writeLog(t, path, strings.Repeat("line\n", 1000))
	received := 0
	f.poll(ctx, func(string) {
		received++
		if received == 3 {
			cancel()
		}
	})
	assert.Equal(t, 3, received, "no line is yielded after the context ends")
}

// Not parallel: it listens to the shared logger.
func TestFileFollower_ReportsAnUncheckableFileOnce(t *testing.T) {
	entries := logger.GetBroadcastHook().Subscribe(t.Name())
	t.Cleanup(func() { logger.GetBroadcastHook().Unsubscribe(t.Name()) })

	t.Run("the path cannot be checked", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "logs")
		require.NoError(t, os.Mkdir(dir, 0o700))
		p := &polledFollower{path: filepath.Join(dir, "access.log")}
		p.fileFollower = newFileFollower(p.path)
		t.Cleanup(p.closeFile)
		writeLog(t, p.path, "")
		assert.Empty(t, p.next())

		// A file in place of the directory makes the check fail with something other than "does not exist".
		require.NoError(t, os.Rename(dir, dir+".old"))
		writeLog(t, dir, "")
		for range 3 {
			assert.Empty(t, p.next())
		}
		assert.Equal(t, 1, loggedFailures(entries, p.path))
	})

	t.Run("the open file cannot be checked", func(t *testing.T) {
		p := newPolledFollower(t)
		writeLog(t, p.path, "")
		assert.Empty(t, p.next())
		require.NoError(t, p.file.Close())
		for range 3 {
			assert.Empty(t, p.next())
		}
		assert.Equal(t, 2, loggedFailures(entries, p.path), "the failed read and the failed check, once each")

		appendLog(t, p.path, "recovered\n")
		assert.Equal(t, []string{"recovered"}, p.next())
	})
}

// breakHandle makes every read and check of the open file fail, as a handle that went stale does.
func (p *polledFollower) breakHandle(t *testing.T) {
	t.Helper()
	require.NoError(t, p.file.Close())
}

func TestFileFollower_ReopensAfterTheHandleGoesBad(t *testing.T) {
	t.Parallel()
	const limit = 10_000
	tooLong := strings.Repeat("b", limit+1)

	setup := func(t *testing.T, content string, want ...string) *polledFollower {
		t.Helper()
		p := newPolledFollower(t)
		p.maxLineSize = limit
		writeLog(t, p.path, "history\n")
		assert.Empty(t, p.next())
		appendLog(t, p.path, content)
		assert.Equal(t, want, p.next())
		return p
	}

	t.Run("the unfinished line is read again and nothing is yielded twice", func(t *testing.T) {
		t.Parallel()
		p := setup(t, "1\n2\nunfin", "1", "2")
		p.breakHandle(t)
		appendLog(t, p.path, "ished\n3\n")
		assert.Empty(t, p.next(), "this poll only reopens the file")
		assert.Equal(t, []string{"unfinished", "3"}, p.next())
		assert.Empty(t, p.next())
	})

	t.Run("history is not replayed when nothing was read yet", func(t *testing.T) {
		t.Parallel()
		p := newPolledFollower(t)
		writeLog(t, p.path, "history\n")
		require.True(t, p.openFirst())
		p.breakHandle(t)
		assert.Empty(t, p.next())
		appendLog(t, p.path, "new\n")
		assert.Equal(t, []string{"new"}, p.next())
	})

	t.Run("an oversized line stays skipped", func(t *testing.T) {
		t.Parallel()
		p := setup(t, "1\n"+tooLong, "1")
		p.breakHandle(t)
		appendLog(t, p.path, "rest of the long line\nnext\n")
		assert.Empty(t, p.next())
		assert.Equal(t, []string{"next"}, p.next())
	})

	t.Run("a different file is read from its beginning", func(t *testing.T) {
		t.Parallel()
		p := setup(t, "1\nunfinished", "1")
		// Rolled, not removed, so the new file cannot get the old inode.
		p.roll(t, 1)
		p.breakHandle(t)
		appendLog(t, p.path, "new\n")
		assert.Empty(t, p.next())
		assert.Equal(t, []string{"new"}, p.next())
	})

	t.Run("a file truncated meanwhile is read from its beginning", func(t *testing.T) {
		t.Parallel()
		p := setup(t, "1\n"+tooLong, "1")
		p.breakHandle(t)
		writeLog(t, p.path, "new\n")
		assert.Empty(t, p.next())
		assert.Equal(t, []string{"new"}, p.next())
	})

	t.Run("the reopening is retried until it works", func(t *testing.T) {
		t.Parallel()
		p := setup(t, "1\nunfin", "1")
		openFile := p.open
		p.open = func(string) (*os.File, error) { return nil, os.ErrPermission }
		p.breakHandle(t)
		appendLog(t, p.path, "ished\n")
		for range 3 {
			assert.Empty(t, p.next())
		}
		p.open = openFile
		assert.Empty(t, p.next())
		assert.Equal(t, []string{"unfinished"}, p.next())
	})
}

// Not parallel: it listens to the shared logger. Reads keep failing while the file itself can still be checked.
func TestFileFollower_ReopensAfterAPersistentReadError(t *testing.T) {
	entries := logger.GetBroadcastHook().Subscribe(t.Name())
	t.Cleanup(func() { logger.GetBroadcastHook().Unsubscribe(t.Name()) })

	p := newPolledFollower(t)
	writeLog(t, p.path, "history\n")
	assert.Empty(t, p.next())
	appendLog(t, p.path, "1\nunfin")
	assert.Equal(t, []string{"1"}, p.next())

	openFile := p.open
	p.open = func(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) } //nolint:gosec // test fixture path
	p.breakHandle(t)
	assert.Empty(t, p.next(), "this poll only replaces the bad handle with one that cannot be read")
	loggedFailures(entries, p.path)

	appendLog(t, p.path, "ished\n2\n")
	for range 3 {
		assert.Empty(t, p.next())
	}
	assert.Zero(t, loggedFailures(entries, p.path), "a read failure that continues is not logged again")

	p.open = openFile
	assert.Empty(t, p.next())
	assert.Equal(t, []string{"unfinished", "2"}, p.next())

	reopened := p.file
	assert.Empty(t, p.next())
	assert.Same(t, reopened, p.file, "a healthy file is not opened again")
}
