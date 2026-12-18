// subtitle_frame_gate.go owns the pre-NVENC subtitle contract check ticket
// CR-06. It runs after ASS lowering (prepareSubtitles) and before the plan is
// marshaled to Chronon/NVENC:
//
//   - every cue renders at most two real lines;
//   - every line measures inside the safe-area box with the real font file;
//   - every rune has a glyph in that font (no tofu);
//   - at most one cue block is active at any frame;
//   - the cue box sits inside the canvas lower band (bottom-centre captions);
//   - the box can hold the rendered lines at the declared font size.
package overlay

import (
	"fmt"
	"math"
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

// ValidateSubtitleBurn checks every lowered subtitle layer against the
// rendered-frame contract. It is fail-closed: any ambiguity (missing font,
// missing glyph, empty cue text) is an error, never a warning.
func ValidateSubtitleBurn(plan *Plan, box SubtitleStyleBox, fontFile string) (SubtitleBurnReport, error) {
	var report SubtitleBurnReport
	if plan == nil {
		return report, fmt.Errorf("subtitle gate: plan is required")
	}
	if box.Width <= 0 || box.Height <= 0 {
		return report, fmt.Errorf("subtitle gate: subtitle box must have positive size")
	}
	if box.X < 0 || box.Y < 0 || box.X+box.Width > plan.Canvas.Width || box.Y+box.Height > plan.Canvas.Height {
		return report, fmt.Errorf("subtitle gate: box x=%d y=%d w=%d h=%d escapes canvas %dx%d",
			box.X, box.Y, box.Width, box.Height, plan.Canvas.Width, plan.Canvas.Height)
	}
	if box.Y < plan.Canvas.Height/2 {
		return report, fmt.Errorf("subtitle gate: subtitle box y=%d is not anchored in the bottom band of the %dpx canvas",
			box.Y, plan.Canvas.Height)
	}
	parsed, err := gateFont(fontFile)
	if err != nil {
		return report, err
	}
	type cueWindow struct {
		id    string
		start int64
		end   int64
	}
	var cues []cueWindow
	for _, layer := range plan.Layers {
		if !strings.HasPrefix(layer.ID, "subtitle_cue_") {
			continue
		}
		if layer.Type != "text" {
			return report, fmt.Errorf("subtitle gate: %s has type %q, want text", layer.ID, layer.Type)
		}
		text := strings.TrimSpace(layer.Text)
		if text == "" {
			return report, fmt.Errorf("subtitle gate: %s carries empty text", layer.ID)
		}
		lines := strings.Split(text, "\n")
		if len(lines) > MaxSubtitleLines {
			return report, fmt.Errorf("subtitle gate: %s renders %d lines (max %d): %q",
				layer.ID, len(lines), MaxSubtitleLines, text)
		}
		if len(lines) > report.MaxLines {
			report.MaxLines = len(lines)
		}
		fontSize := 0.0
		if layer.Style != nil {
			fontSize = layer.Style.FontSize
		}
		if fontSize <= 0 {
			return report, fmt.Errorf("subtitle gate: %s has no font size", layer.ID)
		}
		needed := math.Ceil(float64(len(lines)) * fontSize * subtitleLineHeightFactor)
		if needed > float64(box.Height)+1 {
			return report, fmt.Errorf("subtitle gate: %s needs %.0fpx height, box is %dpx", layer.ID, needed, box.Height)
		}
		for _, line := range lines {
			if strings.TrimSpace(line) == "" {
				return report, fmt.Errorf("subtitle gate: %s has an empty line", layer.ID)
			}
			width, err := measuredLineWidthErr(line, fontFile, fontSize)
			if err != nil {
				return report, fmt.Errorf("subtitle gate: %s line %q: %w", layer.ID, line, err)
			}
			if width > report.MaxLineW {
				report.MaxLineW = width
			}
			if width > float64(box.Width)+0.5 {
				return report, fmt.Errorf("subtitle gate: %s line %q measures %.1fpx, box is %dpx", layer.ID, line, width, box.Width)
			}
			if err := gateGlyphCoverage(parsed, line); err != nil {
				return report, fmt.Errorf("subtitle gate: %s line %q: %w", layer.ID, line, err)
			}
		}
		if layer.DurationFrames <= 0 {
			return report, fmt.Errorf("subtitle gate: %s has non-positive duration", layer.ID)
		}
		start := layer.StartFrame
		end := start + layer.DurationFrames
		if plan.Canvas.DurationFrames > 0 && end > plan.Canvas.DurationFrames {
			return report, fmt.Errorf("subtitle gate: %s window %d..%d exceeds clip frames %d", layer.ID, start, end, plan.Canvas.DurationFrames)
		}
		cues = append(cues, cueWindow{id: layer.ID, start: start, end: end})
		report.CueCount++
		if report.FirstFrame == 0 || start < report.FirstFrame {
			report.FirstFrame = start
		}
		if end > report.LastEndFrame {
			report.LastEndFrame = end
		}
	}
	if report.CueCount == 0 {
		return report, fmt.Errorf("subtitle gate: burn requested but no subtitle cue layer was lowered")
	}
	// One cue block active at a time: sort by start and require no overlap.
	for i := 1; i < len(cues); i++ {
		for j := i; j > 0 && cues[j].start < cues[j-1].start; j-- {
			cues[j], cues[j-1] = cues[j-1], cues[j]
		}
	}
	for i := 1; i < len(cues); i++ {
		if cues[i].start < cues[i-1].end {
			return report, fmt.Errorf("subtitle gate: cues %s and %s overlap at frame %d",
				cues[i-1].id, cues[i].id, cues[i].start)
		}
	}
	report.BoxW = float64(box.Width)
	return report, nil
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

// measuredLineWidthErr is the fail-closed companion of measuredLineWidth for
// the gate: a line that cannot be measured (unparseable/missing font) is an
// error instead of a silently estimated width.
func measuredLineWidthErr(line, fontFile string, fontSize float64) (float64, error) {
	if line == "" || fontSize <= 0 {
		return 0, fmt.Errorf("invalid line/size")
	}
	parsed, err := gateFont(fontFile)
	if err != nil {
		return 0, err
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

// measuredLineWidth delegates the legacy helper, keeping the function name it
// had before the gate existed.
func measuredLineWidthSafe(line, fontFile string, fontSize float64) (float64, error) {
	return measuredLineWidthErr(line, fontFile, fontSize)
}
