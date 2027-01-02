package cerberus

import (
	"sync"
	"time"
)

// readRetryInterval is the wait after a failed read before the database is asked again.
const readRetryInterval = 5 * time.Second

// lastRead holds the result of one database read. When a read fails, the last value that was read stays in use, and
// the read is tried again after readRetryInterval. Until a read has succeeded, the value is the zero value of T.
//
// Reads run without the lock, so a slow read never holds up a request that does not need to read itself.
type lastRead[T any] struct {
	read func() (T, error)
	// maxAge is how long a value is used before it is read again. Zero means every call reads.
	maxAge time.Duration
	now    func() time.Time
	// onFailure is called after each failed read, without the lock.
	onFailure func(err error)

	mu    sync.Mutex
	value T
	// Reads are numbered from 1 in the order they start. valueFrom is the read that gave value, 0 before the first
	// success, and dropped is the last read that started before invalidate was called.
	started, valueFrom, dropped uint64
	// readAt is when the read that gave value started.
	readAt time.Time
	// retryAt is when to read again after a failed read. It is zero while reads work.
	retryAt time.Time
}

// current returns the value, reading it first when it is due.
func (l *lastRead[T]) current() T {
	startedAt := l.now()

	l.mu.Lock()
	if l.usable(startedAt) {
		defer l.mu.Unlock()
		return l.value
	}
	if !l.retryAt.IsZero() {
		// Only this call tries again. The others keep the last value meanwhile.
		l.retryAt = startedAt.Add(readRetryInterval)
	}
	l.started++
	number := l.started
	l.mu.Unlock()

	value, err := l.read()

	l.mu.Lock()
	// A read that started later and succeeded has the newer value, so the result of this one no longer matters.
	if number > l.valueFrom {
		switch {
		case err == nil:
			l.value, l.valueFrom, l.readAt, l.retryAt = value, number, startedAt, time.Time{}
		case number > l.dropped:
			l.retryAt = l.now().Add(readRetryInterval)
		}
	}
	value = l.value
	l.mu.Unlock()

	if err != nil {
		l.onFailure(err)
	}
	return value
}

// usable reports whether the value can be used at now without reading it: it is young enough, or reads are failing and
// the next try is not due. The caller holds the lock.
func (l *lastRead[T]) usable(now time.Time) bool {
	if now.Before(l.retryAt) {
		return true
	}
	return l.valueFrom > l.dropped && now.Sub(l.readAt) < l.maxAge
}

// known reports whether a read has succeeded since the start.
func (l *lastRead[T]) known() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.valueFrom > 0
}

// last returns the value without reading it.
func (l *lastRead[T]) last() T {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.value
}

// invalidate makes the next call of current read again. The value stays in use when that read fails.
func (l *lastRead[T]) invalidate() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dropped = l.started
	l.retryAt = time.Time{}
}
