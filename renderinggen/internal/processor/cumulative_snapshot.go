package processor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// cumulativeSegment is one validated segment of a cumulative snapshot chain.
// Validation resolves the per-layer metadata once, so the render loop and the
// final plan rewrite both read the same start/end/stable values instead of
// trusting layers[0] separately.
type cumulativeSegment struct {
	index  int
	start  int64
	end    int64
	stable int64
	layers []overlay.Layer
}

// materializeCumulativeSnapshotChains turns the transient cumulative-chain
// annotations emitted by the overlay compiler into transparent PNG assets.
// It runs in PrepareJob, before the immutable prepared package and Chronon plan
// are written, so normal script.generate jobs and prepared-package consumers
// share the same implementation.
func (p *Processor) materializeCumulativeSnapshotChains(ctx context.Context, st *prepareState) error {
	if st == nil || st.plan == nil {
		return nil
	}
	chains, err := collectCumulativeChains(st.plan.Layers)
	if err != nil {
		return err
	}
	if len(chains) == 0 {
		return nil
	}
	if p.snapshotRenderer == nil {
		return fmt.Errorf("processor: cumulative PNG chain requires an explicitly configured raw-sink snapshot renderer")
	}
	for _, chainID := range sortedChainIDs(chains) {
		segments, blurPx, err := validateCumulativeChain(chainID, chains[chainID], st.plan.Canvas.DurationFrames)
		if err != nil {
			return err
		}
		if len(segments) < 2 {
			continue
		}
		assetPrefix := cumulativeAssetPrefix(chainID)
		if err := p.renderCumulativeChain(ctx, st, chainID, segments, blurPx, assetPrefix); err != nil {
			return err
		}
		st.plan.Layers = installCumulativeSnapshots(st.plan.Layers, chainID, segments, assetPrefix, st.plan.Canvas.Width, st.plan.Canvas.Height, blurPx)
	}
	return nil
}

// collectCumulativeChains groups the annotated layers by chain and segment and
// rejects metadata that cannot describe a frame window. It owns the per-layer
// half of the contract; validateCumulativeChain owns the cross-layer half.
func collectCumulativeChains(layers []overlay.Layer) (map[string]map[int][]overlay.Layer, error) {
	chains := make(map[string]map[int][]overlay.Layer)
	for _, layer := range layers {
		if layer.CumulativeSnapshotChainID == "" {
			continue
		}
		if layer.CumulativeSnapshotSegmentIndex < 0 || layer.CumulativeSnapshotStartFrame < 0 ||
			layer.CumulativeSnapshotEndFrame <= layer.CumulativeSnapshotStartFrame ||
			layer.CumulativeSnapshotStableFrame < layer.CumulativeSnapshotStartFrame {
			return nil, fmt.Errorf("processor: invalid cumulative snapshot metadata on layer %q", layer.ID)
		}
		chain := chains[layer.CumulativeSnapshotChainID]
		if chain == nil {
			chain = make(map[int][]overlay.Layer)
			chains[layer.CumulativeSnapshotChainID] = chain
		}
		chain[layer.CumulativeSnapshotSegmentIndex] = append(chain[layer.CumulativeSnapshotSegmentIndex], layer)
	}
	return chains, nil
}

func sortedChainIDs(chains map[string]map[int][]overlay.Layer) []string {
	chainIDs := make([]string, 0, len(chains))
	for id := range chains {
		chainIDs = append(chainIDs, id)
	}
	sort.Strings(chainIDs)
	return chainIDs
}

// validateCumulativeChain resolves the chain into ordered, self-consistent
// segments. The invariants are:
//
//   - indices are contiguous from 0 and every segment carries at least one layer;
//   - every layer of a segment agrees on StartFrame/EndFrame, and the segment's
//     settled frame is the latest one declared (the prefix must include every
//     foreground that has settled by then);
//   - blur is a CHAIN property: a per-layer divergence is rejected rather than
//     silently replaced by layers[0]'s value.
func validateCumulativeChain(chainID string, chain map[int][]overlay.Layer, durationFrames int64) ([]cumulativeSegment, float64, error) {
	indices, err := cumulativeChainIndices(chainID, chain)
	if err != nil {
		return nil, 0, err
	}
	blurPx := chain[indices[0]][0].CumulativeSnapshotBlurPx
	if blurPx <= 0 {
		return nil, 0, fmt.Errorf("processor: cumulative chain %q has invalid blur radius", chainID)
	}
	segments := make([]cumulativeSegment, 0, len(indices))
	for position, index := range indices {
		segment, err := validateCumulativeSegment(chainID, index, chain[index], blurPx, durationFrames, position == len(indices)-1)
		if err != nil {
			return nil, 0, err
		}
		segments = append(segments, segment)
	}
	if err := clampCumulativeSegments(chainID, segments); err != nil {
		return nil, 0, err
	}
	return segments, blurPx, nil
}

