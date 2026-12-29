package recorder

import (
	"context"
	"srtransky/internal/httpx"
	"srtransky/internal/util"
	"time"
)

func probeExists(ctx context.Context, rawURL string, retries int, retryInterval time.Duration) *bool {
	for attempt := 1; attempt <= retries; attempt++ {
		res := httpx.Get(ctx, rawURL, httpx.Options{Timeout: 10 * time.Second, RangeProbe: true})
		if res.Status == 200 || res.Status == 206 {
			v := true
			return &v
		}
		if util.GoneStatus(res.Status) {
			v := false
			return &v
		}
		if attempt < retries {
			_ = httpx.Sleep(ctx, httpx.Jitter(httpx.Backoff(retryInterval, 8*time.Second, attempt)))
		}
	}
	return nil
}

func findEarliestAvailable(ctx context.Context, buildURL func(int) string, lo, hi, retries int, retryInterval time.Duration) *int {
	if exists := probeExists(ctx, buildURL(hi), retries, retryInterval); exists == nil || !*exists {
		return nil
	}
	if lo == hi {
		return &lo
	}
	if exists := probeExists(ctx, buildURL(lo), retries, retryInterval); exists != nil && *exists {
		return &lo
	}
	left, right := lo, hi
	for right-left > 1 {
		mid := (left + right) >> 1
		res := probeExists(ctx, buildURL(mid), retries, retryInterval)
		if res != nil && *res {
			right = mid
		} else if res != nil && !*res {
			left = mid
		} else {
			right = mid
		}
	}
	return &right
}
