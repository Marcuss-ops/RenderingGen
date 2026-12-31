package overlay

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Documentary Highlighting motions are phrase-relative. Text byte ranges are
// exact; their marker shapes are laid out against the same wrapped lines as
// the text layer and use a lightweight Playfair advance model for geometry.
// The renderer owns glyph shaping; these shapes only provide the colored ink
// plate and are padded slightly so antialiased glyph edges remain covered.
type documentaryTarget struct {
	start  int
	end    int
	line   int
	prefix string
	value  string
}

var documentaryNeedles = map[string][][]string{
	"doc_01_yellow_marker_sweep":       {{"condanna"}, {"decisione"}},
	"doc_03_documentary_quote_marker":  {{"contestare gli accertamenti"}, {"consulenze tecniche"}},
	"doc_04_archival_source_highlight": {{"atti ufficiali depositati"}, {"atti ufficiali"}},
	"doc_05_selective_phrase_tracking": {{"valutazioni tecniche contrapposte"}, {"tecniche contrapposte"}},
	"doc_06_red_keyword_punch":         {{"responsabilità"}, {"responsabilita"}},
	"doc_08_mixed_font_emphasis":       {{"sentenze definitive"}, {"indagini ancora aperte"}},
	"doc_09_cinematic_underline_draw":  {{"ulteriori integrazioni"}, {"archiviazione"}},
	"doc_10_selective_contrast_focus":  {{"metodi e ai suoi limiti"}, {"limiti"}},
	"doc_11_headline_cinematic_zoom":   {{"presunzione di innocenza"}, {"sentenza definitiva"}},
	"doc_13_analog_scanner_highlight":  {{"fatti e interpretazioni"}, {"interpretazioni"}},
	"doc_14_dual_highlight_sequence":   {{"fatti"}, {"interpretazioni"}},
	"doc_15_documentary_source_focus":  {{"fonti verificabili"}, {"fonti"}},
}

// These public phrase_highlight IDs are catalog aliases for the established
// documentary recipes. Resolve them before applying targeting, color, and
// marker behavior so both vocabularies produce the same render semantics.
var documentaryPhraseAliases = map[string]string{
	"phrase_highlight_soft_marker":    "doc_01_yellow_marker_sweep",
	"phrase_highlight_archive_yellow": "doc_04_archival_source_highlight",
	"phrase_highlight_evidence_red":   "doc_06_red_keyword_punch",
	"phrase_highlight_phrase_focus":   "doc_10_selective_contrast_focus",
	"phrase_highlight_document_scan":  "doc_13_analog_scanner_highlight",
}

func compileDocumentaryPhraseMotion(ri resolvedItem, src *semanticPlan, text Layer, id string) ([]Layer, error) {
	if text.Text == "" || text.Style == nil || len(text.Position) != 2 {
		return nil, fmt.Errorf("overlay: documentary motion %q requires resolved phrase text geometry", id)
	}
	semanticID := id
	if canonical, ok := documentaryPhraseAliases[id]; ok {
		semanticID = canonical
	}
	if _, ok := documentaryMotionIDs[semanticID]; !ok {
		return nil, fmt.Errorf("overlay: unsupported documentary phrase motion %q", id)
	}
	targets, matched := documentaryTargets(text.Text, semanticID)
	// Keep phrase color owned by the selected visual style. In particular, a
	// highlight motion must never fade the underlying copy to grey: the marker
	// is the emphasis. Black is only the fallback when no caller fill exists.
	var markers []Layer
	if strings.TrimSpace(text.Style.Fill) == "" {
		text.Style.Fill = "#000000"
	}
	for index, target := range targets {
		if target.start < 0 || target.end > len(text.Text) || target.start >= target.end {
			continue
		}
		spanID := fmt.Sprintf("%s-target-%d", id, index+1)
		span := map[string]any{"start": target.start, "end": target.end, "semantic_id": spanID}
		style := map[string]any{}
		// doc_08's mixed-font emphasis is only meaningful on the matched
		// wording. The whole-phrase fallback keeps the base typography so a
		// missing needle cannot silently restyle (or lighten) the copy.
		if color := documentaryTextColor(semanticID); color != "" &&
			(semanticID != "doc_08_mixed_font_emphasis" || matched) {
			style["color"] = color
		}
		if font := documentaryTextFont(semanticID); font != "" && matched {
			style["font"] = font
		}
		if len(style) > 0 {
			span["style"] = style
		}
		text.TextSpans = append(text.TextSpans, span)
		if documentaryNeedsMarker(semanticID) {
			markers = append(markers, documentaryMarker(text, src, semanticID, target, index)...)
		}
	}
	// doc_08 used to append an Inter-Bold duplicate of the target span. The
	// renderer now applies the span font and colour in place, so the phrase is
	// rendered exactly once with a genuine mixed-font emphasis.
	return append(markers, text), nil
}

