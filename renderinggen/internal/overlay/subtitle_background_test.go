package overlay

import (
	"math"
	"strings"
	"testing"
)

// TestBurnASSIntoPlanLiftsTightRoundedSubtitlePlate pins the classic CapCut
// caption plate: the burned cue carries a rounded black shape sized to the
// glyph run, not a full-width bar, and the text still sits on the same safe
// area centre.
func TestBurnASSIntoPlanLiftsTightRoundedSubtitlePlate(t *testing.T) {
	plan := &Plan{Schema: "chronon.render-plan.v2", Version: 2, JobID: "j",
		Canvas: Canvas{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, DurationFrames: 150},
		Layers: []Layer{{ID: "source", Type: "video", Source: "assets/source.mp4", DurationFrames: 150}},
		Output: Output{Path: "result.mp4", Format: "mp4", Codec: "h264"}}
	ass := []byte(`[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.50,0:00:02.00,Default,,0,0,0,,Ciao mondo
`)
	opacity := 0.65
	radius := 12.0
	style := &LayerStyle{FontSize: 54, Fill: "#FFFFFF",
		Background: &LayerBackground{Color: "#000000", Opacity: &opacity, Radius: radius,
			Padding: []float64{14, 8}, LiftToShape: true}}
	box := SubtitleStyleBox{Width: 1800, Height: 140, X: 60, Y: 758}

	count, err := BurnASSIntoPlanTyped(plan, ass, "assets/fonts/Poppins-Bold.ttf", style, box)
	if err != nil {
		t.Fatalf("BurnASSIntoPlanTyped: %v", err)
	}
	if count != 1 {
		t.Fatalf("cue count = %d, want 1", count)
	}

	var plate, text *Layer
	for i := range plan.Layers {
		switch plan.Layers[i].ID {
		case "subtitle_plate_0":
			plate = &plan.Layers[i]
		case "subtitle_cue_0":
			text = &plan.Layers[i]
		}
	}
	if plate == nil || text == nil {
		t.Fatalf("plate/text layer missing: %+v", plan.Layers)
	}
	if plate.Type != "shape" || plate.Shape == nil || plate.Shape.Type != "rounded_rect" || plate.Shape.Radius != radius {
		t.Fatalf("plate = %+v, want a rounded_rect with radius %v", plate, radius)
	}
	fill, ok := plate.Shape.Fill.([]float64)
	if !ok || len(fill) != 4 || fill[0] != 0 || fill[1] != 0 || fill[2] != 0 {
		t.Fatalf("plate fill = %v, want black", plate.Shape.Fill)
	}
	if plate.Opacity == nil || *plate.Opacity != opacity {
		t.Fatalf("plate opacity = %v, want %v", plate.Opacity, opacity)
	}
	if len(plate.Size) != 2 {
		t.Fatalf("plate size = %v", plate.Size)
	}
	if plate.Size[0] >= float64(box.Width) || plate.Size[1] >= float64(box.Height) {
		t.Fatalf("plate size = %v, want tighter than the %dx%d safe-area box", plate.Size, box.Width, box.Height)
	}
	if plate.Size[0] < 100 || plate.Size[1] < 54 {
		t.Fatalf("plate size = %v, want a plate that contains the glyph run", plate.Size)
	}
	if math.Abs(plate.Position[0]+plate.Size[0]/2-text.Position[0]) > 1e-6 ||
		math.Abs(plate.Position[1]+plate.Size[1]/2-text.Position[1]) > 1e-6 {
		t.Fatalf("plate centre = %v, want the cue centre %v (top-left %v, size %v)",
			[]float64{plate.Position[0] + plate.Size[0]/2, plate.Position[1] + plate.Size[1]/2}, text.Position, plate.Position, plate.Size)
	}
	if !strings.HasPrefix(plate.ID, "subtitle_plate_") {
		t.Fatalf("unexpected plate id %q", plate.ID)
	}
}

// TestParseStyleBlockAcceptsCaptionBackground pins the wire path used by the
// clip-plan mapper: the typed style block accepts the rounded plate and marks
// it for native lowering.
func TestParseStyleBlockAcceptsCaptionBackground(t *testing.T) {
	block, err := parseStyleBlock(map[string]any{
		"position":     "bottom_center",
		"font_size_px": float64(54),
		"color":        "#FFFFFF",
		"background": map[string]any{
			"color": "#000000", "opacity": 0.65, "radius": 12.0,
			"padding": []any{14.0, 8.0},
		},
	})
	if err != nil {
		t.Fatalf("parseStyleBlock: %v", err)
	}
	background := block.Background
	if background == nil || !background.LiftToShape || background.Color != "#000000" ||
		background.Opacity == nil || *background.Opacity != 0.65 || background.Radius != 12 ||
		len(background.Padding) != 2 || background.Padding[0] != 14 || background.Padding[1] != 8 {
		t.Fatalf("background = %+v", background)
	}
}
