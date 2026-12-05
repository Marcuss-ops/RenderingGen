package chronon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The plain-text marker is retired. A daemon that still emits it must fail
// with an actionable migration error, even when the artifact is on disk:
// accepting it would let a stale engine authorize reuse without speaking the
// structured contract.
func TestIPCClientRenderRejectsRetiredDuplicateTextEvenWithArtifact(t *testing.T) {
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
	if err == nil {
		t.Fatal("the retired text marker must not authorize reuse")
	}
	if !strings.Contains(err.Error(), "retired text marker") {
		t.Fatalf("err=%v want the migration diagnosis", err)
	}
}

func TestIPCClientRenderDuplicateWithoutArtifactStillFails(t *testing.T) {
	reply := `{"status":"duplicate_completed","job_id":"job-123"}`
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
	if !strings.Contains(err.Error(), "missing or empty") {
		t.Fatalf("err=%v want the missing-output diagnosis", err)
	}
}

// TestIsDuplicateCompletedRenderReply pins the reply contract: only JSON
// bodies with the structured status/code authorize reuse. The retired text
// marker and a JSON diagnostic that merely mentions it must stay failures.
func TestIsDuplicateCompletedRenderReply(t *testing.T) {
	cases := []struct {
		name          string
		status        uint32
		body          string
		wantDuplicate bool
	}{
		{"structured status on bad request", ipcStatusBadRequest, `{"status":"duplicate_completed","job_id":"job-123"}`, true},
		{"structured status on ok", ipcStatusOk, `{"status":"duplicate_completed"}`, true},
		{"structured code", ipcStatusBadRequest, `{"code":"duplicate_completed"}`, true},
		{"retired text body", ipcStatusBadRequest, `RENDER_JOB duplicate completed job_id 'job-123'`, false},
		{"json body with legacy text only", ipcStatusBadRequest, `{"status":"error","message":"RENDER_JOB duplicate completed job_id 'job-123'"}`, false},
		{"plain error body", ipcStatusBadRequest, `invalid output_spec`, false},
		{"unknown transport status", ipcStatusError, `{"status":"duplicate_completed"}`, false},
		{"ok reply", ipcStatusOk, `{"status":"ok"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDuplicateCompletedRenderReply(tc.status, tc.body); got != tc.wantDuplicate {
				t.Fatalf("isDuplicateCompletedRenderReply(%d, %q) = %v, want %v", tc.status, tc.body, got, tc.wantDuplicate)
			}
		})
	}
}

func TestIPCClientRenderReusesArtifactWhenDaemonReportsStructuredDuplicate(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "result.mp4")
	if err := os.WriteFile(outputPath, []byte("rendered-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply := `{"status":"duplicate_completed","job_id":"job-123","message":"an identical plan was already rendered; reuse the artifact"}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, reply)

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: outputPath,
	})
	if err != nil {
		t.Fatalf("a structured duplicate-completed render with an existing artifact must succeed: %v", err)
	}
}

func TestIPCClientRenderStructuredDuplicateWithoutArtifactStillFails(t *testing.T) {
	reply := `{"status":"duplicate_completed","job_id":"job-123"}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, reply)

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: filepath.Join(t.TempDir(), "missing.mp4"),
	})
	if err == nil {
		t.Fatal("a structured duplicate-completed reply without bytes on disk must stay a failure")
	}
	if !strings.Contains(err.Error(), "missing or empty") {
		t.Fatalf("err=%v want the missing-output diagnosis", err)
	}
}

func TestIPCClientRenderJSONDuplicateMessageWithoutStatusStaysFatal(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "result.mp4")
	if err := os.WriteFile(outputPath, []byte("stale-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply := `{"status":"error","message":"RENDER_JOB duplicate completed job_id 'job-123'"}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusBadRequest, reply)

	err := NewIPCClient(socketPath).Render(context.Background(), RenderRequest{
		JobID:      "job-123",
		PlanPath:   "/jobs/1/plan.json",
		AssetsRoot: "/jobs/1/assets",
		OutputPath: outputPath,
	})
	if err == nil {
		t.Fatal("a JSON body without the structured duplicate status must not be absorbed")
	}
}

func TestIPCClientRenderBatchReusesStructuredDuplicateEntry(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.mp4")
	second := filepath.Join(dir, "second.mp4")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("rendered-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reply := `{"results":[{"index":0,"status":"ok","message":""},{"index":1,"status":"duplicate_completed","message":"an identical plan was already rendered"}]}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusOk, reply)

	_, err := NewIPCClient(socketPath).RenderBatch(context.Background(), []RenderRequest{
		{PlanPath: "/jobs/0/plan.json", OutputPath: first},
		{PlanPath: "/jobs/1/plan.json", OutputPath: second},
	})
	if err != nil {
		t.Fatalf("a structured duplicate batch entry with an existing artifact must succeed: %v", err)
	}
}

func TestIPCClientRenderBatchRejectsRetiredDuplicateTextEvenWithArtifact(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.mp4")
	second := filepath.Join(dir, "second.mp4")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("rendered-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reply := `{"results":[{"index":0,"status":"ok","message":""},{"index":1,"status":"error","message":"RENDER_JOB duplicate completed job_id 'job-123'"}]}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusOk, reply)

	_, err := NewIPCClient(socketPath).RenderBatch(context.Background(), []RenderRequest{
		{PlanPath: "/jobs/0/plan.json", OutputPath: first},
		{PlanPath: "/jobs/1/plan.json", OutputPath: second},
	})
	if err == nil {
		t.Fatal("the retired text marker must not authorize reuse in a batch")
	}
	if !strings.Contains(err.Error(), "#1") || !strings.Contains(err.Error(), "retired text marker") {
		t.Fatalf("err=%v want the failed index and the migration diagnosis", err)
	}
}

func TestIPCClientRenderBatchStructuredDuplicateWithoutArtifactFails(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.mp4")
	if err := os.WriteFile(first, []byte("rendered-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply := `{"results":[{"index":0,"status":"ok","message":""},{"index":1,"status":"duplicate_completed","message":"an identical plan was already rendered"}]}`
	socketPath, _, _ := startFakeDaemon(t, ipcStatusOk, reply)

	_, err := NewIPCClient(socketPath).RenderBatch(context.Background(), []RenderRequest{
		{PlanPath: "/jobs/0/plan.json", OutputPath: first},
		{PlanPath: "/jobs/1/plan.json", OutputPath: filepath.Join(dir, "missing.mp4")},
	})
	if err == nil {
		t.Fatal("a structured duplicate batch entry without bytes on disk must stay a failure")
	}
	if !strings.Contains(err.Error(), "#1") || !strings.Contains(err.Error(), "missing or empty") {
		t.Fatalf("err=%v want the failed index and the missing-output diagnosis", err)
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
