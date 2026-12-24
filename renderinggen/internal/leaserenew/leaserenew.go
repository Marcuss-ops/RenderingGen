// Package leaserenew implements the single retry/backoff policy for queue
// lease renewal. Both the worker pools and the parent finalizer use it so a
// transient queue blip cannot abort one path while the other survives.
package leaserenew

import (
	"context"
	"errors"
	"log"
	"math/rand"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// Client is the lease surface the policy needs. *queue.Client and
// processor.ParentQueue satisfy it.
type Client interface {
	Renew(ctx context.Context, id string, generation int64) error
}

// Policy is the bounded retry budget for one renewal window.
type Policy struct {
	// Attempts is the total number of tries, including the first.
	Attempts int
	// Backoff is the first retry delay; it doubles per attempt up to interval.
	Backoff time.Duration
}

// Jitter20 spreads a backoff by +/-20% so a fleet does not retry in lockstep.
func Jitter20(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	delta := d / 5
	j := rand.Int63n(int64(2*delta+1)) - int64(delta)
	return d + time.Duration(j)
}

// RenewWithRetry renews the lease until it succeeds, the queue reports a
// definitive ownership loss (409), the attempt budget is spent or ctx ends.
func waitBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func policyWithDefaults(p Policy) (attempts int, backoff time.Duration) {
	attempts = p.Attempts
	if attempts < 1 {
		attempts = 1
	}
	backoff = p.Backoff
	if backoff <= 0 {
		backoff = time.Second
	}
	return attempts, backoff
}

func nextBackoff(current, interval time.Duration) time.Duration {
	current *= 2
	if interval > 0 && current >= interval {
		return interval
	}
	return current
}

func RenewWithRetry(ctx context.Context, q Client, jobID string, generation int64, interval time.Duration, p Policy) bool {
	attempts, backoff := policyWithDefaults(p)
	for attempt := 1; ; attempt++ {
		err := q.Renew(ctx, jobID, generation)
		if err == nil {
			return true
		}
		if errors.Is(err, queue.RenewConflictError) {
			return false
		}
		if attempt >= attempts || ctx.Err() != nil {
			return false
		}
		wait := Jitter20(backoff)
		log.Printf("lease renew job %s attempt %d/%d failed, retrying in %s: %v",
			jobID, attempt, attempts, wait, err)
		if !waitBackoff(ctx, wait) {
			return false
		}
		backoff = nextBackoff(backoff, interval)
	}
}
