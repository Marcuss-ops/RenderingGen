package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/processor"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

func preparedJob(jobID, parentID string) *preppedJob {
	return &preppedJob{job: &queue.Job{ID: jobID, ParentJobID: parentID}}
}

// The preparation token is what keeps pipeline_workers from sizing the
// backlog: with one lane and lookahead 1 only two jobs may be prepared (one
// rendering, one waiting); the third acquire blocks until a render releases.
func TestAdmissionQueueBoundsPreparedJobs(t *testing.T) {
	q := newAdmissionQueue(1, 1, nil)
	ctx := context.Background()

	if err := q.acquire(ctx); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if err := q.acquire(ctx); err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	blocked := make(chan error, 1)
	go func() { blocked <- q.acquire(ctx) }()
	select {
	case err := <-blocked:
		t.Fatalf("third acquire returned %v without a release", err)
	case <-time.After(20 * time.Millisecond):
	}

	q.release()
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("third acquire after release: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("third acquire stayed blocked after a release")
	}
}

// The ready queue itself is capped at lanes*lookahead; enqueue blocks instead
// of growing a tmpfs workspace backlog.
func TestAdmissionQueueBoundsReadyQueue(t *testing.T) {
	q := newAdmissionQueue(1, 1, nil)
	ctx := context.Background()
	if err := q.enqueue(ctx, preparedJob("a", "run-a")); err != nil {
		t.Fatalf("enqueue a: %v", err)
	}

	blocked := make(chan error, 1)
	go func() { blocked <- q.enqueue(ctx, preparedJob("b", "run-b")) }()
	select {
	case err := <-blocked:
		t.Fatalf("second enqueue returned %v with a full queue", err)
	case <-time.After(20 * time.Millisecond):
	}

	first, err := q.dequeue(ctx)
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if first.job.ID != "a" {
		t.Fatalf("first dequeued %q, want a", first.job.ID)
	}
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("second enqueue after dequeue: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second enqueue stayed blocked after a dequeue")
	}
}

// Admission is per parent: two runs alternate instead of one draining its
// whole child set first.
func TestAdmissionQueueRotatesParents(t *testing.T) {
	q := newAdmissionQueue(2, 2, nil)
	ctx := context.Background()
	for _, p := range []*preppedJob{
		preparedJob("a1", "run-a"),
		preparedJob("a2", "run-a"),
		preparedJob("b1", "run-b"),
		preparedJob("b2", "run-b"),
	} {
		if err := q.enqueue(ctx, p); err != nil {
			t.Fatalf("enqueue %s: %v", p.job.ID, err)
		}
	}

	want := []string{"a1", "b1", "a2", "b2"}
	for i, wantID := range want {
		got, err := q.dequeue(ctx)
		if err != nil {
			t.Fatalf("dequeue %d: %v", i, err)
		}
		if got.job.ID != wantID {
			t.Fatalf("dequeue %d = %q, want %q", i, got.job.ID, wantID)
		}
	}
}

// A run that keeps submitting children must not starve a run whose first child
// arrives later: the never-served parent has the lowest score and is admitted
// next, however long the busy run's backlog is.
func TestAdmissionQueueDoesNotStarveANewParent(t *testing.T) {
	q := newAdmissionQueue(1, 5, nil)
	ctx := context.Background()

	if err := q.enqueue(ctx, preparedJob("a1", "run-a")); err != nil {
		t.Fatalf("enqueue a1: %v", err)
	}
	first, err := q.dequeue(ctx)
	if err != nil {
		t.Fatalf("dequeue a1: %v", err)
	}
	if first.job.ID != "a1" {
		t.Fatalf("first dequeued %q, want a1", first.job.ID)
	}

	// run-a keeps the lane fed; run-b only just started.
	for _, p := range []*preppedJob{
		preparedJob("a2", "run-a"),
		preparedJob("a3", "run-a"),
		preparedJob("a4", "run-a"),
		preparedJob("a5", "run-a"),
		preparedJob("b1", "run-b"),
	} {
		if err := q.enqueue(ctx, p); err != nil {
			t.Fatalf("enqueue %s: %v", p.job.ID, err)
		}
	}

	next, err := q.dequeue(ctx)
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if next.job.ID != "b1" {
		t.Fatalf("next admitted %q, want b1 (run-b was starved behind run-a's backlog)", next.job.ID)
	}
}

