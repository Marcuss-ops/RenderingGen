package overlay

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestProgressiveSummaryRenderCanary is the opt-in end-to-end proof that an
// editorial summary sidecar lowers into additive phrase layers and reaches
// real Vulkan Chronon frames. It runs only with CHRONON_BIN set. Raw output
// lets this canary inspect member rows without adding an encoder variable.
func TestProgressiveSummaryRenderCanary(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := groupCanaryAssetsRoot(t)

	plan := map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1",
		"plan_id":        "progressive-summary-canary", "video_id": "progressive-summary-canary",
		"width": 640, "height": 360, "fps_num": 24, "fps_den": 1, "duration_ms": 2500,
		"background": map[string]any{"kind": "color", "color": []any{0.04, 0.05, 0.07, 1}},
		"editorial_compositions": []any{map[string]any{
			"schema_version": "editorial_composition.v1",
			"composition_id": "canary-summary", "scene_id": "scene-1",
			"window": map[string]any{"start_us": 0, "duration_us": 2_500_000},
			"members": []any{map[string]any{
				"member_id": "canary-summary-member", "kind": "summary",
				"start_us": 500_000, "duration_us": 1_250_000,
				"reveal": "progressive",
				"points": []any{
					map[string]any{"text": "First grounded summary point", "start_us": 500_000, "duration_us": 500_000},
					map[string]any{"text": "Second grounded summary point", "start_us": 1_250_000, "duration_us": 500_000},
				},
			}},
		}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile progressive-summary canary: %v", err)
	}
	animated := 0
	summaryFrames := map[string][2]int64{
		"First grounded summary point":  {12, 42},
		"Second grounded summary point": {30, 42},
	}
	seenSummary := make(map[string]bool, len(summaryFrames))
	for _, layer := range compiled.Plan.Layers {
		if animationGroupLayerHasAnimation(layer) {
			animated++
		}
		if layer.Type == "text" {
			for text, want := range summaryFrames {
				if strings.Join(strings.Fields(layer.Text), " ") == text {
					if layer.StartFrame != want[0] || layer.StartFrame+layer.DurationFrames != want[1] {
						t.Fatalf("progressive summary %q timing=[%d,%d), want [%d,%d)", text, layer.StartFrame, layer.StartFrame+layer.DurationFrames, want[0], want[1])
					}
					seenSummary[text] = true
				}
			}
		}
	}
	if len(seenSummary) != len(summaryFrames) {
		t.Fatalf("canary lowered %d progressive summary points, want %d", len(seenSummary), len(summaryFrames))
	}
	if animated < 2 {
		t.Fatalf("progressive summary lowered %d animated layers, want both phrase members animated: %+v", animated, compiled.Plan.Layers)
	}
	planBytes, err := json.Marshal(compiled.Plan)
	if err != nil {
		t.Fatalf("marshal canary Chronon plan: %v", err)
	}
	planPath := filepath.Join(t.TempDir(), "progressive-summary-plan.json")
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"); destination != "" {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "progressive-summary-plan-debug.json"), planBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	videoPath := filepath.Join(t.TempDir(), "progressive-summary-canary.rgba")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, bin,
		"render", "--plan", planPath, "--assets-root", assetsRoot,
		"--backend", "vulkan", "--video-sink", "raw",
		"--hardware", "none", "--gpu-hot-path-mode", "require_gpu_native",
		"-o", videoPath)
	command.Dir = assetsRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Chronon progressive-summary render failed: %v\n%s", err, tailBytes(output))
	}
	info, err := os.Stat(videoPath)
	if err != nil {
		t.Fatalf("stat raw Vulkan progressive-summary output: %v", err)
	}
	const frameBytes = int64(640 * 360 * 4)
	if want := frameBytes * 60; info.Size() != want {
		t.Fatalf("raw Vulkan summary canary bytes = %d, want %d (60 RGBA frames)", info.Size(), want)
	}
	writeCanaryDebugFrames(t, videoPath, os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"), frameBytes, 11, 20, 29, 35, 41, 42, 45)
	blankPixels := map[string]int{
		"11_first":  assertCanaryFrameRegionBlank(t, videoPath, 11, frameBytes, 640, 360, 104),
		"11_second": assertCanaryFrameRegionBlank(t, videoPath, 11, frameBytes, 640, 360, 256),
	}
	visiblePixels := map[int64]int{
		20: assertCanaryFrameRegionVisible(t, videoPath, 20, frameBytes, 640, 360, 104),
		35: assertCanaryFrameRegionVisible(t, videoPath, 35, frameBytes, 640, 360, 256),
		41: assertCanaryFrameRegionVisible(t, videoPath, 41, frameBytes, 640, 360, 256),
	}
	blankPixels["20_second"] = assertCanaryFrameRegionBlank(t, videoPath, 20, frameBytes, 640, 360, 256)
	blankPixels["29_second"] = assertCanaryFrameRegionBlank(t, videoPath, 29, frameBytes, 640, 360, 256)
	assertCanaryFrameRegionVisible(t, videoPath, 35, frameBytes, 640, 360, 104)
	blankPixels["42_first"] = assertCanaryFrameRegionBlank(t, videoPath, 42, frameBytes, 640, 360, 104)
	blankPixels["42_second"] = assertCanaryFrameRegionBlank(t, videoPath, 42, frameBytes, 640, 360, 256)
	blankPixels["45_first"] = assertCanaryFrameRegionBlank(t, videoPath, 45, frameBytes, 640, 360, 104)
	blankPixels["45_second"] = assertCanaryFrameRegionBlank(t, videoPath, 45, frameBytes, 640, 360, 256)

	sidecarPath := videoPath + ".timing.json"
	sidecarBytes, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatalf("read Vulkan canary timing sidecar: %v", err)
	}
	var sidecar struct {
		FramesTotal int `json:"frames_total"`
		Job         struct {
			ExecutionDowngradeCount int `json:"execution_downgrade_count"`
			GPU                     struct {
				EffectiveBackend string `json:"effective_backend"`
				Submissions      int    `json:"gpu_submissions"`
			} `json:"gpu"`
		} `json:"job"`
	}
	if err := json.Unmarshal(sidecarBytes, &sidecar); err != nil {
		t.Fatalf("decode Vulkan canary timing sidecar: %v", err)
	}
	if sidecar.FramesTotal != 60 || sidecar.Job.GPU.EffectiveBackend != "vulkan" ||
		sidecar.Job.GPU.Submissions <= 0 || sidecar.Job.ExecutionDowngradeCount != 0 {
		t.Fatalf("Vulkan canary telemetry does not certify 60 GPU frames: %+v", sidecar)
	}
	writeCanaryEvidence(t, bin, planPath, videoPath, sidecarPath, info.Size(), visiblePixels, blankPixels,
		sidecar.FramesTotal, sidecar.Job.GPU.EffectiveBackend, sidecar.Job.GPU.Submissions)
}

