package httpx

import (
	"math/rand"
	"time"
)

// Backoff returns base*2^(attempt-1), capped at max. The shift is bounded so a
// huge attempt count can never overflow into a zero delay.
func Backoff(base, max time.Duration, attempt int) time.Duration {
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 30 {
		return max
	}
	d := base * time.Duration(int64(1)<<uint(shift))
	if d <= 0 || d > max {
		return max
	}
	return d
}

// Jitter spreads d by up to ±20% so that concurrent retries do not fire in
// lockstep.
func Jitter(d time.Duration) time.Duration {
	return jitterWith(d, rand.Float64())
}

// jitterWith maps r in [0,1) onto a factor in [0.8, 1.2).
func jitterWith(d time.Duration, r float64) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*r))
}
