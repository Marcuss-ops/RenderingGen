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
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/testenv"
)

type clipMotionFrameStats struct {
	redPixels int
	sumX      int64
	sumY      int64
	green     int
	white     int
	grid      int
	minX      int
	maxX      int
	minY      int
	maxY      int
}

func inspectClipMotionImage(frame image.Image) clipMotionFrameStats {
	bounds := frame.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	stats := clipMotionFrameStats{minX: width, minY: height, maxX: -1, maxY: -1}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			r16, g16, b16, _ := frame.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			r, g, b := int(r16>>8), int(g16>>8), int(b16>>8)
			if r > 120 && r > g*3/2 && r > b*3/2 {
				stats.redPixels++
				stats.sumX += int64(x)
				stats.sumY += int64(y)
				if x < stats.minX {
					stats.minX = x
				}
				if x > stats.maxX {
					stats.maxX = x
				}
				if y < stats.minY {
					stats.minY = y
				}
				if y > stats.maxY {
					stats.maxY = y
				}
			}
			if g > 120 && g > r*6/5 && g > b*4/5 {
				stats.green++
			}
			if r > 230 && g > 230 && b > 230 {
				stats.white++
			}
		}
	}
	// Foreground grid lines follow the moving clip and blend #33CCDD at 20%
	// over the red source. The blended color depends on the backend color
	// space, so detect grid pixels as interior pixels whose color differs from
	// the dominant source color; the 24px inset skips the border, stroke and
	// rounded corners.
	stats.grid = countInteriorGridPixels(frame, stats)
	return stats
}

func countInteriorGridPixels(frame image.Image, stats clipMotionFrameStats) int {
	if stats.redPixels == 0 {
		return 0
	}
	x0, x1 := stats.minX+24, stats.maxX-24
	y0, y1 := stats.minY+24, stats.maxY-24
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	base := make(map[uint32]int)
	baseCount := 0
	baseKey := uint32(0)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			r, g, b := clipMotionImagePixel(frame, x, y)
			key := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
			base[key]++
			if base[key] > baseCount {
				baseCount = base[key]
				baseKey = key
			}
		}
	}
	baseR, baseG, baseB := int(baseKey>>16)&0xFF, int(baseKey>>8)&0xFF, int(baseKey)&0xFF
	count := 0
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			r, g, b := clipMotionImagePixel(frame, x, y)
			diff := absInt(r-baseR) + absInt(g-baseG) + absInt(b-baseB)
			if diff > 30 {
				count++
			}
		}
	}
	return count
}

func clipMotionImagePixel(frame image.Image, x, y int) (int, int, int) {
	r16, g16, b16, _ := frame.At(x, y).RGBA()
	return int(r16 >> 8), int(g16 >> 8), int(b16 >> 8)
}

func decodeRenderedFrame(t *testing.T, videoPath string, frame int) image.Image {
	t.Helper()
	data := extractFramePNG(t, videoPath, frame)
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode rendered frame %d: %v", frame, err)
	}
	return decoded
}

