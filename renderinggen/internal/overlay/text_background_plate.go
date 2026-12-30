package overlay

// text_background_plate.go closes the gap between the overlay contract and the
// Chronon renderer: the plan's text style.background is lowered by the text
// compiler into `box_style`, but no Chronon renderer path reads
// `box_style.enabled`/`box_style.background` (only per-glyph highlight boxes are
// drawn). A payload that asked for `card_background` therefore validated and
// then rendered nothing.
//
// The supported primitive is a native shape layer. This pass runs once after
// every semantic item has been compiled, so it applies uniformly to a standalone
// phrase, an entity caption and a chain segment. It inserts a rounded rect
// immediately before the text layer, copies the text's lifetime and layer
// animation (opacity/position entrance) onto the plate, and clears the dead
// text-box field.
//
// Only runtime card_background entries carry LiftToShape. Preset-authored text
// backgrounds keep their historical wire form: lifting them would add layers to
// plans that never asked for the new visual and would change their goldens.

import (
	"math"
	"strconv"
	"strings"
)

// liftTextBackgroundPlates lowers runtime card backgrounds to native shape
// layers. fontFile is the absolute path of the materialized burn font when the
// caller has one (the subtitle pass); every other text plate keeps its authored
// box and passes "". Only burned cues measure their glyph run, because their
// text is the one that varies per line while the plate is derived from it.
func liftTextBackgroundPlates(plan *Plan, fontFile string) {
	if plan == nil || len(plan.Layers) == 0 {
		return
	}
	usedIDs := make(map[string]struct{}, len(plan.Layers))
	for _, layer := range plan.Layers {
		usedIDs[layer.ID] = struct{}{}
	}
	out := make([]Layer, 0, len(plan.Layers))
	plateIndex := 0
	for _, layer := range plan.Layers {
		plate, ok := textBackgroundPlate(&layer, plan.Canvas, usedIDs, plateIndex, fontFile)
		if !ok {
			out = append(out, layer)
			continue
		}
		plateIndex++
		layer.Style.Background = nil
		out = append(out, plate, layer)
		usedIDs[plate.ID] = struct{}{}
	}
	plan.Layers = out
}

func textBackgroundPlate(layer *Layer, canvas Canvas, usedIDs map[string]struct{}, plateIndex int, fontFile string) (Layer, bool) {
	// A captioned entity can select a camera-backed caption motion. That text
	// layer is still a text card and still owns style.background; skipping it
	// here left the first 3D captions with the dead box_style field while the
	// flat captions after them showed their plate. Lift both, preserving the
	// layer's space and camera requirement on the plate.
	if layer.Type != "text" || layer.Style == nil || layer.Style.Background == nil {
		return Layer{}, false
	}
	background := layer.Style.Background
	if !background.LiftToShape {
		return Layer{}, false
	}
	color, err := parseHexColor(background.Color)
	if err != nil || len(color) != 4 {
		return Layer{}, false
	}
	width, height := textPlateBox(*layer, fontFile)
	if width <= 0 || height <= 0 {
		return Layer{}, false
	}
	padX, padY := textPlatePadding(background.Padding)
	if isSubtitleCue(*layer) {
		// A burned cue's plate follows the line: the declared padding is the
		// ceiling, not a fixed gutter that makes a one-phrase cue as wide as a
		// two-line caption.
		padX = subtitlePlateSidePadding(width, padX)
	}
	width += 2 * padX
	height += 2 * padY
	if !finite(width) || !finite(height) || width <= 0 || height <= 0 {
		return Layer{}, false
	}
	radius := background.Radius
	if !finite(radius) || radius < 0 {
		radius = 0
	}
	if maxRadius := math.Min(width, height) / 2; radius > maxRadius {
		radius = maxRadius
	}
	// The text layer carries an absolute canvas centre, while a screen-space
	// shape carries an absolute canvas top-left. Derive both from one box so the
	// panel stays behind its glyphs instead of starting at the canvas centre.
	position := []float64{0, 0}
	plateScreenSpace := layer.ScreenSpace
	if len(layer.Position) >= 2 {
		box := canvasBoxFromCenter(layer.Position[0], layer.Position[1], width, height)
		// Flat plates are canvas-pinned overlays. The renderer's screen-space
		// shape contract consumes an absolute canvas top-left; scene-space
		// shapes consume a different origin and can drift away from text whose
		// position is an absolute centre. Keep camera-backed plates in their
		// authored space, but pin ordinary text plates to the same canvas box.
		if !layer.Enable3D {
			plateScreenSpace = true
		}
		position = box.position("shape", plateScreenSpace, canvas.Width, canvas.Height)
	}
	opacity := textPlateOpacity(background, layer)
	shapeType := "rect"
	if radius > 0 {
		shapeType = "rounded_rect"
	}
	plate := Layer{
		ID:             uniquePlateID(plateIDBase(*layer), usedIDs),
		Type:           "shape",
		Size:           []float64{width, height},
		Position:       position,
		StartFrame:     layer.StartFrame,
		DurationFrames: layer.DurationFrames,
		ScreenSpace:    plateScreenSpace,
		Enable3D:       layer.Enable3D,
		Opacity:        floatPointer(opacity),
		Shape:          &LayerShape{Type: shapeType, Fill: []float64{color[0], color[1], color[2], color[3]}, Radius: radius, Stroke: clonePlateStroke(background.Stroke)},
		Parent:         layer.Parent,
	}
	if background.Shadow != nil {
		shadow := *background.Shadow
		shadow.Offset = append([]float64(nil), background.Shadow.Offset...)
		plate.Style = &LayerStyle{Shadow: &shadow}
	}
	applyTextPlateMotion(&plate, layer, background, plateIndex, width)
	if layer.TransitionIn != nil {
		transition := *layer.TransitionIn
		plate.TransitionIn = &transition
	}
	return plate, true
}

