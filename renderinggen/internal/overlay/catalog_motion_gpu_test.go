package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// TestEveryPresentationMotionExecutesOnTheStrictGPU compiles every presentation
// motion through the semantic contract and renders it through the strict
// Vulkan/NVENC-native lane. The native encoder is required: a raw host-frame
// sink cannot prove GPU-native surface handoff.
func TestEveryPresentationMotionExecutesOnTheStrictGPU(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := certificationAssetsRoot(t)
	type certifiedMotion struct {
		FamilyID string `json:"family_id"`
		MotionID string `json:"motion_id"`
		File     string `json:"file"`
		SHA256   string `json:"sha256"`
		Bytes    int64  `json:"bytes"`
		Codec    string `json:"codec"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
		Frames   int    `json:"frames"`
	}
	outputRoot := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_OUTPUT_DIR"))
	if outputRoot == "" {
		outputRoot = t.TempDir()
	} else if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		t.Fatalf("create persistent GPU certification output directory: %v", err)
	}
	outputRoot, err := filepath.Abs(outputRoot)
	if err != nil {
		t.Fatalf("resolve GPU certification output directory: %v", err)
	}
	certified := make([]certifiedMotion, 0, 70)

	for _, familyID := range motion.Registry.PresentationFamilyIDs() {
		for _, id := range motion.Registry.PresentationMotionIDs(familyID) {
			if !t.Run(id, func(t *testing.T) {
				plugin, err := motion.Registry.Resolve(id)
				if err != nil {
					t.Fatal(err)
				}
				definition := plugin.(motion.DeclarativePlugin).Definition
				item := map[string]any{
					"id": "presentation-" + id, "template_id": definition.SupportedTemplate,
					"preset_id": PhraseDefaultPresetID, "motion_id": id,
					"text": "2026 59.99", "start_ms": 0, "end_ms": 2000,
				}
				switch familyID {
				case "metric_v1", "metric_didone_v1", "metric_typewriter_v1":
					item["kind"] = string(KindMetricStat)
				case "date_v1", "date_didone_v1", "date_typewriter_v1":
					item["kind"] = string(KindTimelineDate)
				case "entity_card_v1":
					item["kind"] = string(KindEntityCard)
					item["entity_id"] = "entity:gpu-certification"
					item["duration_ms"] = 2000
				}
				raw, err := json.Marshal(map[string]any{
					"schema_version": SemanticSchema, "plan_id": "presentation-gpu-" + id,
					"video_id": "presentation-gpu-certification", "width": 1280, "height": 720,
					"fps_num": 24, "fps_den": 1,
					"background": map[string]any{"kind": "color", "color": []float64{0.08, 0.08, 0.08, 1}},
					"items":      []any{item},
				})
				if err != nil {
					t.Fatal(err)
				}
				compiled, err := CompileSemantic(raw)
				if err != nil {
					t.Fatalf("compile motion_id %s: %v", id, err)
				}
				outDir := t.TempDir()
				videoPath := filepath.Join(outputRoot, id+".mp4")
				if _, err := os.Stat(videoPath); err == nil {
					t.Fatalf("refusing to overwrite existing certified output %s", videoPath)
				} else if !os.IsNotExist(err) {
					t.Fatalf("check certification output path %s: %v", videoPath, err)
				}
				compiled.Plan.Output.Path = videoPath
				planBytes, err := json.MarshalIndent(compiled.Plan, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				planPath := filepath.Join(outDir, "plan.json")
				if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				preparedBytes, err := json.MarshalIndent(compiled.Prepared, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				preparedPath := filepath.Join(outDir, "prepared.json")
				if err := os.WriteFile(preparedPath, preparedBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				cmd := exec.CommandContext(ctx, bin, "render", "--plan", planPath, "--prepared-package", preparedPath,
					"--assets-root", assetsRoot, "--backend", "vulkan", "--hardware", "nvenc", "--encoder-backend", "native",
					"--gpu-hot-path-mode", "require_gpu_native", "--encode-preset", "p1", "--rate-control", "qp", "--qp", "23", "-o", videoPath)
				cmd.Dir = assetsRoot
				output, renderErr := cmd.CombinedOutput()
				cancel()
				if renderErr != nil {
					t.Fatalf("strict Vulkan/GPU-native render rejected %s: %v\n%s", id, renderErr, string(output))
				}
				info, err := os.Stat(videoPath)
				if err != nil {
					t.Fatalf("strict GPU render of %s succeeded without an output: %v", id, err)
				}
				if info.Size() == 0 {
					t.Fatalf("strict GPU render of %s produced an empty MP4", id)
				}
				probeOutput, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
					"-count_frames", "-show_entries", "stream=codec_name,width,height,nb_read_frames", "-of", "json", videoPath).Output()
				if err != nil {
					t.Fatalf("ffprobe strict GPU output for %s: %v", id, err)
				}
				var probe struct {
					Streams []struct {
						CodecName     string `json:"codec_name"`
						Width         int    `json:"width"`
						Height        int    `json:"height"`
						FramesDecoded string `json:"nb_read_frames"`
					} `json:"streams"`
				}
				if err := json.Unmarshal(probeOutput, &probe); err != nil {
					t.Fatalf("parse ffprobe output for %s: %v", id, err)
				}
				if len(probe.Streams) != 1 {
					t.Fatalf("strict GPU output for %s has %d video streams, want 1", id, len(probe.Streams))
				}
				stream := probe.Streams[0]
				frames, err := strconv.Atoi(strings.TrimSpace(stream.FramesDecoded))
				if err != nil {
					t.Fatalf("parse decoded frame count %q for %s: %v", stream.FramesDecoded, id, err)
				}
				if stream.CodecName != "h264" || stream.Width != 1280 || stream.Height != 720 || frames != 48 {
					t.Fatalf("strict GPU output for %s: codec=%s size=%dx%d frames=%d; want h264 1280x720 48 frames",
						id, stream.CodecName, stream.Width, stream.Height, frames)
				}
				if err := verifyCatalogMotionOutput(videoPath, 1280, 720, true, 48); err != nil {
					t.Fatalf("verify presentation GPU output %s: %v", id, err)
				}
				file, err := os.Open(videoPath)
				if err != nil {
					t.Fatalf("open certified output %s: %v", videoPath, err)
				}
				hasher := sha256.New()
				if _, err := io.Copy(hasher, file); err != nil {
					_ = file.Close()
					t.Fatalf("hash certified output %s: %v", videoPath, err)
				}
				if err := file.Close(); err != nil {
					t.Fatalf("close certified output %s: %v", videoPath, err)
				}
				certified = append(certified, certifiedMotion{
					FamilyID: familyID, MotionID: id, File: filepath.Base(videoPath),
					SHA256: hex.EncodeToString(hasher.Sum(nil)), Bytes: info.Size(),
					Codec: stream.CodecName, Width: stream.Width, Height: stream.Height, Frames: frames,
				})
			}) {
				t.Fatalf("presentation GPU certification stopped at %s; remaining presets were not run", id)
			}
		}
	}
	if len(certified) != 70 {
		t.Fatalf("GPU certification produced %d verified outputs, want 70", len(certified))
	}
	manifest := struct {
		SchemaVersion string            `json:"schema_version"`
		Backend       string            `json:"backend"`
		GPUHotPath    string            `json:"gpu_hot_path_mode"`
		Encoder       string            `json:"encoder"`
		OutputDir     string            `json:"output_dir"`
		Motions       []certifiedMotion `json:"motions"`
	}{
		SchemaVersion: "renderinggen.presentation-gpu-certification.v1",
		Backend:       "vulkan", GPUHotPath: "require_gpu_native", Encoder: "nvenc-native",
		OutputDir: outputRoot, Motions: certified,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("serialize GPU certification manifest: %v", err)
	}
	manifestBytes = append(manifestBytes, 10)
	manifestPath := filepath.Join(outputRoot, "presentation_gpu_certification_manifest.json")
	if err := os.WriteFile(manifestPath, manifestBytes, 0o644); err != nil {
		t.Fatalf("write GPU certification manifest %s: %v", manifestPath, err)
	}
}

// TestEveryCallableCatalogMotionExecutesOnTheStrictGPU compiles the phrase and
// image inventories, then renders them through the strict Vulkan/NVENC lane.
// CHRONON_BIN keeps this real-engine check opt-in for normal unit-test runs.
func TestEveryCallableCatalogMotionExecutesOnTheStrictGPU(t *testing.T) {
	bin := chrononBinFor(t)
	assetsRoot := certificationAssetsRoot(t)
	outputRoot := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_OUTPUT_DIR"))
	preserveInputs := outputRoot != ""
	if preserveInputs {
		if err := os.MkdirAll(outputRoot, 0o755); err != nil {
			t.Fatalf("create persistent GPU test output directory: %v", err)
		}
	}
	imageBytes := motionCanaryJPEG(t, color.RGBA{R: 32, G: 160, B: 220, A: 255})
	if err := os.MkdirAll(filepath.Join(assetsRoot, "assets", "semantic"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsRoot, "assets", "semantic", certificationAssetID+".jpg"), imageBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	imageDigest := sha256.Sum256(imageBytes)
	imageSHA := hex.EncodeToString(imageDigest[:])
	stackAssetPath := filepath.Join(assetsRoot, "assets", "semantic", "certification_image_back.jpg")
	stackImageBytes := motionCanaryJPEG(t, color.RGBA{R: 210, G: 95, B: 45, A: 255})
	stackImageDigest := sha256.Sum256(stackImageBytes)
	stackImageSHA := hex.EncodeToString(stackImageDigest[:])

	var items []map[string]any
	entityCaptionIDs := motion.Registry.SelectableCategoryMotionIDs("entity_caption_v1")
	trumpEntityCaptionIDs := motion.Registry.SelectableCategoryMotionIDs("trump_entity_text_v1")
	entityPresentationIDs := motion.Registry.PresentationMotionIDs("entity_card_v1")
	entityCaptionStart := 0
	captionMotionIDs := append([]string(nil), entityCaptionIDs...)
	captionMotionIDs = append(captionMotionIDs, trumpEntityCaptionIDs...)
	captionMotionIDs = append(captionMotionIDs, entityPresentationIDs...)
	for i, id := range captionMotionIDs {
		item := map[string]any{
			"id": fmt.Sprintf("entity-caption-%03d", i), "kind": string(KindEntityCard), "template_id": "PERSON",
			"preset_id": PhraseDefaultPresetID, "image_preset_id": "image_scale_in",
			"caption_motion_id": id,
			"entity_caption":    "GPU ENTITY CAPTION CANARY", "text": "GPU ENTITY CAPTION CANARY",
			"entity_id": "entity:gpu-caption-canary", "start_ms": 0, "end_ms": 2000, "duration_ms": 2000,
			"asset_refs": []map[string]any{{"asset_id": certificationAssetID, "sha256": imageSHA,
				"url": "assets/semantic/" + certificationAssetID + ".jpg", "media_type": "image/jpeg"}},
		}
		items = append(items, item)
	}
	entityCaptionCount := len(items)
	phraseStart := entityCaptionCount
	// The phrase gallery is DERIVED from the canonical registry: every active,
	// selectable motion the shared short/long classifier admits is rendered.
	// A manual category list would silently omit new families (and previously
	// omitted typewriter_phrase_v1 and web_phrase_v1).
	phraseIDs := phraseCertificationMotionIDs(t)
	t.Logf("phrase certification inventory: %d motions", len(phraseIDs))
	phraseShortText := "MOTION CATALOG GPU CANARY"
	phraseLongText := "MOTION CATALOG GPU CERTIFICATION CANARY PHRASE"
	for i, id := range phraseIDs {
		plugin, err := motion.Registry.Resolve(id)
		if err != nil {
			t.Fatalf("resolve phrase motion %q: %v", id, err)
		}
		declarative, ok := plugin.(motion.DeclarativePlugin)
		if !ok {
			t.Fatalf("phrase motion %q is not declarative", id)
		}
		definition := declarative.Definition
		text := phraseShortText
		if motion.ClassifyPhraseMotion(&definition) == motion.PhraseMotionLong {
			text = phraseLongText
		}
		// The documentary marker motion needs its canonical target spans; the
		// generic canary has none and would fall back to whole-line emphasis.
		if id == "doc_08_mixed_font_emphasis" {
			text = "Le sentenze definitive vanno separate dalle indagini ancora aperte."
		}
		enterFrames := definition.Enter
		if enterFrames <= 0 {
			enterFrames = 24
		}
		// The fixture must fit the catalog contract: a motion whose declared
		// minimum or entrance exceeds the default 2 s card would be rejected by
		// the very admission gate this gallery certifies.
		frames := int64(48)
		if definition.DurationBounds != nil && definition.DurationBounds.MinimumFrames > frames {
			frames = definition.DurationBounds.MinimumFrames
		}
		if int64(enterFrames+12) > frames {
			frames = int64(enterFrames + 12)
		}
		// Keep the duration a half-second multiple so end_ms is exact and the
		// engine cannot round the expected frame count.
		frames = ((frames + 11) / 12) * 12
		endMS := int(frames * 1000 / 24)
		items = append(items, map[string]any{
			"id": fmt.Sprintf("phrase-%03d", i), "kind": "important_phrase", "template_id": "IMPORTANT_PHRASE",
			"motion_id": id, "preset_id": PhraseDefaultPresetID,
			"motion_params": map[string]any{"enter_frames": enterFrames},
			"text":          text, "start_ms": 0, "end_ms": endMS,
		})
	}
	imageCategories := []string{"image_premium_v1", "editorial_image_v1", "image_25d_clean_v1", "overlay_v3_image", "web", "web_rect_v1", "paint_v1", "light_leak_v1", "brush_v1"}
	imageIDs := make([]string, 0, 126)
	for _, cat := range imageCategories {
		imageIDs = append(imageIDs, motion.Registry.CategoryMotionIDs(cat)...)
	}
	if len(imageIDs) != 126 {
		t.Fatalf("image motion inventory has %d IDs, want 126", len(imageIDs))
	}
	for i, id := range imageIDs {
		item := map[string]any{
			"id": fmt.Sprintf("image-%02d", i), "kind": "image", "template_id": "IMAGE_OVERLAY",
			"preset_id": ImageMotionCorpusPresetID, "motion_id": id, "start_ms": 0, "end_ms": 2000,
			"entity_caption": "GPU motion canary",
			"asset_refs": []map[string]any{{
				"asset_id": certificationAssetID, "sha256": imageSHA,
				"url": "assets/semantic/" + certificationAssetID + ".jpg", "media_type": "image/jpeg",
			}},
		}
		if id == "image_stack_focus" {
			if err := os.WriteFile(stackAssetPath, stackImageBytes, 0o644); err != nil {
				t.Fatalf("materialize second stack image asset: %v", err)
			}
			item["motion_params"] = map[string]any{"active_layer_id": "front"}
			item["image_layers"] = []map[string]any{
				{"id": "back", "asset_id": certificationAssetID, "start_ms": 0, "end_ms": 2000, "preset_id": ImageMotionCorpusPresetID},
				{"id": "front", "asset_id": certificationAssetID, "start_ms": 0, "end_ms": 2000, "preset_id": ImageMotionCorpusPresetID},
			}
			item["asset_refs"] = append(item["asset_refs"].([]map[string]any), map[string]any{
				"asset_id": "certification_image_back", "sha256": stackImageSHA, "url": "assets/semantic/certification_image_back.jpg", "media_type": "image/jpeg",
			})
			item["image_layers"].([]map[string]any)[0]["asset_id"] = "certification_image_back"
			// A composited item owns its caption on the image layer, never on the
			// parent: the compiler rejects a parent entity_caption on image_layers,
			// so the harness must build the plan the contract actually accepts.
			delete(item, "entity_caption")
			item["image_layers"].([]map[string]any)[1]["caption"] = "GPU motion canary"
		}
		items = append(items, item)
	}
	familyFilter := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_FAMILY"))
	motionFilter := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_MOTION"))
	gpuHotPathMode := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_GPU_MODE"))
	if gpuHotPathMode == "" {
		gpuHotPathMode = "require_gpu_native"
	}
	backend := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_BACKEND"))
	if backend == "" {
		backend = "vulkan"
	}
	hardware := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_HARDWARE"))
	if hardware == "" {
		hardware = "nvenc"
	}
	encoderBackend := strings.TrimSpace(os.Getenv("RENDERINGGEN_GPU_CERT_ENCODER_BACKEND"))
	if encoderBackend == "" {
		encoderBackend = "native"
	}
	encodePreset := "p1"
	rateControl := "qp"
	rateValueFlag := "--qp"
	if hardware == "none" {
		encodePreset = "medium"
		rateControl = "crf"
		rateValueFlag = "--crf"
	}
	type motionResult struct {
		MotionID  string  `json:"motion_id"`
		Status    string  `json:"status"`
		DurationS float64 `json:"duration_seconds,omitempty"`
		Error     string  `json:"error,omitempty"`
	}
	var results []motionResult
	writeReport := func() {
		if !preserveInputs {
			return
		}
		report := struct {
			GeneratedAt    string         `json:"generated_at_utc"`
			Backend        string         `json:"backend"`
			Hardware       string         `json:"hardware_encoder"`
			EncoderBackend string         `json:"encoder_backend"`
			GPUHotPathMode string         `json:"gpu_hot_path_mode"`
			Motions        []motionResult `json:"motions"`
		}{time.Now().UTC().Format(time.RFC3339), backend, hardware, encoderBackend, gpuHotPathMode, results}
		data, marshalErr := json.MarshalIndent(report, "", "  ")
		if marshalErr == nil {
			_ = os.WriteFile(filepath.Join(outputRoot, "motion-runtime-report.json"), data, 0o644)
		}
	}
	switch familyFilter {
	case "":
	case "phrase":
		items = items[phraseStart : phraseStart+len(phraseIDs)]
	case "image":
		items = items[entityCaptionCount+len(phraseIDs):]
	case "editorial_image":
		start := entityCaptionCount + len(phraseIDs) + 21
		items = items[start : start+14]
	case "image_25d":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14
		items = items[start : start+8]
	case "overlay_v3_image":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8
		items = items[start : start+10]
	case "web":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8 + 10
		items = items[start : start+14]
	case "web_rect":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8 + 10 + 14
		items = items[start : start+12]
	case "paint":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8 + 10 + 14 + 12
		items = items[start : start+12]
	case "light_leak":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8 + 10 + 14 + 12 + 12
		items = items[start : start+12]
	case "brush":
		start := entityCaptionCount + len(phraseIDs) + 21 + 14 + 8 + 10 + 14 + 12 + 12 + 12
		items = items[start : start+23]
	case "text_3d":
		items = filterCatalogMotionItems(items[phraseStart:phraseStart+len(phraseIDs)], motion.Registry.CategoryMotionIDs("text_3d_v1"))
	case "short_phrase_style":
		items = filterCatalogMotionItems(items[phraseStart:phraseStart+len(phraseIDs)], motion.Registry.ShortPhraseStyleIDs())
	case "entity_caption":
		items = items[entityCaptionStart:entityCaptionCount]
	default:
		t.Fatalf("RENDERINGGEN_GPU_CERT_FAMILY=%q, want phrase, image, editorial_image, image_25d, overlay_v3_image, web, web_rect, paint, light_leak, brush, text_3d, short_phrase_style or entity_caption", familyFilter)
	}
	if motionFilter != "" {
		// Comma-separated batch form (session-proof reruns): each listed ID
		// must match exactly one motion; order is preserved.
		wanted := strings.Split(motionFilter, ",")
		byID := make(map[string]map[string]any, len(items))
		for _, item := range items {
			if id, ok := item["motion_id"].(string); ok && id != "" {
				byID[id] = item
			}
			if id, ok := item["caption_motion_id"].(string); ok && id != "" {
				byID[id] = item
			}
		}
		filtered := make([]map[string]any, 0, len(wanted))
		for _, id := range wanted {
			id = strings.TrimSpace(id)
			item, ok := byID[id]
			if !ok {
				t.Fatalf("RENDERINGGEN_GPU_CERT_MOTION=%q matched no motion for %q", motionFilter, id)
			}
			filtered = append(filtered, item)
		}
		items = filtered
		if items[0]["kind"] == "image" {
			phraseIDs = nil
		}
	}

	// Render each motion in isolation so one unsupported track cannot take down
	// unrelated motions in the same Vulkan device submission. Image motions use
	// one real image per graph, matching the production image overlay request.
	for start := 0; start < len(items); {
		batchSize := 1
		end := start + batchSize
		if end > len(items) {
			end = len(items)
		}
		batchItems := items[start:end]
		ids := make([]string, len(batchItems))
		for i, item := range batchItems {
			if id, ok := item["motion_id"].(string); ok && id != "" {
				ids[i] = id
			} else {
				ids[i] = item["caption_motion_id"].(string)
			}
		}
		canvasWidth, canvasHeight := 1280, 720
		if backend == "software" {
			canvasWidth, canvasHeight = 640, 360
		}
		planDocument := map[string]any{
			"schema_version": "renderinggen.overlay-plan.v1",
			"plan_id":        fmt.Sprintf("catalog-motions-gpu-%03d", start/batchSize),
			"video_id":       "motion-catalog-canary", "width": canvasWidth, "height": canvasHeight, "fps_num": 24, "fps_den": 1,
			"items": batchItems,
		}
		backgroundColor := []float64{0.08, 0.08, 0.08, 1}
		if ids[0] == "doc_08_mixed_font_emphasis" {
			backgroundColor = []float64{1, 1, 1, 1}
		}
		planDocument["background"] = map[string]any{"kind": "color", "color": backgroundColor}
		raw, err := json.Marshal(planDocument)
		if err != nil {
			t.Fatal(err)
		}
		compiled, err := CompileSemantic(raw)
		if err != nil {
			results = append(results, motionResult{MotionID: ids[0], Status: "compile_failed", Error: err.Error()})
			if preserveInputs {
				outDir := filepath.Join(outputRoot, "inputs", ids[0])
				_ = os.MkdirAll(outDir, 0o755)
				_ = os.WriteFile(filepath.Join(outDir, "compile-error.txt"), []byte(err.Error()+"\n"), 0o644)
			}
			writeReport()
			t.Errorf("compile catalog motion %v: %v", ids, err)
			start = end
			continue
		}
		if batchItems[0]["kind"] == "important_phrase" && len(compiled.Plan.Layers) < 2 {
			t.Fatalf("compiled %d layers for phrase motion %v, want background and phrase layer", len(compiled.Plan.Layers), ids)
		}
		if batchItems[0]["kind"] == "image" && len(compiled.Plan.Layers) < 2 {
			t.Fatalf("compiled %d layers for image motion %v, want background and rendered image layers", len(compiled.Plan.Layers), ids)
		}
		if batchItems[0]["kind"] == string(KindEntityCard) {
			captionLayerIndex := len(compiled.Plan.Layers) - 1
			captionLayer := compiled.Plan.Layers[captionLayerIndex]
			if captionLayerIndex < 1 || captionLayer.Type != "text" || !layerHasAnimation(captionLayer) {
				t.Fatalf("entity-caption motion %v did not compile image + animated caption layers: %+v", ids, compiled.Plan.Layers)
			}
		}
		outDir := t.TempDir()
		if preserveInputs {
			outDir = filepath.Join(outputRoot, "inputs", ids[0])
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				t.Fatalf("create persistent GPU input directory: %v", err)
			}
		}
		videoPath := filepath.Join(outDir, "catalog-motions.mp4")
		compiled.Plan.Output.Path = videoPath
		planBytes, err := json.MarshalIndent(compiled.Plan, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		planPath := filepath.Join(outDir, "plan.json")
		if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		preparedBytes, err := json.MarshalIndent(compiled.Prepared, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		preparedPath := filepath.Join(outDir, "prepared.json")
		if err := os.WriteFile(preparedPath, preparedBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		cmdTimeout := 3 * time.Minute
		if encoderBackend == "native" && isMultiAccentMotion(ids[0]) {
			cmdTimeout = 12 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
		renderStarted := time.Now()
		cmd := exec.CommandContext(ctx, bin, "render", "--plan", planPath, "--prepared-package", preparedPath,
			"--assets-root", assetsRoot, "--backend", backend, "--hardware", hardware, "--encoder-backend", encoderBackend,
			"--gpu-hot-path-mode", gpuHotPathMode, "--encode-preset", encodePreset, "--rate-control", rateControl, rateValueFlag, "23", "-o", videoPath)
		cmd.Dir = assetsRoot
		output, renderErr := cmd.CombinedOutput()
		cancel()
		duration := time.Since(renderStarted).Seconds()
		if preserveInputs {
			_ = os.WriteFile(filepath.Join(outDir, "render.log"), output, 0o644)
		}
		if renderErr != nil {
			errStr := renderErr.Error()
			if encoderBackend == "native" && isMultiAccentMotion(ids[0]) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				errStr = fmt.Sprintf("strict native render exceeded %s: %v", cmdTimeout, ctx.Err())
			}
			results = append(results, motionResult{MotionID: ids[0], Status: "render_failed", DurationS: duration, Error: errStr})
			writeReport()
			t.Errorf("strict GPU render rejected catalog motion %v: %v", ids, renderErr)
			start = end
			continue
		}
		if _, err := os.Stat(videoPath); err != nil {
			results = append(results, motionResult{MotionID: ids[0], Status: "output_missing", Error: err.Error()})
			writeReport()
			t.Errorf("strict GPU render of motion %v succeeded but output is missing: %v", ids, err)
			start = end
			continue
		}
		expectedFrames := 48
		if startMS, ok := batchItems[0]["start_ms"].(int); ok {
			if endMS, ok := batchItems[0]["end_ms"].(int); ok && endMS > startMS {
				expectedFrames = (endMS - startMS) * 24 / 1000
			}
		}
		if err := verifyCatalogMotionOutput(videoPath, canvasWidth, canvasHeight,
			backend == "vulkan" && hardware == "nvenc" && encoderBackend == "native" && gpuHotPathMode == "require_gpu_native", expectedFrames); err != nil {
			results = append(results, motionResult{MotionID: ids[0], Status: "verification_failed", DurationS: duration, Error: err.Error()})
			writeReport()
			t.Errorf("verify rendered catalog motion %v: %v", ids, err)
			start = end
			continue
		}
		results = append(results, motionResult{MotionID: ids[0], Status: "passed", DurationS: duration})
		writeReport()
		start = end
	}
}

// A successful process and an existing path are not certification: decode the
// whole video and prove that the strict run did not silently use CPU pixels.
func verifyCatalogMotionOutput(path string, width, height int, strict bool, wantFrames int) error {
	if wantFrames <= 0 {
		wantFrames = 48
	}
	probeBytes, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-count_frames", "-show_entries", "stream=codec_name,width,height,nb_read_frames", "-of", "json", path).Output()
	if err != nil {
		return fmt.Errorf("decode MP4 with ffprobe: %w", err)
	}
	var probe struct {
		Streams []struct {
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Frames string `json:"nb_read_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(probeBytes, &probe); err != nil {
		return fmt.Errorf("parse ffprobe output: %w", err)
	}
	if len(probe.Streams) != 1 {
		return fmt.Errorf("expected one video stream, got %d", len(probe.Streams))
	}
	stream := probe.Streams[0]
	if stream.Codec != "h264" || stream.Width != width || stream.Height != height || stream.Frames != strconv.Itoa(wantFrames) {
		return fmt.Errorf("output is %s %dx%d %s frames, want h264 %dx%d %d frames",
			stream.Codec, stream.Width, stream.Height, stream.Frames, width, height, wantFrames)
	}
	if !strict {
		return nil
	}
	sidecarBytes, err := os.ReadFile(path + ".timing.json")
	if err != nil {
		return fmt.Errorf("read strict GPU telemetry: %w", err)
	}
	var sidecar struct {
		Job struct {
			GPU map[string]json.RawMessage `json:"gpu"`
		} `json:"job"`
	}
	if err := json.Unmarshal(sidecarBytes, &sidecar); err != nil {
		return fmt.Errorf("parse strict GPU telemetry: %w", err)
	}
	for key, want := range map[string]string{"effective_backend": "vulkan", "encoder_backend": "nvenc"} {
		var got string
		if err := json.Unmarshal(sidecar.Job.GPU[key], &got); err != nil || got != want {
			return fmt.Errorf("GPU telemetry %s=%q, want %q (parse error: %v)", key, got, want, err)
		}
	}
	for key, want := range map[string]int64{
		"gpu_native_surface_frames": int64(wantFrames), "gpu_native_encode_frames": int64(wantFrames),
		"cpu_pixel_readback_bytes": 0, "gpu_readback_bytes": 0,
		"software_fallback_nodes": 0, "software_encode_frames": 0,
		"encoder_staging_copy_bytes": 0,
	} {
		var got int64
		if err := json.Unmarshal(sidecar.Job.GPU[key], &got); err != nil || got != want {
			return fmt.Errorf("GPU telemetry %s=%d, want %d (parse error: %v)", key, got, want, err)
		}
	}
	return nil
}

