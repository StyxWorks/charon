package orthrus

import (
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestValidWriteBurst(t *testing.T) {
	cases := map[int]bool{
		MinWriteBurst - 1: false,
		MinWriteBurst:     true,
		DefaultWriteBurst: true,
		MaxWriteBurst:     true,
		MaxWriteBurst + 1: false,
	}
	for n, want := range cases {
		if got := ValidWriteBurst(n); got != want {
			t.Errorf("ValidWriteBurst(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestValidWritePerMinute(t *testing.T) {
	cases := map[int]bool{
		MinWritePerMinute - 1: false,
		MinWritePerMinute:     true,
		DefaultWritePerMinute: true,
		MaxWritePerMinute:     true,
		MaxWritePerMinute + 1: false,
	}
	for n, want := range cases {
		if got := ValidWritePerMinute(n); got != want {
			t.Errorf("ValidWritePerMinute(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestDefaultsMatchTodaysLimiter(t *testing.T) {
	if DefaultWriteBurst != 5 || DefaultWritePerMinute != 30 {
		t.Fatalf("defaults = %d/%d, want 5/30", DefaultWriteBurst, DefaultWritePerMinute)
	}
	lim := WriteAccess{Enabled: true, Burst: DefaultWriteBurst, PerMinute: DefaultWritePerMinute}.limiter()
	if lim == nil {
		t.Fatal("limiter() = nil for enabled access")
	}
	if lim.Burst() != 5 {
		t.Errorf("Burst() = %d, want 5", lim.Burst())
	}
	if lim.Limit() != rate.Every(2*time.Second) {
		t.Errorf("Limit() = %v, want one token every 2s", lim.Limit())
	}
}

func TestWriteAccessLimiterBounds(t *testing.T) {
	lim := WriteAccess{Enabled: true, Burst: MaxWriteBurst, PerMinute: MaxWritePerMinute}.limiter()
	if lim.Burst() != MaxWriteBurst {
		t.Errorf("Burst() = %d, want %d", lim.Burst(), MaxWriteBurst)
	}
	if lim.Limit() != rate.Limit(2) {
		t.Errorf("Limit() = %v, want 2 per second", lim.Limit())
	}
}

func TestWriteAccessLimiterNilWhenOff(t *testing.T) {
	if lim := (WriteAccess{}).limiter(); lim != nil {
		t.Error("limiter() for zero value = non-nil, want nil")
	}
	if lim := (WriteAccess{Enabled: false, Burst: 50, PerMinute: 60}).limiter(); lim != nil {
		t.Error("limiter() with access off = non-nil, want nil")
	}
}

func TestWriteAccessNormalized(t *testing.T) {
	cases := []struct {
		name        string
		in          WriteAccess
		want        WriteAccess
		wantChanged bool
	}{
		{
			name:        "in range is unchanged",
			in:          WriteAccess{Enabled: true, Burst: 50, PerMinute: 60},
			want:        WriteAccess{Enabled: true, Burst: 50, PerMinute: 60},
			wantChanged: false,
		},
		{
			name:        "minimums are unchanged",
			in:          WriteAccess{Enabled: true, Burst: MinWriteBurst, PerMinute: MinWritePerMinute},
			want:        WriteAccess{Enabled: true, Burst: MinWriteBurst, PerMinute: MinWritePerMinute},
			wantChanged: false,
		},
		{
			name:        "maximums are unchanged",
			in:          WriteAccess{Enabled: true, Burst: MaxWriteBurst, PerMinute: MaxWritePerMinute},
			want:        WriteAccess{Enabled: true, Burst: MaxWriteBurst, PerMinute: MaxWritePerMinute},
			wantChanged: false,
		},
		{
			name:        "zero becomes defaults",
			in:          WriteAccess{Enabled: true},
			want:        WriteAccess{Enabled: true, Burst: DefaultWriteBurst, PerMinute: DefaultWritePerMinute},
			wantChanged: true,
		},
		{
			name:        "negative becomes defaults",
			in:          WriteAccess{Enabled: true, Burst: -3, PerMinute: -1},
			want:        WriteAccess{Enabled: true, Burst: DefaultWriteBurst, PerMinute: DefaultWritePerMinute},
			wantChanged: true,
		},
		{
			name:        "too large becomes maximums",
			in:          WriteAccess{Enabled: true, Burst: MaxWriteBurst + 1, PerMinute: MaxWritePerMinute + 1},
			want:        WriteAccess{Enabled: true, Burst: MaxWriteBurst, PerMinute: MaxWritePerMinute},
			wantChanged: true,
		},
		{
			name:        "read-only value is left alone",
			in:          WriteAccess{},
			want:        WriteAccess{},
			wantChanged: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := tc.in.normalized()
			if got != tc.want {
				t.Errorf("normalized() = %+v, want %+v", got, tc.want)
			}
			if changed != tc.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tc.wantChanged)
			}
		})
	}
}
