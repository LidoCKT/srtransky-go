package httpx

import (
	"testing"
	"time"
)

func TestBackoffCapsAndNeverOverflows(t *testing.T) {
	base, max := 3*time.Second, 20*time.Second
	if got := Backoff(base, max, 1); got != base {
		t.Fatalf("attempt 1: %v", got)
	}
	if got := Backoff(base, max, 2); got != 6*time.Second {
		t.Fatalf("attempt 2: %v", got)
	}
	for _, attempt := range []int{5, 40, 64, 65, 999} {
		if got := Backoff(base, max, attempt); got != max {
			t.Fatalf("attempt %d: got %v want %v", attempt, got, max)
		}
	}
}

func TestJitterBounds(t *testing.T) {
	d := 10 * time.Second
	if got := jitterWith(d, 0); got != 8*time.Second {
		t.Fatalf("low bound: %v", got)
	}
	if got := jitterWith(d, 0.5); got != d {
		t.Fatalf("middle: %v", got)
	}
	for i := 0; i < 1000; i++ {
		if got := Jitter(d); got < 8*time.Second || got >= 12*time.Second {
			t.Fatalf("out of range: %v", got)
		}
	}
}
