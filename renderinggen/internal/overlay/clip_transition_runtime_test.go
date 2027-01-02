package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/testenv"
)

// transitionFrameLuma is the mean Rec.709 luma of the frame sampled on a grid.
// It measures whether a full-canvas transition peak (white flash, black dip,
// streak band, zoom disk) is actually visible on the decoded output.
func transitionFrameLuma(frame image.Image) float64 {
	bounds := frame.Bounds()
	var sum float64
	var count int
	for y := 0; y < bounds.Dy(); y += 8 {
		for x := 0; x < bounds.Dx(); x += 8 {
			r, g, b := clipMotionImagePixel(frame, x, y)
			sum += 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func transitionPixelLuma(r, g, b int) float64 {
	return 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
}

func transitionSamplePixel(frame image.Image, x, y int) (int, int, int) {
	bounds := frame.Bounds()
	if x < bounds.Min.X {
		x = bounds.Min.X
	}
	if y < bounds.Min.Y {
		y = bounds.Min.Y
	}
	if x >= bounds.Max.X {
		x = bounds.Max.X - 1
	}
	if y >= bounds.Max.Y {
		y = bounds.Max.Y - 1
	}
	return clipMotionImagePixel(frame, x, y)
}

// decodeTransitionFrame extracts one decoded frame of the rendered video. The
// shared extractFramePNG helper rejects PNGs below 1 KiB as suspicious, but a
// legitimate near-black dip_to_black peak compresses to a few hundred bytes, so
// this decoder has no size floor.
func decodeTransitionFrame(t *testing.T, videoPath string, frame int) image.Image {
	t.Helper()
	out := filepath.Join(t.TempDir(), fmt.Sprintf("transition_frame_%04d.png", frame))
	if output, err := exec.Command("ffmpeg", "-v", "error",
		"-i", videoPath, "-vf", fmt.Sprintf("select=eq(n\\,%d)", frame),
		"-frames:v", "1", "-y", out).CombinedOutput(); err != nil {
		t.Fatalf("extract transition frame %d: %v\n%s", frame, err, tailBytes(output))
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read transition frame %d: %v", frame, err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode transition frame %d: %v", frame, err)
	}
	return decoded
}

// assertTransitionCleanClip checks that a decoded frame still shows the plain
// source clip colour (no transition plate left on top of it).
func assertTransitionCleanClip(t *testing.T, label string, frame image.Image, want [3]int) {
	t.Helper()
	bounds := frame.Bounds()
	points := [][2]int{
		{bounds.Min.X + 10, bounds.Min.Y + 10},
		{bounds.Min.X + bounds.Dx()/2, bounds.Min.Y + bounds.Dy()/2},
		{bounds.Max.X - 10, bounds.Max.Y - 10},
	}
	for _, point := range points {
		r, g, b := transitionSamplePixel(frame, point[0], point[1])
		if absInt(r-want[0]) > 48 || absInt(g-want[1]) > 48 || absInt(b-want[2]) > 48 {
			t.Errorf("%s: pixel(%d,%d) = RGB(%d,%d,%d), want clean clip colour ~RGB(%d,%d,%d)",
				label, point[0], point[1], r, g, b, want[0], want[1], want[2])
		}
	}
}

// TestClipTransitionRealEngineRuntimeBetweenClips is the opt-in real-engine
// check for transitions between several clips played one after the other. The
// source fixture is a 5-clip video (5 one-second colour clips at 24 fps, cuts
// at frames 24/48/72/96) and the plan carries one clip_transition item per cut:
// whip_pan, zoom_through, flash and dip_to_black in sequence. The decoded
// frames verify that every transition sits on its own cut, is visible at the
// cut frame, fades back to the clean incoming clip after its window and never
// leaks into a neighbouring cut.
func TestClipTransitionRealEngineRuntimeBetweenClips(t *testing.T) {
	canaryEnv := func(name, fallback string) string {
		if value := os.Getenv(name); value != "" {
			return value
		}
		return fallback
	}
	backend := canaryEnv("CHRONON_CANARY_BACKEND", "software")
	hardware := canaryEnv("CHRONON_CANARY_HARDWARE", "none")
	encoderBackend := canaryEnv("CHRONON_CANARY_ENCODER_BACKEND", "pipe")
	gpuHotPathMode := canaryEnv("CHRONON_CANARY_GPU_HOT_PATH_MODE", "auto")
	encodePreset := canaryEnv("CHRONON_CANARY_ENCODE_PRESET", "ultrafast")
	bin := chrononBinFor(t)
	testenv.RequireTools(t, "ffmpeg")

	assetsRoot := t.TempDir()
	assetPath := filepath.Join(assetsRoot, "assets", "semantic", "multi-clip-source.mp4")
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	generate := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=0xD02020:s=640x360:r=24:d=1",
		"-f", "lavfi", "-i", "color=c=0x20A040:s=640x360:r=24:d=1",
		"-f", "lavfi", "-i", "color=c=0x2040D0:s=640x360:r=24:d=1",
		"-f", "lavfi", "-i", "color=c=0xE0C020:s=640x360:r=24:d=1",
		"-f", "lavfi", "-i", "color=c=0x8020C0:s=640x360:r=24:d=1",
		"-filter_complex", "[0:v][1:v][2:v][3:v][4:v]concat=n=5:v=1:a=0[v]",
		"-map", "[v]", "-frames:v", "120", "-an", "-c:v", "libx264",
		"-preset", "ultrafast", "-threads", "1", "-pix_fmt", "yuv420p", "-y", assetPath)
	if output, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate five-clip source fixture: %v\n%s", err, tailBytes(output))
	}
	assetBytes, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(assetBytes)
	sourceSHA := hex.EncodeToString(digest[:])

	// Every transition is a 500 ms window centred on its cut: 12 frames at
	// 24 fps, so the plateau keyframe lands exactly on the cut frame.
	raw := []byte(fmt.Sprintf(`{
		"schema_version":"renderinggen.overlay-plan.v1",
		"plan_id":"transition-between-clips","video_id":"multi-clip-source",
		"width":640,"height":360,"fps_num":24,"fps_den":1,"duration_ms":5000,
		"source":{"asset_id":"multi-clip-source","path":"assets/semantic/multi-clip-source.mp4","sha256":"%s"},
		"items":[
			{"id":"transition-whip-pan","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":750,"end_ms":1250,"params":{"transition_type":"whip_pan"}},
			{"id":"transition-zoom-through","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":1750,"end_ms":2250,"params":{"transition_type":"zoom_through"}},
			{"id":"transition-flash","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":2750,"end_ms":3250,"params":{"transition_type":"flash"}},
			{"id":"transition-dip","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":3750,"end_ms":4250,"params":{"transition_type":"dip_to_black"}}
		]
	}`, sourceSHA))
	compiled, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile multi-clip transition plan: %v", err)
	}
	if compiled.Plan == nil {
		t.Fatal("compiled plan is nil")
	}
	wantWindows := map[string][2]int64{
		"transition-whip-pan":     {18, 12},
		"transition-zoom-through": {42, 12},
		"transition-flash":        {66, 12},
		"transition-dip":          {90, 12},
	}
	seen := map[string]bool{}
	for _, layer := range compiled.Plan.Layers {
		if layer.ID == "source" {
			continue
		}
		want, ok := wantWindows[layer.ID]
		if !ok {
			t.Fatalf("unexpected transition layer %q", layer.ID)
		}
		seen[layer.ID] = true
		if layer.StartFrame != want[0] || layer.DurationFrames != want[1] {
			t.Errorf("layer %q window = [%d,+%d), want [%d,+%d)", layer.ID, layer.StartFrame, layer.DurationFrames, want[0], want[1])
		}
		if !layer.ScreenSpace {
			t.Errorf("layer %q must be screen_space", layer.ID)
		}
	}
	if len(seen) != len(wantWindows) {
		t.Fatalf("compiled transition layers = %d, want %d", len(seen), len(wantWindows))
	}
	planPath := filepath.Join(assetsRoot, "transition-between-clips-plan.json")
	planBytes, err := json.Marshal(compiled.Plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"); destination != "" {
		if err := os.MkdirAll(destination, 0o755); err == nil {
			_ = os.WriteFile(filepath.Join(destination, "transition-between-clips-plan.json"), planBytes, 0o644)
		}
	}
	videoPath := filepath.Join(t.TempDir(), "transition-between-clips.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, bin,
		"render", "--plan", planPath, "--assets-root", assetsRoot,
		"--backend", backend, "--encoder-backend", encoderBackend,
		"--hardware", hardware, "--gpu-hot-path-mode", gpuHotPathMode,
		"--encode-preset", encodePreset, "-o", videoPath)
	command.Dir = assetsRoot
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Chronon transition render failed: %v\n%s", err, tailBytes(output))
	}
	if _, err := os.Stat(videoPath); err != nil {
		t.Fatalf("Chronon reported success without output: %v", err)
	}

	red := [3]int{208, 32, 32}
	green := [3]int{32, 160, 64}
	blue := [3]int{32, 64, 208}
	yellow := [3]int{224, 192, 32}
	purple := [3]int{128, 32, 192}

	frames := map[int]image.Image{}
	frameAt := func(index int) image.Image {
		if img, ok := frames[index]; ok {
			return img
		}
		img := decodeTransitionFrame(t, videoPath, index)
		frames[index] = img
		return img
	}

	// Between the transition windows the source plays clean: each side of
	// every cut shows its own clip colour with no leftover overlay.
	clean := []struct {
		frame int
		label string
		want  [3]int
	}{
		{6, "clip 1 red (before cut 1)", red},
		{12, "clip 1 red (before cut 1)", red},
		{36, "clip 2 green (after whip_pan)", green},
		{60, "clip 3 blue (after zoom_through)", blue},
		{84, "clip 4 yellow (after flash)", yellow},
		{108, "clip 5 purple (after dip_to_black)", purple},
		{116, "clip 5 purple (final frames)", purple},
	}
	for _, tc := range clean {
		assertTransitionCleanClip(t, fmt.Sprintf("frame %d %s", tc.frame, tc.label), frameAt(tc.frame), tc.want)
	}

	// Inside each transition window the plate partially covers the frame. The
	// corner still keeps the base clip hue: the outgoing clip before the cut,
	// the incoming clip after the cut. That proves every transition straddles
	// its own cut instead of sitting on a single side or on another cut.
	partial := []struct {
		frame      int
		cleanFrame int
		label      string
		base       [3]int
		mode       string // brighter or darker than the clean clip frame
	}{
		{19, 12, "whip_pan early (outgoing red still plays)", red, "brighter"},
		{29, 36, "whip_pan late (incoming green already plays)", green, "brighter"},
		{43, 42, "zoom_through early (outgoing green still plays)", green, "brighter"},
		{53, 60, "zoom_through late (incoming blue already plays)", blue, "brighter"},
		{69, 66, "flash ramp on outgoing blue", blue, "brighter"},
		{75, 84, "flash decline on incoming yellow", yellow, "brighter"},
		{93, 90, "dip ramp on outgoing yellow", yellow, "darker"},
		{99, 108, "dip decline on incoming purple", purple, "darker"},
	}
	for _, tc := range partial {
		frame := frameAt(tc.frame)
		r, g, b := transitionSamplePixel(frame, 10, 10)
		frameLuma := transitionFrameLuma(frame)
		cleanLuma := transitionFrameLuma(frameAt(tc.cleanFrame))
		// Keep the base hue: the tallest base channel stays the tallest pixel channel.
		keepsHue := false
		switch {
		case tc.base[0] >= tc.base[1] && tc.base[0] >= tc.base[2]:
			keepsHue = r >= g && r >= b
		case tc.base[1] >= tc.base[0] && tc.base[1] >= tc.base[2]:
			keepsHue = g >= r && g >= b
		default:
			keepsHue = b >= r && b >= g
		}
		if !keepsHue {
			t.Errorf("frame %d %s: corner RGB(%d,%d,%d) lost the base hue RGB(%d,%d,%d)",
				tc.frame, tc.label, r, g, b, tc.base[0], tc.base[1], tc.base[2])
		}
		switch tc.mode {
		case "brighter":
			if frameLuma <= cleanLuma+5 {
				t.Errorf("frame %d %s: frame luma %.1f not above clean %.1f: transition not visible over the clip",
					tc.frame, tc.label, frameLuma, cleanLuma)
			}
		case "darker":
			if frameLuma >= cleanLuma-5 {
				t.Errorf("frame %d %s: frame luma %.1f not below clean %.1f: transition not darkening over the clip",
					tc.frame, tc.label, frameLuma, cleanLuma)
			}
		}
	}

	// Small white disk at the centre of the early zoom_through frame: the
	// centre is lit while the corners still show the outgoing clip.
	zoomEarly := frameAt(43)
	cr, cg, cb := transitionSamplePixel(zoomEarly, 320, 180)
	cornerR, cornerG, cornerB := transitionSamplePixel(zoomEarly, 10, 10)
	if transitionPixelLuma(cr, cg, cb) <= transitionPixelLuma(cornerR, cornerG, cornerB)+20 {
		t.Errorf("zoom_through frame 43: centre luma %.1f not brighter than corner luma %.1f",
			transitionPixelLuma(cr, cg, cb), transitionPixelLuma(cornerR, cornerG, cornerB))
	}
	if absInt(cornerR-green[0]) > 48 || absInt(cornerG-green[1]) > 48 || absInt(cornerB-green[2]) > 48 {
		t.Errorf("zoom_through frame 43: corner RGB(%d,%d,%d) should still be the outgoing green clip %v",
			cornerR, cornerG, cornerB, green)
	}

	// The cut frames: each transition is visible and its family signature
	// matches the family placed on that cut.
	cutFrames := []struct {
		frame  int
		label  string
		family string
	}{
		{24, "cut 1 (red -> green)", "whip_pan"},
		{48, "cut 2 (green -> blue)", "zoom_through"},
		{72, "cut 3 (blue -> yellow)", "flash"},
		{96, "cut 4 (yellow -> purple)", "dip_to_black"},
	}
	lumas := map[string]float64{}
	for _, tc := range cutFrames {
		frame := frameAt(tc.frame)
		lumas[tc.family] = transitionFrameLuma(frame)
	}
	t.Logf("cut-frame luma: whip_pan=%.1f zoom_through=%.1f flash=%.1f dip_to_black=%.1f",
		lumas["whip_pan"], lumas["zoom_through"], lumas["flash"], lumas["dip_to_black"])

	if lumas["flash"] < 230 {
		t.Errorf("flash cut frame 72 luma = %.1f, want near-white (>230)", lumas["flash"])
	}
	if lumas["dip_to_black"] > 25 {
		t.Errorf("dip_to_black cut frame 96 luma = %.1f, want near-black (<25)", lumas["dip_to_black"])
	}
	if lumas["zoom_through"] < 200 {
		t.Errorf("zoom_through cut frame 48 luma = %.1f, want bright zoom disk (>200)", lumas["zoom_through"])
	}
	if lumas["whip_pan"] < 120 {
		t.Errorf("whip_pan cut frame 24 luma = %.1f, want bright streak band (>120)", lumas["whip_pan"])
	}
	if lumas["whip_pan"] >= lumas["flash"] {
		t.Errorf("whip_pan cut luma %.1f not below flash %.1f: the streak plate lost its band", lumas["whip_pan"], lumas["flash"])
	}

	// Each transition must differ strongly from the clips on both sides of its
	// cut, proving that the transition is what the viewer sees at the cut.
	cutVisibility := []struct {
		frame    int
		label    string
		before   [3]int
		after    [3]int
		minDelta float64
	}{
		{24, "whip_pan cut", red, green, 40},
		{48, "zoom_through cut", green, blue, 40},
		{72, "flash cut", blue, yellow, 30},
		{96, "dip_to_black cut", yellow, purple, 30},
	}
	for _, tc := range cutVisibility {
		frame := frameAt(tc.frame)
		r, g, b := transitionSamplePixel(frame, 320, 180)
		luma := transitionPixelLuma(r, g, b)
		before := transitionPixelLuma(tc.before[0], tc.before[1], tc.before[2])
		after := transitionPixelLuma(tc.after[0], tc.after[1], tc.after[2])
		if math.Abs(luma-before) < tc.minDelta && math.Abs(luma-after) < tc.minDelta {
			t.Errorf("frame %d (%s): centre luma %.1f too close to both clip lumas (%.1f, %.1f)",
				tc.frame, tc.label, luma, before, after)
		}
	}

	if destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"); destination != "" {
		_ = os.MkdirAll(destination, 0o755)
		for frame, img := range frames {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err == nil {
				_ = os.WriteFile(filepath.Join(destination, fmt.Sprintf("transition-between-clips-frame-%03d.png", frame)), buf.Bytes(), 0o644)
			}
		}
	}
}
