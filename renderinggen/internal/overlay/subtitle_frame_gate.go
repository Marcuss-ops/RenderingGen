// subtitle_frame_gate.go owns the pre-NVENC subtitle contract check ticket
// CR-06. It runs after ASS lowering (prepareSubtitles) and before the plan is
// marshaled to Chronon/NVENC:
//
//   - every cue renders at most two real lines;
//   - every line measures inside the safe-area box with the real font file;
//   - every rune has a glyph in that font (no tofu);
//   - at most one cue block is active at any frame;
//   - the cue box sits on one of the supported subtitle anchor bands;
//   - the box can hold the rendered lines at the declared font size.
package overlay

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// MaxSubtitleLines is the hard on-screen line budget verified before encode.
const MaxSubtitleLines = 2

// subtitleLineHeightFactor mirrors the line pitch used by the caption plate
// and box geometry (1.25x font size for burned captions).
const subtitleLineHeightFactor = 1.25

// SubtitleBurnReport summarizes what the gate inspected (for logs/metrics).
type SubtitleBurnReport struct {
	CueCount     int
	MaxLines     int
	MaxLineW     float64
	BoxW         float64
	FirstFrame   int64
	LastEndFrame int64
}

type subtitleCueWindow struct {
	id    string
	start int64
	end   int64
}

// ValidateSubtitleBurn checks every lowered subtitle layer against the
// rendered-frame contract. It is fail-closed: any ambiguity (missing font,
// missing glyph, empty cue text) is an error, never a warning.
func ValidateSubtitleBurn(plan *Plan, box SubtitleStyleBox, fontFile string) (SubtitleBurnReport, error) {
	var report SubtitleBurnReport
	if err := validateSubtitleBox(plan, box); err != nil {
		return report, err
	}
	parsed, err := gateFont(fontFile)
	if err != nil {
		return report, err
	}
	cues, err := collectSubtitleCueWindows(plan, box, parsed, &report)
	if err != nil {
		return report, err
	}
	if report.CueCount == 0 {
		return report, fmt.Errorf("subtitle gate: burn requested but no subtitle cue layer was lowered")
	}
	if err := validateSubtitleCueWindows(cues); err != nil {
		return report, err
	}
	report.BoxW = float64(box.Width)
	return report, nil
}

func validateSubtitleBox(plan *Plan, box SubtitleStyleBox) error {
	if plan == nil {
		return fmt.Errorf("subtitle gate: plan is required")
	}
	if box.Width <= 0 || box.Height <= 0 {
		return fmt.Errorf("subtitle gate: subtitle box must have positive size")
	}
	if box.X < 0 || box.Y < 0 || box.X+box.Width > plan.Canvas.Width || box.Y+box.Height > plan.Canvas.Height {
		return fmt.Errorf("subtitle gate: box x=%d y=%d w=%d h=%d escapes canvas %dx%d",
			box.X, box.Y, box.Width, box.Height, plan.Canvas.Width, plan.Canvas.Height)
	}
	// PipelineGen owns placement and subtitleCueGeometry supports bottom,
	// top, and middle anchors. Validate the resolved geometry against those
	// same anchors instead of silently imposing bottom_center here.
	canvasH := float64(plan.Canvas.Height)
	boxH := float64(box.Height)
	actualCenter := float64(box.Y) + boxH/2
	anchors := []struct {
		name   string
		center float64
	}{
		{"bottom_center", canvasH * SubtitleBottomCenterYFraction},
		{"top_center", canvasH*SubtitleTopCenterYFraction + boxH/2},
		{"middle_center", canvasH / 2},
	}
	anchored := false
	for _, anchor := range anchors {
		if math.Abs(actualCenter-anchor.center) <= 2 {
			anchored = true
			break
		}
	}
	if !anchored {
		return fmt.Errorf("subtitle gate: subtitle box y=%d is not anchored to a supported subtitle band on the %dpx canvas",
			box.Y, plan.Canvas.Height)
	}
	return nil
}

func collectSubtitleCueWindows(plan *Plan, box SubtitleStyleBox, parsed *sfnt.Font, report *SubtitleBurnReport) ([]subtitleCueWindow, error) {
	var cues []subtitleCueWindow
	for _, layer := range plan.Layers {
		if !strings.HasPrefix(layer.ID, "subtitle_cue_") {
			continue
		}
		win, err := validateSubtitleCueLayer(layer, plan.Canvas, box, parsed, report)
		if err != nil {
			return nil, err
		}
		cues = append(cues, win)
		report.CueCount++
		if report.FirstFrame == 0 || win.start < report.FirstFrame {
			report.FirstFrame = win.start
		}
		if win.end > report.LastEndFrame {
			report.LastEndFrame = win.end
		}
	}
	return cues, nil
}

