package memory

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
)

func submitRetryJob(t *testing.T, repo *Repository, id string) {
	t.Helper()
	if err := repo.Submit(context.Background(), model.Job{ID: id, RenderPlan: []byte(`{"n":1}`)}); err != nil {
		t.Fatalf("Submit(%s): %v", id, err)
	}
}

// TestRetryPendingIsIdempotent pins the De Gennaro #3 contract: re-running a
// video whose render is still pending must not fail with "cannot retry
// non-failed job" and must not enqueue a second FIFO entry.
func TestRetryPendingIsIdempotent(t *testing.T) {
	repo := New(30*time.Second, 3)
	submitRetryJob(t, repo, "job-pending")

	if err := repo.Retry(context.Background(), "job-pending"); err != nil {
		t.Fatalf("Retry(pending) must be a no-op success: %v", err)
	}
	got, err := repo.Get(context.Background(), "job-pending")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StatePending || got.Attempts != 0 {
		t.Fatalf("retry changed a pending job: state=%s attempts=%d", got.State, got.Attempts)
	}

	claimed, _, err := repo.Claim(context.Background(), "w1")
	if err != nil || claimed == nil || claimed.ID != "job-pending" {
		t.Fatalf("claim after retry = %+v, err %v", claimed, err)
	}
	if extra, _, err := repo.Claim(context.Background(), "w2"); err != nil || extra != nil {
		t.Fatalf("a pending retry must not duplicate the FIFO entry: extra=%+v err=%v", extra, err)
	}
}

// TestRetryRunningReusesTheInFlightRender pins the wait/reuse half: retry
// succeeds, keeps the lease owner and generation, and preserves progress so
// the running render is genuinely reused rather than reset.
func TestRetryRunningReusesTheInFlightRender(t *testing.T) {
	repo := New(30*time.Second, 3)
	submitRetryJob(t, repo, "job-running")
	claimed, _, err := repo.Claim(context.Background(), "w1")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if err := repo.SetProgress(context.Background(), "job-running", "w1", claimed.LeaseGeneration, model.Progress{FramesDone: 12, TotalFrames: 100}); err != nil {
		t.Fatalf("SetProgress: %v", err)
	}

	if err := repo.Retry(context.Background(), "job-running"); err != nil {
		t.Fatalf("Retry(running) must be a no-op success: %v", err)
	}
	got, err := repo.Get(context.Background(), "job-running")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StateRunning || got.Worker != "w1" || got.LeaseGeneration != claimed.LeaseGeneration {
		t.Fatalf("retry stole/reset the running render: %+v", got)
	}
	if got.Progress == nil || got.Progress.FramesDone != 12 {
		t.Fatalf("retry cleared in-flight progress: %+v", got.Progress)
	}
	// The owner can still complete the render it is already producing.
	if err := repo.Complete(context.Background(), "job-running", "w1", claimed.LeaseGeneration, model.Artifact{
		StorageKey: "sha", ArtifactHash: "sha", SizeBytes: 1, ContentType: "video/mp4",
	}); err != nil {
		t.Fatalf("Complete after retry: %v", err)
	}
}

// TestRetryRenderedReusesTheDurableArtifact covers the publication-pending
// state: the artifact already exists, so a retry must not throw it away.
func TestRetryRenderedReusesTheDurableArtifact(t *testing.T) {
	repo := New(30*time.Second, 3)
	submitRetryJob(t, repo, "job-rendered")
	claimed, _, err := repo.Claim(context.Background(), "w1")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	artifact := model.Artifact{StorageKey: "sha-rendered", ArtifactHash: "sha-rendered", SizeBytes: 42, ContentType: "video/mp4"}
	if err := repo.Rendered(context.Background(), "job-rendered", "w1", claimed.LeaseGeneration, artifact, "drive down"); err != nil {
		t.Fatalf("Rendered: %v", err)
	}

	if err := repo.Retry(context.Background(), "job-rendered"); err != nil {
		t.Fatalf("Retry(rendered) must be a no-op success: %v", err)
	}
	got, err := repo.Get(context.Background(), "job-rendered")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.StateRendered {
		t.Fatalf("retry changed rendered state to %q", got.State)
	}
	if got.Artifact == nil || got.Artifact.StorageKey != "sha-rendered" {
		t.Fatalf("retry dropped the durable artifact: %+v", got.Artifact)
	}
}

// TestRetryFailedResetsToPending keeps the original behaviour for a genuinely
// failed job.
func TestRetryFailedResetsToPending(t *testing.T) {
	repo := New(30*time.Second, 1) // first failure is terminal
	submitRetryJob(t, repo, "job-failed")
	claimed, _, err := repo.Claim(context.Background(), "w1")
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if err := repo.Fail(context.Background(), "job-failed", "w1", claimed.LeaseGeneration, "render failed"); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	got, _ := repo.Get(context.Background(), "job-failed")
	if got.State != model.StateFailed {
		t.Fatalf("job state = %q, want failed", got.State)
	}

	if err := repo.Retry(context.Background(), "job-failed"); err != nil {
		t.Fatalf("Retry(failed): %v", err)
	}
	got, _ = repo.Get(context.Background(), "job-failed")
	if got.State != model.StatePending || got.FailReason != "" || got.Progress != nil {
		t.Fatalf("failed retry did not reset the job: %+v", got)
	}
	if again, _, err := repo.Claim(context.Background(), "w2"); err != nil || again == nil || again.ID != "job-failed" {
		t.Fatalf("claim after failed retry = %+v, err %v", again, err)
	}
}

// TestRetryTerminalJobIsRejected keeps the boundary: a completed artifact and
// a cancelled job are not retryable.
func TestRetryTerminalJobIsRejected(t *testing.T) {
	repo := New(30*time.Second, 3)

	submitRetryJob(t, repo, "job-completed")
	claimed, _, _ := repo.Claim(context.Background(), "w1")
	if err := repo.Complete(context.Background(), "job-completed", "w1", claimed.LeaseGeneration, model.Artifact{
		StorageKey: "sha", ArtifactHash: "sha", SizeBytes: 1, ContentType: "video/mp4",
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if err := repo.Retry(context.Background(), "job-completed"); err == nil || !strings.Contains(err.Error(), "completed job") {
		t.Fatalf("Retry(completed) error = %v, want a completed-job rejection", err)
	}

	submitRetryJob(t, repo, "job-cancelled")
	if err := repo.Cancel(context.Background(), "job-cancelled"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := repo.Retry(context.Background(), "job-cancelled"); err == nil || !strings.Contains(err.Error(), "cancelled job") {
		t.Fatalf("Retry(cancelled) error = %v, want a cancelled-job rejection", err)
	}
}
