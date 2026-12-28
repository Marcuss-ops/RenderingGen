package processor

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeGateDistinguishesTelemetryFailureCategories(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "result.mp4")

	// Absent sidecar (or a stale pair with no sidecar) => missing.
	if err := requireNativeVulkanTelemetry(path, 1); !errors.Is(err, ErrNativeTelemetryMissing) {
		t.Fatalf("missing sidecar error = %v, want ErrNativeTelemetryMissing", err)
	}

	// Truncated document => incomplete.
	if err := os.WriteFile(path+".timing.json", []byte(`{"schema":"chronon3d.frame-timing.v3","job":{"gpu":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireNativeVulkanTelemetry(path, 1); !errors.Is(err, ErrNativeTelemetryIncomplete) {
		t.Fatalf("truncated sidecar error = %v, want ErrNativeTelemetryIncomplete", err)
	}

	// Unsupported schema => schema category.
	if err := os.WriteFile(path+".timing.json", []byte(`{"schema":"chronon3d.frame-timing.v1","job":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireNativeVulkanTelemetry(path, 1); !errors.Is(err, ErrNativeTelemetrySchema) {
		t.Fatalf("unsupported schema error = %v, want ErrNativeTelemetrySchema", err)
	}

	// Valid document with too few frames => frames category.
	short := `{"schema":"chronon3d.frame-timing.v3","version":3,"summary":{},"job":{"execution_path":"full_graph_native","surface_handoff_path":"direct","gpu":{"effective_backend":"vulkan","encoder_backend":"nvenc","software_fallback_nodes":0,"software_fallback_frames_delta":0,"cpu_readback_frames":0,"software_encode_frames":0,"video_pipe_fallback_frames":0,"nvenc_frames":1,"vulkan_frames":1}}}`
	if err := os.WriteFile(path+".timing.json", []byte(short), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireNativeVulkanTelemetry(path, 5); !errors.Is(err, ErrNativeTelemetryFrames) {
		t.Fatalf("short frame count error = %v, want ErrNativeTelemetryFrames", err)
	}
	if err := requireNativeVulkanTelemetry(path, 1); err != nil {
		t.Fatalf("valid pair rejected: %v", err)
	}
}