// TestEditorialEntityAttachmentRenderCanary is the opt-in Vulkan proof for a
// typed date attachment placed against the final parent-image geometry. Its
// sample region is below the image edge, so the parent photo cannot satisfy
// the text visibility assertion by itself.
func TestEditorialEntityAttachmentRenderCanary(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := groupCanaryAssetsRoot(t)
	assetPath := filepath.Join(assetsRoot, "assets", "semantic", "member-a.png")
	assetHash := fixtureSHA256(t, assetPath)
	plan := map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1", "plan_id": "editorial-date-attachment-canary",
		"video_id": "editorial-date-attachment-canary", "width": 640, "height": 360,
		"fps_num": 24, "fps_den": 1, "duration_ms": 2500,
		"background": map[string]any{"kind": "color", "color": []any{0.04, 0.05, 0.07, 1}},
		"items": []any{map[string]any{
			"id": "entity-photo", "scene_id": "scene-1", "entity_id": "entity:japan", "kind": "image",
			"template_id": "IMAGE_OVERLAY", "preset_id": "image_focus_in", "motion_id": "image_focus_reveal",
			"start_ms": 0, "end_ms": 2500, "text": "Japan",
			"asset_refs": []any{map[string]any{"asset_id": "entity-photo", "sha256": assetHash, "url": "assets/semantic/member-a.png", "media_type": "image/png"}},
			"params":     map[string]any{"width": 240, "height": 180, "position_x": 0, "position_y": 0},
		}},
		"editorial_compositions": []any{map[string]any{
			"schema_version": "editorial_composition.v1", "composition_id": "entity-date",
			"scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 2_500_000},
			"members": []any{map[string]any{
				"member_id": "entity-photo", "kind": "entity", "entity_id": "entity:japan",
				"start_us": 500_000, "duration_us": 1_500_000,
				"attachments": []any{map[string]any{"attachment_id": "date-2015", "role": "date", "value": "2015", "position": "below"}},
			}},
		}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile attached-date canary: %v", err)
	}
	var attached *Layer
	for index := range compiled.Plan.Layers {
		if compiled.Plan.Layers[index].ID == "entity-photo:date-2015" {
			attached = &compiled.Plan.Layers[index]
			break
		}
	}
	if attached == nil || attached.StartFrame != 12 || attached.DurationFrames != 36 || attached.Position[1]-attached.Size[1]/2 < 21 {
		t.Fatalf("attached-date canary layer has invalid timing or geometry: %+v", attached)
	}
	planBytes, err := json.Marshal(compiled.Plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "editorial-date-attachment-plan.json")
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(t.TempDir(), "editorial-date-attachment.rgba")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, bin, "render", "--plan", planPath, "--assets-root", assetsRoot,
		"--backend", "vulkan", "--video-sink", "raw", "--hardware", "none", "--gpu-hot-path-mode", "require_gpu_native", "-o", videoPath)
	command.Dir = assetsRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Chronon attached-date Vulkan render failed: %v\n%s", err, tailBytes(output))
	}
	const frameBytes = int64(640 * 360 * 4)
	info, err := os.Stat(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != frameBytes*60 {
		t.Fatalf("attached-date canary bytes=%d, want exactly 60 RGBA frames", info.Size())
	}
	visiblePixels := make(map[string]int, 2)
	blankBefore := assertEditorialAttachmentBlank(t, videoPath, 11, frameBytes)
	for _, frame := range []int64{12, 30, 47} {
		changed := countCanaryForeground(t, videoPath, frame, frameBytes, 230, 410, 294, 330)
		if changed < 16 {
			t.Fatalf("attached date has only %d visible pixels at frame %d", changed, frame)
		}
		visiblePixels[fmt.Sprintf("%d", frame)] = changed
	}
	blankAfter := assertEditorialAttachmentBlank(t, videoPath, 48, frameBytes)
	timingPath := videoPath + ".timing.json"
	timingBytes, err := os.ReadFile(timingPath)
	if err != nil {
		t.Fatal(err)
	}
	var timing struct {
		FramesTotal int `json:"frames_total"`
		Job         struct {
			ExecutionDowngradeCount int `json:"execution_downgrade_count"`
			GPU                     struct {
				EffectiveBackend string `json:"effective_backend"`
				Submissions      int    `json:"gpu_submissions"`
			} `json:"gpu"`
		} `json:"job"`
	}
	if err := json.Unmarshal(timingBytes, &timing); err != nil {
		t.Fatal(err)
	}
	if timing.FramesTotal != 60 || timing.Job.GPU.EffectiveBackend != "vulkan" || timing.Job.GPU.Submissions <= 0 || timing.Job.ExecutionDowngradeCount != 0 {
		t.Fatalf("attached-date canary telemetry is not GPU-certified: %+v", timing)
	}
	if destination := os.Getenv("CHRONON_ATTACHMENT_EVIDENCE_DIR"); destination != "" {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "editorial-date-attachment-plan.json"), planBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		report := map[string]any{
			"schema": "editorial_attachment_render_canary.v1", "certification": "pass",
			"backend": timing.Job.GPU.EffectiveBackend, "gpu_submissions": timing.Job.GPU.Submissions,
			"execution_downgrade_count": timing.Job.ExecutionDowngradeCount,
			"expected_frames":           60, "actual_frames": timing.FramesTotal,
			"raw_rgba_bytes": info.Size(), "raw_rgba_sha256": hashCanaryFile(t, videoPath),
			"chronon_cli_sha256":     hashCanaryFile(t, bin),
			"visible_pixel_samples":  visiblePixels,
			"blank_boundary_pixels":  map[string]int{"pre_entry_frame_11": blankBefore, "post_exit_frame_48": blankAfter},
			"expected_window_frames": []int{12, 48}, "allowed_frame_tolerance": 0,
		}
		reportBytes, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "report.json"), append(reportBytes, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "editorial-date-attachment.timing.json"), timingBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func assertEditorialAttachmentBlank(t *testing.T, path string, frame, frameBytes int64) int {
	t.Helper()
	changed := countCanaryForeground(t, path, frame, frameBytes, 230, 410, 294, 330)
	if changed > 8 {
		t.Fatalf("attached date region has %d foreground pixels outside its [12,48) frame window at frame %d", changed, frame)
	}
	return changed
}

