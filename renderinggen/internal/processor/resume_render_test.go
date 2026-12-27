package processor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// TestResumableRenderRequiresPriorArtifactAndReceipt pins the retry contract:
// a retried attempt continues from a render a previous attempt completed (so
// Chronon is never asked for the same job id twice), while a first attempt, a
// partial output, a missing receipt or a segmented lane always re-renders.
func TestResumableRenderRequiresPriorArtifactAndReceipt(t *testing.T) {
	output := filepath.Join(t.TempDir(), "render.mp4")
	prepared := &PreparedJob{
		Job:        &queue.Job{ID: "job-42", Attempts: 2},
		OutputPath: output,
	}

	if resumableRender(prepared) {
		t.Fatal("a missing output must not resume")
	}

	if err := os.WriteFile(output, []byte("mp4"), 0o600); err != nil {
		t.Fatal(err)
	}
	if resumableRender(prepared) {
		t.Fatal("an output without a Chronon receipt is partial and must not resume")
	}

	receipt := output + chronon.MediaReceiptSuffix
	digest := sha256File(output)
	if digest == "" {
		t.Fatal("the fixture has no digest")
	}
	body := `{"schema":"chronon3d.render-receipt.v1","verification":{"status":"pass"},"output":{"bytes":3,"sha256":"` + digest + `"}}`
	if err := os.WriteFile(receipt, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if !resumableRender(prepared) {
		t.Fatal("an output plus a matching pass receipt from a prior attempt must resume")
	}
	// A receipt from a different generation of the same output must not be
	// reused: it describes bytes that are no longer on disk.
	if err := os.WriteFile(receipt, []byte(`{"schema":"chronon3d.render-receipt.v1","verification":{"status":"pass"},"output":{"bytes":3,"sha256":"`+strings.Repeat("0", 64)+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if resumableRender(prepared) {
		t.Fatal("a receipt with a foreign digest must not resume")
	}
	if err := os.WriteFile(receipt, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	prepared.Job.Attempts = 1
	if resumableRender(prepared) {
		t.Fatal("a first attempt must always render")
	}

	prepared.Job.Attempts = 2
	prepared.Segments = []chronon.OutputSegment{{}}
	if resumableRender(prepared) {
		t.Fatal("a segmented lane keeps its per-segment repair path")
	}
	prepared.Segments = nil

	empty := filepath.Join(t.TempDir(), "empty.mp4")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty+chronon.MediaReceiptSuffix, []byte(`{"schema":"chronon3d.render-receipt.v1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prepared.OutputPath = empty
	if resumableRender(prepared) {
		t.Fatal("a zero-byte output must not resume")
	}
}

func TestResumableRenderRequiresNativeTelemetryOnStrictLane(t *testing.T) {
	output := filepath.Join(t.TempDir(), "render.mp4")
	if err := os.WriteFile(output, []byte("mp4"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256File(output)
	body := `{"schema":"chronon3d.render-receipt.v1","verification":{"status":"pass"},"output":{"bytes":3,"sha256":"` + digest + `"}}`
	if err := os.WriteFile(output+chronon.MediaReceiptSuffix, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	prepared := &PreparedJob{Job: &queue.Job{ID: "job-native", Attempts: 2}, OutputPath: output}

	if resumableRender(prepared, true) {
		t.Fatal("a strict-native artifact without Vulkan telemetry must not resume")
	}
	sidecar := `{"schema":"chronon3d.frame-timing.v2","version":2,"job":{"execution_path":"full_graph_native","surface_handoff_path":"direct","gpu":{"effective_backend":"vulkan","encoder_backend":"nvenc","software_fallback_nodes":0,"software_fallback_frames_delta":0,"cpu_readback_frames":0,"software_encode_frames":0,"video_pipe_fallback_frames":0,"nvenc_frames":1,"vulkan_frames":1}}}`
	if err := os.WriteFile(output+".timing.json", []byte(sidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	if !resumableRender(prepared, true) {
		t.Fatal("a strict-native artifact with valid telemetry must resume")
	}
}
