// lease.go owns the queue-lease renewal helpers shared by the worker pools:
// every stage runs under a lease that is renewed in the background and aborts
// the work as soon as the queue definitively reports the lease as lost.
package main

import (
	"context"
	"errors"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/config"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/leaserenew"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workerlog"
)

// ErrLeaseLost is the cancellation cause carried by a leaseSession when the
// queue definitively reports that this worker no longer owns the job.
var ErrLeaseLost = errors.New("render lease lost")

// leaseSession is a lease renewal that outlives the function which created it.
//
// The prep pool starts one before acquiring the admission token and attaches
// it to preppedJob. The GPU lane adopts the same session after dequeue instead
// of opening a second renewal loop: that closes the gap between enqueue and
// dequeue where the old code had no renewal at all.
type leaseSession struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	done     chan struct{}
	closed   chan struct{}
	stopOnce chan struct{}
}

type leaseSessionContextKey struct{}

// withLeaseSession attaches a session to ctx so handoffPrepared can store it
// on preppedJob without changing its signature.
func withLeaseSession(ctx context.Context, s *leaseSession) context.Context {
	return context.WithValue(ctx, leaseSessionContextKey{}, s)
}

func leaseSessionFromContext(ctx context.Context) *leaseSession {
	s, _ := ctx.Value(leaseSessionContextKey{}).(*leaseSession)
	return s
}

// startLeaseSession begins renewal immediately. A job without a lease runs in
// the parent context and needs no goroutine.
func startLeaseSession(parent context.Context, job *queue.Job, q *queue.Client, timings config.PipelineConfig) *leaseSession {
	if job == nil || job.Lease <= 0 {
		ctx, cancel := context.WithCancelCause(parent)
		s := &leaseSession{ctx: ctx, cancel: cancel, done: make(chan struct{}), closed: make(chan struct{}), stopOnce: make(chan struct{})}
		close(s.done)
		return s
	}
	ctx, cancel := context.WithCancelCause(parent)
	s := &leaseSession{ctx: ctx, cancel: cancel, done: make(chan struct{}), closed: make(chan struct{}), stopOnce: make(chan struct{})}
	interval := job.Lease / 2
	if interval <= 0 {
		interval = time.Second
	}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.closed:
				return
			case <-parent.Done():
				cancel(parent.Err())
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if renewWithRetry(ctx, job.ID, job.LeaseGeneration, q, interval, timings) {
					continue
				}
				workerlog.ByJobID(job.ID).Errorf("lease renew failed permanently, aborting")
				cancel(ErrLeaseLost)
				return
			}
		}
	}()
	return s
}

// Context returns the job context whose lifetime is the lease.
func (s *leaseSession) Context() context.Context {
	if s == nil {
		return context.Background()
	}
	return s.ctx
}

// Err reports why the session ended, if it did.
func (s *leaseSession) Err() error {
	if s == nil {
		return nil
	}
	return context.Cause(s.ctx)
}

// abortLeaseOnConflict turns a definitive 409 from any queue write into a
// cancellation of the whole lease session. Without this, a progress push could
// still keep working on a job that another worker already owns.
func abortLeaseOnConflict(ctx context.Context, jobID string, err error) bool {
	if err == nil || !errors.Is(err, queue.RenewConflictError) {
		return false
	}
	if s := leaseSessionFromContext(ctx); s != nil {
		s.cancel(ErrLeaseLost)
	}
	workerlog.ByJobID(jobID).Warnf("queue ownership conflict, aborting job: %v", err)
	return true
}

// Stop ends renewal and waits for the renewal goroutine. It is idempotent.
func (s *leaseSession) Stop() {
	if s == nil {
		return
	}
	select {
	case <-s.stopOnce:
		return
	default:
		close(s.stopOnce)
	}
	s.cancel(context.Canceled)
	close(s.closed)
	<-s.done
}

// sleepCtx sleeps for d or until ctx is cancelled; reports whether the sleep
// completed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// withLeaseVoid runs fn while renewing the job's lease in the background.
// If the lease cannot be renewed (e.g. it expired and the job was requeued to
// another worker), the job context is cancelled so the work aborts instead of
// double-processing.
//
// A transient renewal failure (network blip, queue restart) must not abort a
// render that took minutes: each renewal attempt is retried with backoff, and
// the job only aborts when the queue definitively reports the lease as lost
// (a 409-class conflict from the queue) or every retry has been exhausted.
func withLeaseVoid(ctx context.Context, job *queue.Job, q *queue.Client, timings config.PipelineConfig, fn func(context.Context) error) error {
	if job.Lease <= 0 {
		return fn(ctx)
	}
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	interval := job.Lease / 2
	if interval <= 0 {
		interval = time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				if renewWithRetry(jobCtx, job.ID, job.LeaseGeneration, q, interval, timings) {
					continue
				}
				workerlog.ByJobID(job.ID).Errorf("lease renew failed permanently, aborting")
				cancel()
				return
			}
		}
	}()
	return fn(jobCtx)
}

// renewWithRetry attempts one lease renewal with bounded backoff retries.
// It reports whether the lease is still held: true after a successful renew,
// false when the queue reports the job is no longer owned by this worker
// (permanent — the job was requeued elsewhere) or the retry budget is spent.
// Cancellation of ctx always reports false immediately.
func renewWithRetry(ctx context.Context, jobID string, generation int64, q *queue.Client, interval time.Duration, timings config.PipelineConfig) bool {
	return leaserenew.RenewWithRetry(ctx, q, jobID, generation, interval, leaserenew.Policy{
		Attempts: timings.LeaseRenewAttempts,
		Backoff:  timings.LeaseRenewBackoff,
	})
}

// withLease is withLeaseVoid for functions returning an artifact.
func withLease(ctx context.Context, job *queue.Job, q *queue.Client, timings config.PipelineConfig, fn func(context.Context) (queue.Artifact, error)) (queue.Artifact, error) {
	var artifact queue.Artifact
	err := withLeaseVoid(ctx, job, q, timings, func(jobCtx context.Context) error {
		var err error
		artifact, err = fn(jobCtx)
		return err
	})
	return artifact, err
}