// TestEditorialMapCalloutVulkanCanary verifies a fixed photo card and a
// camera-following native leader on decoded Vulkan frames. It is opt-in via
// CHRONON_BIN like the other render canaries.
func TestEditorialMapCalloutVulkanCanary(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := groupCanaryAssetsRoot(t)
	coarsePath := writeSolidPNG(t, filepath.Join(assetsRoot, "assets", "maps", "coarse.png"), color.RGBA{R: 24, G: 50, B: 88, A: 255})
	finePath := writeSolidPNG(t, filepath.Join(assetsRoot, "assets", "maps", "fine.png"), color.RGBA{R: 24, G: 50, B: 88, A: 255})
	photoPath := filepath.Join(assetsRoot, "assets", "semantic", "member-a.png")
	photoHash := fixtureSHA256(t, photoPath)
	coarseHash, fineHash := fixtureSHA256(t, coarsePath), fixtureSHA256(t, finePath)
	plan := cameraMapPlan()
	plan["plan_id"], plan["video_id"] = "editorial-map-callout-canary", "editorial-map-callout-canary"
	plan["duration_ms"], plan["width"], plan["height"], plan["fps_num"], plan["fps_den"] = 2500, 1280, 720, 24, 1
	item := plan["items"].([]any)[0].(map[string]any)
	item["scene_id"], item["end_ms"] = "scene-map", 2500
	item["map"].(map[string]any)["camera_move"].(map[string]any)["to"].(map[string]any)["longitude"] = 1.0
	refs := item["asset_refs"].([]any)
	refs[0].(map[string]any)["sha256"] = coarseHash
	refs[1].(map[string]any)["sha256"] = fineHash
	item["asset_refs"] = append(refs[:2], map[string]any{"asset_id": "callout-photo", "sha256": photoHash, "url": "assets/semantic/member-a.png", "media_type": "image/png"})
	item["map"].(map[string]any)["pins"] = []any{map[string]any{"id": "first", "label": "First", "latitude": 0.0, "longitude": 0.2, "color": "#E11D48", "radius_px": 12.0}}
	plan["editorial_compositions"] = []any{map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "moving-map-photo", "scene_id": "scene-map",
		"window": map[string]any{"start_us": 0, "duration_us": 2_500_000},
		"members": []any{map[string]any{"member_id": "map", "kind": "map", "start_us": 0, "duration_us": 2_500_000,
			"pins": []any{map[string]any{"pin_id": "first", "latitude": 0.0, "longitude": 0.2, "callout": map[string]any{
				"kind": "photo", "asset": map[string]any{"asset_id": "callout-photo", "sha256": photoHash, "media_type": "image/png"},
				"connector": "leader", "placement": "auto", "choreography": "image_focus_reveal",
			}}},
		}},
	}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile Vulkan map-callout canary: %v", err)
	}
	var card, leader *Layer
	for index := range compiled.Plan.Layers {
		layer := &compiled.Plan.Layers[index]
		if layer.ID == "map:callout:first" {
			card = layer
		}
		if layer.ID == "map:callout:first:leader" {
			leader = layer
		}
	}
	if card == nil || leader == nil || leader.Animation == nil || len(compiled.Plan.CameraSamples) != 60 {
		t.Fatalf("map callout/camera lowering incomplete: card=%+v leader=%+v samples=%d", card, leader, len(compiled.Plan.CameraSamples))
	}
	planBytes, err := json.Marshal(compiled.Plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "editorial-map-callout-plan.json")
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if destination := os.Getenv("CHRONON_MAP_CALLOUT_EVIDENCE_DIR"); destination != "" {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "editorial-map-callout-plan.json"), planBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	videoPath := filepath.Join(t.TempDir(), "editorial-map-callout.rgba")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, bin, "render", "--plan", planPath, "--assets-root", assetsRoot, "--backend", "vulkan", "--video-sink", "raw", "--hardware", "none", "--gpu-hot-path-mode", "require_gpu_native", "-o", videoPath)
	command.Dir = assetsRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Chronon moving-map callout Vulkan render failed: %v\n%s", err, tailBytes(output))
	}
	const frameBytes = int64(1280 * 720 * 4)
	info, err := os.Stat(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := frameBytes * 60; info.Size() != want {
		t.Fatalf("map callout raw bytes=%d, want %d (60 RGBA frames)", info.Size(), want)
	}
	cardSamples := make(map[string]int)
	// Frame 0 is the choreography's pre-entry: the card is still transparent
	// there, so the visibility sample starts once its entrance has completed.
	for _, frame := range []int64{30, 45, 59} {
		pixels := readCanaryRGBAFrame(t, videoPath, frame, frameBytes)
		cardSamples[fmt.Sprint(frame)] = countRGBAColor(pixels, 1280, int(card.Position[0]+640), int(card.Position[1]+360), 12, func(r, g, b byte) bool { return r > 130 && g < 100 && b < 100 })
		if cardSamples[fmt.Sprint(frame)] < 40 {
			t.Fatalf("fixed callout card has only %d photo pixels at frame %d: layer=%+v assets=%+v", cardSamples[fmt.Sprint(frame)], frame, card, compiled.Assets)
		}
	}
	startX, startY := projectMapPin(SemanticMapPin{Latitude: 0, Longitude: 0.2}, *compiledCameraMove(t, raw), compiled.Plan.CameraSamples[0].Camera, 1280, 720)
	endX, endY := projectMapPin(SemanticMapPin{Latitude: 0, Longitude: 0.2}, *compiledCameraMove(t, raw), compiled.Plan.CameraSamples[59].Camera, 1280, 720)
	if math.Hypot(endX-startX, endY-startY) < 12 {
		t.Fatalf("canary camera moved the pin by only %.2f px", math.Hypot(endX-startX, endY-startY))
	}
	mapMove := compiledCameraMove(t, raw)
	pin := SemanticMapPin{Latitude: 0, Longitude: 0.2}
	frame30X, frame30Y := projectMapPin(pin, *mapMove, compiled.Plan.CameraSamples[30].Camera, 1280, 720)
	frame59X, frame59Y := projectMapPin(pin, *mapMove, compiled.Plan.CameraSamples[59].Camera, 1280, 720)
	if math.Hypot(frame59X-frame30X, frame59Y-frame30Y) < 12 {
		t.Fatalf("camera-sampled leader anchor did not move at least 12px: frame30=(%.1f,%.1f), frame59=(%.1f,%.1f)", frame30X, frame30Y, frame59X, frame59Y)
	}
	// The native pin must sit under the camera-projected endpoint, not at the
	// unprojected canvas offset. Count the contract ring colour; the white core
	// is indistinguishable from a light basemap.
	pinSamples := make(map[string]int)
	pinProjected := make(map[string][]float64)
	for _, frame := range []int64{30, 45, 59} {
		pixels := readCanaryRGBAFrame(t, videoPath, frame, frameBytes)
		if destination := os.Getenv("CHRONON_MAP_CALLOUT_EVIDENCE_DIR"); destination != "" {
			if err := os.MkdirAll(destination, 0o755); err != nil {
				t.Fatal(err)
			}
			writeCanaryDebugPNG(t, pixels, 1280, 720, filepath.Join(destination, fmt.Sprintf("debug-frame-%02d.png", frame)))
		}
		projectedX, projectedY := projectMapPin(pin, *mapMove, compiled.Plan.CameraSamples[frame].Camera, 1280, 720)
		pinProjected[fmt.Sprint(frame)] = []float64{projectedX, projectedY}
		pinSamples[fmt.Sprint(frame)] = countRGBAColor(pixels, 1280, int(projectedX), int(projectedY), 14, func(r, g, b byte) bool {
			return r > 35 && int(r) > int(g)+15 && int(r) > int(b)+15
		})
		if pinSamples[fmt.Sprint(frame)] < 20 {
			redCount, redBounds := canaryColorBounds(pixels, 1280, 720, func(r, g, b byte) bool {
				return r > 35 && int(r) > int(g)+15 && int(r) > int(b)+15
			})
			basemapCount, _ := canaryColorBounds(pixels, 1280, 720, func(r, g, b byte) bool {
				return r < 45 && g >= 35 && g < 75 && b >= 65 && b < 115
			})
			t.Fatalf("camera-projected pin marker has only %d ring pixels at frame %d (projected %.1f,%.1f); whole-frame red pixels=%d bounds=%v basemap pixels=%d",
				pinSamples[fmt.Sprint(frame)], frame, projectedX, projectedY, redCount, redBounds, basemapCount)
		}
	}
	leaderPixels := make(map[string]int)
	for _, frame := range []int64{30, 45, 59} {
		pixels := readCanaryRGBAFrame(t, videoPath, frame, frameBytes)
		point := [2]float64{sampleTrack(leader.Animation.Tracks[0].Keyframes, frame) + 640, sampleTrack(leader.Animation.Tracks[1].Keyframes, frame) + 360}
		leaderPixels[fmt.Sprint(frame)] = countRGBAColor(pixels, 1280, int(point[0]), int(point[1]), 5, func(r, g, b byte) bool { return r > 180 && g > 170 && b > 150 })
		if leaderPixels[fmt.Sprint(frame)] == 0 {
			t.Fatalf("decoded leader has no visible pixel at its camera-sampled midpoint on frame %d (point %.1f,%.1f)", frame, point[0], point[1])
		}
	}
	timingPath := videoPath + ".timing.json"
	timingBytes, err := os.ReadFile(timingPath)
	if err != nil {
		t.Fatal(err)
	}
	var timing struct {
		FramesTotal int `json:"frames_total"`
		Job         struct {
			ExecutionDowngradeCount int `json:"execution_downgrade_count"`
			GPU                     struct {
				EffectiveBackend string `json:"effective_backend"`
				Submissions      int    `json:"gpu_submissions"`
			} `json:"gpu"`
		} `json:"job"`
	}
	if err := json.Unmarshal(timingBytes, &timing); err != nil {
		t.Fatal(err)
	}
	if timing.FramesTotal != 60 || timing.Job.GPU.EffectiveBackend != "vulkan" || timing.Job.GPU.Submissions <= 0 || timing.Job.ExecutionDowngradeCount != 0 {
		t.Fatalf("moving-map canary telemetry is not Vulkan-certified: %+v", timing)
	}
	if destination := os.Getenv("CHRONON_MAP_CALLOUT_EVIDENCE_DIR"); destination != "" {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "editorial-map-callout-plan.json"), planBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "editorial-map-callout.timing.json"), timingBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		report := map[string]any{"schema": "editorial_map_callout_vulkan.v1", "certification": "pass", "backend": timing.Job.GPU.EffectiveBackend, "gpu_submissions": timing.Job.GPU.Submissions, "execution_downgrade_count": timing.Job.ExecutionDowngradeCount, "expected_frames": 60, "actual_frames": timing.FramesTotal, "allowed_frame_tolerance": 0, "raw_rgba_bytes": info.Size(), "raw_rgba_sha256": hashCanaryFile(t, videoPath), "chronon_cli_sha256": hashCanaryFile(t, bin), "fixed_card_photo_pixels": cardSamples, "leader_anchor_pixels": leaderPixels, "camera_projected_pin_start": []float64{startX, startY}, "camera_projected_pin_end": []float64{endX, endY}, "camera_projected_pin_frame30": []float64{frame30X, frame30Y}, "camera_projected_pin_frame59": []float64{frame59X, frame59Y}, "pin_marker_pixels": pinSamples, "pin_projected_screen": pinProjected}
		reportBytes, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(destination, "report.json"), append(reportBytes, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAnimationGroupSequenceRenderCanary is the opt-in Vulkan proof for ED-25:
// one sequence_v1 group owns three image members, each with its own window, and
// the decoded frames are checked at every member's pre-entry, entrance gate,
// hold and post-exit boundary. The declared tolerance is the authored six-frame
// entrance window; the blank boundaries allow no drift.
func TestAnimationGroupSequenceRenderCanary(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := groupCanaryAssetsRoot(t)
	assetPath := filepath.Join(assetsRoot, "assets", "semantic", "member-a.png")
	assetHash := fixtureSHA256(t, assetPath)

	type sequenceMember struct {
		id                            string
		offsetMS, endMS               int64
		startFrame, endFrame, centerX int
	}
	members := []sequenceMember{
		{id: "sequence-a", offsetMS: 250, endMS: 1250, startFrame: 6, endFrame: 30, centerX: 160},
		{id: "sequence-b", offsetMS: 750, endMS: 1750, startFrame: 18, endFrame: 42, centerX: 320},
		{id: "sequence-c", offsetMS: 1250, endMS: 2000, startFrame: 30, endFrame: 48, centerX: 480},
	}
	const entranceFrames = 6
	items := make([]any, 0, len(members))
	groupMembers := make([]any, 0, len(members))
	for _, member := range members {
		items = append(items, map[string]any{
			"id": member.id, "scene_id": "scene-1", "kind": "image",
			"template_id": "IMAGE_OVERLAY", "preset_id": "image_focus_in",
			"start_ms": 0, "end_ms": 2500,
			"asset_refs": []any{map[string]any{
				"asset_id": "sequence-asset", "sha256": assetHash,
				"url": "assets/semantic/member-a.png", "media_type": "image/png",
			}},
			"params": map[string]any{"width": 120, "height": 90, "position_x": member.centerX - 320, "position_y": 0},
		})
		groupMembers = append(groupMembers, map[string]any{
			"item_id": member.id, "role": AnimationGroupRoleImage,
			"offset_ms": member.offsetMS, "end_offset_ms": member.endMS,
			"motion_id":     "image_focus_reveal",
			"motion_params": map[string]any{"enter_frames": entranceFrames},
		})
	}
	plan := map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1",
		"plan_id":        "sequence-group-canary", "video_id": "sequence-group-canary",
		"width": 640, "height": 360, "fps_num": 24, "fps_den": 1, "duration_ms": 2500,
		"background": map[string]any{"kind": "color", "color": []any{0.04, 0.05, 0.07, 1}},
		"items":      items,
		"animation_groups": []any{map[string]any{
			"id": "sequence-group", "start_ms": 0, "end_ms": 2000,
			"choreography_id": AnimationGroupChoreographySequenceV1,
			"members":         groupMembers,
		}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile sequence_v1 canary: %v", err)
	}
	for _, member := range members {
		var layer *Layer
		for index := range compiled.Plan.Layers {
			candidate := &compiled.Plan.Layers[index]
			if candidate.Type == "image" && (candidate.ID == member.id || strings.HasPrefix(candidate.ID, member.id+":")) {
				layer = candidate
				break
			}
		}
		if layer == nil {
			t.Fatalf("sequence member %q has no image layer: %+v", member.id, compiled.Plan.Layers)
		}
		if layer.StartFrame != int64(member.startFrame) || layer.StartFrame+layer.DurationFrames != int64(member.endFrame) {
			t.Fatalf("sequence member %q window = [%d,%d), want [%d,%d)", member.id,
				layer.StartFrame, layer.StartFrame+layer.DurationFrames, member.startFrame, member.endFrame)
		}
	}
	planBytes, err := json.Marshal(compiled.Plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "sequence-group-plan.json")
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(t.TempDir(), "sequence-group-canary.rgba")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, bin, "render", "--plan", planPath, "--assets-root", assetsRoot,
		"--backend", "vulkan", "--video-sink", "raw", "--hardware", "none",
		"--gpu-hot-path-mode", "require_gpu_native", "-o", videoPath)
	command.Dir = assetsRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Chronon sequence_v1 Vulkan render failed: %v\n%s", err, tailBytes(output))
	}
	const frameBytes = int64(640 * 360 * 4)
	info, err := os.Stat(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := frameBytes * 60; info.Size() != want {
		t.Fatalf("sequence_v1 raw bytes=%d, want %d (60 RGBA frames)", info.Size(), want)
	}
	const visibilityThreshold = 40
	visibility := make(map[string]map[string]int, len(members))
	tolerance := make(map[string]int, len(members))
	for _, member := range members {
		box := [4]int{member.centerX - 60, member.centerX + 60, 135, 225}
		preEntry := countCanaryImagePixels(t, videoPath, int64(member.startFrame-1), frameBytes, box)
		if preEntry > 8 {
			t.Fatalf("sequence member %q has %d pixels before its entrance at frame %d", member.id, preEntry, member.startFrame-1)
		}
		entry := countCanaryImagePixels(t, videoPath, int64(member.startFrame+entranceFrames), frameBytes, box)
		if entry < visibilityThreshold {
			t.Fatalf("sequence member %q has only %d pixels at its entrance gate frame %d", member.id, entry, member.startFrame+entranceFrames)
		}
		holdFrame := int64((member.startFrame + member.endFrame) / 2)
		hold := countCanaryImagePixels(t, videoPath, holdFrame, frameBytes, box)
		if hold < visibilityThreshold {
			t.Fatalf("sequence member %q has only %d pixels at its hold frame %d", member.id, hold, holdFrame)
		}
		postExit := countCanaryImagePixels(t, videoPath, int64(member.endFrame), frameBytes, box)
		if postExit > 8 {
			t.Fatalf("sequence member %q has %d pixels after its exit at frame %d", member.id, postExit, member.endFrame)
		}
		visibility[member.id] = map[string]int{
			"pre_entry": preEntry, "entry_gate": entry, "hold": hold, "post_exit": postExit,
		}
		tolerance[member.id] = entranceFrames
	}
	timingPath := videoPath + ".timing.json"
	timingBytes, err := os.ReadFile(timingPath)
	if err != nil {
		t.Fatalf("read sequence canary timing sidecar: %v", err)
	}
	var timing struct {
		FramesTotal int `json:"frames_total"`
		Job         struct {
			ExecutionDowngradeCount int `json:"execution_downgrade_count"`
			GPU                     struct {
				EffectiveBackend string `json:"effective_backend"`
				Submissions      int    `json:"gpu_submissions"`
			} `json:"gpu"`
		} `json:"job"`
	}
	if err := json.Unmarshal(timingBytes, &timing); err != nil {
		t.Fatalf("decode sequence canary timing sidecar: %v", err)
	}
	if timing.FramesTotal != 60 || timing.Job.GPU.EffectiveBackend != "vulkan" ||
		timing.Job.GPU.Submissions <= 0 || timing.Job.ExecutionDowngradeCount != 0 {
		t.Fatalf("sequence canary telemetry is not GPU-certified: %+v", timing)
	}
	destination := os.Getenv("CHRONON_SEQUENCE_EVIDENCE_DIR")
	if destination == "" {
		return
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "sequence-group-plan.json"), planBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "sequence-group.timing.json"), timingBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{
		"schema": "editorial_sequence_render_canary.v1", "certification": "pass",
		"choreography": AnimationGroupChoreographySequenceV1,
		"backend":      timing.Job.GPU.EffectiveBackend, "gpu_submissions": timing.Job.GPU.Submissions,
		"execution_downgrade_count": timing.Job.ExecutionDowngradeCount,
		"expected_frames":           60, "actual_frames": timing.FramesTotal,
		"canvas":         map[string]int{"width": 640, "height": 360, "fps": 24},
		"raw_rgba_bytes": info.Size(), "raw_rgba_sha256": hashCanaryFile(t, videoPath),
		"chronon_cli_sha256":              hashCanaryFile(t, bin),
		"plan_sha256":                     fmt.Sprintf("%x", sha256.Sum256(planBytes)),
		"visibility_threshold_pixels":     visibilityThreshold,
		"entrance_window_frames":          entranceFrames,
		"allowed_frame_tolerance":         tolerance,
		"member_visibility_pixels":        visibility,
		"member_windows":                  [][2]int64{{6, 30}, {18, 42}, {30, 48}},
		"blank_boundaries_allowed_pixels": 8,
	}
	reportBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "report.json"), append(reportBytes, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeCanaryDebugPNG(t *testing.T, pixels []byte, width, height int, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 4
			img.SetRGBA(x, y, color.RGBA{R: pixels[i], G: pixels[i+1], B: pixels[i+2], A: pixels[i+3]})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func canaryColorBounds(pixels []byte, width, height int, match func(byte, byte, byte) bool) (int, [4]int) {
	count := 0
	bounds := [4]int{width, height, -1, -1}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			i := (y*width + x) * 4
			if !match(pixels[i], pixels[i+1], pixels[i+2]) {
				continue
			}
			count++
			bounds[0] = min(bounds[0], x)
			bounds[1] = min(bounds[1], y)
			bounds[2] = max(bounds[2], x)
			bounds[3] = max(bounds[3], y)
		}
	}
	return count, bounds
}

