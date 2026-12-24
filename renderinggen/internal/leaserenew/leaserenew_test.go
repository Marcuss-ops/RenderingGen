package leaserenew

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

type scriptedRenewer struct {
	errs  []error
	calls int
}

func (s *scriptedRenewer) Renew(_ context.Context, _ string, _ int64) error {
	s.calls++
	if len(s.errs) == 0 {
		return nil
	}
	err := s.errs[0]
	if len(s.errs) > 1 {
		s.errs = s.errs[1:]
	}
	return err
}

func TestRenewWithRetryRetriesTransientFailures(t *testing.T) {
	r := &scriptedRenewer{errs: []error{
		errors.New("blip 1"),
		errors.New("blip 2"),
		nil,
	}}
	if !RenewWithRetry(context.Background(), r, "job-1", 1, time.Second, Policy{Attempts: 3, Backoff: time.Millisecond}) {
		t.Fatal("renewal that succeeds inside the budget must report the lease held")
	}
	if r.calls != 3 {
		t.Fatalf("calls = %d, want 3", r.calls)
	}
}

func TestRenewWithRetryDoesNotRetryAConflict(t *testing.T) {
	r := &scriptedRenewer{errs: []error{queue.RenewConflictError}}
	if RenewWithRetry(context.Background(), r, "job-1", 1, time.Second, Policy{Attempts: 5, Backoff: time.Millisecond}) {
		t.Fatal("conflict must report the lease as lost")
	}
	if r.calls != 1 {
		t.Fatalf("conflict calls = %d, want 1", r.calls)
	}
}

func TestRenewWithRetryGivesUpAfterTheBudget(t *testing.T) {
	r := &scriptedRenewer{errs: []error{errors.New("always")}}
	if RenewWithRetry(context.Background(), r, "job-1", 1, time.Second, Policy{Attempts: 3, Backoff: time.Millisecond}) {
		t.Fatal("exhausted budget must report the lease as lost")
	}
	if r.calls != 3 {
		t.Fatalf("calls = %d, want 3", r.calls)
	}
}

func TestRenewWithRetryHonoursCancellation(t *testing.T) {
	r := &scriptedRenewer{errs: []error{errors.New("always")}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if RenewWithRetry(ctx, r, "job-1", 1, time.Second, Policy{Attempts: 5, Backoff: 10 * time.Second}) {
		t.Fatal("cancelled context must report the lease as lost")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("RenewWithRetry waited out the backoff after cancellation (%v)", elapsed)
	}
}

func TestJitter20WithinBounds(t *testing.T) {
	d := 100 * time.Millisecond
	for i := 0; i < 100; i++ {
		got := Jitter20(d)
		if got < 80*time.Millisecond || got > 120*time.Millisecond {
			t.Fatalf("Jitter20(%v) = %v, want within +/-20%%", d, got)
		}
	}
}
