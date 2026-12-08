package processor

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workspace"
)

type pngSnapshotRenderer struct{ requests []chronon.RenderRequest }

func (r *pngSnapshotRenderer) Render(_ context.Context, req chronon.RenderRequest) error {
	r.requests = append(r.requests, req)
	if !req.RangeEnabled || req.FirstFrame != req.LastFrame || req.Requirements.Backend != "vulkan" || req.VideoSink != "raw" {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o755); err != nil {
		return err
	}
	planBytes, err := os.ReadFile(req.PlanPath)
	if err != nil {
		return err
	}
	var plan overlay.Plan
	if err := json.Unmarshal(planBytes, &plan); err != nil {
		return err
	}
	raw := make([]byte, plan.Canvas.Width*plan.Canvas.Height*4)
	x, y := plan.Canvas.Width/2, plan.Canvas.Height/2
	copy(raw[(y*plan.Canvas.Width+x)*4:], []byte{uint8(100 + req.FirstFrame%100), 0, 0, 255})
	return os.WriteFile(req.OutputPath, raw, 0o600)
}

func TestPrepareJobScriptGenerateCompilesCumulativeCrossGroupChain(t *testing.T) {
	ctx := context.Background()
	assetBytes := testImagePNG(t, 320, 180)
	assetHash := storage.Hash(assetBytes)
	snapshotRenderer := &pngSnapshotRenderer{}
	proc, store, _ := newProcessorWith(t, Options{SnapshotRenderer: snapshotRenderer})
	if err := store.Put(ctx, assetHash, assetBytes); err != nil {
		t.Fatal(err)
	}
	job := &queue.Job{ID: "cumulative-script-generate", Schema: queue.JobSchemaV1, Version: queue.JobSchemaVersionV1,
		RenderPlan: json.RawMessage(fmt.Sprintf(`{
		"schema_version":"renderinggen.overlay-plan.v1","plan_id":"cumulative-script-generate","video_id":"canary",
		"width":640,"height":360,"fps_num":24,"fps_den":1,"duration_ms":9000,
		"items":[{"id":"cumulative-chain","scene_id":"scene-1","kind":"mixed_chain","template_id":"MIXED_CHAIN","preset_id":"phrase_default",
		"motion_id":"image_focus_reveal","start_ms":0,"end_ms":9000,
		"asset_refs":[{"asset_id":"totti-photo","sha256":"%s","url":"https://store.example/objects/totti.png","media_type":"image/png"}],
		"params":{"chain_mode":"cumulative","chain_background":"previous_settled_png_blurred","chain_background_blur_px":12,
		"chain_cross_group":true,"chain_preserve_timing":true,"chain_preserve_motion":true,"chain_gap_us":0,"chain_count":3,
		"chain_segments":[
		{"kind":"entity_image","template_id":"image_popup","asset_id":"totti-photo","entity_id":"person:francesco-totti","group_id":"image-group","subgroup_id":"photo","motion_id":"image_focus_reveal","preset_id":"image_focus_in","start_us":0,"duration_us":3000000},
		{"kind":"timeline_date","template_id":"TIMELINE_DATE_CARD","text":"1992","group_id":"date-group","subgroup_id":"year","motion_id":"date_calendar_flip","preset_id":"phrase_default","start_us":3000000,"duration_us":3000000},
		{"kind":"text_phrase","template_id":"IMPORTANT_PHRASE","text":"Ha avuto una relazione con Ilary Blasi","group_id":"phrase-group","subgroup_id":"important","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","start_us":6000000,"duration_us":3000000}
		]}}]}`, assetHash)),
	}
	prepared, err := proc.PrepareJob(ctx, job)
	if err != nil {
		t.Fatalf("production PrepareJob path: %v", err)
	}
	defer func() { _ = prepared.Workspace.Cleanup() }()
	if len(prepared.ResolvedAssets) != 3 {
		t.Fatalf("resolved assets=%d, want source image plus two settled PNG snapshots", len(prepared.ResolvedAssets))
	}
	if len(prepared.Plan.Layers) < 5 {
		t.Fatalf("prepared cumulative plan has only %d layers", len(prepared.Plan.Layers))
	}
	if len(prepared.PreparedOverlay.Assets) != 3 {
		t.Fatalf("prepared package contains %d assets, want the source image and both settled PNGs", len(prepared.PreparedOverlay.Assets))
	}
	if len(snapshotRenderer.requests) != 2 {
		t.Fatalf("PrepareJob snapshot renders=%d, want two settled prefixes", len(snapshotRenderer.requests))
	}
}

