package services

import (
	"bufio"
	"context"
	"io"
	"os"
	"strings"
	"time"

	"github.com/styxworks/charon/backend/internal/logger"
)

const (
	// followerPollInterval is how long a follower waits at the end of the file before it looks for new data.
	followerPollInterval = 100 * time.Millisecond
	// followerReopenInterval is how long a follower waits before it tries to open the file again.
	followerReopenInterval = time.Second
)

// fileFollower yields the lines appended to a file. It waits for a file that does not exist yet.
type fileFollower struct {
	path           string
	pollInterval   time.Duration
	reopenInterval time.Duration
}

func newFileFollower(path string) *fileFollower {
	return &fileFollower{path: path, pollInterval: followerPollInterval, reopenInterval: followerReopenInterval}
}

// Run calls onLine for each new line, without its newline, until ctx ends.
func (f *fileFollower) Run(ctx context.Context, onLine func(string)) {
	for ctx.Err() == nil {
		f.followOnce(ctx, onLine)
		sleepOrDone(ctx, f.reopenInterval)
	}
}

// followOnce opens the file at its end and reads it until ctx ends or a read fails.
func (f *fileFollower) followOnce(ctx context.Context, onLine func(string)) {
	file, err := os.Open(f.path)
	if os.IsNotExist(err) {
		logger.Log().WithField("path", f.path).Debug("Log file not found, waiting...")
		return
	}
	if err != nil {
		logger.Log().WithError(err).WithField("path", f.path).Error("Failed to open log file for tailing")
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			logger.Log().WithError(err).Warn("Failed to close log file")
		}
	}()

	// Seek to end of file (we only want new entries)
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		logger.Log().WithError(err).Warn("Failed to seek to end of log file")
	}

	reader := bufio.NewReader(file)
	for ctx.Err() == nil {
		line, err := reader.ReadString('\n')
		if err == io.EOF {
			sleepOrDone(ctx, f.pollInterval)
			continue
		}
		if err != nil {
			logger.Log().WithError(err).Debug("Error reading log file, will reopen")
			return
		}
		onLine(strings.TrimSuffix(line, "\n"))
	}
}

// sleepOrDone waits for d, or until ctx ends.
func sleepOrDone(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
