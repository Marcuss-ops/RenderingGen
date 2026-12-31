package overlay

import (
	"os"
	"path/filepath"
	"testing"
)

func gateFixtureFont(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "assets", "fonts", "Inter-Bold.ttf")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fixture font missing: %v", err)
	}
	return path
}

func gateFixturePlan(cues ...Layer) *Plan {
	return &Plan{
		Canvas: Canvas{Width: 1920, Height: 1080, FPSNum: 30, FPSDen: 1, DurationFrames: 900},
		Layers: cues,
	}
}

func gateFixtureCue(id, text string, start, dur int64) Layer {
	return Layer{
		ID:             id,
		Type:           "text",
		Text:           text,
		StartFrame:     start,
		DurationFrames: dur,
		Style:          &LayerStyle{FontSize: 58},
	}
}

func gateFixtureBox() SubtitleStyleBox {
	// 1920x1080, side margin 120, bottom-centre box 1680x145 at y=792.
	return SubtitleStyleBox{X: 120, Y: 792, Width: 1680, Height: 145}
}

func TestSubtitleGateAcceptsTwoBottomCentreLines(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(
		gateFixtureCue("subtitle_cue_0001", "Prima riga di testo leggibile\nSeconda riga completa", 0, 90),
		gateFixtureCue("subtitle_cue_0002", "Cue successiva senza sovrapposizione", 90, 120),
	)
	report, err := ValidateSubtitleBurn(plan, gateFixtureBox(), font)
	if err != nil {
		t.Fatalf("valid two-line captions rejected: %v", err)
	}
	if report.CueCount != 2 || report.MaxLines != 2 {
		t.Fatalf("report = %+v, want 2 cues max 2 lines", report)
	}
	if report.MaxLineW <= 0 || report.MaxLineW > report.BoxW {
		t.Fatalf("max line width %.1f outside box %.1f", report.MaxLineW, report.BoxW)
	}
}

func TestSubtitleGateRejectsThreeLines(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "uno\ndue\ntre", 0, 60))
	if _, err := ValidateSubtitleBurn(plan, gateFixtureBox(), font); err == nil {
		t.Fatal("3-line cue must be rejected before NVENC")
	}
}

func TestSubtitleGateRejectsOverlappingCues(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(
		gateFixtureCue("subtitle_cue_0001", "prima", 0, 90),
		gateFixtureCue("subtitle_cue_0002", "seconda", 60, 90),
	)
	if _, err := ValidateSubtitleBurn(plan, gateFixtureBox(), font); err == nil {
		t.Fatal("overlapping cues (two active blocks) must be rejected")
	}
}

func TestSubtitleGateRejectsLineWiderThanBoxWithRealMetrics(t *testing.T) {
	font := gateFixtureFont(t)
	long := "Questa riga e volutamente lunghissima per superare la larghezza reale della box"
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", long, 0, 60))
	if _, err := ValidateSubtitleBurn(plan, gateFixtureBox(), font); err == nil {
		t.Fatal("line wider than the real-font box must be rejected")
	}
}

func TestSubtitleGateRejectsMissingGlyph(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "emoji 😀 non coperta", 0, 60))
	if _, err := ValidateSubtitleBurn(plan, gateFixtureBox(), font); err == nil {
		t.Fatal("missing glyph (tofu) must be rejected")
	}
}

func TestSubtitleGateRejectsOutOfCanvasAndNotBottom(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "ciao", 0, 60))

	out := gateFixtureBox()
	out.X = 400
	if _, err := ValidateSubtitleBurn(plan, out, font); err == nil {
		t.Fatal("box overflowing canvas must be rejected")
	}
	top := gateFixtureBox()
	top.Y = 200
	if _, err := ValidateSubtitleBurn(plan, top, font); err == nil {
		t.Fatal("subtitle box outside the bottom band must be rejected")
	}
}

func TestSubtitleGateAcceptsEverySupportedAnchor(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "ciao", 0, 60))
	boxes := []struct {
		name string
		box  SubtitleStyleBox
	}{
		{"bottom_center", SubtitleStyleBox{X: 120, Y: 792, Width: 1680, Height: 145}},
		{"top_center", SubtitleStyleBox{X: 120, Y: 108, Width: 1680, Height: 145}},
		{"middle_center", SubtitleStyleBox{X: 120, Y: 467, Width: 1680, Height: 145}},
	}
	for _, tc := range boxes {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateSubtitleBurn(plan, tc.box, font); err != nil {
				t.Fatalf("supported subtitle anchor rejected: %v", err)
			}
		})
	}
}

func TestSubtitleGateRejectsMissingFontEmptyCuesAndTooShortBox(t *testing.T) {
	font := gateFixtureFont(t)
	plan := gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "ciao", 0, 60))

	if _, err := ValidateSubtitleBurn(plan, gateFixtureBox(), ""); err == nil {
		t.Fatal("missing font file must fail closed")
	}
	if _, err := ValidateSubtitleBurn(gateFixturePlan(), gateFixtureBox(), font); err == nil {
		t.Fatal("burn with no lowered cue layer must fail closed")
	}
	short := gateFixtureBox()
	short.Height = 100
	if _, err := ValidateSubtitleBurn(gateFixturePlan(gateFixtureCue("subtitle_cue_0001", "uno\ndue", 0, 60)), short, font); err == nil {
		t.Fatal("box too short for two lines must be rejected")
	}
}
