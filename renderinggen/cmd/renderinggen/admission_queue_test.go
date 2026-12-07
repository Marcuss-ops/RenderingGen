package main

import (
	"context"
	"testing"
	"time"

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
