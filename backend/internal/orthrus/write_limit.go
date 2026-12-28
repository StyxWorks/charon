package orthrus

import (
	"time"

	"golang.org/x/time/rate"
)

// Write-rate limit settings for one write-enabled agent session. Writes are
// Docker API requests that are not GET or HEAD. Each write spends one token
// from a token bucket.
//
// Sizing: replacing one container is five write calls (pull, stop, remove,
// create, start), so the default burst of 5 lets one full replacement run at
// once. The default of 30 per minute is one token every 2 seconds, which keeps
// sustained container churn well below what a periodic update checker needs.
// The bounds below let an admin raise or lower this per agent. The values are
// also the ceiling: no setting turns the limit off.
const (
	DefaultWriteBurst     = 5
	MinWriteBurst         = 1
	MaxWriteBurst         = 100
	DefaultWritePerMinute = 30
	MinWritePerMinute     = 1
	MaxWritePerMinute     = 120
)

// WriteAccess is the write mode negotiated for one session. The zero value is
// read-only, and its Burst and PerMinute are not used.
type WriteAccess struct {
	Enabled   bool
	Burst     int
	PerMinute int
}

// ValidWriteBurst reports whether n is an allowed burst size.
func ValidWriteBurst(n int) bool {
	return n >= MinWriteBurst && n <= MaxWriteBurst
}

// ValidWritePerMinute reports whether n is an allowed sustained rate per minute.
func ValidWritePerMinute(n int) bool {
	return n >= MinWritePerMinute && n <= MaxWritePerMinute
}

// normalized returns the values to enforce for an enabled session. A value
// below its minimum becomes the default, and a value above its maximum becomes
// the maximum. changed reports whether either value was replaced, so the caller
// can log a warning. A read-only value is returned unchanged.
//
// The API rejects out-of-range values before they are stored, so this only
// matters for rows changed outside the API.
func (a WriteAccess) normalized() (out WriteAccess, changed bool) {
	if !a.Enabled {
		return a, false
	}
	out = a
	switch {
	case a.Burst < MinWriteBurst:
		out.Burst = DefaultWriteBurst
	case a.Burst > MaxWriteBurst:
		out.Burst = MaxWriteBurst
	}
	switch {
	case a.PerMinute < MinWritePerMinute:
		out.PerMinute = DefaultWritePerMinute
	case a.PerMinute > MaxWritePerMinute:
		out.PerMinute = MaxWritePerMinute
	}
	return out, out != a
}

// limiter returns the token bucket for these settings, or nil when write access
// is off. The rate is PerMinute requests per minute, with a bucket of Burst.
func (a WriteAccess) limiter() *rate.Limiter {
	if !a.Enabled {
		return nil
	}
	perSecond := rate.Limit(float64(a.PerMinute) / time.Minute.Seconds())
	return rate.NewLimiter(perSecond, a.Burst)
}
