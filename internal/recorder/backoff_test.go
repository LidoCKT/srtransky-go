package recorder

import (
	"testing"
	"time"
)

func TestBackoffCapsAndNeverOverflows(t *testing.T) {
	base, max := 3*time.Second, 20*time.Second
	if got := backoff(base, max, 1); got != base {
		t.Fatalf("attempt 1: %v", got)
	}
	for _, attempt := range []int{5, 40, 64, 65, 999} {
		if got := backoff(base, max, attempt); got != max {
			t.Fatalf("attempt %d: got %v want %v", attempt, got, max)
		}
	}
}