func validateSubtitleCueLayer(layer Layer, canvas Canvas, box SubtitleStyleBox, parsed *sfnt.Font, report *SubtitleBurnReport) (subtitleCueWindow, error) {
	lines, fontSize, err := subtitleCueMetrics(layer, box)
	if err != nil {
		return subtitleCueWindow{}, err
	}
	if len(lines) > report.MaxLines {
		report.MaxLines = len(lines)
	}
	for _, line := range lines {
		if err := validateSubtitleLine(layer.ID, line, float64(box.Width), parsed, fontSize, report); err != nil {
			return subtitleCueWindow{}, err
		}
	}
	if layer.DurationFrames <= 0 {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s has non-positive duration", layer.ID)
	}
	start := layer.StartFrame
	end := start + layer.DurationFrames
	if canvas.DurationFrames > 0 && end > canvas.DurationFrames {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s window %d..%d exceeds clip frames %d",
			layer.ID, start, end, canvas.DurationFrames)
	}
	return subtitleCueWindow{id: layer.ID, start: start, end: end}, nil
}

// subtitleCueMetrics validates the textual shape and font size of one cue and
// returns its lines so the caller can measure them.
func subtitleCueMetrics(layer Layer, box SubtitleStyleBox) ([]string, float64, error) {
	if layer.Type != "text" {
		return nil, 0, fmt.Errorf("subtitle gate: %s has type %q, want text", layer.ID, layer.Type)
	}
	text := strings.TrimSpace(layer.Text)
	if text == "" {
		return nil, 0, fmt.Errorf("subtitle gate: %s carries empty text", layer.ID)
	}
	lines := strings.Split(text, "\n")
	if len(lines) > MaxSubtitleLines {
		return nil, 0, fmt.Errorf("subtitle gate: %s renders %d lines (max %d): %q",
			layer.ID, len(lines), MaxSubtitleLines, text)
	}
	fontSize := 0.0
	if layer.Style != nil {
		fontSize = layer.Style.FontSize
	}
	if fontSize <= 0 {
		return nil, 0, fmt.Errorf("subtitle gate: %s has no font size", layer.ID)
	}
	needed := math.Ceil(float64(len(lines)) * fontSize * subtitleLineHeightFactor)
	if needed > float64(box.Height)+1 {
		return nil, 0, fmt.Errorf("subtitle gate: %s needs %.0fpx height, box is %dpx", layer.ID, needed, box.Height)
	}
	return lines, fontSize, nil
}

func validateSubtitleLine(layerID, line string, boxWidth float64, parsed *sfnt.Font, fontSize float64, report *SubtitleBurnReport) error {
	if strings.TrimSpace(line) == "" {
		return fmt.Errorf("subtitle gate: %s has an empty line", layerID)
	}
	width, err := measureSubtitleLineWidth(parsed, line, fontSize)
	if err != nil {
		return fmt.Errorf("subtitle gate: %s line %q: %w", layerID, line, err)
	}
	if width > report.MaxLineW {
		report.MaxLineW = width
	}
	if width > boxWidth+0.5 {
		return fmt.Errorf("subtitle gate: %s line %q measures %.1fpx, box is %.0fpx", layerID, line, width, boxWidth)
	}
	if err := gateGlyphCoverage(parsed, line); err != nil {
		return fmt.Errorf("subtitle gate: %s line %q: %w", layerID, line, err)
	}
	return nil
}

// validateSubtitleCueWindows sorts by start and requires no overlap: one cue
// block active at a time.
func validateSubtitleCueWindows(cues []subtitleCueWindow) error {
	sort.Slice(cues, func(i, j int) bool { return cues[i].start < cues[j].start })
	for i := 1; i < len(cues); i++ {
		if cues[i].start < cues[i-1].end {
			return fmt.Errorf("subtitle gate: cues %s and %s overlap at frame %d",
				cues[i-1].id, cues[i].id, cues[i].start)
		}
	}
	return nil
}

func gateFont(fontFile string) (*sfnt.Font, error) {
	if strings.TrimSpace(fontFile) == "" {
		return nil, fmt.Errorf("subtitle gate: no font file provided for measurement")
	}
	parsed := captionFont(fontFile)
	if parsed == nil {
		return nil, fmt.Errorf("subtitle gate: cannot parse font file %s", fontFile)
	}
	return parsed, nil
}

func gateGlyphCoverage(f *sfnt.Font, line string) error {
	var buf sfnt.Buffer
	for _, r := range line {
		if r == ' ' || r == '\t' {
			continue
		}
		index, err := f.GlyphIndex(&buf, r)
		if err != nil || index == 0 {
			return fmt.Errorf("font has no glyph for %q (U+%04X)", string(r), r)
		}
	}
	return nil
}

// measureSubtitleLineWidth is the fail-closed width measurement of the gate:
// it uses the already-parsed font (no cache lookup per line) and rejects a
// line whose glyphs are missing instead of estimating silently.
func measureSubtitleLineWidth(parsed *sfnt.Font, line string, fontSize float64) (float64, error) {
	if line == "" || fontSize <= 0 {
		return 0, fmt.Errorf("invalid line/size")
	}
	ppem := fixed.Int26_6(math.Round(fontSize * 64))
	var buf sfnt.Buffer
	var total fixed.Int26_6
	for _, r := range line {
		index, err := parsed.GlyphIndex(&buf, r)
		if err != nil || index == 0 {
			return 0, fmt.Errorf("missing glyph for %q", string(r))
		}
		advance, err := parsed.GlyphAdvance(&buf, index, ppem, font.HintingNone)
		if err != nil {
			return 0, err
		}
		total += advance
	}
	return float64(total) / 64, nil
}
