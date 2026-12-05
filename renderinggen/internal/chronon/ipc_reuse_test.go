package chronon

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExistingRenderArtifactsRequiresEveryOutput pins the fail-closed reuse
// decision: the daemon's duplicate marker is not enough when one of the
// segment files this request names is missing. The merged file alone used to
// pass, which could report a successful batch before the mux read a missing
// segment.
func TestExistingRenderArtifactsRequiresEveryOutput(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root.mp4")
	seg := filepath.Join(dir, "segment-000.mp4")
	if err := os.WriteFile(root, []byte("root"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := RenderRequest{
		OutputPath:     root,
		OutputSegments: []OutputSegment{{OutputPath: seg}},
	}
	if existingRenderArtifacts(req) {
		t.Fatal("reuse accepted a request whose segment output is missing")
	}
	if err := os.WriteFile(seg, []byte("segment"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !existingRenderArtifacts(req) {
		t.Fatal("reuse rejected a request whose outputs all exist")
	}
	if err := os.WriteFile(seg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if existingRenderArtifacts(req) {
		t.Fatal("reuse accepted an empty segment output")
	}
}
