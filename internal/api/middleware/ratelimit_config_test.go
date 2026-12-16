package middleware

import (
	"testing"
	"time"
)

func TestRateLimiterConfigPerMinute(t *testing.T) {
	if got := RateLimiterConfigPerMinute(600); got.RequestsPerWindow != 600 || got.WindowDuration != time.Minute {
		t.Fatalf("600/min: got %d per %s", got.RequestsPerWindow, got.WindowDuration)
	}
	for _, n := range []int{0, -1} {
		if got := RateLimiterConfigPerMinute(n); got.RequestsPerWindow != DefaultRateLimiterConfig().RequestsPerWindow {
			t.Fatalf("%d keeps the default: got %d", n, got.RequestsPerWindow)
		}
	}
}