var documentaryMotionIDs = map[string]struct{}{
	"doc_01_yellow_marker_sweep": {}, "doc_02_multiline_stagger_highlight": {}, "doc_03_documentary_quote_marker": {},
	"doc_04_archival_source_highlight": {}, "doc_05_selective_phrase_tracking": {}, "doc_06_red_keyword_punch": {},
	"doc_07_word_impact_reveal": {}, "doc_08_mixed_font_emphasis": {}, "doc_09_cinematic_underline_draw": {},
	"doc_10_selective_contrast_focus": {}, "doc_11_headline_cinematic_zoom": {}, "doc_12_quote_line_by_line_reveal": {},
	"doc_13_analog_scanner_highlight": {}, "doc_14_dual_highlight_sequence": {}, "doc_15_documentary_source_focus": {},
}

func documentaryTargets(text, id string) ([]documentaryTarget, bool) {
	if id == "doc_02_multiline_stagger_highlight" || id == "doc_12_quote_line_by_line_reveal" {
		var out []documentaryTarget
		at := 0
		for lineIndex, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) != "" {
				out = append(out, documentaryTarget{start: at, end: at + len(line), line: lineIndex, value: line})
			}
			at += len(line) + 1
		}
		return out, true
	}

	// Match against the unwrapped copy so a preferred phrase survives the
	// compiler's line wrapping, then split the match back into one target per
	// line. A cross-line span otherwise misses the needle and falls back to the
	// whole phrase, which duplicates the text in doc_08's alternate font layer.
	normalized := strings.ReplaceAll(text, "\n", " ")
	lower := strings.ToLower(normalized)
	if needles, ok := documentaryNeedles[id]; ok {
		for _, alternatives := range needles {
			for _, needle := range alternatives {
				at := strings.Index(lower, strings.ToLower(needle))
				if at >= 0 {
					if id != "doc_14_dual_highlight_sequence" {
						return targetsForRange(text, at, at+len(needle)), true
					}
					first := targetsForRange(text, at, at+len(needle))
					secondAt := strings.LastIndex(lower, "interpretazioni")
					if secondAt > at {
						return append(first, targetsForRange(text, secondAt, secondAt+len("interpretazioni"))...), true
					}
					return first, true
				}
			}
		}
	}

	// If a motion's preferred wording is absent, emphasize the actual phrase as
	// a whole. Guessing the last token made the marker appear on arbitrary words
	// unrelated to the motion's intended emphasis. The bool reports whether a
	// preferred needle matched; doc_08 needs it to avoid duplicating the whole
	// phrase in the alternate font layer.
	var out []documentaryTarget
	at := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, targetAt(text, at, at+len(line)))
		}
		at += len(line) + 1
	}
	return out, false
}

func lightSolidBackground(background *semanticBackground) bool {
	if background == nil || background.Kind != "color" || len(background.Color) < 3 {
		return false
	}
	return background.Color[0] >= 0.92 && background.Color[1] >= 0.92 && background.Color[2] >= 0.92
}

// targetsForRange splits a byte range into per-line targets. The range may
// cross one or more wrapped lines; newlines are excluded from the targets.
func targetsForRange(text string, start, end int) []documentaryTarget {
	out := make([]documentaryTarget, 0, 2)
	for start < end {
		lineEnd := len(text)
		if n := strings.IndexByte(text[start:], '\n'); n >= 0 {
			lineEnd = start + n
		}
		segmentEnd := end
		if segmentEnd > lineEnd {
			segmentEnd = lineEnd
		}
		if segmentEnd > start {
			out = append(out, targetAt(text, start, segmentEnd))
		}
		if segmentEnd < lineEnd {
			start = segmentEnd
			continue
		}
		start = lineEnd + 1
	}
	return out
}

