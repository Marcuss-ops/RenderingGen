package overlay

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSubtitlePlateMarginScalesWithTheRenderedLine pins the one-phrase
// caption fix: the plate used the font-agnostic width estimate plus the full
// declared padding, so a short line carried the same 150px gutters as a long
// two-line caption. A burned cue must size its plate from the real font and
// scale the margin with the line.
func TestSubtitlePlateMarginScalesWithTheRenderedLine(t *testing.T) {
	fontFile, err := filepath.Abs(filepath.Join("..", "..", "assets", "fonts", "Poppins-Bold.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fontFile); err != nil {
		t.Fatalf("test font: %v", err)
	}
	const longLine = "Una frase abbastanza lunga"
	const shortLine = "Sì"
	plan := &Plan{Schema: "chronon.render-plan.v2", Version: 2, JobID: "j",
		Canvas: Canvas{Width: 1920, Height: 1080, FPSNum: 24, FPSDen: 1, DurationFrames: 240},
		Layers: []Layer{{ID: "source", Type: "video", Source: "assets/source.mp4", DurationFrames: 240}},
		Output: Output{Path: "result.mp4", Format: "mp4", Codec: "h264"}}
	ass := []byte(`[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:02.00,Default,,0,0,0,,` + longLine + `
Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,` + shortLine + `
`)
	style := &LayerStyle{FontSize: 62, Fill: "#FFFFFF",
		Background: &LayerBackground{Color: "#C00000", Padding: []float64{150, 60}, LiftToShape: true}}
	box := SubtitleStyleBox{Width: 1536, Height: 156, X: 192, Y: 786, FontFile: fontFile}
	if _, err := BurnASSIntoPlanTyped(plan, ass, "assets/fonts/Poppins-Bold.ttf", style, box); err != nil {
		t.Fatalf("BurnASSIntoPlanTyped: %v", err)
	}

	plates := map[string]Layer{}
	for _, layer := range plan.Layers {
		if strings.HasPrefix(layer.ID, "subtitle_plate_") {
			plates[layer.ID] = layer
		}
	}
	longPlate, ok := plates["subtitle_plate_0"]
	if !ok {
		t.Fatalf("long cue plate missing: %+v", plates)
	}
	shortPlate, ok := plates["subtitle_plate_1"]
	if !ok {
		t.Fatalf("short cue plate missing: %+v", plates)
	}

	longWidth, ok := measuredLineWidth(longLine, fontFile, 62)
	if !ok {
		t.Fatal("the test font must be measurable")
	}
	wantLongPad := math.Round(longWidth * subtitlePlateSideRatio)
	if got, want := longPlate.Size[0], longWidth+2*wantLongPad; math.Abs(got-want) > 1 {
		t.Fatalf("long plate width = %.1f, want %.1f (line %.1f + 2×%.0f)", got, want, longWidth, wantLongPad)
	}
	if longPlate.Size[0] < longWidth*1.05 {
		t.Fatalf("long plate %.1f is not 5%% wider than the %.1f px line", longPlate.Size[0], longWidth)
	}
	if longPlate.Size[0] >= longWidth+2*150 {
		t.Fatalf("long plate %.1f still carries the fixed 150px gutters", longPlate.Size[0])
	}

	shortWidth, ok := measuredLineWidth(shortLine, fontFile, 62)
	if !ok {
		t.Fatal("the test font must be measurable")
	}
	wantShort := shortWidth + 2*subtitlePlateMinSidePX
	if got := shortPlate.Size[0]; math.Abs(got-wantShort) > 1 {
		t.Fatalf("short plate width = %.1f, want %.1f (line %.1f + 2×%.0f)", got, wantShort, shortWidth, subtitlePlateMinSidePX)
	}
	if shortPlate.Size[0] >= shortWidth+2*150 {
		t.Fatalf("short plate %.1f kept the fixed 150px gutters", shortPlate.Size[0])
	}
}

// TestCaptionLineWidthScalesTheFallbackEstimate pins the safety net for a
// cue whose font could not be measured: the plate must not be sized from the
// raw rune table, which sits ~10% below a bold display face.
func TestCaptionLineWidthScalesTheFallbackEstimate(t *testing.T) {
	const line = "I degni è scomparza a notte"
	got := captionLineWidth(line, "", 62)
	want := estimatedTextWidth(line, 62) * subtitlePlateFallbackWidthSafety
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("fallback width = %.2f, want %.2f", got, want)
	}
	if measured, ok := measuredLineWidth(line, "", 62); ok || measured != 0 {
		t.Fatalf("an empty font path measured %.2f (ok=%v)", measured, ok)
	}
}

// TestNonSubtitlePlateKeepsDeclaredPadding guards the scope of the rule: a
// runtime card that is not a burned cue still uses its authored box and
// padding verbatim.
func TestNonSubtitlePlateKeepsDeclaredPadding(t *testing.T) {
	layer := Layer{
		ID: "caption", Type: "text", Size: []float64{400, 100}, Position: []float64{640, 360},
		DurationFrames: 10,
		Style: &LayerStyle{FontSize: 42, Background: &LayerBackground{
			Color: "#112233", Padding: []float64{40, 20}, LiftToShape: true,
		}},
	}
	plan := &Plan{Canvas: Canvas{Width: 1280, Height: 720}, Layers: []Layer{layer}}
	liftTextBackgroundPlates(plan, "")
	if len(plan.Layers) != 2 {
		t.Fatalf("got %d layers, want plate + text", len(plan.Layers))
	}
	if got := plan.Layers[0].Size; len(got) != 2 || got[0] != 480 || got[1] != 140 {
		t.Fatalf("non-subtitle plate size = %v, want the authored 400x100 + [40,20]", got)
	}
}