// TestClipMotionRealEngineRuntimeAllDirections is the opt-in real-engine
// canary (CLM-09/CLM-10): it renders a source clip with frame/shadow/stroke/
// foreground grid and motion for all four directions through Chronon and
// checks the initial, partial-entrance, hold, partial-exit and final frames.
// The backend, hardware encoder, encoder backend and GPU hot-path mode can be
// overridden with CHRONON_CANARY_BACKEND, CHRONON_CANARY_HARDWARE,
// CHRONON_CANARY_ENCODER_BACKEND and CHRONON_CANARY_GPU_HOT_PATH_MODE; the
// defaults use the software backend.
func TestClipMotionRealEngineRuntimeAllDirections(t *testing.T) {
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
	assetPath := filepath.Join(assetsRoot, "assets", "semantic", "motion-source.mp4")
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	generate := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=0xD02020:s=640x360:r=24:d=1",
		"-frames:v", "24", "-an", "-c:v", "libx264", "-preset", "ultrafast",
		"-threads", "1", "-pix_fmt", "yuv420p", "-y", assetPath)
	if output, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate one-second source fixture: %v\n%s", err, tailBytes(output))
	}
	assetBytes, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(assetBytes)
	sourceSHA := hex.EncodeToString(digest[:])

	opposite := map[string]string{"left": "right", "right": "left", "top": "bottom", "bottom": "top"}
	const width, height = 640, 360
	const frames = 24
	for _, direction := range []string{"left", "right", "top", "bottom"} {
		t.Run(direction, func(t *testing.T) {
			raw := []byte(fmt.Sprintf(`{
				"schema_version":"renderinggen.overlay-plan.v1",
				"plan_id":"motion-canary-%s","video_id":"motion-source",
				"width":640,"height":360,"fps_num":24,"fps_den":1,"duration_ms":1000,
				"source":{"asset_id":"motion-source","path":"assets/semantic/motion-source.mp4","sha256":"%s"},
				"foreground_scale_percent":80,
				"source_frame":{
					"border":{"width_px":8,"color":"#FFFFFF","radius_px":20},
					"shadow":{"color":"#000000","opacity":0.5,"blur_px":12,"offset_x_px":0,"offset_y_px":8},
					"stroke":{"width_px":4,"color":"#00FF80"}
				},
				"background":{"kind":"color","color":[0.04,0.08,0.35,1]},
				"clip_grid":{"scope":"foreground","spacing_px":64,"line_width_px":1,"color":"#33CCDD","opacity":0.2},
				"motion":{
					"entrance":{"type":"slide","direction":"%s","duration_ms":400,"easing":"out_cubic"},
					"exit":{"type":"slide","direction":"%s","duration_ms":350,"easing":"in_cubic"}
				},
				"items":[]
			}`, direction, sourceSHA, direction, opposite[direction]))
			compiled, err := CompileSemantic(raw)
			if err != nil {
				t.Fatalf("compile motion canary %s: %v", direction, err)
			}
			// Timeline/audio contract: motion never changes the layer duration.
			for _, layer := range compiled.Plan.Layers {
				if layer.ID == "source" && layer.DurationFrames != frames {
					t.Fatalf("source duration = %d frames, want %d (timeline unchanged)", layer.DurationFrames, frames)
				}
			}
			planPath := filepath.Join(assetsRoot, fmt.Sprintf("motion-%s-plan.json", direction))
			planBytes, err := json.Marshal(compiled.Plan)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(planPath, planBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			if destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"); destination != "" {
				if err := os.MkdirAll(destination, 0o755); err == nil {
					_ = os.WriteFile(filepath.Join(destination, fmt.Sprintf("motion-%s-plan.json", direction)), planBytes, 0o644)
				}
			}
			videoPath := filepath.Join(t.TempDir(), fmt.Sprintf("motion-%s.mp4", direction))
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			// The real engine renders the clip. On a certified GPU host set the
			// CHRONON_CANARY_* variables to vulkan/nvenc/native/require_gpu_native;
			// on hosts without a usable GPU the defaults keep the software path.
			command := exec.CommandContext(ctx, bin,
				"render", "--plan", planPath, "--assets-root", assetsRoot,
				"--backend", backend, "--encoder-backend", encoderBackend,
				"--hardware", hardware, "--gpu-hot-path-mode", gpuHotPathMode,
				"--encode-preset", encodePreset, "-o", videoPath)
			command.Dir = assetsRoot
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("Chronon motion render %s failed: %v\n%s", direction, err, tailBytes(output))
			}
			if _, err := os.Stat(videoPath); err != nil {
				t.Fatalf("Chronon reported success without output: %v", err)
			}

			// Initial frame: the clip is fully off-canvas (no red source and no
			// green perimeter stroke), while the background is still painted.
			firstFrame := decodeRenderedFrame(t, videoPath, 0)
			if got := firstFrame.Bounds().Size(); got != image.Pt(width, height) {
				t.Fatalf("rendered frame is %v, want %dx%d", got, width, height)
			}
			first := inspectClipMotionImage(firstFrame)
			if first.redPixels != 0 || first.green != 0 || first.white != 0 || first.grid != 0 {
				t.Errorf("frame 0 (initial): red=%d green=%d white=%d grid=%d, want clip/frame/shadow/grid fully outside the canvas", first.redPixels, first.green, first.white, first.grid)
			}
			if r, g, b := clipMotionImagePixel(firstFrame, 4, 4); !(b > r*2 && b > g*2) {
				t.Errorf("frame 0 background corner = RGB(%d,%d,%d), want blue background", r, g, b)
			}
			// Partial entrance (frame 3 of 10): the clip enters from `direction`.
			entranceFrame := decodeRenderedFrame(t, videoPath, 3)
			entrance := inspectClipMotionImage(entranceFrame)
			if entrance.redPixels < 500 {
				t.Fatalf("frame 3 (entrance): only %d red pixels visible", entrance.redPixels)
			}
			cx, cy := float64(entrance.sumX)/float64(entrance.redPixels), float64(entrance.sumY)/float64(entrance.redPixels)
			switch direction {
			case "left":
				if cx >= width/2-20 {
					t.Errorf("left entrance frame 3 centroid x=%.1f, want left of center", cx)
				}
			case "right":
				if cx <= width/2+20 {
					t.Errorf("right entrance frame 3 centroid x=%.1f, want right of center", cx)
				}
			case "top":
				if cy >= height/2-20 {
					t.Errorf("top entrance frame 3 centroid y=%.1f, want above center", cy)
				}
			case "bottom":
				if cy <= height/2+20 {
					t.Errorf("bottom entrance frame 3 centroid y=%.1f, want below center", cy)
				}
			}
			if entrance.green == 0 {
				t.Error("frame 3 (entrance): perimeter stroke did not follow the moving clip")
			}
			if entrance.white == 0 {
				t.Error("frame 3 (entrance): border plate/shadow did not follow the moving clip")
			}
			if entrance.grid == 0 {
				t.Error("frame 3 (entrance): foreground grid did not follow the moving clip")
			}
			// Hold (frame 12): the clip is centred, its frame stroke follows it,
			// and the background corners stayed still.
			holdFrame := decodeRenderedFrame(t, videoPath, 12)
			hold := inspectClipMotionImage(holdFrame)
			if hold.redPixels < 80000 {
				t.Errorf("frame 12 (hold): red pixels=%d, want the full centred foreground", hold.redPixels)
			}
			holdCx, holdCy := float64(hold.sumX)/float64(hold.redPixels), float64(hold.sumY)/float64(hold.redPixels)
			if holdCx < width/2-8 || holdCx > width/2+8 || holdCy < height/2-8 || holdCy > height/2+8 {
				t.Errorf("frame 12 (hold) centroid = (%.1f,%.1f), want canvas center", holdCx, holdCy)
			}
			if hold.green == 0 {
				t.Error("frame 12 (hold): perimeter stroke is not visible")
			}
			if hold.white == 0 {
				t.Error("frame 12 (hold): border plate is not visible")
			}
			if hold.grid == 0 {
				t.Error("frame 12 (hold): foreground grid is not visible")
			}
			if r, g, b := clipMotionImagePixel(holdFrame, 4, 4); !(b > r*2 && b > g*2) {
				t.Errorf("frame 12 background corner = RGB(%d,%d,%d), want blue background", r, g, b)
			}
			if r, g, b := clipMotionImagePixel(holdFrame, width/2+16, height/2+16); !(r > g*3/2 && r > b*3/2) {
				t.Errorf("frame 12 hold center cell = RGB(%d,%d,%d), want red source clip", r, g, b)
			}
			// Partial exit (frame 20 of 24; exit starts frame 14): the clip
			// leaves towards the opposite direction.
			exitFrame := decodeRenderedFrame(t, videoPath, 20)
			exit := inspectClipMotionImage(exitFrame)
			if exit.redPixels < 500 {
				t.Fatalf("frame 20 (exit): only %d red pixels visible", exit.redPixels)
			}
			exCx, exCy := float64(exit.sumX)/float64(exit.redPixels), float64(exit.sumY)/float64(exit.redPixels)
			exitDirection := opposite[direction]
			switch exitDirection {
			case "left":
				if exCx >= width/2-20 {
					t.Errorf("left exit frame 20 centroid x=%.1f, want left of center", exCx)
				}
			case "right":
				if exCx <= width/2+20 {
					t.Errorf("right exit frame 20 centroid x=%.1f, want right of center", exCx)
				}
			case "top":
				if exCy >= height/2-20 {
					t.Errorf("top exit frame 20 centroid y=%.1f, want above center", exCy)
				}
			case "bottom":
				if exCy <= height/2+20 {
					t.Errorf("bottom exit frame 20 centroid y=%.1f, want below center", exCy)
				}
			}
			if exit.green == 0 {
				t.Error("frame 20 (exit): perimeter stroke did not follow the exiting clip")
			}
			if exit.white == 0 {
				t.Error("frame 20 (exit): border plate/shadow did not follow the exiting clip")
			}
			if exit.grid == 0 {
				t.Error("frame 20 (exit): foreground grid did not follow the exiting clip")
			}
			// Final frame: the clip has left the canvas completely; frame and
			// stroke moved with it.
			lastFrame := decodeRenderedFrame(t, videoPath, frames-1)
			last := inspectClipMotionImage(lastFrame)
			if last.redPixels != 0 || last.green != 0 || last.white != 0 || last.grid != 0 {
				t.Errorf("frame %d (final): red=%d green=%d white=%d grid=%d, want clip/frame/shadow/grid fully outside the canvas", frames-1, last.redPixels, last.green, last.white, last.grid)
			}
			if r, g, b := clipMotionImagePixel(lastFrame, 4, 4); !(b > r*2 && b > g*2) {
				t.Errorf("frame %d background corner = RGB(%d,%d,%d), want blue background", frames-1, r, g, b)
			}
			if destination := os.Getenv("CHRONON_CANARY_EVIDENCE_DIR"); destination != "" {
				_ = os.MkdirAll(destination, 0o755)
				for frame, img := range map[int]image.Image{0: firstFrame, 3: entranceFrame, 12: holdFrame, 20: exitFrame, 23: lastFrame} {
					var buf bytes.Buffer
					if err := png.Encode(&buf, img); err == nil {
						_ = os.WriteFile(filepath.Join(destination, fmt.Sprintf("motion-%s-frame-%02d.png", direction, frame)), buf.Bytes(), 0o644)
					}
				}
			}
			t.Logf("%s: entrance frame 3 red=%d centroid=(%.1f,%.1f) white=%d grid=%d | hold frame 12 red=%d centroid=(%.1f,%.1f) white=%d grid=%d | exit->%s frame 20 red=%d centroid=(%.1f,%.1f) white=%d grid=%d",
				direction, entrance.redPixels, cx, cy, entrance.white, entrance.grid, hold.redPixels, holdCx, holdCy, hold.white, hold.grid, exitDirection, exit.redPixels, exCx, exCy, exit.white, exit.grid)
		})
	}
}