func countCanaryImagePixels(t *testing.T, path string, frame, frameBytes int64, box [4]int) int {
	t.Helper()
	pixels := readCanaryRGBAFrame(t, path, frame, frameBytes)
	count := 0
	for y := box[2]; y < box[3]; y++ {
		for x := box[0]; x < box[1]; x++ {
			i := (y*640 + x) * 4
			if pixels[i] > 120 && pixels[i+1] < 90 && pixels[i+2] < 90 {
				count++
			}
		}
	}
	return count
}

func readCanaryRGBAFrame(t *testing.T, path string, frame, frameBytes int64) []byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Seek(frame*frameBytes, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	pixels := make([]byte, frameBytes)
	if _, err := io.ReadFull(file, pixels); err != nil {
		t.Fatal(err)
	}
	return pixels
}

func countRGBAColor(pixels []byte, width, centerX, centerY, radius int, match func(byte, byte, byte) bool) int {
	count := 0
	for y := max(0, centerY-radius); y < min(720, centerY+radius); y++ {
		for x := max(0, centerX-radius); x < min(width, centerX+radius); x++ {
			i := (y*width + x) * 4
			if match(pixels[i], pixels[i+1], pixels[i+2]) {
				count++
			}
		}
	}
	return count
}

func sampleTrack(keys []AnimationKeyframe, frame int64) float64 {
	if len(keys) == 0 {
		return 0
	}
	if frame <= keys[0].Frame {
		return keys[0].Value.(float64)
	}
	for index := 1; index < len(keys); index++ {
		if frame <= keys[index].Frame {
			left, right := keys[index-1], keys[index]
			fraction := float64(frame-left.Frame) / float64(right.Frame-left.Frame)
			return left.Value.(float64) + (right.Value.(float64)-left.Value.(float64))*fraction
		}
	}
	return keys[len(keys)-1].Value.(float64)
}

