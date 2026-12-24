package processor

import "sync"

// forEachBounded runs fn(0..n-1) with at most limit goroutines alive at once.
// The token is acquired BEFORE the goroutine is created, so the goroutine count
// is bounded by limit regardless of n. fn must not assume any execution order.
func forEachBounded(n, limit int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}(i)
	}
	wg.Wait()
}
