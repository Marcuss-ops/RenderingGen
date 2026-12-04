package chronon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The daemon refuses an identical plan with BadRequest+RENDER_JOB duplicate
// completed job_id. When the artifact is on disk that is a completed render,
// not a failure: reusing it is what the refactor's resumableRender path already
// does client-side, and it must not cost another full retry.
func TestIPCClientRenderReusesArtifactWhenDaemonReportsDuplicate(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "result.mp4")
	if err := os.WriteFile(outputPath, []byte("rendered-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply := `RENDER_JOB duplicate completed job_id 'job-123' (an identical plan was already rendered; reuse the artifact)`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, reply)

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: outputPath,
	})
	if err != nil {
		t.Fatalf("duplicate-completed render with an existing artifact must succeed: %v", err)
	}
}

func TestIPCClientRenderDuplicateWithoutArtifactStillFails(t *testing.T) {
	reply := `RENDER_JOB duplicate completed job_id 'job-123' (an identical plan was already rendered; reuse the artifact)`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, reply)

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: filepath.Join(t.TempDir(), "missing.mp4"),
	})
	if err == nil {
		t.Fatal("a duplicate-completed reply without bytes on disk must stay a failure")
	}
	if !strings.Contains(err.Error(), "duplicate completed job_id") {
		t.Fatalf("err=%v want the daemon diagnostic preserved", err)
	}
}

func TestIPCClientRenderBadRequestThatIsNotADuplicateStaysFatal(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "result.mp4")
	if err := os.WriteFile(outputPath, []byte("stale-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, "invalid output_spec")

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: outputPath,
	})
	if err == nil {
		t.Fatal("a plain BadRequest must not be absorbed by the duplicate-reuse path")
	}
}
