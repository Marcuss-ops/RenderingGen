package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository/memory"
)

// jobRepositoryOnly exposes exactly the JobRepository method set. Embedding the
// INTERFACE (not the concrete memory backend) is deliberate: only the
// interface's methods are promoted, so SubmitIdempotent is not visible and the
// service must take its explicit unsupported-capability path.
type jobRepositoryOnly struct{ repository.JobRepository }

func TestIdempotentSubmitRequiresAtomicRepository(t *testing.T) {
	svc := New(jobRepositoryOnly{JobRepository: memory.New(30*time.Second, 3)})
	ctx := context.Background()

	err := svc.Submit(ctx, model.Job{ID: "keyed", IdempotencyKey: "run-1/chunk-0"})
	if err == nil || !strings.Contains(err.Error(), "does not support idempotent submit") {
		t.Fatalf("keyed submit on a non-atomic repository = %v, want an explicit capability error", err)
	}
	if _, _, err := svc.SubmitIdempotent(ctx, model.Job{ID: "keyed-2", IdempotencyKey: "run-2/chunk-0"}); err == nil {
		t.Fatal("SubmitIdempotent accepted a repository without atomic semantics")
	}

	// A job without an idempotency key has no idempotent contract to honour, so
	// the plain submit path stays available on any JobRepository.
	if err := svc.Submit(ctx, model.Job{ID: "plain"}); err != nil {
		t.Fatalf("plain submit: %v", err)
	}
}
