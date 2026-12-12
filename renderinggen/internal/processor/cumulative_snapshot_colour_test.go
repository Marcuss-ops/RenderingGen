package processor

// Regression guard for r4v: `overlay_background: {"kind":"color","color":[0,0,0,1]}`
// lowers to a layer with Type "color" and ID "background". The cumulative
// prefix must leave it out, otherwise stage_00.png is fully opaque and
// verifySnapshotAlpha refuses to bake it over the dynamic video background.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workspace"
)

func TestIsBackdropLayerCoversEveryOpaqueFill(t *testing.T) {
	cases := []struct {
		name  string
		layer overlay.Layer
		want  bool
	}{
		{"video", overlay.Layer{ID: "source", Type: "video"}, true},
		{"legacy background type", overlay.Layer{ID: "bg", Type: "background"}, true},
		{"solid_background", overlay.Layer{ID: "fill", Type: "solid_background"}, true},
		{"colour from overlay_background", overlay.Layer{ID: "background", Type: "color"}, true},
		{"gradient", overlay.Layer{ID: "wash", Type: "gradient"}, true},
		{"legacy id without known type", overlay.Layer{ID: "background", Type: "shape"}, true},
		{"foreground image", overlay.Layer{ID: "photo", Type: "image"}, false},
		{"foreground text", overlay.Layer{ID: "phrase", Type: "text"}, false},
		{"a patch on a different id", overlay.Layer{ID: "badge", Type: "solid"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isBackdropLayer(tc.layer); got != tc.want {
				t.Fatalf("isBackdropLayer(%+v) = %v, want %v", tc.layer, got, tc.want)
			}
		})
	}
}

// The full production path: a text layer carrying the chain drives the
// snapshots, the colour background stays in the final plan but never in a
// prefix. Before the fix this failed with
// "cumulative snapshot ... is fully opaque".
func TestCumulativeChainWithColourBackgroundKeepsPrefixTransparent(t *testing.T) {
	ws, err := workspace.New(t.TempDir(), "cumulative-colour")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup()
	renderer := &pngSnapshotRenderer{}
	proc := NewWithOptions(t.TempDir(), "software", "test", "", nil, &fakeRenderer{}, Options{SnapshotRenderer: renderer})
	sourceAsset := []byte("colour background source")
	if err := os.WriteFile(filepath.Join(ws.Root(), "source.png"), sourceAsset, 0o600); err != nil {
		t.Fatal(err)
	}
	const chainID = "colour-background-chain"
	segments := []struct {
		start, end, settled int64
		id                  string
	}{
		{0, 72, 5, "photo"}, {72, 144, 77, "date"}, {144, 216, 149, "phrase"},
	}
	layers := []overlay.Layer{
		// The compiler's lowered overlay_background {kind:"color"}.
		{ID: "background", Type: "color", StartFrame: 0, DurationFrames: 216},
	}
	for i, seg := range segments {
		layers = append(layers, overlay.Layer{ID: seg.id, Type: "image", Asset: "source.png", Size: []float64{8, 8}, StartFrame: seg.start, DurationFrames: seg.end - seg.start,
			CumulativeSnapshotChainID: chainID, CumulativeSnapshotSegmentIndex: i,
			CumulativeSnapshotStartFrame: seg.start, CumulativeSnapshotEndFrame: seg.end,
			CumulativeSnapshotStableFrame: seg.settled, CumulativeSnapshotBlurPx: 12})
	}
	sourceRef := queue.AssetRef{Hash: storage.Hash(sourceAsset), LogicalPath: "source.png"}
	st := &prepareState{job: &queue.Job{ID: "cumulative-colour"}, ws: ws, assets: []queue.AssetRef{sourceRef}, compiledAssets: []overlay.Asset{{Hash: sourceRef.Hash, LogicalPath: sourceRef.LogicalPath}},
		plan: &overlay.Plan{Schema: "chronon.render-plan.v3", Version: 3, JobID: "cumulative-colour", Canvas: overlay.Canvas{Width: 16, Height: 9, FPSNum: 24, FPSDen: 1, DurationFrames: 216}, Layers: layers},
	}
	if err := proc.materializeCumulativeSnapshotChains(context.Background(), st); err != nil {
		t.Fatalf("cumulative chain with colour background: %v", err)
	}
	if len(renderer.requests) != len(segments)-1 {
		t.Fatalf("snapshot render count=%d, want %d", len(renderer.requests), len(segments)-1)
	}
	for i, req := range renderer.requests {
		raw, err := os.ReadFile(req.PlanPath)
		if err != nil {
			t.Fatal(err)
		}
		var prefix overlay.Plan
		if err := json.Unmarshal(raw, &prefix); err != nil {
			t.Fatal(err)
		}
		for _, layer := range prefix.Layers {
			if isBackdropLayer(layer) {
				t.Fatalf("snapshot %d captured backdrop layer %q (type %q)", i, layer.ID, layer.Type)
			}
		}
	}
	// The final plan still composes the colour background.
	found := false
	for _, layer := range st.plan.Layers {
		if layer.Type == "color" && layer.ID == "background" {
			found = true
		}
	}
	if !found {
		t.Fatalf("final plan lost the colour background: %+v", st.plan.Layers)
	}
}