func targetAt(text string, start, end int) documentaryTarget {
	line := strings.Count(text[:start], "\n")
	lineStart := strings.LastIndex(text[:start], "\n") + 1
	return documentaryTarget{start: start, end: end, line: line, prefix: text[lineStart:start], value: text[start:end]}
}

func documentaryTextColor(id string) string {
	switch id {
	case "doc_06_red_keyword_punch":
		return "#FFFFFF"
	case "doc_10_selective_contrast_focus":
		return "#111827"
	case "doc_08_mixed_font_emphasis":
		// Warm dark brown stays legible on both the white documentary plate
		// and the amber marker, unlike the old amber-on-amber pair.
		return "#7C2D12"
	default:
		return ""
	}
}

// documentaryTextFont is the per-span alternate family. The base phrase uses
// the preset's bold sans; doc_08 contrasts the matched wording with an italic
// serif. The path travels through the Chronon span style contract.
func documentaryTextFont(id string) string {
	if id != "doc_08_mixed_font_emphasis" {
		return ""
	}
	path, ok := runtimeFontPath("playfair_display_italic")
	if !ok {
		return ""
	}
	return path
}

func documentaryHighlightColor(id string) string {
	switch id {
	case "doc_06_red_keyword_punch":
		return "#DC2626"
	case "doc_15_documentary_source_focus":
		return "#06B6D4"
	case "doc_10_selective_contrast_focus":
		return "#38BDF8"
	case "doc_08_mixed_font_emphasis":
		return "#D97706"
	case "doc_13_analog_scanner_highlight":
		return "#FFE600"
	default:
		return "#FFE600"
	}
}

func documentaryNeedsMarker(id string) bool {
	switch id {
	case "doc_01_yellow_marker_sweep", "doc_02_multiline_stagger_highlight", "doc_03_documentary_quote_marker",
		"doc_04_archival_source_highlight", "doc_05_selective_phrase_tracking", "doc_06_red_keyword_punch", "doc_08_mixed_font_emphasis",
		"doc_09_cinematic_underline_draw", "doc_10_selective_contrast_focus", "doc_11_headline_cinematic_zoom",
		"doc_07_word_impact_reveal", "doc_12_quote_line_by_line_reveal", "doc_13_analog_scanner_highlight", "doc_14_dual_highlight_sequence",
		"doc_15_documentary_source_focus":
		return true
	default:
		return false
	}
}

