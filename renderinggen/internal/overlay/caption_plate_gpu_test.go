package overlay

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestCaptionPlateGPURender is the opt-in pixel certification for the classic
// CaptCut-style caption plate: Oswald glyphs over a rounded black plate. It
// runs a real Vulkan Chronon render, then samples the encoded frame. Normal
// unit runs skip it; enable it with
//
//	CHRONON_BIN=/usr/local/bin/chronon3d_cli \
//	VELOX_CAPTION_GPU_RENDER=1 \
//	CAPTION_GPU_OUT=/path/to/artifacts \
//	go test ./internal/overlay/ -run TestCaptionPlateGPURender -count=1 -v
func TestCaptionPlateGPURender(t *testing.T) {
	if os.Getenv("VELOX_CAPTION_GPU_RENDER") != "1" {
		t.Skip("set VELOX_CAPTION_GPU_RENDER=1 to run the real caption plate GPU render")
	}
	bin := os.Getenv("CHRONON_BIN")
	if bin == "" {
		t.Skip("set CHRONON_BIN to a chronon3d_cli binary")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is required to extract the certified frame")
	}

	outDir := os.Getenv("CAPTION_GPU_OUT")
	if outDir == "" {
		outDir = t.TempDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	assetsRoot := outDir
	fontDir := filepath.Join(assetsRoot, "assets", "fonts")
	if err := os.MkdirAll(fontDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fontSrc := filepath.Join("..", "..", "..", "..", "refactored", "assets", "fonts", "Oswald.ttf")
	fontBytes, err := os.ReadFile(fontSrc)
	if err != nil {
		t.Fatalf("read Oswald.ttf from %s: %v", fontSrc, err)
	}
	if err := os.WriteFile(filepath.Join(fontDir, "Oswald.ttf"), fontBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	plan := &Plan{Schema: "chronon.render-plan.v2", Version: 2, JobID: "caption-plate-gpu-cert",
		Canvas: Canvas{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, DurationFrames: 150},
		Layers: []Layer{{
			ID: "bg", Type: "color", StartFrame: 0, DurationFrames: 150,
			Size: []float64{1920, 1080}, Position: []float64{0, 0},
			Color: []float64{0.30, 0.40, 0.50, 1},
		}},
		Output: Output{Format: "mp4", Codec: "h264"},
	}
	ass := []byte(`[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.20,0:00:02.50,Default,,0,0,0,,Ciao mondo
Dialogue: 0,0:00:02.70,0:00:04.80,Default,,0,0,0,,Font Oswald e box nero
`)
	opacity := 0.65
	radius := 12.0
	style := &LayerStyle{FontSize: 56, Fill: "#FFFFFF",
		Background: &LayerBackground{Color: "#000000", Opacity: &opacity, Radius: radius,
			Padding: []float64{14, 8}, LiftToShape: true}}
	box := SubtitleStyleBox{Width: 1800, Height: 140, X: 60, Y: 794}
	if _, err := BurnASSIntoPlanTyped(plan, ass, "assets/fonts/Oswald.ttf", style, box); err != nil {
		t.Fatalf("burn subtitles: %v", err)
	}

	videoPath := filepath.Join(outDir, "caption_plate_oswald.mp4")
	plan.Output.Path = videoPath
	planPath := filepath.Join(outDir, "caption_plate_plan.json")
	raw, err := plan.MarshalIndent("", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "render", "--plan", planPath,
		"--assets-root", assetsRoot, "--backend", "vulkan", "--gpu-hot-path-mode", "auto",
		"--hardware", "auto", "--encode-preset", "ultrafast", "-o", videoPath)
	cmd.Dir = assetsRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("chronon Vulkan render: %v\n%s", err, tailBytes(out))
	}
	if info, err := os.Stat(videoPath); err != nil || info.Size() == 0 {
		t.Fatalf("render reported success but output is missing/empty: %v", err)
	}

	framePath := filepath.Join(outDir, "caption_plate_frame.png")
	extract := exec.Command("ffmpeg", "-y", "-ss", "1.0", "-i", videoPath, "-frames:v", "1", framePath)
	if out, err := extract.CombinedOutput(); err != nil {
		t.Fatalf("extract frame: %v\n%s", err, tailBytes(out))
	}
	file, err := os.Open(framePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	frame, err := png.Decode(file)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}

	var plate *Layer
	for i := range plan.Layers {
		if plan.Layers[i].ID == "subtitle_plate_0" {
			plate = &plan.Layers[i]
		}
	}
	if plate == nil || len(plate.Position) != 2 || len(plate.Size) != 2 {
		t.Fatalf("plate layer missing: %+v", plate)
	}
	w, h := int(plate.Size[0]), int(plate.Size[1])
	if w >= 1800 || h >= 140 {
		t.Fatalf("plate size = %dx%d, want tighter than the safe-area box", w, h)
	}
	// Screen-space shapes use absolute canvas top-left coordinates; scene-space
	// shapes use centre-relative coordinates. Sample according to the emitted
	// layer contract so the GPU assertion catches a centre/top-left mismatch.
	x, y := int(plate.Position[0]), int(plate.Position[1])
	if !plate.ScreenSpace {
		x += 1920/2 - w/2
		y += 1080/2 - h/2
	}
	corner := sampleRGB(t, frame, x+2, y+2)
	inside := sampleRGB(t, frame, x+int(radius)+2, y+4)
	edge := sampleRGB(t, frame, x+4, y+h/2)
	cornerLum, insideLum, edgeLum := luminance(corner), luminance(inside), luminance(edge)
	if insideLum > cornerLum-20 || edgeLum > cornerLum-20 {
		t.Fatalf("plate is not visibly dark/rounded: corner=%v (lum %.1f) inside=%v (lum %.1f) edge=%v (lum %.1f)",
			corner, cornerLum, inside, insideLum, edge, edgeLum)
	}
	white := 0
	for py := y; py < y+h && py < frame.Bounds().Dy(); py++ {
		for px := x; px < x+w && px < frame.Bounds().Dx(); px++ {
			pixel := sampleRGB(t, frame, px, py)
			if pixel.r > 210 && pixel.g > 210 && pixel.b > 210 {
				white++
			}
		}
	}
	if white < 100 {
		t.Fatalf("white Oswald glyph pixels inside the plate = %d, want >100", white)
	}
	t.Logf("GPU caption plate: %dx%d at (%d,%d), corner=%v (%.1f) inside=%v (%.1f) edge=%v (%.1f) white_px=%d",
		w, h, x, y, corner, cornerLum, inside, insideLum, edge, edgeLum, white)
	fmt.Printf("caption plate artifact: %s\n", videoPath)
}

type rgb struct{ r, g, b uint8 }

func sampleRGB(t *testing.T, frame image.Image, x, y int) rgb {
	t.Helper()
	if x < 0 || y < 0 || x >= frame.Bounds().Dx() || y >= frame.Bounds().Dy() {
		t.Fatalf("sample (%d,%d) outside frame %v", x, y, frame.Bounds())
	}
	r, g, b, _ := frame.At(x, y).RGBA()
	return rgb{r: uint8(r >> 8), g: uint8(g >> 8), b: uint8(b >> 8)}
}

func luminance(color rgb) float64 {
	return 0.2126*float64(color.r) + 0.7152*float64(color.g) + 0.0722*float64(color.b)
}
