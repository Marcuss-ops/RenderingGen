package memory

import (
	"context"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
)

// TestSubmitNormalizesEmptyJobType is the memory half of the parity contract:
// an empty job_type must be stored as the canonical render_segment default,
// exactly as PostgreSQL does, instead of remaining empty and being interpreted
// later by the worker.
func TestSubmitNormalizesEmptyJobType(t *testing.T) {
	repo := New(time.Minute, 3)
	ctx := context.Background()
	if err := repo.Submit(ctx, model.Job{ID: "empty-type"}); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	stored, err := repo.Get(ctx, "empty-type")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.JobType != model.JobTypeRenderSegment {
		t.Fatalf("stored job_type = %q, want %q", stored.JobType, model.JobTypeRenderSegment)
	}
}

// TestSubmitRejectsUnknownJobType pins the other half: a type PostgreSQL
// rejects must be rejected by the in-memory backend too, not silently stored.
func TestSubmitRejectsUnknownJobType(t *testing.T) {
	repo := New(time.Minute, 3)
	if err := repo.Submit(context.Background(), model.Job{ID: "bad-type", JobType: "nope"}); err == nil {
		t.Fatal("unknown job_type was accepted by the memory backend")
	}
}

// TestSubmitBatchNormalizesJobTypes covers the batch path, which used to bypass
// the single-submit normalization entirely.
func TestSubmitBatchNormalizesJobTypes(t *testing.T) {
	repo := New(time.Minute, 3)
	ctx := context.Background()
	jobs := []model.Job{
		{ID: "anchor", RenderPlan: []byte(`{"n":1}`)},
		{ID: "child", ParentJobID: "anchor", ChunkIndex: 0, FrameRange: &model.FrameRange{Start: 0, End: 1}, RenderPlan: []byte(`{"n":1}`)},
	}
	if err := repo.SubmitBatch(ctx, jobs); err != nil {
		t.Fatalf("SubmitBatch: %v", err)
	}
	for _, id := range []string{"anchor", "child"} {
		stored, err := repo.Get(ctx, id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if stored.JobType != model.JobTypeRenderSegment {
			t.Fatalf("stored job_type for %s = %q, want %q", id, stored.JobType, model.JobTypeRenderSegment)
		}
		if stored.ExecutionPolicy != model.ExecutionPolicyGPUPreferred {
			t.Fatalf("stored execution_policy for %s = %q, want gpu_preferred", id, stored.ExecutionPolicy)
		}
	}
}