func textPlateOpacity(background *LayerBackground, layer *Layer) float64 {
	opacity := 1.0
	if background.Opacity != nil && finite(*background.Opacity) && *background.Opacity >= 0 && *background.Opacity <= 1 {
		opacity = *background.Opacity
	}
	// The plate must fade with its text when a producer set a static layer
	// opacity (for example a documentary phrase split into 0.88-opacity runs).
	// Animation tracks are copied below; the static value is not an animation
	// track and would otherwise leave an opaque plate behind transparent text.
	if layer.Opacity != nil && finite(*layer.Opacity) && *layer.Opacity >= 0 && *layer.Opacity <= 1 {
		opacity *= *layer.Opacity
	}
	return opacity
}

// applyTextPlateMotion copies the card entrance, or the text's own animation
// when the card has no authored motion. The label starts when the plate settles.
func applyTextPlateMotion(plate, layer *Layer, background *LayerBackground, plateIndex int, width float64) {
	if motion := plateMotionForIndex(background, plateIndex); motion != "" {
		enter := int64(plateMotionDefaultEnterFrames)
		if layer.DurationFrames > 0 && enter > layer.DurationFrames/2 {
			enter = layer.DurationFrames / 2
		}
		if enter < 1 {
			enter = 1
		}
		if animation, ok := plateEntranceAnimation(motion, width, enter, layer.StartFrame); ok {
			plate.Animation = animation
		}
		// The plate entrance owns the card. Starting the label on the frame the
		// plate settles keeps it (and its shadow/glow) from hanging outside a
		// half-drawn or half-scaled rectangle.
		if layer.DurationFrames > enter {
			layer.StartFrame += enter
			layer.DurationFrames -= enter
		}
		revealPlateTextAfterEntrance(layer)
	} else if layer.Animation != nil {
		plate.Animation = &LayerAnimation{Tracks: cloneAnimationTracks(layer.Animation.Tracks)}
	}
}

func textPlateBox(layer Layer, fontFile string) (float64, float64) {
	// Burned subtitle cues carry the full safe-area box as their layer size.
	// Sizing the plate from that box would paint a full-width black bar; the
	// classic caption plate hugs the glyph run instead. Every other text layer
	// keeps its authored box.
	if isSubtitleCue(layer) {
		if width, height, ok := subtitleTextPlateBox(layer, fontFile); ok {
			return width, height
		}
	}
	if len(layer.Size) == 2 && finite(layer.Size[0]) && finite(layer.Size[1]) {
		return layer.Size[0], layer.Size[1]
	}
	return float64(layer.BoxWidth), float64(layer.BoxHeight)
}