func motionCanaryJPEG(t *testing.T, base color.RGBA) []byte {
	t.Helper()
	const width, height = 480, 360
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			stripe := uint8((x/32 + y/32) % 2 * 24)
			img.SetRGBA(x, y, color.RGBA{R: min(base.R+stripe, 255), G: base.G, B: base.B, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		t.Fatalf("encode GPU motion canary image: %v", err)
	}
	return buf.Bytes()
}

// phraseCertificationMotionIDs is the dynamic phrase gallery: the classifier
// that drives the picker, the runtime fallback and the admission gate is the
// only membership test, so a newly catalogued phrase motion cannot be omitted
// from the GPU gallery by forgetting a category string.
func phraseCertificationMotionIDs(t *testing.T) []string {
	t.Helper()
	ids := make([]string, 0, 275)
	for _, id := range motion.Registry.List() {
		if !motion.Registry.Selectable(id) {
			continue
		}
		plugin, err := motion.Registry.Resolve(id)
		if err != nil {
			continue
		}
		declarative, ok := plugin.(motion.DeclarativePlugin)
		if !ok {
			continue
		}
		if motion.ClassifyPhraseMotion(&declarative.Definition) == motion.PhraseMotionNone {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		t.Fatal("the canonical registry classifies no phrase motions")
	}
	return ids
}

// filterCatalogMotionItems keeps the items whose motion_id belongs to ids,
// preserving catalog order and refusing an empty projection: a renamed
// category must fail the family filter instead of silently selecting nothing.
func filterCatalogMotionItems(items []map[string]any, ids []string) []map[string]any {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	out := make([]map[string]any, 0, len(ids))
	for _, item := range items {
		id, _ := item["motion_id"].(string)
		if wanted[id] {
			out = append(out, item)
			delete(wanted, id)
		}
	}
	return out
}

func isMultiAccentMotion(id string) bool {
	plugin, err := motion.Registry.Resolve(id)
	if err != nil {
		return false
	}
	dec, ok := plugin.(motion.DeclarativePlugin)
	return ok && len(dec.Definition.LayerComponents) > 1
}