// TestCumulativeSnapshotChrononGPUCanary runs the production snapshot helper
// against a real Vulkan Chronon CLI and renders the final MP4. It is opt-in so
// ordinary unit suites do not require a GPU or a local Chronon installation:
// CHRONON3D_CLI=/path/to/chronon3d_cli go test ./internal/processor -run GPUCanary.
func TestCumulativeSnapshotChrononGPUCanary(t *testing.T) {
	binary := os.Getenv("CHRONON3D_CLI")
	if binary == "" {
		t.Skip("set CHRONON3D_CLI to run the Vulkan cumulative-chain canary")
	}
	ws, err := workspace.New(t.TempDir(), "cumulative-gpu-canary")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup()
	const width, height = 640, 360
	if err := os.MkdirAll(filepath.Join(ws.Root(), "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	colors := []color.NRGBA{{R: 240, G: 40, B: 40, A: 255}, {R: 40, G: 220, B: 60, A: 255}, {R: 40, G: 70, B: 240, A: 255}, {R: 240, G: 210, B: 40, A: 255}, {R: 220, G: 40, B: 210, A: 255}}
	centers := []image.Point{{90, 180}, {205, 180}, {320, 180}, {435, 180}, {550, 180}}
	for i, c := range colors {
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		for y := centers[i].Y - 25; y < centers[i].Y+25; y++ {
			for x := centers[i].X - 25; x < centers[i].X+25; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		f, err := os.Create(filepath.Join(ws.Root(), "assets", fmt.Sprintf("stage-%d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate cumulative snapshot test source")
	}
	fontSource := filepath.Join(filepath.Dir(currentFile), "../../assets/fonts/Poppins-Bold.ttf")
	fontBytes, err := os.ReadFile(fontSource)
	if err != nil {
		t.Fatalf("read deterministic canary font %q: %v", fontSource, err)
	}
	fontPath := filepath.Join(ws.Root(), "assets", "Poppins-Bold.ttf")
	if err := os.WriteFile(fontPath, fontBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	cli := &chronon.Client{BinaryPath: binary, Backend: "vulkan", HardwareEncoder: chronon.HardwareEncoderNone}
	if err := cli.Verify(); err != nil {
		t.Fatalf("verify Chronon CLI: %v", err)
	}
	var layers []overlay.Layer
	for i := range colors {
		start := int64(i * 72)
		layers = append(layers, overlay.Layer{ID: fmt.Sprintf("stage-%d", i), Type: "image", Asset: fmt.Sprintf("assets/stage-%d.png", i), Size: []float64{width, height}, Fit: "contain", Position: []float64{0, 0}, StartFrame: start, DurationFrames: 72,
			CumulativeSnapshotChainID: "five-stage-gpu-canary", CumulativeSnapshotSegmentIndex: i,
			CumulativeSnapshotStartFrame: start, CumulativeSnapshotEndFrame: start + 72,
			CumulativeSnapshotStableFrame: start + 12, CumulativeSnapshotBlurPx: 12})
		if i == 1 || i == 2 {
			text := "1992"
			if i == 2 {
				text = "Totti e Ilary: una storia importante"
			}
			fontSize := 50.0
			if i == 2 {
				fontSize = 23
			}
			layers = append(layers, overlay.Layer{ID: fmt.Sprintf("stage-%d-text", i), Type: "text", Text: text, Size: []float64{580, 82}, Position: []float64{30, 40}, StartFrame: start, DurationFrames: 72, ScreenSpace: true,
				Style:                     &overlay.LayerStyle{Font: "assets/Poppins-Bold.ttf", FontSize: fontSize, Fill: "#FFFFFF", TextAlign: "center"},
				CumulativeSnapshotChainID: "five-stage-gpu-canary", CumulativeSnapshotSegmentIndex: i,
				CumulativeSnapshotStartFrame: start, CumulativeSnapshotEndFrame: start + 72,
				CumulativeSnapshotStableFrame: start + 12, CumulativeSnapshotBlurPx: 12})
		}
	}
	plan := &overlay.Plan{Schema: "chronon.render-plan.v3", Version: 3, JobID: "cumulative-gpu-canary", Canvas: overlay.Canvas{Width: width, Height: height, FPSNum: 24, FPSDen: 1, DurationFrames: 360}, Layers: layers, Output: overlay.Output{Path: "result.mp4", Format: "mp4", Codec: "h264"}}
	renderer := chronon.LimitConcurrency(cli, 1)
	proc := NewWithOptions(t.TempDir(), "vulkan", cli.Version(), "", nil, renderer, Options{SnapshotRenderer: renderer})
	st := &prepareState{job: &queue.Job{ID: "cumulative-gpu-canary"}, ws: ws, plan: plan}
	if err := proc.materializeCumulativeSnapshotChains(context.Background(), st); err != nil {
		t.Fatalf("materialize GPU snapshots: %v", err)
	}
	if len(st.assets) != 4 {
		t.Fatalf("generated %d snapshots, want four", len(st.assets))
	}
	for stage := 1; stage < 5; stage++ {
		file, err := os.Open(filepath.Join(ws.Root(), filepath.FromSlash(st.assets[stage-1].LogicalPath)))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(file)
		_ = file.Close()
		if err != nil {
			t.Fatalf("decode stage %d snapshot: %v", stage, err)
		}
		for prior := 0; prior < stage; prior++ {
			x, y := centers[prior].X, centers[prior].Y
			_, _, _, alpha := img.At(x, y).RGBA()
			if alpha == 0 {
				t.Fatalf("stage %d snapshot lost earlier stage %d at pixel (%d,%d)", stage, prior, x, y)
			}
		}
		if stage == 2 {
			brightTextPixels := 0
			for y := 40; y < 130; y++ {
				for x := 20; x < width-20; x++ {
					r, g, b, a := img.At(x, y).RGBA()
					if a > 0x8000 && r > 0xb000 && g > 0xb000 && b > 0xb000 {
						brightTextPixels++
					}
				}
			}
			if brightTextPixels < 100 {
				t.Fatalf("settled date text was not captured by raw pixel-truth sink: %d bright pixels", brightTextPixels)
			}
		}
	}
	planBytes, err := plan.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	finalPlan := filepath.Join(ws.Root(), "final.plan.json")
	if err := os.WriteFile(finalPlan, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(ws.Root(), "cumulative-canary.mp4")
	if err := renderer.Render(context.Background(), chronon.RenderRequest{JobID: "cumulative-gpu-canary", PlanPath: finalPlan, AssetsRoot: ws.Root(), OutputPath: output, HardwareEncoder: "nvenc", Requirements: chronon.ExecutionRequirements{Backend: "vulkan", CompositionRequired: true}}); err != nil {
		t.Fatalf("render final GPU canary: %v", err)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() < 10_000 {
		t.Fatalf("final MP4 unexpectedly small: %d bytes", info.Size())
	}
	probe, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-count_frames", "-show_entries", "stream=nb_read_frames", "-of", "default=nokey=1:noprint_wrappers=1", output).Output()
	if err != nil {
		t.Fatalf("ffprobe final MP4: %v", err)
	}
	if got := strings.TrimSpace(string(probe)); got != "360" {
		t.Fatalf("final canary frame count=%q, want 360", got)
	}
	for _, frame := range []int{84, 156, 300} {
		framePNG := filepath.Join(ws.Root(), fmt.Sprintf("final-frame-%d.png", frame))
		filter := fmt.Sprintf("select=eq(n\\,%d)", frame)
		if output, err := exec.Command("ffmpeg", "-v", "error", "-i", output, "-vf", filter, "-frames:v", "1", "-y", framePNG).CombinedOutput(); err != nil {
			t.Fatalf("extract final MP4 frame %d: %v: %s", frame, err, output)
		}
		f, err := os.Open(framePNG)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("decode final MP4 frame %d: %v", frame, err)
		}
		visible := 0
		for y := 0; y < height; y += 2 {
			for x := 0; x < width; x += 2 {
				r, g, b, _ := decoded.At(x, y).RGBA()
				if r > 0x1800 || g > 0x1800 || b > 0x1800 {
					visible++
				}
			}
		}
		if visible < 100 {
			t.Fatalf("final MP4 frame %d appears empty/black: %d visible sample pixels", frame, visible)
		}
	}
}

// TestCumulativeChainRejectsPerLayerBlurDivergence pins the chain-level
// ownership of the blur radius: the renderer bakes ONE radius into every
// snapshot, so a layer that declares a different one is a plan error instead of
// a value silently replaced by the first layer's.
func TestCumulativeChainRejectsPerLayerBlurDivergence(t *testing.T) {
	ws, err := workspace.New(t.TempDir(), "cumulative-blur")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup()
	layers := []overlay.Layer{
		{ID: "photo", Type: "image", Asset: "source.png", StartFrame: 0, DurationFrames: 72,
			CumulativeSnapshotChainID: "chain", CumulativeSnapshotSegmentIndex: 0,
			CumulativeSnapshotStartFrame: 0, CumulativeSnapshotEndFrame: 72,
			CumulativeSnapshotStableFrame: 5, CumulativeSnapshotBlurPx: 12},
		{ID: "date", Type: "image", Asset: "source.png", StartFrame: 72, DurationFrames: 72,
			CumulativeSnapshotChainID: "chain", CumulativeSnapshotSegmentIndex: 1,
			CumulativeSnapshotStartFrame: 72, CumulativeSnapshotEndFrame: 144,
			CumulativeSnapshotStableFrame: 77, CumulativeSnapshotBlurPx: 24},
	}
	proc := NewWithOptions(t.TempDir(), "software", "test", "", nil, &fakeRenderer{}, Options{SnapshotRenderer: &pngSnapshotRenderer{}})
	st := &prepareState{
		job:  &queue.Job{ID: "cumulative-blur"},
		ws:   ws,
		plan: &overlay.Plan{Canvas: overlay.Canvas{Width: 8, Height: 8, FPSNum: 24, FPSDen: 1, DurationFrames: 144}, Layers: layers},
	}
	err = proc.materializeCumulativeSnapshotChains(context.Background(), st)
	if err == nil || !strings.Contains(err.Error(), "want the chain's 12.0px") {
		t.Fatalf("per-layer blur divergence = %v, want a chain-level validation error", err)
	}
}

// Go re-anchors spoken phrases after the planner, so a later segment may start
// before the previous segment's declared settled frame. The prefix capture must
// stay before the incoming segment or the backdrop bakes the next overlay in.
func TestValidateCumulativeChainClampsTheCaptureBeforeTheNextSegment(t *testing.T) {
	chain := map[int][]overlay.Layer{
		0: {{ID: "photo", Type: "image", StartFrame: 0, DurationFrames: 100,
			CumulativeSnapshotChainID: "chain", CumulativeSnapshotSegmentIndex: 0,
			CumulativeSnapshotStartFrame: 0, CumulativeSnapshotEndFrame: 100,
			CumulativeSnapshotStableFrame: 95, CumulativeSnapshotBlurPx: 12}},
		1: {{ID: "phrase", Type: "text", StartFrame: 80, DurationFrames: 100,
			CumulativeSnapshotChainID: "chain", CumulativeSnapshotSegmentIndex: 1,
			CumulativeSnapshotStartFrame: 80, CumulativeSnapshotEndFrame: 180,
			CumulativeSnapshotStableFrame: 85, CumulativeSnapshotBlurPx: 12}},
	}
	segments, _, err := validateCumulativeChain("chain", chain, 200)
	if err != nil {
		t.Fatalf("validate cumulative chain: %v", err)
	}
	if segments[0].stable != 79 {
		t.Fatalf("segment 0 capture frame = %d, want 79 (the frame before the phrase enters at 80)", segments[0].stable)
	}
}

func TestPrepareMaterializesCumulativeSettledPNGSnapshots(t *testing.T) {
	ws, err := workspace.New(t.TempDir(), "cumulative-test")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup()
	renderer := &pngSnapshotRenderer{}
	proc := NewWithOptions(t.TempDir(), "software", "test", "", nil, &fakeRenderer{}, Options{SnapshotRenderer: renderer})
	sourceAsset := []byte("test source image asset")
	if err := os.WriteFile(filepath.Join(ws.Root(), "source.png"), sourceAsset, 0o600); err != nil {
		t.Fatal(err)
	}
	const chainID = "foto-data-frase-test"
	segments := []struct {
		start, end, settled int64
		id                  string
	}{
		{0, 72, 5, "photo"}, {72, 144, 77, "date"}, {144, 216, 149, "phrase"},
	}
	var layers []overlay.Layer
	for i, seg := range segments {
		layers = append(layers, overlay.Layer{ID: seg.id, Type: "image", Asset: "source.png", Size: []float64{8, 8}, StartFrame: seg.start, DurationFrames: seg.end - seg.start,
			CumulativeSnapshotChainID: chainID, CumulativeSnapshotSegmentIndex: i,
			CumulativeSnapshotStartFrame: seg.start, CumulativeSnapshotEndFrame: seg.end,
			CumulativeSnapshotStableFrame: seg.settled, CumulativeSnapshotBlurPx: 12})
	}
	sourceRef := queue.AssetRef{Hash: storage.Hash(sourceAsset), LogicalPath: "source.png"}
	st := &prepareState{job: &queue.Job{ID: "cumulative-test"}, ws: ws, assets: []queue.AssetRef{sourceRef}, compiledAssets: []overlay.Asset{{Hash: sourceRef.Hash, LogicalPath: sourceRef.LogicalPath}},
		plan: &overlay.Plan{Schema: "chronon.render-plan.v3", Version: 3, JobID: "cumulative-test", Canvas: overlay.Canvas{Width: 16, Height: 9, FPSNum: 24, FPSDen: 1, DurationFrames: 216}, Layers: layers},
	}
	if err := proc.materializeCumulativeSnapshotChains(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	if len(renderer.requests) != 2 {
		t.Fatalf("snapshot render count=%d, want two", len(renderer.requests))
	}
	if len(st.assets) != 3 || len(st.compiledAssets) != 3 || !st.packageStale {
		t.Fatalf("snapshot assets not sealed: assets=%d compiled=%d stale=%v", len(st.assets), len(st.compiledAssets), st.packageStale)
	}
	if err := proc.rebuildPreparedPackage(st); err != nil {
		t.Fatalf("seal cumulative snapshot package: %v", err)
	}
	if len(st.preparedPackage.Assets) != 3 {
		t.Fatalf("prepared package assets=%d, want source image and both generated snapshot PNGs", len(st.preparedPackage.Assets))
	}
	for _, asset := range st.assets {
		if asset.Hash == "" {
			t.Fatalf("snapshot %q has no content hash", asset.LogicalPath)
		}
		if _, err := os.Stat(filepath.Join(ws.Root(), filepath.FromSlash(asset.LogicalPath))); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.plan.Layers) != 5 {
		t.Fatalf("final layer count=%d, want three foregrounds and two snapshots", len(st.plan.Layers))
	}
	if st.plan.Layers[0].ID != "photo" || st.plan.Layers[0].DurationFrames != 72 {
		t.Fatalf("photo lifetime=%+v", st.plan.Layers[0])
	}
	if st.plan.Layers[1].Type != "image" || st.plan.Layers[1].Asset != st.assets[1].LogicalPath || st.plan.Layers[1].StartFrame != 72 || st.plan.Layers[1].Effects[0].Type != "gaussian_blur" {
		t.Fatalf("date backdrop=%+v", st.plan.Layers[1])
	}
	if len(st.plan.Layers[1].Scale) != 2 || st.plan.Layers[1].Scale[0] != cumulativeSnapshotScale || st.plan.Layers[1].Scale[1] != cumulativeSnapshotScale {
		t.Fatalf("date backdrop scale=%v, want the slight zoom-out %g", st.plan.Layers[1].Scale, cumulativeSnapshotScale)
	}
	if st.plan.Layers[2].ID != "date" || st.plan.Layers[2].DurationFrames != 72 {
		t.Fatalf("date lifetime=%+v", st.plan.Layers[2])
	}
	if st.plan.Layers[3].Asset != st.assets[2].LogicalPath || st.plan.Layers[3].StartFrame != 144 {
		t.Fatalf("phrase backdrop=%+v", st.plan.Layers[3])
	}
	if st.plan.Layers[4].ID != "phrase" {
		t.Fatalf("phrase missing from final plan: %+v", st.plan.Layers[4])
	}
	for i, req := range renderer.requests {
		var prefix overlay.Plan
		b, err := os.ReadFile(req.PlanPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &prefix); err != nil {
			t.Fatal(err)
		}
		for _, layer := range prefix.Layers {
			if layer.Type == "video" || layer.Type == "background" || layer.Type == "solid_background" {
				t.Fatalf("snapshot %d captured dynamic/opaque background layer %q", i, layer.ID)
			}
		}
		if req.FirstFrame != segments[i].settled {
			t.Fatalf("capture frame=%d, want settled frame %d", req.FirstFrame, segments[i].settled)
		}
	}
}
