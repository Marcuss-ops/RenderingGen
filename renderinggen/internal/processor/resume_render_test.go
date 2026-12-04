package processor

import (
	"os"
	"path/filepath"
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
	if err := os.WriteFile(receipt, []byte(`{"schema":"chronon3d.render-receipt.v1","output":{"bytes":3,"sha256":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !resumableRender(prepared) {
		t.Fatal("an output plus its receipt from a prior attempt must resume")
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
