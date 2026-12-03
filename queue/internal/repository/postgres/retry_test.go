package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
)

// TestRetryPendingIsIdempotent pins the De Gennaro #3 contract on the
// PostgreSQL backend: a retry of a still-pending job succeeds without touching
// its state, attempts, progress or queue position.
func TestRetryPendingIsIdempotent(t *testing.T) {
	r := newRepo(t, 30*time.Second, 3)
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-pending", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}

	if err := r.Retry(ctx, "job-pending"); err != nil {
		t.Fatalf("Retry(pending) must be a no-op success: %v", err)
	}
	got, err := r.Get(ctx, "job-pending")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StatePending || got.Attempts != 0 {
		t.Fatalf("retry changed a pending job: state=%s attempts=%d", got.State, got.Attempts)
	}
	claimed, _, err := r.ClaimState(ctx, "w1", "")
	if err != nil || claimed == nil || claimed.ID != "job-pending" {
		t.Fatalf("claim after retry = %+v, err %v", claimed, err)
	}
}

// TestRetryRunningReusesTheInFlightRender pins the wait/reuse half on the SQL
// backend: the retry must not steal the render from the worker that owns it,
// must not reset progress, and the owner must still be able to finish.
func TestRetryRunningReusesTheInFlightRender(t *testing.T) {
	r := newRepo(t, 30*time.Second, 3)
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-running", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	claimed, _, err := r.ClaimState(ctx, "w1", "")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if err := r.SetProgress(ctx, "job-running", "w1", claimed.LeaseGeneration, model.Progress{FramesDone: 12, TotalFrames: 100}); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}

	if err := r.Retry(ctx, "job-running"); err != nil {
		t.Fatalf("Retry(running) must be a no-op success: %v", err)
	}
	got, err := r.Get(ctx, "job-running")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StateRunning || got.Worker != "w1" || got.LeaseGeneration != claimed.LeaseGeneration {
		t.Fatalf("retry stole/reset the running render: %+v", got)
	}
	if got.Progress == nil || got.Progress.FramesDone != 12 {
		t.Fatalf("retry cleared in-flight progress: %+v", got.Progress)
	}
	// The owner keeps its lease and can complete the render it is producing.
	if err := r.Complete(ctx, "job-running", "w1", claimed.LeaseGeneration, model.Artifact{
		StorageKey: "sha", ArtifactHash: "sha", SizeBytes: 1, ContentType: "video/mp4",
	}); err != nil {
		t.Fatalf("Complete after retry: %v", err)
	}
}

// TestRetryRenderedReusesTheDurableArtifact covers the publication-pending
// state on SQL: the artifact already exists, so a retry must keep it and stay
// claimable for the publication-only pass.
func TestRetryRenderedReusesTheDurableArtifact(t *testing.T) {
	r := newRepo(t, 30*time.Second, 3)
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-rendered", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	claimed, _, err := r.ClaimState(ctx, "w1", "")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	artifact := model.Artifact{StorageKey: "sha-rendered", ArtifactHash: "sha-rendered", SizeBytes: 42, ContentType: "video/mp4"}
	if err := r.Rendered(ctx, "job-rendered", "w1", claimed.LeaseGeneration, artifact, "drive upload failed"); err != nil {
		t.Fatalf("Rendered: %v", err)
	}

	if err := r.Retry(ctx, "job-rendered"); err != nil {
		t.Fatalf("Retry(rendered) must be a no-op success: %v", err)
	}
	got, err := r.Get(ctx, "job-rendered")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StateRendered {
		t.Fatalf("retry changed rendered state to %q", got.State)
	}
	if got.Artifact == nil || got.Artifact.StorageKey != "sha-rendered" {
		t.Fatalf("retry dropped the durable artifact: %+v", got.Artifact)
	}
	again, _, err := r.ClaimState(ctx, "w2", model.StateRendered)
	if err != nil || again == nil || again.ID != "job-rendered" {
		t.Fatalf("rendered job must stay claimable for publication: %+v %v", again, err)
	}
}

// TestRetryFinalizingReusesTheAssembly pins the finalizer half: an assembly
// anchor retried while its finalizer holds the lease stays finalizing, and the
// finalizer can still complete it.
func TestRetryFinalizingReusesTheAssembly(t *testing.T) {
	r := newRepo(t, 30*time.Second, 3)
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-parent", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Submit(ctx, model.Job{ID: "job-parent-chunk-0", ParentJobID: "job-parent", ChunkIndex: 0, RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	fin, claimed, _, err := r.ClaimFinalization(ctx, "job-parent", "w1")
	if err != nil || !claimed {
		t.Fatalf("ClaimFinalization: claimed=%v %+v %v", claimed, fin, err)
	}

	if err := r.Retry(ctx, "job-parent"); err != nil {
		t.Fatalf("Retry(finalizing) must be a no-op success: %v", err)
	}
	got, err := r.Get(ctx, "job-parent")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StateFinalizing || got.Worker != "w1" || got.LeaseGeneration != fin.LeaseGeneration {
		t.Fatalf("retry stole/reset the finalization lease: %+v", got)
	}
	if err := r.Complete(ctx, "job-parent", "w1", fin.LeaseGeneration, model.Artifact{
		StorageKey: "sha-final", ArtifactHash: "sha-final", SizeBytes: 7, ContentType: "video/mp4",
	}); err != nil {
		t.Fatalf("Complete after retry: %v", err)
	}
}

// TestRetryFailedResetsToPending keeps the original recovery path.
func TestRetryFailedResetsToPending(t *testing.T) {
	r := newRepo(t, 30*time.Second, 1) // first failure is terminal
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-failed", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	claimed, _, err := r.ClaimState(ctx, "w1", "")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if err := r.Fail(ctx, "job-failed", "w1", claimed.LeaseGeneration, "render failed"); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	got, _ := r.Get(ctx, "job-failed")
	if got.State != model.StateFailed {
		t.Fatalf("job state = %q, want failed", got.State)
	}

	if err := r.Retry(ctx, "job-failed"); err != nil {
		t.Fatalf("Retry(failed): %v", err)
	}
	got, _ = r.Get(ctx, "job-failed")
	if got.State != model.StatePending || got.FailReason != "" {
		t.Fatalf("failed retry did not reset the job: %+v", got)
	}
}

// TestRetryTerminalJobIsRejected keeps the boundary on the SQL path.
func TestRetryTerminalJobIsRejected(t *testing.T) {
	r := newRepo(t, 30*time.Second, 3)
	ctx := context.Background()
	if err := r.Submit(ctx, model.Job{ID: "job-cancelled", RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Cancel(ctx, "job-cancelled"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := r.Retry(ctx, "job-cancelled"); err == nil || !strings.Contains(err.Error(), "cancelled job") {
		t.Fatalf("Retry(cancelled) error = %v, want a cancelled-job rejection", err)
	}
}
