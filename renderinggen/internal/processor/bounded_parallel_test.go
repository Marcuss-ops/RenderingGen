package processor

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestForEachBoundedLimitsConcurrency(t *testing.T) {
	const n, limit = 64, 5
	var active, peak atomic.Int64
	seen := make([]bool, n)
	forEachBounded(n, limit, func(i int) {
		seen[i] = true
		cur := active.Add(1)
		for {
			p := peak.Load()
			if cur <= p || peak.CompareAndSwap(p, cur) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		active.Add(-1)
	})
	if peak.Load() > limit {
		t.Fatalf("peak concurrency = %d, want <= %d", peak.Load(), limit)
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("index %d not visited", i)
		}
	}
}

func TestForEachBoundedEmptyAndZeroLimit(t *testing.T) {
	forEachBounded(0, 4, func(int) { t.Fatal("fn called for n=0") })
	var calls atomic.Int64
	forEachBounded(3, 0, func(int) { calls.Add(1) })
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3", calls.Load())
	}
}