func compiledCameraMove(t *testing.T, raw []byte) *SemanticMapCameraMove {
	t.Helper()
	var plan semanticPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) == 0 || plan.Items[0].Map == nil || plan.Items[0].Map.CameraMove == nil {
		t.Fatal("canary plan has no camera move")
	}
	return plan.Items[0].Map.CameraMove
}

func countCanaryForeground(t *testing.T, path string, frame, frameBytes int64, x0, x1, y0, y1 int) int {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Seek(frame*frameBytes, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	pixels := make([]byte, frameBytes)
	if _, err := io.ReadFull(file, pixels); err != nil {
		t.Fatal(err)
	}
	changed := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*640 + x) * 4
			if absByteDelta(pixels[i], 10) > 18 || absByteDelta(pixels[i+1], 13) > 18 || absByteDelta(pixels[i+2], 18) > 18 {
				changed++
			}
		}
	}
	return changed
}

func writeCanaryDebugFrames(t *testing.T, videoPath, destination string, frameBytes int64, frames ...int64) {
	t.Helper()
	if destination == "" {
		return
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(videoPath)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	for _, frame := range frames {
		if _, err := input.Seek(frame*frameBytes, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		pixels := make([]byte, frameBytes)
		if _, err := io.ReadFull(input, pixels); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(destination, fmt.Sprintf("debug-frame-%02d.rgba", frame))
		if err := os.WriteFile(path, pixels, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// canaryFrameRegionChanges reads one frame and counts pixels whose RGB moved
// far enough from the neutral backdrop inside the band centered on centerY.
// Visible and blank differ only in the threshold they assert; keeping the read
// and the scan in one place stops the two copies from sampling different
// windows while still claiming to test the same frame.
func canaryFrameRegionChanges(t *testing.T, path string, frame, frameBytes int64, width, height, centerY int) int {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Seek(frame*frameBytes, io.SeekStart); err != nil {
		t.Fatalf("seek canary frame %d: %v", frame, err)
	}
	frameData := make([]byte, frameBytes)
	if _, err := io.ReadFull(file, frameData); err != nil {
		t.Fatalf("read canary frame %d: %v", frame, err)
	}
	changed := 0
	for y := max(0, centerY-48); y < min(height, centerY+48); y++ {
		for x := width / 8; x < width*7/8; x++ {
			i := (y*width + x) * 4
			if absByteDelta(frameData[i], 10) > 18 || absByteDelta(frameData[i+1], 13) > 18 || absByteDelta(frameData[i+2], 18) > 18 {
				changed++
			}
		}
	}
	return changed
}

func assertCanaryFrameRegionVisible(t *testing.T, path string, frame, frameBytes int64, width, height, centerY int) int {
	t.Helper()
	changed := canaryFrameRegionChanges(t, path, frame, frameBytes, width, height, centerY)
	if changed < 32 {
		t.Fatalf("canary frame %d region centered at y=%d contains only %d foreground pixels", frame, centerY, changed)
	}
	return changed
}

func assertCanaryFrameRegionBlank(t *testing.T, path string, frame, frameBytes int64, width, height, centerY int) int {
	t.Helper()
	changed := canaryFrameRegionChanges(t, path, frame, frameBytes, width, height, centerY)
	if changed > 8 {
		t.Fatalf("canary frame %d region centered at y=%d contains %d foreground pixels after its expected hold/end", frame, centerY, changed)
	}
	return changed
}

func absByteDelta(left, right byte) int {
	if left > right {
		return int(left - right)
	}
	return int(right - left)
}

func writeCanaryEvidence(t *testing.T, bin, planPath, rawPath, sidecarPath string, rawBytes int64,
	visiblePixels map[int64]int, blankPixels map[string]int, frameCount int, backend string, submissions int) {
	t.Helper()
	destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR")
	if destination == "" {
		return
	}
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatalf("create canary evidence directory: %v", err)
	}
	planBytes, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	sidecarBytes, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "progressive-summary-plan.json"), planBytes, 0o644); err != nil {
		t.Fatalf("write canary plan evidence: %v", err)
	}
	if err := os.WriteFile(filepath.Join(destination, "progressive-summary.timing.json"), sidecarBytes, 0o644); err != nil {
		t.Fatalf("write canary telemetry evidence: %v", err)
	}
	_, sourcePath, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve canary source path")
	}
	commit, _ := exec.Command("git", "rev-parse", "HEAD").Output()
	cliSHA := os.Getenv("CHRONON_BUILD_SHA256")
	if cliSHA == "" {
		cliSHA = hashCanaryFile(t, bin)
	}
	report := map[string]any{
		"schema":                               "editorial_composition_render_canary.v1",
		"certification":                        "pass",
		"source_commit":                        strings.TrimSpace(string(commit)),
		"renderinggen_source_sha256":           hashCanaryFile(t, sourcePath),
		"chronon_cli_sha256":                   cliSHA,
		"plan_sha256":                          fmt.Sprintf("%x", sha256.Sum256(planBytes)),
		"raw_rgba_sha256":                      hashCanaryFile(t, rawPath),
		"backend":                              backend,
		"gpu_submissions":                      submissions,
		"execution_downgrade_count":            0,
		"canvas":                               map[string]int{"width": 640, "height": 360, "fps": 24},
		"expected_frames":                      60,
		"actual_frames":                        frameCount,
		"allowed_frame_tolerance":              0,
		"raw_rgba_bytes":                       rawBytes,
		"background_rgba":                      []int{10, 13, 18, 255},
		"visibility_samples_foreground_pixels": visiblePixels,
		"blank_boundary_foreground_pixels":     blankPixels,
		"visibility_threshold_pixels":          32,
		"visibility_sample_frames":             []int{20, 35, 41},
		"blank_boundary_frames":                []int{11, 20, 29, 42, 45},
	}
	reportBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "report.json"), append(reportBytes, '\n'), 0o644); err != nil {
		t.Fatalf("write canary evidence report: %v", err)
	}
}

func hashCanaryFile(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open canary evidence input %s: %v", path, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.CopyBuffer(hash, file, make([]byte, 1024*1024)); err != nil {
		t.Fatalf("hash canary evidence input %s: %v", path, err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}
