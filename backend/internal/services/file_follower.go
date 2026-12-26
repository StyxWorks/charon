package services

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/styxworks/charon/backend/internal/logger"
)

const (
	// followerPollInterval is how long a follower waits at the end of the file before it looks for new data.
	followerPollInterval = 100 * time.Millisecond
	// followerMaxLineSize is the longest line a follower yields. Longer lines are skipped.
	followerMaxLineSize = 1 << 20
)

// fileFollower yields complete lines from a file that may be renamed, recreated or truncated.
//
// It keeps the file open and compares it with the path only when it has read the file to its end. If the file was
// replaced several times since the last check, only the current one is read next. A handle that can no longer be read or
// checked is replaced by opening the path again.
type fileFollower struct {
	path         string
	pollInterval time.Duration
	maxLineSize  int
	open         func(path string) (*os.File, error) // os.Open, except in tests

	file   *os.File    // nil until the first successful open
	info   os.FileInfo // identifies file, also after the handle went bad
	reader *bufio.Reader
	offset int64 // bytes read from file so far

	partial  []byte // the start of a line whose newline has not been read yet
	skipping bool   // the current line is too long; ignore data up to its newline

	pathWasMissing bool // the path did not exist when first checked, so the whole file is new
	openFailed     bool // a failure to reach the path was logged and has not ended
	readFailed     bool // a failed read was logged and the end of the file was not reached since
}

func newFileFollower(path string) *fileFollower {
	return &fileFollower{
		path:         path,
		pollInterval: followerPollInterval,
		maxLineSize:  followerMaxLineSize,
		open:         os.Open,
	}
}