func documentaryMarker(text Layer, src *semanticPlan, id string, target documentaryTarget, index int) []Layer {
	fontSize := text.Style.FontSize
	if fontSize <= 0 {
		fontSize = 72
	}
	lineText := text.Text
	lineStart := strings.LastIndex(lineText[:target.start], "\n") + 1
	lineEnd := len(lineText)
	if n := strings.Index(lineText[target.end:], "\n"); n >= 0 {
		lineEnd = target.end + n
	}
	line := lineText[lineStart:lineEnd]
	prefix := lineText[lineStart:target.start]
	value := lineText[target.start:target.end]
	if id == "doc_02_multiline_stagger_highlight" || id == "doc_12_quote_line_by_line_reveal" {
		prefix, value = "", line
	}
	fontFile := text.Style.Font
	// Keep the line origin in the text compiler's existing centering model;
	// only the highlighted span width uses font metrics. This avoids moving the
	// marker relative to the renderer's centered line box while giving the ink
	// enough measured width to cover the actual glyphs.
	lineAdvance := documentaryAdvance(line, fontSize)
	prefixAdvance := documentaryAdvance(prefix, fontSize)
	valueAdvance := documentaryGlyphAdvance(value, fontFile, fontSize) + float64(len([]rune(value)))*text.Style.Tracking
	width := math.Max(fontSize*1.6, valueAdvance+fontSize*0.20)
	if id == "doc_02_multiline_stagger_highlight" || id == "doc_12_quote_line_by_line_reveal" {
		width = valueAdvance + fontSize*0.20
	}
	if width > float64(src.Width-64) {
		width = float64(src.Width - 64)
	}
	lineCount := strings.Count(text.Text, "\n") + 1
	// Use the same line pitch as text fitting. The marker follows the wrapped
	// glyph line instead of deriving its vertical positions from a separate,
	// tighter heuristic that drifted across three-line phrases.
	lineHeight := fontSize * textLineSpacingFactor
	y := text.Position[1] + (float64(target.line)-(float64(lineCount)-1)/2)*lineHeight
	markerHeight := fontSize * 0.72
	markerColor := documentaryRGB(documentaryHighlightColor(id))
	if id == "doc_09_cinematic_underline_draw" {
		markerColor = []float64{0.16, 0.20, 0.25, 0.96}
		markerHeight = math.Max(3, fontSize*0.035)
		y += fontSize * 0.54
	}
	x := -lineAdvance/2 + prefixAdvance + valueAdvance/2
	if id == "doc_02_multiline_stagger_highlight" || id == "doc_12_quote_line_by_line_reveal" {
		x = 0
	}
	textOriginX, textOriginY := text.Position[0], text.Position[1]
	if text.ScreenSpace && math.Abs(text.Position[0]) < 1e-6 && math.Abs(text.Position[1]) < 1e-6 {
		// Screen-space text uses offsets from the canvas center ([0,0] is
		// centered); shape positions use absolute canvas coordinates. Some
		// compiled plans already materialize absolute center coordinates, so
		// only convert the canonical zero-offset case.
		textOriginX += float64(src.Width) / 2
		textOriginY += float64(src.Height) / 2
	}
	y += textOriginY - text.Position[1]
	enter := int64(36)
	if id == "doc_02_multiline_stagger_highlight" || id == "doc_12_quote_line_by_line_reveal" {
		enter = 20 + int64(index)*18
	}
	if duration := text.DurationFrames; enter > duration/2 {
		enter = duration / 2
	}
	markerBox := canvasBox{left: textOriginX + x - width/2, top: y - markerHeight/2, width: width, height: markerHeight}
	marker := Layer{
		ID: fmt.Sprintf("%s-marker-%d", text.ID, index+1), Type: "shape",
		Size: []float64{width, markerHeight}, Position: markerBox.position("shape", true, src.Width, src.Height),
		StartFrame: text.StartFrame, DurationFrames: text.DurationFrames, ScreenSpace: true,
		Opacity: floatPointer(0.88), Shape: &LayerShape{Type: "rounded_rect", Fill: markerColor, Radius: math.Min(fontSize*0.06, markerHeight/2)},
		Animation: &LayerAnimation{Tracks: []AnimationTrack{
			{Property: "scale_x", Easing: "out_cubic", Keyframes: []AnimationKeyframe{{Frame: 0, Value: 0.01}, {Frame: enter, Value: 1.0}}},
			{Property: "position_x", Easing: "out_cubic", Keyframes: []AnimationKeyframe{{Frame: 0, Value: -width * 0.495}, {Frame: enter, Value: 0.0}}},
		}},
	}
	return []Layer{marker}
}

func documentaryAdvance(text string, fontSize float64) float64 {
	units := 0.0
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			units += 0.22
		case strings.ContainsRune("ilI.,:;!'|", r):
			units += 0.20
		case strings.ContainsRune("MW@%&", r):
			units += 0.58
		case unicode.IsPunct(r):
			units += 0.23
		default:
			units += 0.34
		}
	}
	return units * fontSize
}

func documentaryGlyphAdvance(text, fontFile string, fontSize float64) float64 {
	if measured, ok := measuredLineWidth(text, fontFile, fontSize); ok {
		return measured
	}
	// Keep the fallback in lockstep with the wrapper's layout model. The 1.1
	// safety margin used for caption plates is intentionally absent here: it is
	// not part of the text line's own origin and would shift every marker.
	return estimatedTextWidth(text, fontSize)
}

func documentaryRGB(hex string) []float64 {
	if len(hex) != 7 || hex[0] != '#' {
		return []float64{1, 0.9, 0, 0.88}
	}
	value, err := strconv.ParseUint(hex[1:], 16, 24)
	if err != nil {
		return []float64{1, 0.9, 0, 0.88}
	}
	return []float64{
		float64(value>>16&0xFF) / 255,
		float64(value>>8&0xFF) / 255,
		float64(value&0xFF) / 255,
		0.88,
	}
}

func floatPointer(v float64) *float64 { return &v }
