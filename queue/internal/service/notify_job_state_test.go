package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository/memory"
)

func completedArtifact() model.Artifact {
	return model.Artifact{
		StorageKey:   testArtifactSHA,
		ArtifactHash: testArtifactSHA,
		SizeBytes:    1,
		ContentType:  "video/mp4",
		FrameCount:   1,
		DurationUS:   1,
	}
}

// TestWaitStateConcurrentDifferentJobsWakesExactJob pins the bug the per-job
// notifier replaces: with the old FIFO, completing job-2 woke the waiter
// parked on job-1 (head of the queue), which re-read a still-running job and
// re-parked while job-2's own waiter slept until its 2s re-poll.
func TestWaitStateConcurrentDifferentJobsWakesExactJob(t *testing.T) {
	svc := New(memory.New(30*time.Second, 3))
	ctx := context.Background()
	if err := svc.Submit(ctx, model.Job{ID: "job-1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Claim(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Submit(ctx, model.Job{ID: "job-2"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Claim(ctx, "w2"); err != nil {
		t.Fatal(err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() {
		_, err := svc.WaitState(ctx1, "job-1", 10*time.Second)
		done1 <- err
	}()
	waitUntilParked(t, svc.stateNotify, 1)

	done2 := make(chan *model.Job, 1)
	go func() {
		job, err := svc.WaitState(ctx, "job-2", 10*time.Second)
		if err != nil {
			t.Errorf("wait job-2: %v", err)
		}
		done2 <- job
	}()
	waitUntilParked(t, svc.stateNotify, 2)

	start := time.Now()
	if err := svc.Complete(ctx, "job-2", "w2", 1, completedArtifact()); err != nil {
		t.Fatal(err)
	}
	select {
	case job := <-done2:
		if job == nil || job.State != model.StateCompleted {
			t.Fatalf("job-2 = %+v, want completed", job)
		}
	case <-time.After(time.Second):
		t.Fatal("job-2 waiter was not woken by its own terminal transition")
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("job-2 wake took %s; expected the event-driven path, not the re-poll", elapsed)
	}

	// The waiter on job-1 must still be parked on job-1, not woken by job-2.
	if got := svc.stateNotify.parkedFor("job-1"); got != 1 {
		t.Fatalf("job-1 waiters = %d, want 1 (job-2's wake consumed the wrong waiter)", got)
	}
	select {
	case err := <-done1:
		t.Fatalf("job-1 waiter returned before its job was terminal: %v", err)
	default:
	}

	cancel1()
	select {
	case err := <-done1:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("job-1 wait error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("job-1 waiter did not return after cancellation")
	}
	if got := svc.stateNotify.parked(); got != 0 {
		t.Fatalf("%d waiter(s) leaked after cancellation", got)
	}
}

// TestWaitStateMultipleWaitersOnSameJobAllWake covers two producers waiting on
// the same job (for example a retried HTTP long-poll): both must be woken, not
// just one.
func TestWaitStateMultipleWaitersOnSameJobAllWake(t *testing.T) {
	svc := New(memory.New(30*time.Second, 3))
	ctx := context.Background()
	if err := svc.Submit(ctx, model.Job{ID: "job-1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Claim(ctx, "w1"); err != nil {
		t.Fatal(err)
	}

	const waiters = 2
	results := make(chan *model.Job, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			job, err := svc.WaitState(ctx, "job-1", 10*time.Second)
			if err != nil {
				t.Errorf("wait: %v", err)
			}
			results <- job
		}()
	}
	waitUntilParked(t, svc.stateNotify, waiters)
	if err := svc.Complete(ctx, "job-1", "w1", 1, completedArtifact()); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < waiters; i++ {
		select {
		case job := <-results:
			if job == nil || job.State != model.StateCompleted {
				t.Fatalf("waiter %d = %+v, want completed", i, job)
			}
		case <-time.After(time.Second):
			t.Fatalf("waiter %d was not woken", i)
		}
	}
	if got := svc.stateNotify.parked(); got != 0 {
		t.Fatalf("%d waiter(s) leaked after completion", got)
	}
}

// TestWaitStateForgetLeavesZeroLeakedMapEntries drives many short waits and
// checks that both the channels and the jobID entries are gone: an empty set
// left in the map is still unbounded growth on a long-lived replica.
func TestWaitStateForgetLeavesZeroLeakedMapEntries(t *testing.T) {
	svc := New(memory.New(30*time.Second, 3))
	ctx := context.Background()
	if err := svc.Submit(ctx, model.Job{ID: "job-1"}); err != nil {
		t.Fatal(err)
	}

	const waiters = 100
	var wg sync.WaitGroup
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.WaitState(ctx, "job-1", 35*time.Millisecond); err != nil {
				t.Errorf("wait: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := svc.stateNotify.parked(); got != 0 {
		t.Fatalf("%d parked channel(s) after %d timeouts", got, waiters)
	}
	if got := svc.stateNotify.jobs(); got != 0 {
		t.Fatalf("%d jobID map entr(ies) left after %d timeouts", got, waiters)
	}
}

// TestRequeueExpiredTerminalJobWakesStateWaiter pins the third gap: a lease
// expiry can move a job straight to terminal FAILED, and the producer parked
// on it must be woken even though the repository reports only a count.
func TestRequeueExpiredTerminalJobWakesStateWaiter(t *testing.T) {
	svc := New(memory.New(30*time.Second, 1))
	ctx := context.Background()
	if err := svc.Submit(ctx, model.Job{ID: "job-1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Claim(ctx, "w1"); err != nil {
		t.Fatal(err)
	}

	done := make(chan *model.Job, 1)
	go func() {
		job, err := svc.WaitState(ctx, "job-1", 10*time.Second)
		if err != nil {
			t.Errorf("wait: %v", err)
		}
		done <- job
	}()
	waitUntilParked(t, svc.stateNotify, 1)

	n, err := svc.RequeueExpired(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("requeued = %d, want 1", n)
	}
	job, err := svc.Get(ctx, "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if job.State != model.StateFailed {
		t.Fatalf("job state = %s, want failed after max attempts", job.State)
	}

	select {
	case got := <-done:
		if got == nil || got.State != model.StateFailed {
			t.Fatalf("waiter = %+v, want failed", got)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal lease expiry did not wake the state waiter")
	}
	if got := svc.stateNotify.parked(); got != 0 {
		t.Fatalf("%d waiter(s) leaked after terminal requeue", got)
	}
}