// Run calls onLine for each new line, without its newline, until ctx ends. A file that exists at the start is read
// from its end; one that appears later is read from its beginning. Run must be called only once.
func (f *fileFollower) Run(ctx context.Context, onLine func(string)) {
	defer f.closeFile()
	ticker := time.NewTicker(f.pollInterval)
	defer ticker.Stop()
	for {
		f.poll(ctx, onLine)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// poll yields every line available now, across a replacement or truncation of the file.
func (f *fileFollower) poll(ctx context.Context, onLine func(string)) {
	if f.file == nil && !f.openFirst() {
		return
	}
	for ctx.Err() == nil {
		f.readLines(ctx, onLine)
		if !f.advance(ctx, onLine) {
			return
		}
	}
}

// openPath opens the file now at the path, together with the information that identifies it.
func (f *fileFollower) openPath() (*os.File, os.FileInfo, error) {
	file, err := f.open(f.path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

// openFirst opens the file for the first time and reports whether that worked.
func (f *fileFollower) openFirst() bool {
	file, info, err := f.openPath()
	if errors.Is(err, os.ErrNotExist) {
		f.pathWasMissing = true
		return false
	}
	if err != nil {
		f.reportOpenFailure(err)
		return false
	}

	var offset int64
	if !f.pathWasMissing {
		if offset, err = file.Seek(0, io.SeekEnd); err != nil {
			_ = file.Close()
			f.reportOpenFailure(fmt.Errorf("seek to the end: %w", err))
			return false
		}
	}
	f.use(file, info, offset)
	return true
}

// readLines yields the complete lines up to the end of the open file and keeps the start of an unfinished one.
func (f *fileFollower) readLines(ctx context.Context, onLine func(string)) {
	for ctx.Err() == nil {
		chunk, err := f.reader.ReadSlice('\n')
		f.offset += int64(len(chunk))

		content, complete := bytes.CutSuffix(chunk, []byte{'\n'})
		f.collect(content)
		if complete {
			line, skipped := string(f.partial), f.skipping
			f.resetLine()
			if !skipped {
				onLine(line)
			}
		}

		if err == nil || errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			f.readFailed = false
		} else if !f.readFailed {
			f.readFailed = true
			logger.Log().WithError(err).WithField("path", f.path).Warn("Failed to read followed file, will retry")
		}
		return
	}
}

// collect adds content to the current line, or drops the line once it is longer than maxLineSize.
func (f *fileFollower) collect(content []byte) {
	if f.skipping {
		return
	}
	if len(f.partial)+len(content) > f.maxLineSize {
		f.partial = nil
		f.skipping = true
		logger.Log().WithField("path", f.path).WithField("max_bytes", f.maxLineSize).Warn("Skipping an oversized line in followed file")
		return
	}
	f.partial = append(f.partial, content...)
}

// advance runs at the end of the open file. It moves to the file now at the path if that is a different one, or to the
// beginning if the open file was truncated, and reports whether there may be more to read at once. A bad handle is only
// replaced here; reading continues at the next poll, so a file that keeps failing cannot turn the poll into a busy loop.
func (f *fileFollower) advance(ctx context.Context, onLine func(string)) bool {
	current, err := os.Stat(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return false // Between the rename and the creation of the new file.
	}
	if err != nil {
		f.reportOpenFailure(err)
		return false
	}
	// The size comes from the open handle: the path may name another file by now.
	opened, err := f.file.Stat()
	if err != nil {
		f.reportOpenFailure(err)
		f.reopen()
		return false
	}

	// The open handle keeps the old inode in use, so a new file can never be mistaken for the old one.
	if !os.SameFile(opened, current) {
		return f.switchFile(ctx, onLine)
	}
	if opened.Size() < f.offset {
		return f.rewind()
	}
	if f.readFailed {
		f.reopen()
		return false
	}
	f.openFailed = false
	return false
}

// switchFile reads the rest of the replaced file, then moves to the beginning of the one now at the path. If that one
// cannot be opened, the old file stays in use.
func (f *fileFollower) switchFile(ctx context.Context, onLine func(string)) bool {
	// Lines may have arrived between the read that reached the end and the check that noticed the replacement.
	f.readLines(ctx, onLine)

	file, info, err := f.openPath()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			f.reportOpenFailure(err)
		}
		return false
	}
	f.closeFile()
	f.use(file, info, 0)
	return true
}

// reopen replaces a handle that went bad. The same file continues at the start of its unfinished line, or inside the
// oversized line being skipped, so no line is lost or yielded twice. A different or truncated file is read from its
// beginning. If the path cannot be opened, the next poll tries again.
func (f *fileFollower) reopen() {
	file, info, err := f.openPath()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			f.reportOpenFailure(err)
		}
		return
	}

	var offset int64
	skipping := false
	if os.SameFile(f.info, info) && info.Size() >= f.offset {
		offset = f.offset - int64(len(f.partial))
		skipping = f.skipping
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		f.reportOpenFailure(fmt.Errorf("seek to the last position: %w", err))
		return
	}
	_ = f.file.Close() // The handle is known to be bad, so a failure to close it says nothing new.
	f.use(file, info, offset)
	f.skipping = skipping
}

// rewind continues from the beginning of a truncated file.
func (f *fileFollower) rewind() bool {
	if _, err := f.file.Seek(0, io.SeekStart); err != nil {
		f.reportOpenFailure(fmt.Errorf("seek to the beginning: %w", err))
		return false
	}
	f.use(f.file, f.info, 0)
	return true
}

// use makes file, positioned at offset, the one being read. Text buffered or collected before is dropped.
func (f *fileFollower) use(file *os.File, info os.FileInfo, offset int64) {
	f.file = file
	f.info = info
	f.offset = offset
	if f.reader == nil {
		f.reader = bufio.NewReader(file)
	} else {
		f.reader.Reset(file)
	}
	f.resetLine()
	f.openFailed = false
}

func (f *fileFollower) resetLine() {
	f.partial = f.partial[:0]
	f.skipping = false
}

func (f *fileFollower) closeFile() {
	if f.file == nil {
		return
	}
	if err := f.file.Close(); err != nil {
		logger.Log().WithError(err).WithField("path", f.path).Warn("Failed to close followed file")
	}
	f.file = nil
}

// reportOpenFailure logs a failure to reach the file once, until it ends.
func (f *fileFollower) reportOpenFailure(err error) {
	if f.openFailed {
		return
	}
	f.openFailed = true
	logger.Log().WithError(err).WithField("path", f.path).Error("Failed to open file to follow, will retry")
}