// A lane waiting on an empty queue must stop on cancellation, not leak a
// goroutine after shutdown.
func TestAdmissionQueueDequeueHonorsCancellation(t *testing.T) {
	q := newAdmissionQueue(1, 1, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := q.dequeue(ctx); err == nil {
		t.Fatal("dequeue on a cancelled context returned a job")
	}
}

// A job that waits for admission past its lease TTL must keep both the lease
// renewal and the frames=0 heartbeat alive. This is the invariant that makes a
// bounded queue safe: the wait is inside the lease region, so the queue never
// sees silence, never requeues, and the worker never renders the job twice.
func TestAdmissionWaitKeepsLeaseAndHeartbeatAlive(t *testing.T) {
	f := newFakeQueue(t) // every renew and progress answers 200
	q := f.client("worker-1")
	admission := newAdmissionQueue(1, 1, nil)
	ctx := context.Background()

	// Saturate the preparation budget so the hand-off blocks on acquire.
	if err := admission.acquire(ctx); err != nil {
		t.Fatalf("pre-fill acquire 1: %v", err)
	}
	if err := admission.acquire(ctx); err != nil {
		t.Fatalf("pre-fill acquire 2: %v", err)
	}

	// The lease is deliberately far shorter than the wait below: with renewal
	// broken, the queue would requeue the job and the hand-off would fail.
	const lease = 80 * time.Millisecond
	job := leasedJob(lease)
	job.ID = "job-waiting"

	type handoffResult struct {
		prepared *processor.PreparedJob
		err      error
	}
	result := make(chan handoffResult, 1)
	go func() {
		var prepared *processor.PreparedJob
		err := withLeaseVoid(ctx, job, q, timingsFor(3, time.Millisecond), func(jobCtx context.Context) error {
			var err error
			prepared, err = handoffPrepared(jobCtx, q, job, admission, 5*time.Millisecond, func(context.Context) (*processor.PreparedJob, error) {
				return &processor.PreparedJob{Job: job, Metrics: map[string]float64{}}, nil
			})
			return err
		})
		result <- handoffResult{prepared, err}
	}()

	// Wait well beyond the lease TTL, with the lane still stalled.
	time.Sleep(4 * lease)
	if got := f.renewAttempts(); got < 2 {
		t.Fatalf("renew attempts during the wait = %d, want at least 2 (lease would have expired)", got)
	}
	if got := f.progressTicks(); got < 2 {
		t.Fatalf("frames=0 heartbeat ticks during the wait = %d, want at least 2", got)
	}
	select {
	case res := <-result:
		t.Fatalf("hand-off returned while the budget was still exhausted: err=%v", res.err)
	default:
	}

	// A lane frees one slot: the job must be admitted exactly once.
	admission.release()
	select {
	case res := <-result:
		if res.err != nil {
			t.Fatalf("hand-off after a release: %v", res.err)
		}
		if res.prepared == nil {
			t.Fatal("hand-off reported success without a prepared job")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hand-off stayed blocked after a release")
	}
	if got := admission.len(); got != 1 {
		t.Fatalf("ready queue holds %d job(s) after the hand-off, want exactly 1 (no double submit)", got)
	}
	if err := q.Renew(ctx, job.ID, job.LeaseGeneration); err != nil && errors.Is(err, queue.RenewConflictError) {
		t.Fatalf("the queue reported the lease as lost: %v", err)
	}
}

// An open interval must reach the counter without waiting for a state change:
// otherwise an idle lane exports nothing, and a scrape cannot tell "the lane
// has been idle for an hour" from "the lane never started". Repeated beats must
// also not account the same time twice.
func TestLaneAccountingBeatExportsAnOpenInterval(t *testing.T) {
	now := time.Unix(100, 0)
	accounting := newLaneAccounting(func() time.Time { return now }, nil)

	accounting.SetState(laneIdle)
	now = now.Add(2 * time.Second)
	accounting.Beat()
	if got := accounting.Snapshot()[laneIdle]; got != 2*time.Second {
		t.Fatalf("idle after one beat = %v, want 2s", got)
	}

	now = now.Add(time.Second)
	accounting.Beat()
	if got := accounting.Snapshot()[laneIdle]; got != 3*time.Second {
		t.Fatalf("idle after two beats = %v, want 3s (the first interval must not be counted twice)", got)
	}
}

// The three lane states must sum to the measured span. The fake clock keeps
// this assertion deterministic.
func TestLaneAccountingSplitsIdleReadyRender(t *testing.T) {
	now := time.Unix(100, 0)
	var observed []time.Duration
	accounting := newLaneAccounting(func() time.Time { return now }, func(_ string, d time.Duration) {
		observed = append(observed, d)
	})

	accounting.SetState(laneIdle)
	now = now.Add(2 * time.Second)
	accounting.SetState(laneReady)
	now = now.Add(1 * time.Second)
	accounting.SetState(laneRendering)
	now = now.Add(3 * time.Second)
	accounting.Flush()

	snapshot := accounting.Snapshot()
	if got := snapshot[laneIdle]; got != 2*time.Second {
		t.Errorf("idle = %v, want 2s", got)
	}
	if got := snapshot[laneReady]; got != time.Second {
		t.Errorf("ready = %v, want 1s", got)
	}
	if got := snapshot[laneRendering]; got != 3*time.Second {
		t.Errorf("render = %v, want 3s", got)
	}
	var sum time.Duration
	for _, d := range observed {
		sum += d
	}
	if sum != 6*time.Second {
		t.Errorf("observed intervals sum to %v, want 6s", sum)
	}
}
