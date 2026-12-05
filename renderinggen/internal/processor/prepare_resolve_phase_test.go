package processor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workspace"
)

// TestPrepareAssetResolvePhaseIsWallClock pins the phase accounting contract:
// the phase is ONE wall-clock interval. The materialization pool resolves up to
// 12 assets concurrently, so summing the per-asset durations (the historical
// shape) reported a phase several times longer than the phase itself — and
// longer than prepare_total, which is measured the same wall-clock way.
func TestPrepareAssetResolvePhaseIsWallClock(t *testing.T) {
	ws, err := workspace.New(t.TempDir(), "resolve-phase")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup()

	store := storage.New(storage.NewMemory(), storage.Options{})
	proc := NewWithOptions(t.TempDir(), "software", "test", "", store, &fakeRenderer{}, Options{})
	const (
		assetCount = 8
		perAsset   = 20 * time.Millisecond
	)
	var recorded time.Duration
	st := &prepareState{
		job:     &queue.Job{ID: "resolve-phase"},
		metrics: map[string]float64{},
		record: func(phase string, start time.Time) {
			if phase == metricnames.PrepareAssetResolveStem {
				recorded = time.Since(start)
			}
		},
	}
	resolve := func(_ context.Context, a queue.AssetRef) (workspace.ResolvedAsset, error) {
		time.Sleep(perAsset)
		dst := filepath.Join(ws.Root(), filepath.FromSlash(a.LogicalPath))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return workspace.ResolvedAsset{}, err
		}
		if err := os.WriteFile(dst, []byte("1"), 0o600); err != nil {
			return workspace.ResolvedAsset{}, err
		}
		return workspace.ResolvedAsset{LocalPath: dst, SizeBytes: 1}, nil
	}
	for i := 0; i < assetCount; i++ {
		st.assets = append(st.assets, queue.AssetRef{
			LogicalPath: fmt.Sprintf("assets/%02d.png", i),
			Hash:        fmt.Sprintf("%064d", i),
		})
	}

	start := time.Now()
	if err := proc.materializeAssetsWith(context.Background(), ws, st, resolve); err != nil {
		t.Fatal(err)
	}
	wall := time.Since(start)

	if recorded == 0 {
		t.Fatal("the asset resolve phase was not recorded")
	}
	if recorded > wall+5*time.Millisecond {
		t.Fatalf("recorded resolve phase %s exceeds its wall interval %s: concurrent per-asset durations were summed", recorded, wall)
	}
	if sum := assetCount * perAsset; recorded >= sum {
		t.Fatalf("recorded resolve phase %s equals the sum of %d concurrent %s resolves", recorded, assetCount, perAsset)
	}
	if st.inputBytes != assetCount {
		t.Fatalf("inputBytes = %d, want %d", st.inputBytes, assetCount)
	}
}