func cumulativeChainIndices(chainID string, chain map[int][]overlay.Layer) ([]int, error) {
	indices := make([]int, 0, len(chain))
	for index := range chain {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	if len(indices) == 0 {
		return nil, fmt.Errorf("processor: cumulative chain %q has no segments", chainID)
	}
	for i, index := range indices {
		if index != i || len(chain[index]) == 0 {
			return nil, fmt.Errorf("processor: cumulative chain %q has missing or empty segment index %d", chainID, i)
		}
	}
	return indices, nil
}

func validateCumulativeSegment(chainID string, index int, layers []overlay.Layer, blurPx float64, durationFrames int64, isLast bool) (cumulativeSegment, error) {
	start, end := layers[0].CumulativeSnapshotStartFrame, layers[0].CumulativeSnapshotEndFrame
	stable := layers[0].CumulativeSnapshotStableFrame
	for _, layer := range layers {
		if layer.CumulativeSnapshotStartFrame != start || layer.CumulativeSnapshotEndFrame != end {
			return cumulativeSegment{}, fmt.Errorf("processor: cumulative chain %q segment %d has inconsistent timing", chainID, index)
		}
		if layer.CumulativeSnapshotBlurPx != blurPx {
			return cumulativeSegment{}, fmt.Errorf("processor: cumulative chain %q segment %d layer %q has blur %.1fpx, want the chain's %.1fpx", chainID, index, layer.ID, layer.CumulativeSnapshotBlurPx, blurPx)
		}
		if layer.CumulativeSnapshotStableFrame > stable {
			stable = layer.CumulativeSnapshotStableFrame
		}
	}
	// The last segment produces no prefix snapshot, so its settled frame is
	// not consumed; validating it anyway would reject plans the render never
	// reads.
	if !isLast && (stable < start || stable >= end || stable >= durationFrames) {
		return cumulativeSegment{}, fmt.Errorf("processor: cumulative chain %q segment %d settled frame %d is outside [%d,%d)", chainID, index, stable, start, end)
	}
	return cumulativeSegment{index: index, start: start, end: end, stable: stable, layers: layers}, nil
}

func clampCumulativeSegments(chainID string, segments []cumulativeSegment) error {
	// PipelineGen re-anchors spoken phrases after the planner, so a later
	// segment can begin before the previous one's declared settled frame. The
	// backdrop must never contain the incoming overlay: capture the prefix just
	// before the next segment starts instead of trusting the later stable frame.
	for i := 0; i+1 < len(segments); i++ {
		if segments[i].stable >= segments[i+1].start {
			segments[i].stable = segments[i+1].start - 1
		}
		if segments[i].stable < segments[i].start {
			return fmt.Errorf("processor: cumulative chain %q segment %d settled frame %d is before its start %d; the segments overlap", chainID, segments[i].index, segments[i].stable, segments[i].start)
		}
	}
	return nil
}

func cumulativeAssetPrefix(chainID string) string {
	chainHash := sha256.Sum256([]byte(chainID))
	return filepath.ToSlash(filepath.Join("assets", "generated", "cumulative-snapshots", hex.EncodeToString(chainHash[:8])))
}

// renderCumulativeChain renders the settled prefix of every segment except the
// last. Each prefix is rendered by the raw-sink snapshot renderer at ONE frame,
// then published as a straight-alpha PNG under the chain's asset prefix.
func (p *Processor) renderCumulativeChain(ctx context.Context, st *prepareState, chainID string, segments []cumulativeSegment, blurPx float64, assetPrefix string) error {
	var priorPath string
	for _, segment := range segments[:len(segments)-1] {
		logicalPath := filepath.ToSlash(filepath.Join(assetPrefix, fmt.Sprintf("stage_%02d.png", segment.index)))
		if err := p.renderCumulativePrefix(ctx, st, chainID, segment, priorPath, blurPx, logicalPath); err != nil {
			return err
		}
		priorPath = logicalPath
	}
	if priorPath == "" {
		return fmt.Errorf("processor: cumulative chain %q produced no snapshot", chainID)
	}
	return nil
}

func (p *Processor) renderCumulativePrefix(ctx context.Context, st *prepareState, chainID string, segment cumulativeSegment, priorPath string, blurPx float64, logicalPath string) error {
	prefix := *st.plan
	prefix.JobID = fmt.Sprintf("%s-cumulative-%d", st.job.ID, segment.index)
	prefix.Camera, prefix.CameraSamples, prefix.CameraAnimation, prefix.Audio = nil, nil, nil, nil
	prefix.Layers = nil
	if priorPath != "" {
		prefix.Layers = append(prefix.Layers, snapshotLayer(priorPath, st.plan.Canvas.Width, st.plan.Canvas.Height, segment.start, segment.stable-segment.start+1, blurPx, "cumulative-background"))
	}
	for _, layer := range segment.layers {
		if isBackdropLayer(layer) {
			continue
		}
		layer = clearCumulativeSnapshotMetadata(layer)
		if layer.StartFrame > segment.stable {
			continue
		}
		layer.DurationFrames = segment.stable - layer.StartFrame + 1
		prefix.Layers = append(prefix.Layers, layer)
	}
	if len(prefix.Layers) == 0 {
		return fmt.Errorf("processor: cumulative chain %q segment %d has no snapshot-eligible layers", chainID, segment.index)
	}
	physicalPath := filepath.Join(st.ws.Root(), filepath.FromSlash(logicalPath))
	if err := os.MkdirAll(filepath.Dir(physicalPath), 0o755); err != nil {
		return err
	}
	planPath, err := writeSnapshotPlan(st, &prefix, segment.index)
	if err != nil {
		return err
	}
	rawPath := physicalPath + ".rgba"
	if err := p.snapshotRenderer.Render(ctx, snapshotRenderRequest(prefix.JobID, planPath, st.ws.Root(), rawPath, segment.stable)); err != nil {
		return fmt.Errorf("processor: render cumulative snapshot for chain %q segment %d: %w", chainID, segment.index, err)
	}
	raw, err := readRenderedSnapshot(rawPath)
	if err != nil {
		return fmt.Errorf("processor: read raw cumulative snapshot %q: %w", logicalPath, err)
	}
	if err := verifySnapshotFrame(raw, st.plan.Canvas.Width, st.plan.Canvas.Height, logicalPath); err != nil {
		return err
	}
	// Alpha is proven on the raw frame that was just rendered. Re-decoding the
	// PNG only proved what png.Encode had already written; the raw buffer is the
	// one source of the pixels, and it is already in memory.
	if err := verifySnapshotAlpha(raw, logicalPath); err != nil {
		return err
	}
	hash, size, err := writeStraightAlphaPNG(physicalPath, raw, st.plan.Canvas.Width, st.plan.Canvas.Height)
	if err != nil {
		return fmt.Errorf("processor: encode cumulative snapshot %q: %w", logicalPath, err)
	}
	st.assets = append(st.assets, queue.AssetRef{Hash: hash, LogicalPath: logicalPath})
	st.compiledAssets = append(st.compiledAssets, overlay.Asset{Hash: hash, LogicalPath: logicalPath})
	st.inputBytes += size
	st.packageStale = true
	return nil
}

func writeSnapshotPlan(st *prepareState, prefix *overlay.Plan, index int) (string, error) {
	planBytes, err := json.Marshal(prefix)
	if err != nil {
		return "", fmt.Errorf("processor: encode cumulative snapshot plan: %w", err)
	}
	planPath := filepath.Join(st.ws.Root(), fmt.Sprintf("cumulative_%02d.plan.json", index))
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		return "", err
	}
	return planPath, nil
}