// subtitleTextPlateBox measures the actual cue text so the plate hugs the
// longest line and the real line count. Clamped to the cue's safe-area box so
// an unexpectedly long line never escapes the authored subtitle area.
func subtitleTextPlateBox(layer Layer, fontFile string) (float64, float64, bool) {
	if layer.Style == nil || layer.Style.FontSize <= 0 {
		return 0, 0, false
	}
	lines := strings.Split(strings.TrimSpace(layer.Text), "\n")
	width := 0.0
	for _, line := range lines {
		if measured := captionLineWidth(strings.TrimSpace(line), fontFile, layer.Style.FontSize); measured > width {
			width = measured
		}
	}
	if width <= 0 {
		return 0, 0, false
	}
	height := float64(len(lines)) * layer.Style.FontSize * 1.25
	width, height = clampSubtitlePlateSize(layer, width, height)
	return width, height, true
}

func clampSubtitlePlateSize(layer Layer, width, height float64) (float64, float64) {
	if len(layer.Size) != 2 {
		return width, height
	}
	// textBackgroundPlate adds the padding AFTER this measurement; reserve
	// it here so the final plate still fits inside the safe-area box.
	padX, padY := 0.0, 0.0
	if layer.Style.Background != nil {
		padX, padY = textPlatePadding(layer.Style.Background.Padding)
	}
	if maxWidth := layer.Size[0] - 2*padX; maxWidth > 0 && width > maxWidth {
		width = maxWidth
	}
	if maxHeight := layer.Size[1] - 2*padY; maxHeight > 0 && height > maxHeight {
		height = maxHeight
	}
	return width, height
}

const (
	// subtitlePlateSideRatio is the caption plate's visible side margin as a
	// fraction of the widest line: 8% per side keeps a long line at the ~100px
	// gutter the product asked for, while a one-phrase cue shrinks with its
	// own text instead of carrying a full line's padding.
	subtitlePlateSideRatio = 0.08
	// subtitlePlateMinSidePX is the smallest side margin: ~0.45em at the 62px
	// caption preset, enough to keep the keyline off the rounded edge.
	subtitlePlateMinSidePX = 28.0
)

// subtitlePlateSidePadding returns the plate's horizontal margin for one cue.
// The declared padding is the ceiling (a caller asking for a tighter plate
// still gets it), the ratio scales the margin with the rendered line, and the
// floor keeps the shortest cues legible. The resulting plate is always more
// than 5% wider than the measured text: 8% per side is 16% total.
func subtitlePlateSidePadding(lineWidth, declared float64) float64 {
	if lineWidth <= 0 {
		return 0
	}
	pad := math.Round(lineWidth * subtitlePlateSideRatio)
	if pad < subtitlePlateMinSidePX {
		pad = subtitlePlateMinSidePX
	}
	if declared > 0 && pad > declared {
		pad = declared
	}
	return pad
}

func textPlatePadding(padding []float64) (float64, float64) {
	switch len(padding) {
	case 0:
		return 0, 0
	case 1:
		if finite(padding[0]) && padding[0] > 0 {
			return padding[0], padding[0]
		}
	default:
		padX, padY := padding[0], padding[1]
		if !finite(padX) || padX < 0 {
			padX = 0
		}
		if !finite(padY) || padY < 0 {
			padY = 0
		}
		return padX, padY
	}
	return 0, 0
}

func clonePlateStroke(stroke *LayerStroke) *LayerStroke {
	if stroke == nil {
		return nil
	}
	value := *stroke
	return &value
}

func cloneAnimationTracks(tracks []AnimationTrack) []AnimationTrack {
	if len(tracks) == 0 {
		return nil
	}
	out := make([]AnimationTrack, len(tracks))
	for i, track := range tracks {
		out[i] = track
		out[i].Keyframes = append([]AnimationKeyframe(nil), track.Keyframes...)
	}
	return out
}

// isSubtitleCue identifies a burned caption layer: the only text whose plate
// geometry is derived from a measured glyph run instead of an authored box.
func isSubtitleCue(layer Layer) bool {
	return strings.HasPrefix(layer.ID, "subtitle_cue_")
}

// plateIDBase keeps subtitle plates out of the `subtitle_cue_` namespace:
// the burn pass counts and idempotency-check cue layers by that prefix, so a
// plate named `subtitle_cue_0:plate` would be counted as a second cue.
func plateIDBase(layer Layer) string {
	if strings.HasPrefix(layer.ID, "subtitle_cue_") {
		return "subtitle_plate_" + strings.TrimPrefix(layer.ID, "subtitle_cue_")
	}
	return layer.ID + ":plate"
}

func uniquePlateID(base string, used map[string]struct{}) string {
	if _, exists := used[base]; !exists {
		return base
	}
	for suffix := 2; ; suffix++ {
		candidate := base + "-" + strconv.Itoa(suffix)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}
