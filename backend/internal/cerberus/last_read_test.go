package cerberus

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pendingRead is one read of a steppedRead that waits for its result.
type pendingRead struct{ finish chan readResult }

type readResult struct {
	value string
	err   error
}

// steppedRead returns a lastRead whose reads wait until the test finishes them, and the channel that announces each
// read when it starts.
func steppedRead(clock *testClock, maxAge time.Duration) (l *lastRead[string], reads chan pendingRead) {
	reads = make(chan pendingRead, 1)
	l = &lastRead[string]{
		read: func() (string, error) {
			pending := pendingRead{finish: make(chan readResult, 1)}
			reads <- pending
			result := <-pending.finish
			return result.value, result.err
		},
		maxAge:    maxAge,
		now:       clock.Now,
		onFailure: func(error) {},
	}
	return l, reads
}

// await receives from ch, and fails the test when nothing arrives within two seconds.
func await[T any](t *testing.T, ch <-chan T, what string) (v T) {
	t.Helper()
	select {
	case v = <-ch:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for "+what)
	}
	return v
}

// call runs current in the background and returns its result channel.
func call(l *lastRead[string]) <-chan string {
	got := make(chan string, 1)
	go func() { got <- l.current() }()
	return got
}

// start calls current in the background and returns its result channel together with the read it started.
func start(t *testing.T, l *lastRead[string], reads <-chan pendingRead) (got <-chan string, read pendingRead) {
	t.Helper()
	got = call(l)
	return got, await(t, reads, "a read to start")
}

// finishNext answers one read through current and returns what current gave.
func finishNext(t *testing.T, l *lastRead[string], reads <-chan pendingRead, result readResult) string {
	t.Helper()
	got, read := start(t, l, reads)
	read.finish <- result
	return await(t, got, "the result of a read")
}

// withoutRead returns what current gives when it does not have to read.
func withoutRead(t *testing.T, l *lastRead[string]) string {
	t.Helper()
	return await(t, call(l), "a value without a read")
}

var errUnreadable = errors.New("unreadable")

// TestLastRead_RetryDoesNotHoldUpOthers: while one caller waits for a slow retry, the others get the last value.
func TestLastRead_RetryDoesNotHoldUpOthers(t *testing.T) {
	clock := newTestClock()
	l, reads := steppedRead(clock, 0)
	require.Equal(t, "first", finishNext(t, l, reads, readResult{value: "first"}))
	require.Equal(t, "first", finishNext(t, l, reads, readResult{err: errUnreadable}), "a failed read keeps the last value")

	clock.Advance(5 * time.Second)
	got, retry := start(t, l, reads)
	for range 3 {
		assert.Equal(t, "first", withoutRead(t, l))
	}
	assert.Empty(t, reads, "no other read was started")

	retry.finish <- readResult{value: "second"}
	assert.Equal(t, "second", await(t, got, "the retry"))
	assert.Equal(t, "third", finishNext(t, l, reads, readResult{value: "third"}), "every call reads again once reads work")
}

// TestLastRead_RetryWaitCountsFromTheFailure: a read that takes long to fail is followed by the full wait of 5 seconds.
func TestLastRead_RetryWaitCountsFromTheFailure(t *testing.T) {
	clock := newTestClock()
	l, reads := steppedRead(clock, 0)
	got, slow := start(t, l, reads)
	clock.Advance(time.Minute)
	slow.finish <- readResult{err: errUnreadable}
	await(t, got, "the failed read")

	clock.Advance(5*time.Second - time.Nanosecond)
	assert.Empty(t, withoutRead(t, l), "nothing was read yet")
	clock.Advance(time.Nanosecond)
	assert.Equal(t, "first", finishNext(t, l, reads, readResult{value: "first"}))
}

// TestLastRead_AgeCountsFromTheStartOfTheRead: a value is as old as the read that gave it, however long that read took.
func TestLastRead_AgeCountsFromTheStartOfTheRead(t *testing.T) {
	clock := newTestClock()
	l, reads := steppedRead(clock, time.Minute)
	got, slow := start(t, l, reads)
	clock.Advance(40 * time.Second)
	slow.finish <- readResult{value: "first"}
	require.Equal(t, "first", await(t, got, "the slow read"))

	clock.Advance(20*time.Second - time.Nanosecond)
	assert.Equal(t, "first", withoutRead(t, l))
	clock.Advance(time.Nanosecond)
	assert.Equal(t, "second", finishNext(t, l, reads, readResult{value: "second"}))
}

// TestLastRead_InvalidateDuringRead: a read that started before invalidate may hold the old value, so the next call
// reads again, whether the earlier read works or fails.
func TestLastRead_InvalidateDuringRead(t *testing.T) {
	for name, early := range map[string]readResult{
		"the earlier read works": {value: "old"},
		"the earlier read fails": {err: errUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			l, reads := steppedRead(newTestClock(), time.Hour)
			got, read := start(t, l, reads)
			l.invalidate()
			read.finish <- early
			assert.Equal(t, early.value, await(t, got, "the earlier read"))

			assert.Equal(t, "new", finishNext(t, l, reads, readResult{value: "new"}))
			assert.Equal(t, "new", withoutRead(t, l), "the new value is kept for its full age")
		})
	}
}

// TestLastRead_LateResultOfAnOlderRead: a read that started first and ends last does not replace the newer value, and
// its failure does not delay the next read.
func TestLastRead_LateResultOfAnOlderRead(t *testing.T) {
	for name, late := range map[string]readResult{
		"old value": {value: "old"},
		"failure":   {err: errUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			l, reads := steppedRead(newTestClock(), 0)
			got, older := start(t, l, reads)
			require.Equal(t, "new", finishNext(t, l, reads, readResult{value: "new"}))

			older.finish <- late
			assert.Equal(t, "new", await(t, got, "the older read"))
			assert.Equal(t, "new", l.last())
			assert.Equal(t, "newest", finishNext(t, l, reads, readResult{value: "newest"}))
		})
	}
}