func snapshotRenderRequest(jobID, planPath, assetsRoot, outputPath string, frame int64) chronon.RenderRequest {
	return chronon.RenderRequest{
		JobID: jobID, PlanPath: planPath, AssetsRoot: assetsRoot, OutputPath: outputPath,
		RangeEnabled: true, FirstFrame: frame, LastFrame: frame,
		VideoSink:       "raw",
		HardwareEncoder: chronon.HardwareEncoderNone,
		Requirements:    chronon.ExecutionRequirements{Backend: "vulkan", CompositionRequired: true},
	}
}

// readRenderedSnapshot reads the raw frame and removes the sink's side files.
// The removals are best-effort: the workspace is per-job and cleaned as a
// whole, so a failed unlink here cannot leak beyond the job.
func readRenderedSnapshot(rawPath string) ([]byte, error) {
	raw, err := os.ReadFile(rawPath)
	_ = os.Remove(rawPath)
	_ = os.Remove(rawPath + ".timing.json")
	return raw, err
}

func verifySnapshotFrame(raw []byte, width, height int, logicalPath string) error {
	expectedRawBytes := width * height * 4
	if len(raw) != expectedRawBytes {
		return fmt.Errorf("processor: cumulative raw snapshot %q has %d bytes, want one %dx%dx4 frame (%d bytes)", logicalPath, len(raw), width, height, expectedRawBytes)
	}
	return nil
}

// verifySnapshotAlpha rejects a snapshot that would either disappear or cover
// the dynamic background completely. It reads the alpha byte of the raw sink
// frame and stops at the first pair (opaque, transparent).
func verifySnapshotAlpha(raw []byte, logicalPath string) error {
	nonTransparent, hasTransparent := false, false
	for i := 3; i < len(raw); i += 4 {
		if raw[i] == 0 {
			hasTransparent = true
		} else {
			nonTransparent = true
		}
		if nonTransparent && hasTransparent {
			return nil
		}
	}
	if !nonTransparent {
		return fmt.Errorf("processor: cumulative snapshot %q is fully transparent", logicalPath)
	}
	return fmt.Errorf("processor: cumulative snapshot %q is fully opaque; refusing to bake over the dynamic video background", logicalPath)
}

// snapshotByteCounter counts what png.Encode wrote, so the asset hash and the
// ledger's input bytes come from the same single write instead of re-reading
// the finished file.
type snapshotByteCounter struct {
	w io.Writer
	n int64
}

func (c *snapshotByteCounter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// writeStraightAlphaPNG encodes the raw sink frame to PNG while hashing it, and
// returns the content address storage.Hash would compute for those exact bytes.
func writeStraightAlphaPNG(physicalPath string, raw []byte, width, height int) (string, int64, error) {
	file, err := os.Create(physicalPath)
	if err != nil {
		return "", 0, err
	}
	hasher := sha256.New()
	counter := &snapshotByteCounter{w: file}
	encodeErr := png.Encode(io.MultiWriter(counter, hasher), straightAlphaRGBA8(raw, width, height))
	closeErr := file.Close()
	if encodeErr != nil {
		return "", 0, encodeErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	return hex.EncodeToString(hasher.Sum(nil)), counter.n, nil
}

// The raw video sink writes premultiplied sRGB RGBA8. PNG expects straight
// alpha, so invert the sink's declared sRGB transfer around unpremultiplication
// (opaque pixels remain byte-identical).
func straightAlphaRGBA8(raw []byte, width, height int) *image.NRGBA {
	pixels := image.NewNRGBA(image.Rect(0, 0, width, height))
	copy(pixels.Pix, raw)
	for i := 0; i < len(raw); i += 4 {
		a := raw[i+3]
		if a == 255 {
			continue
		}
		if a == 0 {
			pixels.Pix[i], pixels.Pix[i+1], pixels.Pix[i+2] = 0, 0, 0
			continue
		}
		for channel := 0; channel < 3; channel++ {
			v := float64(raw[i+channel]) / 255
			if v <= 0.04045 {
				v /= 12.92
			} else {
				v = math.Pow((v+0.055)/1.055, 2.4)
			}
			v = math.Min(1, v/(float64(a)/255))
			if v <= 0.0031308 {
				v *= 12.92
			} else {
				v = 1.055*math.Pow(v, 1.0/2.4) - 0.055
			}
			pixels.Pix[i+channel] = uint8(math.Round(math.Max(0, math.Min(1, v)) * 255))
		}
	}
	return pixels
}

func snapshotLayer(asset string, width, height int, start, duration int64, blur float64, id string) overlay.Layer {
	return overlay.Layer{ID: id, Type: "image", Asset: asset, Size: []float64{float64(width), float64(height)}, Fit: "contain", Position: []float64{0, 0}, StartFrame: start, DurationFrames: duration, ScreenSpace: true, Effects: []overlay.LayerEffect{{Type: "gaussian_blur", Params: map[string]any{"radius": blur}}}}
}

// isBackdropLayer reports whether the layer is the composition backdrop that
// must never be baked into a transparent cumulative prefix: it either provides
// the video itself or an opaque fill behind it.
//
// The compiler lowers overlay_background {kind:"color"} to a layer with
// Type "color" and ID "background". Classifying by Type alone missed it, so
// stage_00.png became fully opaque, verifySnapshotAlpha refused it and every
// cumulative chain with a colour background failed (r4v). The default on ID
// covers legacy layers whose Type is not in the list; a new fill type is one
// line here instead of a field report.
func isBackdropLayer(layer overlay.Layer) bool {
	switch layer.Type {
	case "video", "background", "solid_background", "color", "gradient":
		return true
	}
	return layer.ID == "background"
}

// clearCumulativeSnapshotMetadata strips the transient chain annotations from a
// layer that has been consumed (rendered into the prefix or installed in the
// final plan). It is the ONE place that knows the full annotation set, so a new
// field cannot be cleared in one path and forgotten in the other.
func clearCumulativeSnapshotMetadata(layer overlay.Layer) overlay.Layer {
	layer.CumulativeSnapshotChainID = ""
	layer.CumulativeSnapshotSegmentIndex = 0
	layer.CumulativeSnapshotStartFrame = 0
	layer.CumulativeSnapshotEndFrame = 0
	layer.CumulativeSnapshotStableFrame = 0
	layer.CumulativeSnapshotBlurPx = 0
	return layer
}

// trimToNextSegment shortens a layer that would outlive its own segment: the
// next segment's settled prefix must show that layer as it looked at the cut.
// A layer that starts at or after the cut is dropped.
func trimToNextSegment(layer overlay.Layer, next cumulativeSegment) (overlay.Layer, bool) {
	if layer.StartFrame >= next.start {
		return layer, false
	}
	if layer.StartFrame+layer.DurationFrames > next.start {
		layer.DurationFrames = next.start - layer.StartFrame
	}
	return layer, layer.DurationFrames > 0
}

// insertSettledSnapshot places the settled PNG of segment index immediately
// before its first foreground layer, once.
func insertSettledSnapshot(result []overlay.Layer, inserted map[int]bool, segment cumulativeSegment, prefix string, width, height int, blur float64) []overlay.Layer {
	if inserted[segment.index] || segment.index == 0 {
		return result
	}
	asset := filepath.ToSlash(filepath.Join(prefix, fmt.Sprintf("stage_%02d.png", segment.index-1)))
	snapshot := snapshotLayer(asset, width, height, segment.start, max64(1, segment.end-segment.start), blur, fmt.Sprintf("cumulative_snapshot_%02d", segment.index-1))
	// The previous overlay recedes a touch as it becomes the backdrop, so the
	// incoming overlay reads as the new foreground instead of a cross-fade
	// between two copies at the same size.
	snapshot.Scale = []float64{cumulativeSnapshotScale, cumulativeSnapshotScale}
	result = append(result, snapshot)
	inserted[segment.index] = true
	return result
}

func installCumulativeSnapshots(layers []overlay.Layer, chainID string, segments []cumulativeSegment, prefix string, width, height int, blur float64) []overlay.Layer {
	byIndex := make(map[int]cumulativeSegment, len(segments))
	for _, segment := range segments {
		byIndex[segment.index] = segment
	}
	result := make([]overlay.Layer, 0, len(layers)+len(segments)-1)
	inserted := make(map[int]bool, len(segments))
	for _, original := range layers {
		index := original.CumulativeSnapshotSegmentIndex
		if original.CumulativeSnapshotChainID != chainID {
			result = append(result, original)
			continue
		}
		if next, ok := byIndex[index+1]; ok {
			var keep bool
			original, keep = trimToNextSegment(original, next)
			if !keep {
				continue
			}
		}
		if segment, ok := byIndex[index]; ok {
			result = insertSettledSnapshot(result, inserted, segment, prefix, width, height, blur)
		}
		result = append(result, clearCumulativeSnapshotMetadata(original))
	}
	return result
}

// cumulativeSnapshotScale is the settled backdrop's slight zoom-out. The
// prefix PNG is captured at the hero size, then shown a few percent smaller so
// the incoming overlay owns the foreground.
const cumulativeSnapshotScale = 0.96

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
